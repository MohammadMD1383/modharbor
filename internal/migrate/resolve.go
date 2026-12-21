package migrate

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/MohammadMD1383/modharbor/internal/compat"
	"github.com/MohammadMD1383/modharbor/internal/hashutil"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/modmeta"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
)

// buildSource is where one candidate build's jar comes from.
type buildSource struct {
	// version is the Modrinth build; nil for a jar already on disk.
	version *modrinth.Version
	file    modrinth.File
	url     string
	// path is the jar on disk once known: fetched into the scratch
	// directory, or the installed jar.
	path string
	// installed marks the jar the instance already has, offered last so an
	// update can fall back to keeping it.
	installed bool
}

// reconcileRanges is the range pass described at the top of ranges.go: it builds a
// compat.Problem from the plan, solves it and applies the picks to results.
// jars is a scratch directory owned by the caller.
func (e *Engine) reconcileRanges(ctx context.Context, results []Result, src, dst *instance.Info, opts Options, jars string) []string {
	e.prefetch(ctx, results, jars)

	sources := map[*compat.Build]*buildSource{}
	load := func(m *compat.Mod, b *compat.Build) error {
		bs := sources[b]
		if bs == nil {
			return fmt.Errorf("unknown build")
		}
		if bs.path == "" {
			url := bs.url
			if url == "" {
				u, err := e.mr.CDNURL(ctx, bs.file)
				if err != nil {
					return err
				}
				url, bs.url = u, u
			}
			path, err := e.fetchJar(ctx, jars, url, bs.file.SHA1(), bs.file.SHA512())
			if err != nil {
				return err
			}
			bs.path = path
		}
		fillBuild(b, readPlanJar(bs.path))
		return nil
	}

	prob := &compat.Problem{Load: load, Scope: scopeText(dst)}
	owner := map[*compat.Mod]int{}
	planned := map[string]bool{}

	for i := range results {
		r := &results[i]
		var m *compat.Mod
		switch {
		case changes(*r) && r.cachedJar != "":
			m = e.candidateMod(ctx, r, src, dst, opts, sources)
		case changes(*r):
			// The jar could not be fetched; materialize downloads it
			// again and reports the failure.
			continue
		case r.Action == ActionKeep && r.TargetFile != "":
			m = fixedJarMod(r.ProjectID, r.Title, filepath.Join(dst.ModsDirOrDefault(), r.TargetFile), r.deps, sources)
		case r.Action == ActionCopy && r.SourceFile != "":
			m = fixedJarMod("", r.Title, filepath.Join(src.ModsDirOrDefault(), r.SourceFile), nil, sources)
		default:
			continue
		}
		m.Key = fmt.Sprintf("result:%d", i)
		owner[m] = i
		prob.Mods = append(prob.Mods, m)
		if b := m.Builds[0]; sources[b] != nil && sources[b].path != "" {
			for id := range readPlanJar(sources[b].path).provides() {
				planned[id] = true
			}
		}
	}
	if len(owner) == 0 {
		return nil
	}

	if l := loaderMod(dst); l != nil {
		prob.Mods = append(prob.Mods, l)
	}
	prob.Mods = append(prob.Mods, e.otherInstalled(results, src, dst, planned, sources)...)

	sol := compat.Solve(prob)

	for k, m := range prob.Mods {
		i, ok := owner[m]
		if !ok || m.Fixed {
			continue
		}
		r := &results[i]
		pick := sol.Picks[k]
		why := sol.Reasons[k]
		switch {
		case pick == 0:
			if bs := sources[m.Builds[0]]; bs != nil && bs.path != "" {
				r.cachedJar = bs.path
			}
		case pick == compat.Dropped:
			e.holdBack(r, src, dst, why)
		case sources[m.Builds[pick]].installed:
			e.holdBack(r, src, dst, why)
		default:
			bs := sources[m.Builds[pick]]
			v, file := bs.version, bs.file
			r.TargetVersion = v.VersionNumber
			r.TargetFile = file.Filename
			r.SHA1 = file.SHA1()
			r.ExpectedSHA512 = file.SHA512()
			r.Size = file.Size
			r.DownloadURL = bs.url
			r.cachedJar = bs.path
			r.Warning = "held back: " + why
		}
	}

	// Whatever still does not fit, and the soft conflicts, go on the result
	// of the mod that declared them (or, for a jar outside the plan, on the
	// mod it names).
	for _, is := range sol.Issues {
		i, ok := resultIndex(prob, owner, is.ModKey)
		if !ok {
			if i, ok = resultIndex(prob, owner, is.WithKey); !ok {
				continue
			}
		}
		r := &results[i]
		if r.Action == ActionSkip {
			continue
		}
		r.Conflicts = append(r.Conflicts, is)
		note := is.Detail
		if is.Hard() {
			note += "; run modharbor doctor afterwards"
		}
		if r.Warning == "" {
			r.Warning = note
		} else if !strings.Contains(r.Warning, is.Detail) {
			r.Warning += "; " + note
		}
	}

	var notes []string
	if sol.Aborted {
		notes = append(notes, fmt.Sprintf("the compatibility search stopped after %d steps; "+
			"each mod got the newest build that fit the mods before it", sol.Steps))
	}
	return notes
}

