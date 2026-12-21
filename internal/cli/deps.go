package cli

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/modmeta"
	"github.com/MohammadMD1383/modharbor/internal/ui"
	"github.com/MohammadMD1383/modharbor/internal/verrange"
	"github.com/spf13/cobra"
)

func newDepsCmd() *cobra.Command {
	var missing bool

	cmd := &cobra.Command{
		Use:   "deps [instance]",
		Short: "Show what each mod depends on",
		Long: strings.TrimSpace(`
List the dependencies declared by every installed mod, and which are satisfied.

This reads each jar's own metadata (fabric.mod.json, quilt.mod.json or
mods.toml), so it works offline and needs no network lookup.
`),
		Example: examples(`
  modharbor deps
  modharbor deps --missing
`),
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := bootstrap()
			if err != nil {
				return fail("%v", err)
			}
			inst, err := resolveInstance(a, args)
			if err != nil {
				return err
			}
			rows, err := scanInstance(cmd.Context(), a, inst, false)
			if err != nil {
				return fail("%v", err)
			}

			deps := collectDeps(inst, rows)
			present := presentIDs(inst, rows)
			versions := presentVersions(inst, rows)
			for i := range deps {
				deps[i].Satisfied, deps[i].Installed = depSatisfied(deps[i].Dep, deps[i].Range, present, versions)
			}

			if flagJSON {
				if deps == nil {
					deps = []depRow{}
				}
				return printJSON(map[string]any{"instance": inst.ID, "dependencies": deps})
			}

			ui.Heading("Dependencies", inst.Label())
			ui.Blank()

			if missing {
				shown := 0
				for _, d := range deps {
					if d.Satisfied {
						continue
					}
					shown++
					ui.Task("warn", ui.Pad(ui.Truncate(d.Mod, 28), 30),
						ui.Bad("needs "+d.Dep)+ui.Faint("  "+d.Range+haveSuffix(d.Installed)))
				}
				ui.Blank()
				if shown == 0 {
					ui.Success("all declared dependencies are satisfied")
				} else {
					ui.Warn("%d missing dependency reference(s)", shown)
				}
				ui.Blank()
				return nil
			}

			if len(deps) == 0 {
				ui.Warn("no dependencies declared")
				ui.Blank()
				return nil
			}

			tab := ui.NewTable("", "MOD", "REQUIRES", "RANGE", "INSTALLED")
			tab.Align(0, ui.AlignRight)
			for _, d := range deps {
				mark := ui.OK(ui.SymOK)
				if !d.Satisfied {
					mark = ui.Bad(ui.SymFail)
				}
				tab.Row(mark, ui.Pad(ui.Truncate(d.Mod, 28), 28), ui.Muted(d.Dep), ui.Faint(orDash(d.Range)), ui.Faint(orDash(d.Installed)))
			}
			tab.Render()
			ui.Hint("run `modharbor doctor` for a full compatibility report")
			ui.Blank()
			return nil
		},
	}

	cmd.Flags().BoolVar(&missing, "missing", false, "only show unsatisfied dependencies")
	return cmd
}

// loaderProvided lists mod ids the loader satisfies without a jar in mods/.
var loaderProvided = []string{
	"minecraft", "java", "fabricloader", "fabric-api", "quilt_loader",
	"forge", "neoforge", "minecraftcore", "intermediary", "kotlin-stdlib",
}

// presentIDs builds the set of mod ids a dependency check should treat as
// available: every installed jar's own id, plus the ids of the libraries
// nested inside those jars, plus what the loader itself provides.
//
// Counting nested jars matters. Sodium bundles several Fabric API modules
// under "jars/", Mod Menu bundles the screen and key-mapping APIs, and so on.
// Ignoring that produces a long list of false "missing dependency" reports.
func presentIDs(inst *instance.Info, rows []ScannedMod) map[string]bool {
	out := map[string]bool{}
	modsDir := inst.ModsDirOrDefault()
	for _, r := range rows {
		if r.ModID != "" {
			out[strings.ToLower(r.ModID)] = true
		}
		for id := range modmeta.ProvidedIDs(filepath.Join(modsDir, r.FileName)) {
			out[id] = true
		}
	}
	for _, k := range loaderProvided {
		out[k] = true
	}
	return out
}

// depRow is one declared dependency edge.
type depRow struct {
	Mod       string `json:"mod"`
	Dep       string `json:"dependency"`
	Range     string `json:"range,omitempty"`
	Installed string `json:"installed,omitempty"`
	Satisfied bool   `json:"satisfied"`
}

// presentVersions maps each available mod id to the versions installed for
// it: jars' own versions, nested libraries' versions, and the loader version
// of the instance.
func presentVersions(inst *instance.Info, rows []ScannedMod) map[string][]string {
	out := map[string][]string{}
	add := func(id, v string) {
		id, v = strings.ToLower(strings.TrimSpace(id)), strings.TrimSpace(v)
		if id != "" && v != "" {
			out[id] = append(out[id], v)
		}
	}
	modsDir := inst.ModsDirOrDefault()
	for _, r := range rows {
		jar := filepath.Join(modsDir, r.FileName)
		if meta, err := modmeta.Read(jar); err == nil && meta != nil {
			add(meta.ModID, meta.Version)
		}
		if nested, err := modmeta.ReadNested(jar); err == nil {
			for _, n := range nested {
				add(n.ModID, n.Version)
			}
		}
	}
	// Minecraft itself is left out on purpose: doctor already warns when a
	// mod declares another Minecraft version, and that stays a warning.
	switch inst.Type {
	case instance.TypeFabric:
		add("fabricloader", inst.LoaderVersion)
	case instance.TypeQuilt:
		add("quilt_loader", inst.LoaderVersion)
	case instance.TypeForge:
		add("forge", inst.LoaderVersion)
	case instance.TypeNeoForge:
		add("neoforge", inst.LoaderVersion)
	}
	return out
}

// depSatisfied reports whether a dependency is present in a version its range
// accepts, and the installed version(s) for display. A version or range that
// cannot be parsed counts as satisfied: presence is all that can be said.
func depSatisfied(dep, spec string, present map[string]bool, versions map[string][]string) (bool, string) {
	id := strings.ToLower(dep)
	if !present[id] {
		return false, ""
	}
	have := versions[id]
	if len(have) == 0 {
		return true, ""
	}
	for _, v := range have {
		if ok, _ := verrange.Satisfies(v, spec); ok {
			return true, v
		}
	}
	return false, strings.Join(have, ", ")
}

// haveSuffix renders "  (installed: X)" when a version is known.
func haveSuffix(v string) string {
	if v == "" {
		return ""
	}
	return "  (installed: " + v + ")"
}

// collectDeps reads each jar's own metadata and returns declared
// dependencies, sorted for stable output.
func collectDeps(inst *instance.Info, rows []ScannedMod) []depRow {
	modsDir := inst.ModsDirOrDefault()
	var out []depRow

	for _, r := range rows {
		meta, err := modmeta.Read(filepath.Join(modsDir, r.FileName))
		if err != nil || meta == nil {
			continue
		}
		for id, spec := range meta.DependsOn {
			out = append(out, depRow{Mod: r.Title, Dep: id, Range: spec})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Mod != out[j].Mod {
			return strings.ToLower(out[i].Mod) < strings.ToLower(out[j].Mod)
		}
		return out[i].Dep < out[j].Dep
	})
	return out
}
