package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MohammadMD1383/modharbor/internal/app"
	"github.com/MohammadMD1383/modharbor/internal/compat"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/modmeta"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
)

// installProjects resolves projects and their dependencies, then downloads
// them into the instance.
//
// Resolution order per project:
//  1. exact project id or slug lookup
//  2. search, ranked by similarity against the query
//
// Dependencies declared by the chosen version are followed recursively when
// withDeps is true, which is how things like "Sodium" and its core library
// both land in the folder.
//
// The new projects are then resolved together with what is installed (see
// package compat): each offers its newest compatible build and a few older
// ones, the installed jars and the loader are fixed, and the builds picked
// are the newest that satisfy every declared range. A build that needs a
// newer loader than the instance has is passed over for an older one, and
// when none fits the command fails. A mod that still breaks, or is broken by,
// something already installed or planned is reported; ask (when non-nil) is
// asked whether to install it anyway, and a "no" leaves it out.
//
// When dryRun is set the function resolves exactly as far as it otherwise
// would and reports the same plan, but skips the download and the write.
// Resolution needs the API, so a dry run still talks to Modrinth; what it must
// never do is put a jar on disk and then claim it wrote nothing. Without the
// jars, a dry run checks only what Modrinth itself declares.
func installProjects(ctx context.Context, a *app.App, inst *instance.Info, projects []string, withDeps bool, dryRun bool, channel modrinth.Channel, ask func(title string, issues []compat.Issue) bool) ([]installedMod, []string, error) {
	cli := a.MR()
	loader := loaderName(inst.Type)
	if loader == "" {
		loader = "fabric"
	}

	modsDir := inst.ModsDirOrDefault()
	rows, existing, err := installedRows(ctx, a, inst)
	if err != nil {
		return nil, nil, err
	}

	type planned struct {
		proj       *modrinth.Project
		candidates []modrinth.Version
	}
	var (
		plan      []planned
		skipped   []string
		seen      = map[string]bool{}
		queue     = projects
		backupDir string
		scratch   string
	)

	bar := newLiveBar("resolving")
	defer bar.Stop()
	processed := 0

	for len(queue) > 0 {
		ref := queue[0]
		queue = queue[1:]
		ref = strings.TrimSpace(ref)
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		// Dependencies join the queue as they are discovered, so the total
		// is what is known so far: done plus this one plus what is queued.
		known := processed + 1 + len(queue)
		bar.Step("resolving", processed, known, ref)

		proj, err := resolveProject(ctx, cli, ref)
		processed++
		if err != nil {
			return nil, nil, fmt.Errorf("resolving %s: %w", ref, err)
		}
		if seen[proj.ID] && proj.ID != ref {
			continue
		}
		seen[proj.ID] = true

		verbosef("resolved %q to %s (%s)", ref, proj.Title, proj.ID)

		// Already installed?
		if _, ok := existing[proj.ID]; ok {
			verbosef("skipping %s: already installed", proj.Title)
			skipped = append(skipped, proj.Title)
			continue
		}

		candidates, reason := compatibleBuilds(ctx, cli, proj.ID, inst.MCVersion, loader, channel)
		if len(candidates) == 0 {
			return nil, nil, fmt.Errorf("%s: %s", proj.Title, reason)
		}
		if len(candidates) > addCandidates {
			candidates = candidates[:addCandidates]
		}
		plan = append(plan, planned{proj: proj, candidates: candidates})

		// No ui.Task here on purpose: the caller renders the result list once,
		// from the returned slices. Printing here too duplicated every line and
		// put a stray row on stdout ahead of the JSON under --json.
		if withDeps {
			for _, dep := range candidates[0].Dependencies {
				switch strings.ToLower(dep.DependencyType) {
				case modrinth.DependencyRequired:
					if dep.ProjectID != "" && !seen[dep.ProjectID] {
						queue = append(queue, dep.ProjectID)
					}
				}
			}
		}
	}
	if len(plan) == 0 {
		return nil, skipped, nil
	}

	// ── resolve the new builds against each other and what is installed ──
	type source struct {
		version *modrinth.Version
		file    modrinth.File
		url     string
		path    string
	}
	sources := map[*compat.Build]*source{}
	prob := &compat.Problem{Scope: "for MC " + inst.MCVersion}
	fetched := 0
	loadErr := map[string]error{}
	prob.Load = func(m *compat.Mod, b *compat.Build) (err error) {
		defer func() {
			if err != nil {
				loadErr[m.Key] = err
			}
		}()
		src := sources[b]
		b.Loaded = true
		if dryRun {
			return nil
		}
		if scratch == "" {
			dir, err := os.MkdirTemp("", "modharbor-add-*")
			if err != nil {
				return err
			}
			scratch = dir
		}
		u, err := cli.CDNURL(ctx, src.file)
		if err != nil {
			u = src.file.URL
		}
		path := filepath.Join(scratch, src.file.SHA1()+".jar")
		if _, err := os.Stat(path); err != nil {
			if err := downloadInto(ctx, u, path, src.file.SHA512(), addTransfer(bar, fetched, len(plan), m.Title, src.file.Size)); err != nil {
				return fmt.Errorf("downloading %s: %w", m.Title, err)
			}
			fetched++
		}
		src.url, src.path = u, path
		meta, _ := modmeta.Read(path)
		nested, _ := modmeta.ReadNested(path)
		b.Provides = compat.Provides(meta, nested)
		b.Constraints = append(b.Constraints, compat.FromMeta(meta)...)
		return nil
	}
	newMods := make([]*compat.Mod, len(plan))
	for i, pl := range plan {
		m := &compat.Mod{Key: pl.proj.ID, Project: pl.proj.ID, Title: pl.proj.Title}
		for k := range pl.candidates {
			v := &pl.candidates[k]
			f, _ := v.PrimaryFile()
			b := &compat.Build{VersionID: v.ID, Version: v.VersionNumber, Constraints: compat.FromModrinth(v.Dependencies)}
			sources[b] = &source{version: v, file: f}
			m.Builds = append(m.Builds, b)
		}
		newMods[i] = m
		prob.Mods = append(prob.Mods, m)
	}
	prob.Mods = append(prob.Mods, installedSet(ctx, a, inst, rows)...)
	if l := loaderFixedMod(inst); l != nil {
		prob.Mods = append(prob.Mods, l)
	}
	sol := compat.Solve(prob)
	if scratch != "" {
		defer os.RemoveAll(scratch)
	}

	byKey := map[string][]compat.Issue{}
	for _, is := range sol.Issues {
		byKey[is.ModKey] = append(byKey[is.ModKey], is)
		if is.WithKey != is.ModKey {
			byKey[is.WithKey] = append(byKey[is.WithKey], is)
		}
	}

	var installed []installedMod
	for i, m := range newMods {
		k := sol.Picks[i]
		if k < 0 {
			if err := loadErr[m.Key]; err != nil {
				return nil, nil, err
			}
			return nil, nil, fmt.Errorf("%s: no build could be used", m.Title)
		}
		b := m.Builds[k]
		src := sources[b]
		if !dryRun && src.path == "" {
			if err := loadErr[m.Key]; err != nil {
				return nil, nil, err
			}
			return nil, nil, fmt.Errorf("%s: no build could be downloaded", m.Title)
		}
		var hard []compat.Issue
		for _, is := range byKey[m.Key] {
			if is.Hard() && (is.WithKey == "loader" || is.ModKey == "loader") {
				return nil, nil, fmt.Errorf("%s: every recent build needs %s %s (instance has %s); install a newer loader first",
					m.Title, loaderModIDOf(inst), is.Range, inst.LoaderVersion)
			}
			if is.Hard() {
				hard = append(hard, is)
			}
		}
		note := ""
		if k > 0 {
			note = "held back: " + sol.Reasons[i]
		}
		if len(hard) > 0 && ask != nil {
			// The live line must be gone before a question is printed.
			bar.Stop()
		}
		if len(hard) > 0 && ask != nil && !ask(m.Title, hard) {
			continue
		}
		file := src.file
		url := src.url
		if url == "" {
			if u, err := cli.CDNURL(ctx, file); err == nil {
				url = u
			} else {
				url = file.URL
			}
		}
		verbosef("selected %s %s for MC %s / %s (%s from %s)",
			m.Title, src.version.VersionNumber, inst.MCVersion, loader, file.Filename, url)

		mod := installedMod{
			name:      m.Title,
			version:   src.version.VersionNumber,
			filename:  file.Filename,
			sha1:      file.SHA1(),
			sha512:    file.SHA512(),
			url:       url,
			size:      file.Size,
			dryRun:    dryRun,
			note:      note,
			conflicts: byKey[m.Key],
		}

		// A dry run resolves exactly as far as it otherwise would — that needs
		// the API — but must never put a jar on disk and then report that it
		// wrote nothing.
		if !dryRun {
			// A jar with the same file name is about to be overwritten. Keep
			// a copy in a restorable snapshot first; add used to overwrite it
			// silently.
			if _, err := os.Stat(filepath.Join(modsDir, file.Filename)); err == nil {
				if backupDir == "" {
					backupDir = filepath.Join(modsDir, backupDirName, nextStamp(modsDir, time.Now()))
				}
				if err := copyFileTo(filepath.Join(modsDir, file.Filename), filepath.Join(backupDir, file.Filename)); err != nil {
					return nil, nil, fmt.Errorf("backing up %s: %w", file.Filename, err)
				}
			}
			if err := placeJar(ctx, src.path, file.SHA512(), filepath.Join(modsDir, file.Filename)); err != nil {
				return nil, nil, fmt.Errorf("installing %s: %w", m.Title, err)
			}
			verbosef("verified %s sha1=%s sha512=%s", file.Filename,
				shortDigest(file.SHA1()), shortDigest(file.SHA512()))
		}
		installed = append(installed, mod)
	}

	return installed, skipped, nil
}