func resultIndex(prob *compat.Problem, owner map[*compat.Mod]int, key string) (int, bool) {
	for _, m := range prob.Mods {
		if m.Key == key {
			i, ok := owner[m]
			return i, ok
		}
	}
	return 0, false
}

func scopeText(dst *instance.Info) string {
	if dst.MCVersion == "" {
		return ""
	}
	return "for MC " + dst.MCVersion
}

// prefetch downloads every jar the plan would install, which the search
// reads first, with the progress the range check has always shown.
func (e *Engine) prefetch(ctx context.Context, results []Result, jars string) {
	toCheck := 0
	for i := range results {
		if changes(results[i]) && results[i].DownloadURL != "" && results[i].cachedJar == "" {
			toCheck++
		}
	}
	checked := 0
	for i := range results {
		r := &results[i]
		if !changes(*r) || r.DownloadURL == "" || r.cachedJar != "" {
			continue
		}
		if e.runProgress != nil {
			e.runProgress.Step(PhaseChecking, checked, toCheck, r.Title)
		}
		path, err := e.fetchJar(observeDownload(ctx, e.runProgress, checked, toCheck, r.Title, false), jars, r.DownloadURL, r.SHA1, r.ExpectedSHA512)
		checked++
		if e.runProgress != nil {
			e.runProgress.Step(PhaseChecking, checked, toCheck, r.Title)
		}
		if err == nil {
			// materialize downloads it again and reports a failure.
			r.cachedJar = path
		}
	}
}

// fillBuild records what a jar provides and declares on its build. The
// Modrinth constraints the build was created with are kept.
func fillBuild(b *compat.Build, p planJar) {
	b.Provides = compat.Provides(p.meta, p.nested)
	if p.meta != nil && b.Version == "" {
		b.Version = p.meta.Version
	}
	b.Constraints = append(b.Constraints, compat.FromMeta(p.meta)...)
	b.Loaded = true
}

