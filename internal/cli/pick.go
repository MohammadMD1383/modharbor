package cli

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/MohammadMD1383/modharbor/internal/app"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/modmeta"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
	"github.com/MohammadMD1383/modharbor/internal/ui"
)

// Interactive choices for add and remove. Each goes through newPrompter, so
// a terminal gets the arrow-key picker and tests get the numbered prompt.

// searchAndPick runs `modharbor add` with no arguments: ask for a query,
// search Modrinth for builds compatible with inst, and let the user pick.
// It returns project ids; ok is false when the user gave up.
func searchAndPick(ctx context.Context, a *app.App, inst *instance.Info) (ids []string, ok bool, err error) {
	p := newPrompter(false)
	opts := modrinth.SearchOptions{Limit: 20, GameVersion: inst.MCVersion, Loader: loaderName(inst.Type)}
	for {
		q := strings.TrimSpace(p.Input("Search Modrinth (enter to stop)", ""))
		if q == "" {
			return nil, false, nil
		}
		res, err := a.MR().Search(ctx, q, opts)
		if err != nil {
			return nil, false, err
		}
		if res == nil || len(res.Hits) == 0 {
			ui.Warn("no results for %q on %s; try another search", q, inst.Label())
			continue
		}
		title := fmt.Sprintf("Install which of these %d result(s)?", len(res.Hits))
		if res.TotalHits > len(res.Hits) {
			title = fmt.Sprintf("Install which? (top %d of %d results; search again to narrow)", len(res.Hits), res.TotalHits)
		}
		ids, ok := pickHits(title, res.Hits, nil)
		if !ok {
			return nil, false, nil
		}
		if len(ids) == 0 {
			ui.Info("nothing selected; search again, or press enter to stop")
			continue
		}
		return ids, true, nil
	}
}

// disambiguateProjects asks which project a name meant when it is not a
// slug or id and the search behind it matches several projects without an
// exact hit. Anything it cannot settle is passed through unchanged, so
// installProjects resolves and reports it exactly as it would without a
// terminal. The search mirrors resolveProject's, and its top hit is
// preselected, so accepting the default installs what --yes would.
func disambiguateProjects(ctx context.Context, a *app.App, refs []string) (out []string, ok bool, err error) {
	cli := a.MR()
	for _, ref := range refs {
		key := projectKey(ref)
		if key == "" {
			continue
		}
		if _, err := cli.Project(ctx, key); err == nil {
			out = append(out, ref)
			continue
		}
		res, err := cli.Search(ctx, key, modrinth.SearchOptions{Limit: 10})
		if err != nil || res == nil || len(res.Hits) < 2 || hasExactHit(res.Hits, key) {
			out = append(out, ref)
			continue
		}
		def := make([]bool, len(res.Hits))
		def[0] = true
		ids, ok := pickHits(fmt.Sprintf("%q is not a project id; which did you mean?", ref), res.Hits, def)
		if !ok {
			return nil, false, nil
		}
		out = append(out, ids...)
	}
	return out, true, nil
}

// hasExactHit reports whether resolveProject would settle on a hit without
// guessing.
func hasExactHit(hits []modrinth.Hit, key string) bool {
	want := modmeta.NormalizeName(key)
	for _, h := range hits {
		if modmeta.NormalizeName(h.Slug) == want || modmeta.NormalizeName(h.Title) == want {
			return true
		}
	}
	return false
}

// pickHits shows search hits in a multi-select and returns the chosen
// project ids.
func pickHits(title string, hits []modrinth.Hit, def []bool) ([]string, bool) {
	tw, sw := 0, 0
	for _, h := range hits {
		tw = max(tw, ui.VisibleWidth(ui.Truncate(h.Title, 28)))
		sw = max(sw, ui.VisibleWidth(ui.Truncate(h.Slug, 28)))
	}
	labels := make([]string, len(hits))
	for i, h := range hits {
		labels[i] = fmt.Sprintf("%s  %s  %s  %s",
			ui.Pad(ui.Truncate(h.Title, 28), tw),
			ui.Brand(ui.Pad(ui.Truncate(h.Slug, 28), sw)),
			ui.Faint(ui.PadLeft(compactCount(h.Downloads), 6)),
			ui.Muted(h.Description))
	}
	if def == nil {
		def = make([]bool, len(hits))
	}
	chosen, ok := newPrompter(false).MultiSelect(title, labels, def)
	if !ok {
		return nil, false
	}
	ids := make([]string, 0, len(chosen))
	for _, i := range chosen {
		ids = append(ids, hits[i].ProjectID)
	}
	return ids, true
}

// pickInstalledMods lets the user choose jars to remove. Nothing is
// preselected: removing is the destructive direction.
func pickInstalledMods(rows []ScannedMod) ([]ScannedMod, bool) {
	sorted := append([]ScannedMod(nil), rows...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return strings.ToLower(modLabel(sorted[i])) < strings.ToLower(modLabel(sorted[j]))
	})
	nw, vw := 0, 0
	for _, r := range sorted {
		nw = max(nw, ui.VisibleWidth(truncateName(modLabel(r), 30)))
		vw = max(vw, ui.VisibleWidth(r.Version))
	}
	labels := make([]string, len(sorted))
	for i, r := range sorted {
		file := r.FileName
		if modLabel(r) == file {
			file = "" // an unidentified jar is already listed by its file name
		}
		labels[i] = strings.TrimRight(fmt.Sprintf("%s  %s  %s",
			ui.Pad(truncateName(modLabel(r), 30), nw),
			ui.Muted(ui.Pad(r.Version, vw)),
			ui.Faint(file)), " ")
	}
	chosen, ok := newPrompter(false).MultiSelect("Select mods to remove", labels, make([]bool, len(sorted)))
	if !ok {
		return nil, false
	}
	out := make([]ScannedMod, 0, len(chosen))
	for _, i := range chosen {
		out = append(out, sorted[i])
	}
	return out, true
}

func modLabel(r ScannedMod) string {
	switch {
	case r.Title != "":
		return r.Title
	case r.ModID != "":
		return r.ModID
	}
	return r.FileName
}
