package cli

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/MohammadMD1383/modharbor/internal/app"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
	"github.com/MohammadMD1383/modharbor/internal/resolver"
	"github.com/MohammadMD1383/modharbor/internal/side"
	"github.com/MohammadMD1383/modharbor/internal/ui"
	"github.com/spf13/cobra"
)

func newListCmd() *cobra.Command {
	var (
		onlyKnown bool
		force     bool
	)

	cmd := &cobra.Command{
		Use:     "list [instance]",
		Aliases: []string{"ls"},
		Short:   "List the mods installed in an instance",
		Long: strings.TrimSpace(`
List every jar in an instance's mods directory with its resolved identity.

Identities come from the local cache, so repeat runs are instant. A jar is
still listed even when nothing upstream matches it, marked with a dim dot,
because knowing what is installed matters more than knowing what it resolved
to. Pass --offline to guarantee no network requests.

The SIDE column says whether a mod runs on the client, the server or both, as
declared on its Modrinth page or, failing that, in the jar itself. "?" means
neither says.
`),
		Example: examples(`
  modharbor list
  modharbor list 26.3-fabric-mod --all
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

			rows, err := scanInstance(cmd.Context(), a, inst, force)
			if err != nil {
				return fail("%v", err)
			}
			fillSides(cmd.Context(), a, rows)

			if flagJSON {
				return printJSON(newScanJSON(inst, rows))
			}

			identified := 0
			for _, r := range rows {
				if r.Method != resolver.MethodUnmatched {
					identified++
				}
			}

			ui.Heading("Installed mods", inst.Label())
			ui.Blank()

			tab := ui.NewTable("", "MOD", "VERSION", "SIDE", "SIZE", "ID")
			tab.Align(0, ui.AlignRight)
			tab.Align(4, ui.AlignRight)

			for _, r := range rows {
				if r.Method == resolver.MethodUnmatched && onlyKnown {
					continue
				}
				marker := ui.OK(ui.SymOK)
				if r.Method == resolver.MethodUnmatched {
					marker = ui.Faint(ui.SymDot)
				}
				tab.Row(
					marker,
					truncateName(r.Title, 32),
					ui.Muted(orDash(r.Version)),
					sideCell(r.Side),
					ui.Faint(ui.HumanBytes(r.Size)),
					ui.Faint(orDash(r.ModID)),
				)
			}
			tab.Footer("", fmt.Sprint(identified), "identified", "", ui.HumanBytes(totalSize(rows)), "")
			tab.Render()

			if len(rows) == 0 {
				ui.Warn("this instance has no mods installed")
				ui.Blank()
				return nil
			}
			if identified < len(rows) {
				ui.Note("%d jar(s) have no upstream match; run `modharbor scan` to try again", len(rows)-identified)
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&onlyKnown, "known", false, "hide mods with no upstream match")
	cmd.Flags().BoolVar(&force, "force", false, "re-resolve identities")
	return cmd
}

// fillSides sets each row's Side from its Modrinth project's declarations,
// fetched in one batched request (or read from the state cache, which is all
// --offline uses), falling back to the jar's own environment.
func fillSides(ctx context.Context, a *app.App, rows []ScannedMod) {
	var ids []string
	for _, r := range rows {
		if r.ProjectID != "" && (r.Provider == "" || r.Provider == "modrinth") {
			ids = append(ids, r.ProjectID)
		}
	}
	var mr *modrinth.Client
	if !flagOffline {
		mr = a.MR()
	}
	st, _ := a.State()
	declared := side.Lookup(ctx, mr, st, ids)
	if st != nil {
		if err := st.Save(); err != nil {
			ui.Warn("could not save cache: %v", err)
		}
	}
	for i := range rows {
		d := declared[rows[i].ProjectID]
		rows[i].Side = string(d.Side(rows[i].jarEnv))
	}
}

// sideCell renders a side compactly for the list table.
func sideCell(s string) string {
	label := side.Side(s).Label()
	if label == "?" {
		return ui.Faint(label)
	}
	return ui.Muted(label)
}

func totalSize(rows []ScannedMod) int64 {
	var n int64
	for _, r := range rows {
		n += r.Size
	}
	return n
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// ─── instances ──────────────────────────────────────────────────────────────

func newInstancesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "instances",
		Aliases: []string{"profiles"},
		Short:   "List the Minecraft instances modharbor can see",
		Long: strings.TrimSpace(`
Discover every instance under the Minecraft directory, plus the instances of
Prism Launcher, the Modrinth App, the CurseForge app and ATLauncher when they
are installed in their default locations. Add other instance folders, such as
a portable MultiMC, with ` + "`modharbor config set instanceRoots <path>`" + `.

The Minecraft version is read from launcher metadata when available, which is
what makes migration correct for launchers that use names like "26.3-fabric-mod".
An id that two launchers share is shown with the launcher in front of it, as
in "prism:1.21.1"; pass that to pick the instance.
`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := bootstrap()
			if err != nil {
				return fail("%v", err)
			}
			roots := a.InstanceRoots()
			if err := checkMinecraftDir(a); err != nil && len(roots) == 0 {
				return err
			}
			insts, err := a.Instances()
			if err != nil {
				return fail("%v\n\nSet it with `modharbor config set minecraftDir <path>`", err)
			}
			if flagJSON {
				type row struct {
					ID        string `json:"id"`
					MCVersion string `json:"mcVersion,omitempty"`
					Loader    string `json:"loader"`
					LoaderVer string `json:"loaderVersion,omitempty"`
					Mods      int    `json:"mods"`
					Launcher  string `json:"launcher,omitempty"`
					Path      string `json:"path"`
				}
				out := make([]row, 0, len(insts))
				for _, i := range insts {
					out = append(out, row{
						ID: i.ID, MCVersion: i.MCVersion, Loader: loaderLabel(i.Type),
						LoaderVer: i.LoaderVersion, Mods: i.ModCount,
						Launcher: i.Launcher, Path: i.Path,
					})
				}
				sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
				return printJSON(map[string]any{"instances": out})
			}

			ui.Heading("Instances", a.MinecraftDir())
			ui.Blank()
			if len(insts) == 0 {
				ui.Warn("no instances found under %s", a.MinecraftDir())
				return nil
			}
			for _, r := range roots {
				verbosef("also searched %s", r)
			}

			tab := ui.NewTable("ID", "MC", "LOADER", "MODS", "LAUNCHER")
			tab.Align(3, ui.AlignRight)
			for _, i := range insts {
				mods := ui.Faint("0")
				if i.ModCount > 0 {
					mods = ui.Bold(fmt.Sprint(i.ModCount))
				}
				tab.Row(
					i.ID,
					ui.Muted(orDash(i.MCVersion)),
					loaderCell(i),
					mods,
					ui.Faint(orDash(i.Launcher)),
				)
			}
			tab.Render()
			return nil
		},
	}
	return cmd
}

func loaderCell(i *instance.Info) string {
	l := loaderLabel(i.Type)
	if i.LoaderVersion != "" {
		return ui.Muted(l) + ui.Faint(" "+i.LoaderVersion)
	}
	return ui.Muted(l)
}