// candidateMod offers the plan's pick for r and the older compatible builds
// behind it, newest first. An in-place update stops at the installed build
// and offers it last, which is how "keep what you have" stays the fallback.
func (e *Engine) candidateMod(ctx context.Context, r *Result, src, dst *instance.Info, opts Options, sources map[*compat.Build]*buildSource) *compat.Mod {
	m := &compat.Mod{Project: r.ProjectID, Title: r.Title}
	add := func(bs *buildSource, versionID, number string, deps []modrinth.Dependency) {
		b := &compat.Build{VersionID: versionID, Version: number, Constraints: compat.FromModrinth(deps)}
		sources[b] = bs
		m.Builds = append(m.Builds, b)
	}

	inPlace := r.Action == ActionReplace && src.Path == dst.Path && r.SourceFile != ""
	vers, _ := e.compatibleVersions(ctx, r.ProjectID, dst, opts.Channel)
	start := -1
	for k := range vers {
		if f, ok := vers[k].PrimaryFile(); ok && strings.EqualFold(f.SHA1(), r.SHA1) {
			start = k
			break
		}
	}
	if start < 0 {
		// The plan's pick is not in the list (a reinstall from another
		// source, or the list changed): offer only it.
		add(&buildSource{url: r.DownloadURL, path: r.cachedJar, file: modrinth.File{
			Filename: r.TargetFile, Size: r.Size,
			Hashes: map[string]string{"sha1": r.SHA1, "sha512": r.ExpectedSHA512},
		}, version: &modrinth.Version{VersionNumber: r.TargetVersion}}, r.versionID, r.TargetVersion, r.deps)
		return m
	}
	older := 0
	for k := start; k < len(vers); k++ {
		v := vers[k]
		file, ok := v.PrimaryFile()
		if !ok {
			continue
		}
		if k > start {
			if inPlace && r.sourceSHA1 != "" && strings.EqualFold(file.SHA1(), r.sourceSHA1) {
				break
			}
			if older >= maxRetreat {
				break
			}
			older++
		}
		bs := &buildSource{version: &vers[k], file: file}
		if k == start {
			bs.url, bs.path = r.DownloadURL, r.cachedJar
		}
		add(bs, v.ID, v.VersionNumber, v.Dependencies)
	}
	if inPlace {
		path := filepath.Join(dst.ModsDirOrDefault(), r.SourceFile)
		add(&buildSource{path: path, installed: true}, "", r.SourceVersion, nil)
	} else {
		m.Droppable = true
	}
	return m
}

// fixedJarMod is a jar that stays as it is.
func fixedJarMod(project, title, path string, deps []modrinth.Dependency, sources map[*compat.Build]*buildSource) *compat.Mod {
	b := &compat.Build{Constraints: compat.FromModrinth(deps)}
	sources[b] = &buildSource{path: path}
	return &compat.Mod{Project: project, Title: title, Fixed: true, Builds: []*compat.Build{b}}
}

// loaderMod is the instance's loader, as a fixed mod providing its id.
func loaderMod(dst *instance.Info) *compat.Mod {
	id := loaderModID(dst.Type)
	if id == "" || dst.LoaderVersion == "" {
		return nil
	}
	return &compat.Mod{Key: "loader", Title: id, Fixed: true, Builds: []*compat.Build{{
		Version: dst.LoaderVersion, Loaded: true, Provides: map[string]string{id: dst.LoaderVersion},
	}}}
}

// otherInstalled lists the target's jars that the plan does not cover, such
// as mods left out by --include: they stay, so the picks must fit them.
func (e *Engine) otherInstalled(results []Result, src, dst *instance.Info, planned map[string]bool, sources map[*compat.Build]*buildSource) []*compat.Mod {
	files, err := instance.ModFiles(dst.ModsDirOrDefault())
	if err != nil {
		return nil
	}
	covered := map[string]bool{}
	for _, r := range results {
		if r.Action == ActionKeep && r.TargetFile != "" {
			covered[r.TargetFile] = true
		}
		if src.Path == dst.Path && r.SourceFile != "" {
			covered[r.SourceFile] = true
		}
	}
	var out []*compat.Mod
	for _, f := range files {
		base := filepath.Base(f)
		if covered[base] {
			continue
		}
		meta, err := modmeta.Read(f)
		if err != nil || meta == nil || meta.ModID == "" || planned[strings.ToLower(meta.ModID)] {
			continue
		}
		project := ""
		if e.cache != nil {
			if sha, err := hashutil.SHA1File(f); err == nil {
				if prev, ok := e.cache.Lookup(sha); ok {
					project = prev.ProjectID
				}
			}
		}
		title := meta.Name
		if title == "" {
			title = base
		}
		m := fixedJarMod(project, title, f, nil, sources)
		m.Key = "installed:" + base
		out = append(out, m)
	}
	return out
}
