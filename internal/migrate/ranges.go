package migrate

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/MohammadMD1383/modharbor/internal/hashutil"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/modmeta"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
	"github.com/MohammadMD1383/modharbor/internal/verrange"
)

// Dependency ranges.
//
// Modrinth's version list only says which game versions and loaders a build
// supports. The ranges a mod puts on its dependencies ("fabricloader
// >=0.17.0", "sodium 0.6.x") live inside the jar, so the newest compatible
// build can still refuse to start next to the loader or the other mods the
// plan picked. doctor and deps report that afterwards; this pass prevents it.
//
// Before anything is written, every jar the plan would install is fetched into
// a scratch directory and its declared ranges are checked against the
// instance's loader version and against the versions of the other mods in the
// plan. A build that does not fit is swapped for the newest older build that
// does. When none fits, a new mod is skipped with the reason and an update
// keeps the installed jar, so a run never leaves the game unable to start
// because of a range it could have read.
//
// Dry runs do not download jars, so their preview shows the newest builds;
// the real run applies this pass and says which builds it held back.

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

// reconcileRanges is the range pass described at the top of this file. jars
// is a scratch directory owned by the caller.
func (e *Engine) reconcileRanges(ctx context.Context, results []Result, src, dst *instance.Info, opts Options, jars string) {
	plan := make([]planJar, len(results))
	toCheck := 0
	for i := range results {
		if changes(results[i]) && results[i].DownloadURL != "" {
			toCheck++
		}
	}
	checked := 0
	for i := range results {
		r := &results[i]
		switch {
		case changes(*r) && r.DownloadURL != "":
			if e.runProgress != nil {
				e.runProgress.Step(PhaseChecking, checked, toCheck, r.Title)
			}
			path, err := e.fetchJar(observeDownload(ctx, e.runProgress, checked, toCheck, r.Title, false), jars, r.DownloadURL, r.SHA1, r.ExpectedSHA512)
			checked++
			if e.runProgress != nil {
				e.runProgress.Step(PhaseChecking, checked, toCheck, r.Title)
			}
			if err != nil {
				// materialize downloads it again and reports the failure.
				continue
			}
			r.cachedJar = path
			plan[i] = readPlanJar(path)
		case r.Action == ActionKeep && r.TargetFile != "":
			plan[i] = readPlanJar(filepath.Join(dst.ModsDirOrDefault(), r.TargetFile))
		case r.Action == ActionCopy && r.SourceFile != "":
			plan[i] = readPlanJar(filepath.Join(src.ModsDirOrDefault(), r.SourceFile))
		}
	}

	// Pass 1: the loader. Nothing else in the plan can fix a build that needs
	// a newer loader than the instance has.
	for i := range results {
		if !changes(results[i]) || plan[i].meta == nil {
			continue
		}
		problem := loaderProblem(plan[i], dst)
		if problem == "" {
			continue
		}
		accept := func(p planJar) bool { return loaderProblem(p, dst) == "" }
		if p, ok := e.retreat(ctx, &results[i], dst, opts, jars, accept); ok {
			results[i].Warning = "newer builds need " + problem
			plan[i] = p
			continue
		}
		e.holdBack(&results[i], src, dst, "every recent build needs "+problem)
		plan[i] = planJar{}
	}

	// Pass 2: the other mods. When one mod needs a version of another that
	// the plan did not pick, an older build of the dependency is tried first
	// (the dependent asked for it), then an older build of the dependent.
	for i := range results {
		if !changes(results[i]) || plan[i].meta == nil {
			continue
		}
		deps := make([]string, 0, len(plan[i].meta.DependsOn))
		for id := range plan[i].meta.DependsOn {
			deps = append(deps, id)
		}
		sort.Strings(deps)
		for _, dep := range deps {
			spec := plan[i].meta.DependsOn[dep]
			id := strings.ToLower(dep)
			if id == loaderModID(dst.Type) || id == "minecraft" || id == "java" {
				continue
			}
			j, have := providerOf(plan, i, id)
			if j < 0 {
				continue
			}
			if fits, _ := verrange.Satisfies(have, spec); fits {
				continue
			}
			if changes(results[j]) {
				accept := func(p planJar) bool {
					v, ok := p.provides()[id]
					fits, _ := verrange.Satisfies(v, spec)
					return ok && fits && loaderProblem(p, dst) == ""
				}
				if p, ok := e.retreat(ctx, &results[j], dst, opts, jars, accept); ok {
					results[j].Warning = fmt.Sprintf("held back: %s needs %s %s", results[i].Title, dep, spec)
					plan[j] = p
					continue
				}
			}
			accept := func(p planJar) bool {
				if p.meta == nil || loaderProblem(p, dst) != "" {
					return false
				}
				s, ok := p.meta.DependsOn[dep]
				if !ok {
					return true
				}
				fits, _ := verrange.Satisfies(have, s)
				return fits
			}
			if p, ok := e.retreat(ctx, &results[i], dst, opts, jars, accept); ok {
				results[i].Warning = fmt.Sprintf("held back: newer builds need %s %s (planned: %s)", dep, spec, have)
				plan[i] = p
				break
			}
			results[i].Warning = fmt.Sprintf("needs %s %s but the plan has %s; run modharbor doctor afterwards", dep, spec, have)
		}
	}
}

// providerOf finds the result, other than skip, whose jar provides id.
func providerOf(plan []planJar, skip int, id string) (int, string) {
	for j, p := range plan {
		if j == skip {
			continue
		}
		if v, ok := p.provides()[id]; ok {
			return j, v
		}
	}
	return -1, ""
}

// retreat walks older compatible builds of r's project, newest first, and
// switches r to the first one accept likes. In an in-place update it never
// goes below the installed jar: reaching it means "keep what you have".
func (e *Engine) retreat(ctx context.Context, r *Result, dst *instance.Info, opts Options, jars string, accept func(planJar) bool) (planJar, bool) {
	vers, _ := e.compatibleVersions(ctx, r.ProjectID, dst, opts.Channel)
	tried := 0
	for k := range vers {
		v := vers[k]
		file, ok := v.PrimaryFile()
		if !ok || strings.EqualFold(file.SHA1(), r.SHA1) {
			continue
		}
		if r.sourceSHA1 != "" && strings.EqualFold(file.SHA1(), r.sourceSHA1) && r.SourceFile != "" &&
			r.Action == ActionReplace {
			// The installed build: keeping it is the fallback, not a pick.
			return planJar{}, false
		}
		if tried >= maxRetreat {
			break
		}
		tried++
		url, err := e.mr.CDNURL(ctx, file)
		if err != nil {
			continue
		}
		path, err := e.fetchJar(ctx, jars, url, file.SHA1(), file.SHA512())
		if err != nil {
			continue
		}
		p := readPlanJar(path)
		if !accept(p) {
			continue
		}
		r.TargetVersion = v.VersionNumber
		r.TargetFile = file.Filename
		r.SHA1 = file.SHA1()
		r.ExpectedSHA512 = file.SHA512()
		r.Size = file.Size
		r.DownloadURL = url
		r.cachedJar = path
		return p, true
	}
	return planJar{}, false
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
// loader on the requested channel, newest first.
func (e *Engine) compatibleVersions(ctx context.Context, projectID string, dst *instance.Info, channel modrinth.Channel) ([]modrinth.Version, error) {
	loader := loaderName(dst.Type)
	if loader == "" {
		loader = "fabric"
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