// addCandidates bounds the builds of one project add considers: the newest
// and a few older ones to fall back to.
const addCandidates = 9

// loaderFixedMod is the instance's loader as a fixed member of a compat
// problem, so loader ranges are checked like any other.
func loaderFixedMod(inst *instance.Info) *compat.Mod {
	id := loaderModIDOf(inst)
	if id == "" || inst.LoaderVersion == "" {
		return nil
	}
	return &compat.Mod{Key: "loader", Title: id, Fixed: true, Builds: []*compat.Build{{
		Version: inst.LoaderVersion, Loaded: true, Provides: map[string]string{id: inst.LoaderVersion},
	}}}
}

// loaderModIDOf is the id mods use to depend on the instance's loader.
func loaderModIDOf(inst *instance.Info) string {
	switch inst.Type {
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

// installedRows scans an instance for add: every jar, and the identified ones
// by project id.
func installedRows(ctx context.Context, a *app.App, inst *instance.Info) ([]ScannedMod, map[string]ScannedMod, error) {
	out := map[string]ScannedMod{}
	if flagOffline {
		return nil, out, nil
	}
	rows, err := scanInstance(ctx, a, inst, false)
	if err != nil {
		// An unreadable mods directory is not fatal for `add`.
		return nil, out, nil
	}
	for _, r := range rows {
		// Emitted for every jar, not just the identified ones: "why did
		// modharbor decide this folder was empty?" is answered by the row that
		// came back unmatched.
		verboseResolution(r)
		if r.ProjectID != "" {
			out[r.ProjectID] = r
		}
	}
	return rows, out, nil
}

// verboseResolution reports one jar's identification for --verbose.
//
// This is the diagnostic that answers "why did modharbor think that was X?".
// Every field already exists on ScannedMod, so this costs nothing beyond the
// flag: file name, the strategy that matched, the project, and the confidence
// the strategy earned.
func verboseResolution(r ScannedMod) {
	project := r.ProjectID
	if project == "" {
		project = "none"
	}
	verbosef("%s  method=%s  project=%s  title=%s  confidence=%d%%",
		r.FileName, orDash(r.Method), project, orDash(r.Title),
		int(r.Confidence*100+0.5))
}

// resolveProject looks up a project by id or slug, falling back to search.
func resolveProject(ctx context.Context, cli *modrinth.Client, ref string) (*modrinth.Project, error) {
	key := projectKey(ref)
	if p, err := cli.Project(ctx, key); err == nil {
		return p, nil
	}
	res, err := cli.Search(ctx, key, modrinth.SearchOptions{Limit: 10})
	if err != nil {
		return nil, err
	}
	if res == nil || len(res.Hits) == 0 {
		return nil, fmt.Errorf("no project matching %q", ref)
	}
	// Prefer an exact slug or title hit, otherwise take the top result.
	want := modmeta.NormalizeName(key)
	for _, h := range res.Hits {
		if modmeta.NormalizeName(h.Slug) == want || modmeta.NormalizeName(h.Title) == want {
			return cli.Project(ctx, h.ProjectID)
		}
	}
	return cli.Project(ctx, res.Hits[0].ProjectID)
}

// compatibleBuilds lists the builds matching the target environment, best first.
func compatibleBuilds(ctx context.Context, cli *modrinth.Client, projectID, mcVersion, loader string, channel modrinth.Channel) ([]modrinth.Version, string) {
	opts := modrinth.VersionListOptions{
		Channel: channel,
		Loaders: []string{loader},
	}
	if mcVersion != "" {
		opts.GameVersions = []string{mcVersion}
	}

	vers, err := cli.Versions(ctx, projectID, opts)
	if err != nil {
		return nil, "lookup failed: " + err.Error()
	}
	if len(vers) == 0 {
		// Report the reason precisely: missing mod vs no compatible build.
		if _, perr := cli.Project(ctx, projectID); perr != nil {
			return nil, "project not found"
		}
		if mcVersion == "" {
			return nil, "no versions available"
		}
		return nil, fmt.Sprintf("no %s build for MC %s", loader, mcVersion)
	}

	// The channel is a hard filter: on the default release channel a beta or
	// alpha build is never installed. Before this, add ranked every type
	// equally and installed whatever was newest, betas included.
	allowed := modrinth.FilterByChannel(vers, channel)
	if len(allowed) == 0 {
		if len(modrinth.FilterByChannel(vers, modrinth.ChannelBeta)) > 0 {
			return nil, fmt.Sprintf("only a beta build exists for MC %s; retry with --channel beta", mcVersion)
		}
		return nil, fmt.Sprintf("only an alpha build exists for MC %s; retry with --channel alpha", mcVersion)
	}

	// Releases win over betas when the channel allows both.
	sorted := append([]modrinth.Version(nil), allowed...)
	sortVersionsByPreference(sorted, channel)

	out := sorted[:0]
	for _, v := range sorted {
		if _, ok := v.PrimaryFile(); ok {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil, "no version with a downloadable jar"
	}
	return out, ""
}

// downloadInto fetches a file into the instance's mods directory, verifying
// its checksum before the file becomes visible to the loader.
//
// tr may be nil, meaning the transfer is silent.
func downloadInto(ctx context.Context, url, dest, sha512 string, tr *transfer) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return fetchFile(ctx, url, dest, sha512, tr)
}

// shortDigest abbreviates a digest for display. Verification errors carry the
// full value; --verbose lines only need enough to compare against a
// published hash by eye.
func shortDigest(d string) string {
	if len(d) > 12 {
		return d[:12]
	}
	if d == "" {
		return "none"
	}
	return d
}

// addTransfer builds the transfer for one add download, drawn on the shared
// live line with the overall count of mods (including dependencies).
func addTransfer(bar *liveBar, done, total int, label string, size int64) *transfer {
	if !progressEnabled() || bar == nil {
		return nil
	}
	bar.Step("downloading", done, total, label)
	return &transfer{Label: label, Total: size, live: bar, done: done, total: total}
}
