package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/MohammadMD1383/modharbor/internal/app"
	"github.com/MohammadMD1383/modharbor/internal/compat"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/loadermeta"
	"github.com/MohammadMD1383/modharbor/internal/migrate"
	"github.com/MohammadMD1383/modharbor/internal/resolver"
	"github.com/MohammadMD1383/modharbor/internal/side"
	"github.com/MohammadMD1383/modharbor/internal/ui"
	"github.com/spf13/cobra"
)

// newLoaderMeta is an indirection so tests can point upgrade at a fake
// Fabric/Quilt metadata server.
var newLoaderMeta = func(a *app.App) *loadermeta.Client { return loadermeta.New(a.HTTPClient()) }

// readiness is the --check answer: which mods have a build for the target.
type readiness struct {
	Ready   []string     `json:"ready"`
	Blocked []blockedMod `json:"blocked"`
	Unknown []string     `json:"unidentified"`
	report  *migrate.Report
}

type blockedMod struct {
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

type upgradeJSON struct {
	Source        string         `json:"source"`
	From          string         `json:"from"`
	To            string         `json:"to"`
	Loader        string         `json:"loader"`
	Ready         int            `json:"ready"`
	Total         int            `json:"total"`
	Blocked       []blockedMod   `json:"blocked"`
	Unidentified  []string       `json:"unidentified"`
	CheckOnly     bool           `json:"checkOnly"`
	DryRun        bool           `json:"dryRun"`
	Target        string         `json:"target,omitempty"`
	TargetPath    string         `json:"targetPath,omitempty"`
	TargetCreated bool           `json:"targetCreated"`
	LauncherSteps []string       `json:"launcherSteps,omitempty"`
	Summary       *tallyJSON     `json:"summary,omitempty"`
	Changes       []updateEntry  `json:"changes,omitempty"`
	Conflicts     []compat.Issue `json:"conflicts,omitempty"`
	Notes         []string       `json:"notes,omitempty"`
	DoctorErrors  int            `json:"doctorErrors"`
	DoctorWarns   int            `json:"doctorWarnings"`
}

func newUpgradeCmd() *cobra.Command {
	var (
		to            string
		check         bool
		into          string
		name          string
		loaderVersion string
		withConfigs   bool
		copyUnknown   bool
		dryRun        bool
		yes           bool
		sideFlag      string
	)

	cmd := &cobra.Command{
		Use:   "upgrade <instance> --to <minecraft-version>",
		Short: "Move an instance's mods to a new Minecraft version in one step",
		Long: strings.TrimSpace(`
Upgrade an instance to another Minecraft version in one confirmed step:

  1. check which mods have builds for the target version, and which block it
  2. find the target instance, or create it next to the old one
  3. migrate the mods (and configs with --with-configs)
  4. run doctor on the result and print what still needs a decision

The old instance is never modified, so you can switch back at any time.

modharbor creates the target instance itself for Fabric and Quilt instances in
the vanilla/TLauncher layout (versions/<id>) and for Prism Launcher / MultiMC
instances, using the loader's official metadata service. For Forge, NeoForge
and other launchers it prints the exact launcher steps instead; create the
instance as described and run the command again, or pass --into.

--check only answers "can I upgrade yet?" and exits 1 while any identified mod
has no build for the target version, so it can run from a script or schedule.
`),
		Example: examples(`
  # Can I upgrade yet?
  modharbor upgrade 26.3-fabric-mod --to 26.4 --check

  # See everything that would happen
  modharbor upgrade 26.3-fabric-mod --to 26.4 --dry-run

  # Do it, carrying configs too
  modharbor upgrade 26.3-fabric-mod --to 26.4 --with-configs

  # Use an instance you already created in the launcher
  modharbor upgrade 26.3-forge --to 26.4 --into 26.4-forge
`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(to) == "" {
				return fail("--to is required, e.g. --to 26.4")
			}
			to = strings.TrimSpace(to)
			a, err := bootstrap()
			if err != nil {
				return fail("%v", err)
			}
			targetSide, err := side.Parse(sideFlag)
			if err != nil {
				return fail("%v", err)
			}
			src, err := a.ResolveInstance(args[0])
			if err != nil {
				return fail("%v", err)
			}
			if err := applyOverrides(src); err != nil {
				return err
			}
			if err := requireMCVersion(src); err != nil {
				return err
			}
			if src.Type == instance.TypeVanilla || src.Type == instance.TypeUnknown || src.Type == "" {
				return fail("%s has no mod loader; pass --loader to say which one it uses", src.ID)
			}
			if src.MCVersion == to {
				return fail("%s already runs Minecraft %s", src.ID, to)
			}
			if flagJSON {
				yes = true
			}

			st, err := a.State()
			if err != nil {
				return fail("%v", err)
			}
			eng := migrate.New(a.MR(), resolver.New(resolver.Options{Modrinth: a.MR(), Cache: st}), st)
			defer eng.Close()
			baseOpts := migrate.Options{
				Channel:     a.Channel(),
				CopyUnknown: copyUnknown,
				Side:        targetSide,
			}

			// 1. Readiness, planned against an empty stand-in for the target.
			rd, err := checkReadiness(cmd.Context(), eng, src, to, baseOpts)
			if err != nil {
				return fail("%v", err)
			}
			out := upgradeJSON{
				Source: src.ID, From: src.MCVersion, To: to, Loader: loaderLabel(src.Type),
				Ready: len(rd.Ready), Total: len(rd.Ready) + len(rd.Blocked),
				Blocked: rd.Blocked, Unidentified: rd.Unknown,
				CheckOnly: check, DryRun: dryRun,
			}
			if !flagJSON {
				renderReadiness(src, to, rd, copyUnknown)
			}
			if check {
				if flagJSON {
					if err := printJSON(out); err != nil {
						return fail("%v", err)
					}
				}
				if len(rd.Blocked) > 0 {
					return exitWithCode(1, nil)
				}
				return nil
			}
			if out.Total == 0 && !copyUnknown {
				return fail("no identified mods to carry over")
			}

			// 2. Target instance: given, found, or created.
			var (
				dst     *instance.Info
				plan    *creationPlan
				created bool
			)
			if into != "" {
				if dst, err = a.ResolveInstance(into); err != nil {
					return fail("target instance: %v", err)
				}
			} else if dst, err = findTarget(a, src, to); err != nil {
				return fail("%v", err)
			}
			if dst == nil {
				plan, err = planCreation(cmd.Context(), newLoaderMeta(a), a, src, to, name, loaderVersion)
				if err != nil {
					var steps *launcherSteps
					if errors.As(err, &steps) {
						out.LauncherSteps = steps.steps
						if flagJSON {
							_ = printJSON(out)
						} else {
							renderLauncherSteps(src, to, steps)
						}
						return exitWithCode(1, nil)
					}
					return fail("%v", err)
				}
			} else {
				if dst.Path == src.Path {
					return fail("the target is the source instance")
				}
				if dst.MCVersion != "" && dst.MCVersion != to {
					return fail("%s runs Minecraft %s, not %s", dst.ID, dst.MCVersion, to)
				}
				if dst.MCVersion == "" {
					dst.MCVersion = to
				}
				if dst.Type == "" || dst.Type == instance.TypeVanilla || dst.Type == instance.TypeUnknown {
					dst.Type = src.Type
				}
			}

			if !flagJSON {
				ui.Blank()
				if plan != nil {
					ui.Info("will create %s at %s", ui.Bold(plan.id), ui.Path(plan.dir))
					ui.Hint("%s %s for Minecraft %s", loaderDisplay(src.Type), plan.loaderVersion, to)
				} else {
					ui.Info("target: %s", ui.Bold(dst.Label()))
				}
			}

			if dryRun {
				// Plan against the real target when it exists, else against
				// the empty stand-in the readiness check already used.
				rep := rd.report
				if dst != nil {
					o := baseOpts
					o.DryRun = true
					o.ResolveDryRun = true
					if rep, err = runPlanning(func(progress func(*migrate.Options)) (*migrate.Report, error) {
						progress(&o)
						return eng.Run(cmd.Context(), src, dst, o)
					}); err != nil {
						return fail("%v", err)
					}
				}
				if flagJSON {
					t := tallyOf(rep)
					out.Summary, out.Changes = &t, toUpdateEntries(rep.Results)
					if plan != nil {
						out.Target, out.TargetPath = plan.id, plan.dir
					} else {
						out.Target, out.TargetPath = dst.ID, dst.Path
					}
					return printJSON(out)
				}
				renderMigration(src, stand(dst, plan, src, to), rep, true)
				if plan != nil {
					ui.Note("%s was not created", plan.id)
					ui.Blank()
				}
				return nil
			}

			if !yes {
				if !interactive() {
					return fail("refusing to upgrade without a terminal; pass --yes")
				}
				q := fmt.Sprintf("\n  Migrate %d mod(s) to Minecraft %s?", len(rd.Ready), to)
				if plan != nil {
					q = fmt.Sprintf("\n  Create %s and migrate %d mod(s) to it?", plan.id, len(rd.Ready))
				}
				if !newPrompter(false).Confirm(q, false) {
					ui.Blank()
					ui.Info("nothing was changed")
					return nil
				}
			}

			if plan != nil {
				if dst, err = plan.create(); err != nil {
					return fail("create %s: %v", plan.id, err)
				}
				created = true
				if !flagJSON {
					ui.Success("created %s", dst.Label())
				}
			}

			// 3. Migrate.
			opts := baseOpts
			rep, err := runPlanning(func(progress func(*migrate.Options)) (*migrate.Report, error) {
				progress(&opts)
				return eng.Run(cmd.Context(), src, dst, opts)
			})
			if err != nil {
				return fail("%v", err)
			}
			refreshLock(cmd.Context(), a, dst)
			if withConfigs {
				if err := migrateConfigs(src, dst, false); err != nil && !flagJSON {
					ui.Warn("configs: %v", err)
				}
			}

			// 4. Doctor on the result. The instance was loaded before the
			// migration filled its mods folder, so count the jars again.
			if files, err := instance.ModFiles(dst.ModsDirOrDefault()); err == nil {
				dst.ModCount = len(files)
			}
			var findings []finding
			if rows, err := scanInstance(cmd.Context(), a, dst, false); err == nil {
				findings, _ = diagnose(cmd.Context(), a, dst, rows)
			}
			for _, f := range findings {
				switch f.severity {
				case sevError:
					out.DoctorErrors++
				case sevWarn:
					out.DoctorWarns++
				}
			}

			if flagJSON {
				t := tallyOf(rep)
				out.Summary, out.Changes = &t, toUpdateEntries(rep.Results)
				out.Conflicts, out.Notes = conflictsOf(rep.Results), rep.Notes
				out.Target, out.TargetPath, out.TargetCreated = dst.ID, dst.Path, created
				return printJSON(out)
			}
			renderMigration(src, dst, rep, false)
			renderDoctor(dst, findings)
			ui.Hint("%s is unchanged; switch back to it any time", src.ID)
			if created && plan.layout == layoutVersions {
				ui.Hint("launch %s once from your launcher so it downloads Minecraft %s", dst.ID, to)
			}
			ui.Blank()
			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&to, "to", "", "target Minecraft version (required)")
	f.BoolVar(&check, "check", false, "only report whether every mod has a build for the target (exit 1 if not)")
	f.StringVar(&into, "into", "", "migrate into this existing instance instead of finding or creating one")
	f.StringVar(&name, "name", "", "id for the instance upgrade creates (default: source id with the new version)")
	f.StringVar(&loaderVersion, "loader-version", "", "loader version for a created instance (default: newest stable)")
	f.BoolVar(&withConfigs, "with-configs", false, "also copy config, defaultconfigs, resourcepacks and shaderpacks")
	f.BoolVar(&copyUnknown, "copy-unknown", false, "copy mods that have no upstream match verbatim")
	f.BoolVar(&dryRun, "dry-run", false, "show what would happen without creating or changing anything")
	f.BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	f.StringVar(&sideFlag, "side", "both", "only carry mods that run on this side: client, server or both")
	return cmd
}

// checkReadiness plans a migration into an empty stand-in for the target
// version and sorts the results into ready, blocked and unidentified.
func checkReadiness(ctx context.Context, eng *migrate.Engine, src *instance.Info, to string, opts migrate.Options) (*readiness, error) {
	tmp, err := os.MkdirTemp("", "modharbor-upgrade-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	probe := &instance.Info{
		ID: src.ID + " → " + to, Name: src.Name + " → " + to, Path: tmp,
		ModsDir: filepath.Join(tmp, "mods"), MCVersion: to, Type: src.Type,
	}
	if err := os.MkdirAll(probe.ModsDir, 0o755); err != nil {
		return nil, err
	}
	opts.DryRun = true
	rep, err := runPlanning(func(progress func(*migrate.Options)) (*migrate.Report, error) {
		progress(&opts)
		return eng.Run(ctx, src, probe, opts)
	})
	if err != nil {
		return nil, err
	}
	rd := &readiness{report: rep, Ready: []string{}, Blocked: []blockedMod{}, Unknown: []string{}}
	for _, r := range rep.Results {
		switch r.Action {
		case migrate.ActionInstall, migrate.ActionReplace, migrate.ActionKeep, migrate.ActionReinstall:
			rd.Ready = append(rd.Ready, r.Title)
		case migrate.ActionSkip:
			if r.OtherSide {
				continue
			}
			rd.Blocked = append(rd.Blocked, blockedMod{Title: r.Title, Reason: r.Reason})
		case migrate.ActionUnmatched, migrate.ActionCopy:
			rd.Unknown = append(rd.Unknown, orDash(firstNonEmpty(r.Title, r.SourceFile)))
		case migrate.ActionError:
			rd.Blocked = append(rd.Blocked, blockedMod{Title: r.Title, Reason: r.Reason})
		}
	}
	sort.Strings(rd.Ready)
	sort.Strings(rd.Unknown)
	sort.Slice(rd.Blocked, func(i, j int) bool { return rd.Blocked[i].Title < rd.Blocked[j].Title })
	return rd, nil
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

func renderReadiness(src *instance.Info, to string, rd *readiness, copyUnknown bool) {
	ui.Heading("Upgrade readiness", fmt.Sprintf("%s → MC %s", src.Label(), to))
	ui.Blank()
	total := len(rd.Ready) + len(rd.Blocked)
	if len(rd.Blocked) == 0 {
		ui.Success("%d/%d mods are ready for %s", len(rd.Ready), total, to)
	} else {
		names := make([]string, len(rd.Blocked))
		for i, b := range rd.Blocked {
			names[i] = b.Title
		}
		ui.Warn("%d/%d mods are ready for %s; waiting on %s", len(rd.Ready), total, to, strings.Join(names, ", "))
		for _, b := range rd.Blocked {
			ui.Printf("      %s %s\n", ui.Bold(b.Title), ui.Muted(b.Reason))
		}
	}
	if len(rd.Unknown) > 0 {
		if copyUnknown {
			ui.Note("%d unidentified jar(s) will be copied as they are: %s", len(rd.Unknown), strings.Join(rd.Unknown, ", "))
		} else {
			ui.Note("%d unidentified jar(s) will be left behind (pass --copy-unknown to copy them): %s",
				len(rd.Unknown), strings.Join(rd.Unknown, ", "))
		}
	}
}

// findTarget looks for an existing instance running to with the same loader.
// More than one candidate is an error: picking one silently could migrate
// into the wrong instance.
func findTarget(a *app.App, src *instance.Info, to string) (*instance.Info, error) {
	all, err := a.Instances()
	if err != nil {
		return nil, nil
	}
	var hits []*instance.Info
	for _, i := range all {
		if i.Path == src.Path || i.MCVersion != to {
			continue
		}
		if i.Type == src.Type || instance.CompatibleLoader(src.Type, i.Type) {
			hits = append(hits, i)
		}
	}
	switch len(hits) {
	case 0:
		return nil, nil
	case 1:
		return hits[0], nil
	}
	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = h.ID
	}
	return nil, fmt.Errorf("several instances run Minecraft %s (%s); choose one with --into", to, strings.Join(ids, ", "))
}

// ─── Creating the target instance ──────────────────────────────────────────

type layout int

const (
	layoutVersions layout = iota + 1 // <.minecraft>/versions/<id>
	layoutMMC                        // Prism Launcher / MultiMC
)

// creationPlan is everything needed to create the target, decided before the
// user confirms so --dry-run can show it.
type creationPlan struct {
	layout        layout
	id            string
	dir           string // instance folder to create
	gameDir       string // folder that will hold mods/
	loaderVersion string
	profile       []byte // version JSON (versions layout)
	mmcPack       []byte // mmc-pack.json (MMC layout)
	mmcCfg        []byte // instance.cfg (MMC layout)
	launcherJSON  string // launcher_profiles.json to register in, if present
	src           *instance.Info
	to            string
}

// launcherSteps is returned when the target cannot be created automatically.
type launcherSteps struct {
	reason string
	steps  []string
}

func (l *launcherSteps) Error() string { return l.reason }

// planCreation decides how to create the target instance.
func planCreation(ctx context.Context, meta *loadermeta.Client, a *app.App, src *instance.Info, to, name, loaderVersion string) (*creationPlan, error) {
	lay := detectLayout(src)
	loader := loaderName(src.Type)
	id := name
	if id == "" {
		id = upgradedID(src, to)
	}
	manual := func(reason string) error {
		return &launcherSteps{reason: reason, steps: manualSteps(src, to, id)}
	}
	if !loadermeta.Supports(loader) {
		return nil, manual(fmt.Sprintf("%s installs need the %s installer, which modharbor cannot run", loaderDisplay(src.Type), loaderDisplay(src.Type)))
	}
	if lay == 0 {
		return nil, manual(fmt.Sprintf("modharbor cannot create %s instances", orDash(src.Launcher)))
	}
	if strings.ContainsAny(id, `/\:*?"<>|`) || strings.TrimSpace(id) == "" || id == "." || id == ".." {
		return nil, fmt.Errorf("%q cannot be used as an instance folder name; pass --name", id)
	}

	lv := loaderVersion
	var err error
	if lv == "" {
		lv, err = meta.LatestStable(ctx, loadermeta.Loader(loader), to)
		if errors.Is(err, loadermeta.ErrNoLoader) {
			return nil, fmt.Errorf("%s has no loader build for Minecraft %s (is %q a released version?)", loaderDisplay(src.Type), to, to)
		}
		if err != nil {
			return nil, fmt.Errorf("%s metadata: %w", loaderDisplay(src.Type), err)
		}
	}
	p := &creationPlan{layout: lay, id: id, loaderVersion: lv, src: src, to: to}

	switch lay {
	case layoutVersions:
		versions := filepath.Dir(src.Path)
		p.dir = filepath.Join(versions, id)
		p.gameDir = p.dir
		if p.profile, err = meta.Profile(ctx, loadermeta.Loader(loader), to, lv, id); err != nil {
			if errors.Is(err, loadermeta.ErrNoLoader) {
				return nil, fmt.Errorf("%s %s has no profile for Minecraft %s", loaderDisplay(src.Type), lv, to)
			}
			return nil, err
		}
		lp := filepath.Join(filepath.Dir(versions), "launcher_profiles.json")
		if _, err := os.Stat(lp); err == nil {
			p.launcherJSON = lp
		}
	case layoutMMC:
		root := filepath.Dir(src.Path) // instance folder holding mmc-pack.json
		p.dir = filepath.Join(filepath.Dir(root), id)
		p.gameDir = filepath.Join(p.dir, filepath.Base(src.Path))
		p.mmcPack = mmcPackFor(loader, to, lv)
		p.mmcCfg = mmcCfgFor(filepath.Join(root, "instance.cfg"), id)
	}
	if _, err := os.Stat(p.dir); err == nil {
		return nil, fmt.Errorf("%s already exists; pass --into %s to use it, or --name to pick another id", p.dir, id)
	}
	return p, nil
}

func detectLayout(src *instance.Info) layout {
	base := filepath.Base(src.Path)
	if filepath.Base(filepath.Dir(src.Path)) == "versions" {
		if _, err := os.Stat(filepath.Join(src.Path, base+".json")); err == nil {
			return layoutVersions
		}
	}
	if base == ".minecraft" || base == "minecraft" {
		if _, err := os.Stat(filepath.Join(filepath.Dir(src.Path), "mmc-pack.json")); err == nil {
			return layoutMMC
		}
	}
	return 0
}

// upgradedID names the new instance after the old one, with the Minecraft
// version swapped: "26.3-fabric-mod" becomes "26.4-fabric-mod".
func upgradedID(src *instance.Info, to string) string {
	base := src.ID
	if detectLayout(src) == layoutMMC {
		base = filepath.Base(filepath.Dir(src.Path))
	}
	if src.MCVersion != "" && strings.Contains(base, src.MCVersion) {
		return strings.Replace(base, src.MCVersion, to, 1)
	}
	return base + "-" + to
}

func manualSteps(src *instance.Info, to, id string) []string {
	launcher := src.Launcher
	if launcher == "" {
		launcher = "your launcher"
	}
	return []string{
		fmt.Sprintf("In %s, create a new %s instance for Minecraft %s (for example %q).", launcher, loaderDisplay(src.Type), to, id),
		"Launch it once so the launcher installs the game and the loader, then close it.",
		fmt.Sprintf("Run: modharbor upgrade %s --to %s --into %s", src.ID, to, id),
	}
}

func renderLauncherSteps(src *instance.Info, to string, s *launcherSteps) {
	ui.Blank()
	ui.Warn("no instance runs Minecraft %s with %s yet, and %s", to, loaderDisplay(src.Type), s.reason)
	ui.Blank()
	for i, step := range s.steps {
		ui.Printf("  %s %s\n", ui.Brand(fmt.Sprintf("%d.", i+1)), step)
	}
	ui.Blank()
}

// mmcPackFor writes a minimal mmc-pack.json. Prism and MultiMC resolve the
// components' dependencies (intermediary mappings, LWJGL) when the instance
// is first opened, the same as after adding a loader in the instance editor.
func mmcPackFor(loader, mc, lv string) []byte {
	uid := map[string]string{
		"fabric": "net.fabricmc.fabric-loader",
		"quilt":  "org.quiltmc.quilt-loader",
	}[loader]
	doc := map[string]any{
		"formatVersion": 1,
		"components": []map[string]any{
			{"uid": "net.minecraft", "version": mc, "important": true},
			{"uid": uid, "version": lv},
		},
	}
	b, _ := json.MarshalIndent(doc, "", "    ")
	return b
}

// mmcCfgFor copies the source's instance.cfg with a new name, dropping
// per-instance history such as play time.
func mmcCfgFor(srcCfg, name string) []byte {
	var lines []string
	if b, err := os.ReadFile(srcCfg); err == nil {
		for _, l := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
			k, _, _ := strings.Cut(l, "=")
			switch strings.TrimSpace(k) {
			case "name", "lastLaunchTime", "totalTimePlayed", "lastTimePlayed",
				"IntendedVersion", "MinecraftVersion", "ManagedPack", "ManagedPackID",
				"ManagedPackName", "ManagedPackType", "ManagedPackVersionID", "ManagedPackVersionName", "":
				continue
			}
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		lines = append(lines, "InstanceType=OneSix")
	}
	lines = append(lines, "name="+name)
	return []byte(strings.Join(lines, "\n") + "\n")
}

// stand returns the instance the plan targets, for rendering a dry run.
func stand(dst *instance.Info, p *creationPlan, src *instance.Info, to string) *instance.Info {
	if dst != nil {
		return dst
	}
	return &instance.Info{ID: p.id, Name: p.id, Path: p.gameDir, MCVersion: to, Type: src.Type}
}

// create writes the planned instance and loads it. A failure part-way removes
// what was written, so a retry starts clean.
func (p *creationPlan) create() (*instance.Info, error) {
	if err := os.MkdirAll(filepath.Join(p.gameDir, "mods"), 0o755); err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(p.dir)
		}
	}()
	switch p.layout {
	case layoutVersions:
		if err := writeFileAtomic(filepath.Join(p.dir, p.id+".json"), p.profile); err != nil {
			return nil, err
		}
	case layoutMMC:
		if err := writeFileAtomic(filepath.Join(p.dir, "mmc-pack.json"), p.mmcPack); err != nil {
			return nil, err
		}
		if err := writeFileAtomic(filepath.Join(p.dir, "instance.cfg"), p.mmcCfg); err != nil {
			return nil, err
		}
	}
	inst, err := instance.Load(p.gameDir)
	if err != nil {
		return nil, err
	}
	if inst.MCVersion == "" {
		inst.MCVersion = p.to
	}
	if inst.Type == "" || inst.Type == instance.TypeVanilla || inst.Type == instance.TypeUnknown {
		inst.Type = p.src.Type
	}
	ok = true
	if p.launcherJSON != "" {
		// The official launcher only lists versions that have a profile; the
		// instance works without one, so a failure here is a warning.
		if err := registerLauncherProfile(p.launcherJSON, p.id, p.dir); err != nil {
			ui.Warn("could not add %s to launcher_profiles.json: %v", p.id, err)
		}
	}
	return inst, nil
}

