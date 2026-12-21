package migrate

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/MohammadMD1383/modharbor/internal/hashutil"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/modmeta"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
	"github.com/MohammadMD1383/modharbor/internal/verrange"
)

// Dependency ranges and the mod set.
//
// Modrinth's version list only says which game versions and loaders a build
// supports. What a build needs from the other mods ("fabricloader >=0.17.0",
// "sodium 0.9.x") and what it cannot run with (fabric.mod.json "breaks",
// NeoForge type="incompatible", Modrinth "incompatible" dependencies) lives in
// the jar and in the version record, so the newest compatible build of each
// mod, picked on its own, can still refuse to start next to the loader or the
// other mods the plan picked. doctor and deps report that afterwards; this
// pass prevents it.
//
// Every jar the plan would install is fetched into a scratch directory, and
// the plan is handed to compat.Solve as one problem: each mod offers its
// planned build and up to maxRetreat older compatible builds, newest first;
// the jars that stay (kept, copied, or outside the plan) and the loader are
// fixed. The solver backtracks over those candidates for a set in which every
// declared range holds, reading an older jar only when the search reaches it.
// A mod that cannot get its newest build is held back to the newest one that
// fits and says which constraint drove it; when no set fits, a new mod is
// skipped with the explanation and an update keeps the installed jar, so a
// run never leaves the game unable to start because of a range it could have
// read.
//
// The real run always does this. A dry run does it when Options.ResolveDryRun
// is set (migrate --dry-run, update's plan); otherwise it shows the newest
// builds without downloading anything.

// maxRetreat bounds how many older builds of one project are fetched while
// looking for one whose ranges fit.
const maxRetreat = 8

// planJar is what the range pass knows about one result's jar.
type planJar struct {
	meta   *modmeta.Meta
	nested []modmeta.Nested
}

// provides lists every mod id the jar makes available, with its version.
func (p planJar) provides() map[string]string {
	out := map[string]string{}
	if p.meta != nil && p.meta.ModID != "" {
		out[strings.ToLower(p.meta.ModID)] = p.meta.Version
	}
	for _, n := range p.nested {
		if n.ModID != "" {
			if _, ok := out[strings.ToLower(n.ModID)]; !ok {
				out[strings.ToLower(n.ModID)] = n.Version
			}
		}
	}
	return out
}

func readPlanJar(path string) planJar {
	var p planJar
	if m, err := modmeta.Read(path); err == nil {
		p.meta = m
	}
	if n, err := modmeta.ReadNested(path); err == nil {
		p.nested = n
	}
	return p
}

// loaderModID is the id mods use to depend on the instance's loader.
func loaderModID(t instance.Type) string {
	switch t {
	case instance.TypeFabric:
		return "fabricloader"
	case instance.TypeQuilt:
		return "quilt_loader"
	case instance.TypeForge:
		return "forge"
	case instance.TypeNeoForge:
		return "neoforge"
	}
	return ""
}

// changes reports whether a result puts a new jar on disk.
func changes(r Result) bool {
	switch r.Action {
	case ActionInstall, ActionReplace, ActionReinstall:
		return true
	}
	return false
}

// loaderProblem returns the loader range a jar declares that the instance's
// loader version does not meet, or "".
func loaderProblem(p planJar, dst *instance.Info) string {
	id := loaderModID(dst.Type)
	if p.meta == nil || id == "" || dst.LoaderVersion == "" {
		return ""
	}
	spec, ok := p.meta.DependsOn[id]
	if !ok {
		return ""
	}
	if fits, _ := verrange.Satisfies(dst.LoaderVersion, spec); fits {
		return ""
	}
	return fmt.Sprintf("%s %s (instance has %s)", id, spec, dst.LoaderVersion)
}

// LoaderProblem reports the loader range the jar at path declares that inst's
// loader does not meet, or "" when it fits or says nothing.
func LoaderProblem(path string, inst *instance.Info) string {
	return loaderProblem(readPlanJar(path), inst)
}

// holdBack gives up on changing r: an update keeps the installed jar, a new
// install is skipped. reason says why.
func (e *Engine) holdBack(r *Result, src, dst *instance.Info, reason string) {
	r.cachedJar = ""
	if r.Action == ActionReplace && src.Path == dst.Path {
		r.Action = ActionKeep
		r.TargetFile = r.SourceFile
		r.TargetVersion = r.SourceVersion
		r.Warning = "not updated: " + reason
		return
	}
	r.Action = ActionSkip
	r.Reason = reason
}

// compatibleVersions lists the builds for the target's game version and
// loader on the requested channel, newest first. The list bestVersion
// fetched while planning is reused.
func (e *Engine) compatibleVersions(ctx context.Context, projectID string, dst *instance.Info, channel modrinth.Channel) ([]modrinth.Version, error) {
	loader := loaderName(dst.Type)
	if loader == "" {
		loader = "fabric"
	}
	if vers, ok := e.recallVersions(projectID, dst, loader, channel); ok {
		return vers, nil
	}
	opts := modrinth.VersionListOptions{Loaders: []string{loader}}
	if dst.MCVersion != "" {
		opts.GameVersions = []string{dst.MCVersion}
	}
	vers, err := e.mr.Versions(ctx, projectID, opts)
	if err != nil {
		return nil, err
	}
	return modrinth.FilterByChannel(vers, channel), nil
}

// fetchJar downloads a jar into dir once, keyed by its sha1.
func (e *Engine) fetchJar(ctx context.Context, dir, url, sha1, sha512 string) (string, error) {
	key := strings.ToLower(sha1)
	if key == "" {
		key = hashutil.SHA1Bytes([]byte(url))
	}
	path := filepath.Join(dir, key+".jar")
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if err := downloadTo(ctx, url, path, sha512, sha1); err != nil {
		return "", err
	}
	return path, nil
}

// versionsKey identifies one compatible-version query.
func versionsKey(projectID string, dst *instance.Info, loader string, channel modrinth.Channel) string {
	return strings.Join([]string{projectID, dst.MCVersion, loader, string(channel)}, "|")
}

// rememberVersions keeps a compatible-version list for the range pass.
func (e *Engine) rememberVersions(projectID string, dst *instance.Info, loader string, channel modrinth.Channel, vers []modrinth.Version) {
	e.memoMu.Lock()
	defer e.memoMu.Unlock()
	if e.versionMemo == nil {
		e.versionMemo = map[string][]modrinth.Version{}
	}
	e.versionMemo[versionsKey(projectID, dst, loader, channel)] = vers
}

func (e *Engine) recallVersions(projectID string, dst *instance.Info, loader string, channel modrinth.Channel) ([]modrinth.Version, bool) {
	e.memoMu.Lock()
	defer e.memoMu.Unlock()
	vers, ok := e.versionMemo[versionsKey(projectID, dst, loader, channel)]
	return vers, ok
}
