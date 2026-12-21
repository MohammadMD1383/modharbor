package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/MohammadMD1383/modharbor/internal/app"
	"github.com/MohammadMD1383/modharbor/internal/compat"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/migrate"
	"github.com/MohammadMD1383/modharbor/internal/modmeta"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
	"github.com/MohammadMD1383/modharbor/internal/verrange"
)

// installedSet describes the jars in an instance as fixed
// compat mods: what each provides and what it declares about the others, from
// the jar and, when online and the build is known, from Modrinth.
func installedSet(ctx context.Context, a *app.App, inst *instance.Info, rows []ScannedMod) []*compat.Mod {
	modsDir := inst.ModsDirOrDefault()
	deps := modrinthDeps(ctx, a, rows)

	var out []*compat.Mod
	for _, r := range rows {
		if r.Corrupt {
			continue
		}
		jar := filepath.Join(modsDir, r.FileName)
		meta, err := modmeta.Read(jar)
		if err != nil {
			continue
		}
		nested, _ := modmeta.ReadNested(jar)
		title := r.Title
		if title == "" {
			title = meta.Name
		}
		if title == "" {
			title = r.FileName
		}
		version := meta.Version
		if version == "" {
			version = r.Version
		}
		b := &compat.Build{
			Version:     version,
			Provides:    compat.Provides(meta, nested),
			Constraints: append(compat.FromMeta(meta), compat.FromModrinth(deps[r.SHA1])...),
			Loaded:      true,
		}
		out = append(out, &compat.Mod{
			Key: r.FileName, Project: r.ProjectID, Title: title, Fixed: true,
			Builds: []*compat.Build{b},
		})
	}
	return out
}

// modrinthDeps fetches the Modrinth dependency lists of the installed builds
// whose version is known from the scan cache, keyed by jar sha1. One batched
// request; nothing offline.
func modrinthDeps(ctx context.Context, a *app.App, rows []ScannedMod) map[string][]modrinth.Dependency {
	out := map[string][]modrinth.Dependency{}
	if flagOffline {
		return out
	}
	st, err := a.State()
	if err != nil {
		return out
	}
	byVersion := map[string]string{}
	var ids []string
	for _, r := range rows {
		if r.SHA1 == "" {
			continue
		}
		if prev, ok := st.Lookup(r.SHA1); ok && prev.VersionID != "" {
			if _, seen := byVersion[prev.VersionID]; !seen {
				ids = append(ids, prev.VersionID)
			}
			byVersion[prev.VersionID] = r.SHA1
		}
	}
	if len(ids) == 0 {
		return out
	}
	vers, err := a.MR().VersionsBatch(ctx, ids)
	if err != nil {
		return out
	}
	for _, v := range vers {
		if sha, ok := byVersion[v.ID]; ok {
			out[sha] = v.Dependencies
		}
	}
	return out
}

// conflictFindings turns the declared incompatibilities among installed mods
// into doctor findings, one per pair of mods. updates is what `update` would
// install, used to suggest a version that resolves a range-limited conflict.
func conflictFindings(issues []compat.Issue, updates []migrate.Result) []finding {
	type pair struct {
		a, b   string
		hard   bool
		issues []compat.Issue
	}
	byPair := map[string]*pair{}
	var order []string
	for _, is := range issues {
		a, b := is.Mod, is.With
		if strings.ToLower(b) < strings.ToLower(a) {
			a, b = b, a
		}
		key := a + "\x00" + b
		p, ok := byPair[key]
		if !ok {
			p = &pair{a: a, b: b}
			byPair[key] = p
			order = append(order, key)
		}
		p.hard = p.hard || is.Hard()
		p.issues = append(p.issues, is)
	}
	sort.Strings(order)

	var out []finding
	for _, key := range order {
		p := byPair[key]
		var details []string
		for _, is := range p.issues {
			d := is.Detail
			if is.Source != "" && is.Source != "Modrinth" {
				d += " (" + is.Source + ")"
			}
			details = append(details, d)
		}
		f := finding{
			severity: sevWarn,
			title:    fmt.Sprintf("%s conflicts with %s", p.a, p.b),
			detail:   strings.Join(details, "; "),
			fix:      conflictFix(p.issues, updates),
			issues:   p.issues,
		}
		if p.hard {
			f.severity = sevError
			f.title = fmt.Sprintf("%s and %s cannot run together", p.a, p.b)
		}
		out = append(out, f)
	}
	return out
}

// conflictFix suggests how to resolve a conflicting pair: the update that
// moves the other mod out of the declared range when one is known, otherwise
// removing one of the two.
func conflictFix(issues []compat.Issue, updates []migrate.Result) string {
	for _, is := range issues {
		if is.Range == "" || is.Range == "*" {
			continue
		}
		for _, u := range updates {
			if !strings.EqualFold(u.Title, is.With) || u.TargetVersion == "" {
				continue
			}
			hit, known := verrange.Satisfies(u.TargetVersion, is.Range)
			if known && !hit {
				return fmt.Sprintf("update %s to %s, which is outside %s (`modharbor update --include %s`)",
					is.With, u.TargetVersion, is.Range, titleOf(u))
			}
		}
	}
	is := issues[0]
	return fmt.Sprintf("remove one of them (`modharbor remove %q` or `modharbor remove %q`)", is.With, is.Mod)
}