// registerLauncherProfile adds a custom installation for id to the official
// launcher's launcher_profiles.json, with its game directory set to the
// version folder so the launcher loads mods from versions/<id>/mods. Every
// field already in the file is kept.
func registerLauncherProfile(path, id, gameDir string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(b, &doc); err != nil {
		return err
	}
	profiles := map[string]json.RawMessage{}
	if raw, ok := doc["profiles"]; ok {
		if err := json.Unmarshal(raw, &profiles); err != nil {
			return err
		}
	}
	key := "modharbor-" + id
	if _, ok := profiles[key]; ok {
		return nil
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	entry, _ := json.Marshal(map[string]any{
		"name": id, "type": "custom", "lastVersionId": id, "gameDir": gameDir,
		"created": now, "lastUsed": now, "icon": "Furnace",
	})
	profiles[key] = entry
	pb, err := json.Marshal(profiles)
	if err != nil {
		return err
	}
	doc["profiles"] = pb
	nb, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, nb)
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".modharbor-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return syncDir(filepath.Dir(path))
}

// loaderDisplay names a loader in prose: "Fabric", "NeoForge".
func loaderDisplay(t instance.Type) string {
	switch t {
	case instance.TypeFabric:
		return "Fabric"
	case instance.TypeQuilt:
		return "Quilt"
	case instance.TypeForge:
		return "Forge"
	case instance.TypeNeoForge:
		return "NeoForge"
	}
	return "vanilla"
}
