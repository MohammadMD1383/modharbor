package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/MohammadMD1383/modharbor/internal/compat"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/migrate"
	"github.com/MohammadMD1383/modharbor/internal/resolver"
	"github.com/MohammadMD1383/modharbor/internal/side"
	"github.com/MohammadMD1383/modharbor/internal/ui"
	"github.com/spf13/cobra"
)

func newMigrateCmd() *cobra.Command {
	var (
		dryRun         bool
		copyUnknown    bool
		allowDowngrade bool
		channel        string
		include        []string
		exclude        []string
		yes            bool
		quietSummary   bool
		yesToAll       bool
		sideFlag       string
	)

	cmd := &cobra.Command{
		Use:   "migrate <source> <target>",
		Short: "Copy mods from one instance to another, resolving versions",
		Long: strings.TrimSpace(`
Migrate mods between two Minecraft instances.

This is the command for the usual upgrade: you have a working instance with a
pile of mods, install a fresh one for a new Minecraft release, and want the
same set of mods working there.

For each mod found in the source instance, modharbor:

  1. identifies it (exact hash lookup where possible)
  2. finds the newest build for the target's Minecraft version and loader
  3. resolves the whole set together: each build's declared dependency ranges
     and known conflicts (breaks / incompatible) must hold, so a mod whose
     newest build would not load next to the others is held back to an older
     one, and the plan says which constraint drove it
  4. downloads it and verifies the checksum
  5. installs it, backing up anything it replaces

Mods with no compatible upstream build are reported with the reason. Mods that
cannot be identified at all are left alone unless --copy-unknown is passed.

Pass --side server to build a dedicated server's mod set from a client
instance: client-only mods (minimaps, shaders, HUDs) are skipped and reported.
--side client does the reverse. The side comes from the project's Modrinth
page, or the jar's own metadata when Modrinth does not say; a mod whose side
is unknown is always kept.

Nothing is written unless you confirm, so it is safe to explore with --dry-run.
`),
		Example: examples(`
  # See exactly what would happen
  modharbor migrate 26.2-fabric-mod 26.3-fabric-mod --dry-run

  # Do it
  modharbor migrate 26.2-fabric-mod 26.3-fabric-mod

  # Include a private jar you built yourself
  modharbor migrate 26.2-fabric-mod 26.3-fabric-mod --copy-unknown

  # Carry configs as well as mods
  modharbor migrate 26.2-fabric-mod 26.3-fabric-mod --with-configs

  # Build a dedicated server's mods from a client instance
  modharbor migrate 26.3-fabric-mod 26.3-server --side server
`),
		Args: cobra.RangeArgs(2, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := bootstrap()
			if err != nil {
				return fail("%v", err)
			}
			if channel != "" {
				a.Config.Update.Channel = channel
			}
			target, err := side.Parse(sideFlag)
			if err != nil {
				return fail("%v", err)
			}

			src, err := a.ResolveInstance(args[0])
			if err != nil {
				return fail("source instance: %v", err)
			}
			dst, err := a.ResolveInstance(args[1])
			if err != nil {
				return fail("target instance: %v", err)
			}
			// --loader applies to the target: version selection reads the
			// destination's loader, the source side is only identified.
			if err := applyOverrides(dst); err != nil {
				return err
			}
			if err := requireMCVersion(dst); err != nil {
				return err
			}
			if src.Path == dst.Path {
				return fail("source and target are the same instance (%s)", src.ID)
			}
			if flagJSON {
				// JSON mode is non-interactive and never prompts.
				yesToAll = true
				quietSummary = true
			}

			st, err := a.State()
			if err != nil {
				return fail("%v", err)
			}

			eng := migrate.New(a.MR(), resolver.New(resolver.Options{
				Modrinth: a.MR(), Cache: st,
			}), st)
			defer eng.Close()

			// Dry runs resolve the set too, so the preview shows the builds
			// that will be installed and why any was held back.
			opts := migrate.Options{
				Channel:        a.Channel(),
				CopyUnknown:    copyUnknown,
				DryRun:         dryRun,
				ResolveDryRun:  true,
				AllowDowngrade: allowDowngrade,
				Include:        include,
				Exclude:        exclude,
				Side:           target,
			}

			if !dryRun && !yes && !yesToAll && interactive() {
				// Show the plan before touching anything. The preview must be a
				// dry run: Engine.Run materialises as it decides, so a plain
				// run here downloaded every jar before the question was even
				// asked, and answering "no" changed nothing back.
				previewOpts := opts
				previewOpts.DryRun = true
				preview, err := runPlanning(func(progress func(*migrate.Options)) (*migrate.Report, error) {
					progress(&previewOpts)
					return eng.Run(cmd.Context(), src, dst, previewOpts)
				})
				if err != nil {
					return fail("%v", err)
				}
				renderMigration(src, dst, preview, true)
				p := newPrompter(false)
				question := "\n  Apply these changes?"
				if n := hardConflicts(preview.Results); n > 0 {
					ui.Warn("%d planned mod(s) conflict with the rest of the set and may stop the game from starting", n)
					question = "\n  Apply these changes anyway?"
				}
				if !p.Confirm(question, false) {
					ui.Blank()
					ui.Info("nothing was changed")
					return nil
				}
			}

			rep, err := runPlanning(func(progress func(*migrate.Options)) (*migrate.Report, error) {
				progress(&opts)
				return eng.Run(cmd.Context(), src, dst, opts)
			})
			if err != nil {
				return fail("%v", err)
			}
			if !dryRun {
				refreshLock(cmd.Context(), a, dst)
			}

			if withConfigs {
				if err := migrateConfigs(src, dst, dryRun); err != nil {
					ui.Warn("configs: %v", err)
				}
			}

			if flagJSON {
				return printJSON(migrationJSON{
					Source: src.ID, Target: dst.ID, DryRun: rep.DryRun,
					Summary: tallyOf(rep), Changes: toUpdateEntries(rep.Results),
					Conflicts: conflictsOf(rep.Results), Notes: rep.Notes,
				})
			}
			if quietSummary {
				ui.Blank()
				ui.Success("migration complete")
				return nil
			}
			renderMigration(src, dst, rep, false)
			return nil
		},
	}

	f := cmd.Flags()
	f.BoolVar(&dryRun, "dry-run", false, "show the plan without changing anything")
	f.BoolVar(&copyUnknown, "copy-unknown", false, "copy mods that have no upstream match verbatim")
	f.BoolVar(&allowDowngrade, "allow-downgrade", false, "install older builds when the target has newer ones")
	f.StringVar(&channel, "version-channel", "", "release channel: release, beta, alpha")
	// The global --channel does the same thing; this spelling stays working.
	_ = f.MarkDeprecated("version-channel", "use --channel instead")
	f.StringArrayVar(&include, "include", nil, "only migrate these mods (repeatable)")
	f.StringArrayVar(&exclude, "exclude", nil, "skip these mods (repeatable)")
	f.BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	f.BoolVar(&quietSummary, "quiet-summary", false, "print only the summary")
	f.BoolVar(&withConfigs, "with-configs", false, "also copy config, defaultconfigs, resourcepacks and shaderpacks")
	f.StringVar(&sideFlag, "side", "both", "only migrate mods that run on this side: client, server or both")
	return cmd
}

// withConfigs enables the optional config-directory carry-over.
var withConfigs bool

// runPlanning runs one engine pass with a live progress line, and always stops
// it before it returns, whether the pass succeeded, failed, or found no mods
// at all. Callers therefore never render output or ask a question while
// progress is still redrawing its line.
//
// The old planning spinner was started by migrateProgress as soon as the
// progress callback was built, and only stopped by that callback on
// done == total. The engine never called OnProgress, so nothing ever stopped
// it: the spinner built for the options kept animating through the preview
// and kept erasing the "Apply these changes?" prompt, and each later pass
// started one more.
func runPlanning(pass func(opts func(*migrate.Options)) (*migrate.Report, error)) (*migrate.Report, error) {
	bar := newLiveBar("planning")
	defer bar.Stop()
	return pass(func(o *migrate.Options) {
		o.Progress = bar
	})
}

// liveBar adapts ui.TaskBar to migrate.ProgressSink and mrpack progress.
// A nil *liveBar draws nothing, and every method accepts it.
type liveBar struct {
	bar *ui.TaskBar

	mu    sync.Mutex
	done  int
	total int
}

// newLiveBar starts a live progress line, or returns nil when progress
// output is disabled by --quiet or --json. The bar itself also stays silent
// when stderr is not a terminal, colour is off, or CI is set.
func newLiveBar(phase string) *liveBar {
	if flagQuiet || flagJSON {
		return nil
	}
	return &liveBar{bar: ui.NewTaskBar(phase)}
}

func (l *liveBar) Step(phase string, done, total int, item string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.done, l.total = done, total
	l.mu.Unlock()
	l.bar.Step(phase, done, total, item)
}

func (l *liveBar) FileStart(done, total int, item string, size int64) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.done, l.total = done, total
	l.mu.Unlock()
	l.bar.StartFile("", done, total, item, size)
}

func (l *liveBar) FileBytes(n int64) {
	if l == nil {
		return
	}
	l.bar.AddBytes(n)
}

func (l *liveBar) Stop() {
	if l == nil {
		return
	}
	l.bar.Stop()
}

// tallyJSON is the machine-readable form of a migration's outcome counts.
type tallyJSON struct {
	Installed   int `json:"installed"`
	Replaced    int `json:"replaced"`
	Reinstalled int `json:"reinstalled"`
	Kept        int `json:"kept"`
	Skipped     int `json:"skipped"`
	Unmatched   int `json:"unmatched"`
	Copied      int `json:"copied"`
	Duplicates  int `json:"duplicates"`
	Failed      int `json:"failed"`
}

type migrationJSON struct {
	Source  string        `json:"source"`
	Target  string        `json:"target"`
	DryRun  bool          `json:"dryRun"`
	Summary tallyJSON     `json:"summary"`
	Changes []updateEntry `json:"changes"`
	// Conflicts are the declared incompatibilities the resolved set still
	// contains; never null.
	Conflicts []compat.Issue `json:"conflicts"`
	Notes     []string       `json:"notes,omitempty"`
}

// tallyOf projects a report's counters into the JSON shape.
func tallyOf(r *migrate.Report) tallyJSON {
	return tallyJSON{
		Installed: r.Installed, Replaced: r.Replaced, Kept: r.Kept,
		Reinstalled: r.Reinstalled,
		Skipped:     r.Skipped, Unmatched: r.Unmatched, Copied: r.Copied,
		Duplicates: r.Duplicates, Failed: r.Failed,
	}
}

// renderMigration prints the plan or the result.
// pick returns a when cond holds, else b.
func pick(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

func renderMigration(src, dst *instance.Info, rep *migrate.Report, isPreview bool) {
	title := "Migration plan"
	if !rep.DryRun {
		title = "Migration complete"
	}
	_ = isPreview

	ui.Heading(title, src.Label()+"  "+ui.Arrow()+"  "+dst.Label())
	ui.Blank()

	rows := make([]migrate.Result, 0, len(rep.Results))
	rows = append(rows, rep.Results...)
	sort.SliceStable(rows, func(i, j int) bool {
		return actionRank(rows[i].Action) < actionRank(rows[j].Action)
	})

	// Versions are padded to one width so the file names line up.
	detailWidth = 0
	for _, r := range rows {
		if r.Action == migrate.ActionInstall {
			detailWidth = max(detailWidth, ui.VisibleWidth(r.TargetVersion))
		}
	}

	shown := 0
	for _, r := range rows {
		if r.Action == migrate.ActionKeep && r.Warning == "" {
			continue
		}
		if r.Action == migrate.ActionKeep {
			ui.Task("warn", truncateName(r.Title, 30), ui.Warnc(r.Warning))
			shown++
			continue
		}
		ui.Task(actionState(r.Action), truncateName(r.Title, 30), actionDetail(r))
		if r.Warning != "" {
			ui.Hint(r.Warning)
		}
		shown++
	}
	if shown > 0 {
		ui.Blank()
	}

	kept := 0
	for _, r := range rows {
		if r.Action == migrate.ActionKeep {
			kept++
		}
	}
	if kept > 0 {
		ui.Note("%d mod(s) already up to date", kept)
		ui.Blank()
	}

	p := ui.NewPanel("Summary")
	if rep.Installed > 0 {
		p.Linef("%s  %s", ui.PadLeft(fmt.Sprint(rep.Installed), 4), ui.OK(pick(rep.DryRun, "to install", "installed")))
	}
	if rep.Replaced > 0 {
		p.Linef("%s  %s", ui.PadLeft(fmt.Sprint(rep.Replaced), 4), ui.Accent(pick(rep.DryRun, "to replace", "replaced")))
	}
	if rep.Copied > 0 {
		p.Linef("%s  %s", ui.PadLeft(fmt.Sprint(rep.Copied), 4), ui.Muted("copied verbatim"))
	}
	otherSide := otherSideSkips(rep)
	if n := rep.Skipped - otherSide; n > 0 {
		p.Linef("%s  %s", ui.PadLeft(fmt.Sprint(n), 4), ui.Warnc("no compatible build"))
	}
	if otherSide > 0 {
		p.Linef("%s  %s", ui.PadLeft(fmt.Sprint(otherSide), 4), ui.Muted("not for this side"))
	}
	if rep.Reinstalled > 0 {
		p.Linef("%s  %s", ui.PadLeft(fmt.Sprint(rep.Reinstalled), 4), ui.Muted("re-fetched from upstream"))
	}
	if rep.Duplicates > 0 {
		p.Linef("%s  %s", ui.PadLeft(fmt.Sprint(rep.Duplicates), 4), ui.Warnc("duplicate jars"))
	}
	if rep.Unmatched > 0 {
		p.Linef("%s  %s", ui.PadLeft(fmt.Sprint(rep.Unmatched), 4), ui.Bad("unmatched upstream"))
	}
	if kept > 0 {
		p.Linef("%s  %s", ui.PadLeft(fmt.Sprint(kept), 4), ui.Faint("already current"))
	}
	if len(rep.Results) == 0 {
		p.Line("nothing to do")
	}
	p.Render()
	ui.Blank()

	for _, n := range rep.Notes {
		ui.Note("%s", n)
	}
	if rep.DryRun {
		ui.Info("dry run: nothing was written")
		ui.Hint("re-run without --dry-run to apply")
		if rep.Installed+rep.Replaced > 0 && !rep.Resolved {
			ui.Hint("dependency ranges are checked once the jars are downloaded; the real run may pick an older build")
		}
		ui.Blank()
		return
	}

	if rep.Duplicates > 0 {
		ui.Warn("%d duplicate jar(s) — only one copy of each mod can load", rep.Duplicates)
		for _, r := range rep.Results {
			if r.Action == migrate.ActionDuplicate {
				ui.Task("warn", truncateName(r.Title, 30), ui.Faint(r.Reason))
			}
		}
		ui.Blank()
	}
	if rep.Unmatched > 0 || rep.Skipped > otherSide {
		ui.Warn("%d mod(s) need a manual decision", rep.Unmatched+rep.Skipped-otherSide)
		for _, r := range rep.Results {
			if r.Action == migrate.ActionSkip && !r.OtherSide {
				ui.Task("skip", truncateName(r.Title, 30), ui.Faint(r.Reason))
			}
			if r.Action == migrate.ActionUnmatched {
				ui.Task("skip", truncateName(r.Title, 30),
					ui.Faint("no upstream match — re-run with --copy-unknown to carry it over"))
			}
		}
		ui.Blank()
	}
}

// otherSideSkips counts the mods left out by --side, which are deliberate
// and so are reported apart from mods that have no compatible build.
func otherSideSkips(rep *migrate.Report) int {
	n := 0
	for _, r := range rep.Results {
		if r.Action == migrate.ActionSkip && r.OtherSide {
			n++
		}
	}
	return n
}

// actionState maps an action to the glyph used by ui.Task.
func actionState(a migrate.Action) string {
	switch a {
	case migrate.ActionInstall:
		return "add"
	case migrate.ActionReplace:
		return "move"
	case migrate.ActionCopy:
		return "add"
	case migrate.ActionReinstall:
		return "move"
	case migrate.ActionSkip:
		return "skip"
	case migrate.ActionDuplicate:
		return "warn"
	case migrate.ActionUnmatched:
		return "warn"
	default:
		return "ok"
	}
}

// detailWidth is the column width renderMigration pads versions to.
var detailWidth int

func actionDetail(r migrate.Result) string {
	switch r.Action {
	case migrate.ActionInstall:
		return ui.OK(ui.Pad(r.TargetVersion, detailWidth)) + ui.Faint("  "+r.TargetFile)
	case migrate.ActionReplace:
		return ui.Diff(orDash(r.SourceVersion), r.TargetVersion)
	case migrate.ActionCopy:
		return ui.Muted("copied verbatim")
	case migrate.ActionReinstall:
		return ui.Muted("re-fetched ") + ui.Muted(r.TargetVersion) + ui.Faint("  "+r.Reason)
	case migrate.ActionSkip:
		return ui.Warnc(r.Reason)
	case migrate.ActionDuplicate:
		return ui.Warnc(r.Reason)
	case migrate.ActionUnmatched:
		if r.Reason != "" {
			return ui.Faint(r.Reason)
		}
		return ui.Faint("no upstream match — pass --copy-unknown to carry it over")
	default:
		return ""
	}
}

// actionRank orders rows so changes appear before no-ops.
func actionRank(a migrate.Action) int {
	switch a {
	case migrate.ActionInstall:
		return 0
	case migrate.ActionReplace:
		return 1
	case migrate.ActionCopy:
		return 2
	case migrate.ActionReinstall:
		return 3
	case migrate.ActionSkip:
		return 4
	case migrate.ActionDuplicate:
		return 5
	case migrate.ActionUnmatched:
		return 6
	default:
		return 7
	}
}

// migrateConfigs copies mod configuration directories between instances.
func migrateConfigs(src, dst *instance.Info, dryRun bool) error {
	dirs := []string{"config", "defaultconfigs", "resourcepacks", "shaderpacks"}
	copied := 0
	for _, d := range dirs {
		from := filepath.Join(src.Path, d)
		to := filepath.Join(dst.Path, d)
		if _, err := os.Stat(from); err != nil {
			continue
		}
		if _, err := os.Stat(to); err == nil {
			// Never clobber existing configuration.
			continue
		}
		if dryRun {
			copied++
			continue
		}
		if err := copyTree(from, to); err != nil {
			return fmt.Errorf("%s: %w", d, err)
		}
		copied++
	}
	if copied > 0 {
		verb := "copied"
		if dryRun {
			verb = "would copy"
		}
		ui.Success("%s %d config directory(ies)", verb, copied)
	}
	return nil
}

// copyTree recursively copies a directory tree.
func copyTree(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return copyFileTo(path, target)
	})
}

// copyFileTo copies src to dst through a temporary file renamed into place.
//
// dst is never opened for writing: a jar in mods/ can be a hard link into the
// jar cache, and truncating it in place would rewrite the cached bytes too.
func copyFileTo(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	mode := os.FileMode(0o644)
	if fi, err := in.Stat(); err == nil {
		mode = fi.Mode().Perm()
	}
	out, err := os.CreateTemp(filepath.Dir(dst), ".modharbor-cp-*")
	if err != nil {
		return err
	}
	tmpName := out.Name()
	defer os.Remove(tmpName)
	buf := make([]byte, 32*1024)
	if _, err := io.CopyBuffer(out, in, buf); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return err
	}
	return os.Rename(tmpName, dst)
}

// conflictsOf collects the declared incompatibilities left in a plan. The
// result is never nil, so JSON shows `[]` rather than `null`.
func conflictsOf(results []migrate.Result) []compat.Issue {
	out := []compat.Issue{}
	for _, r := range results {
		out = append(out, r.Conflicts...)
	}
	return out
}

// hardConflicts counts planned results whose build still breaks, or is broken
// by, another mod in the set.
func hardConflicts(results []migrate.Result) int {
	n := 0
	for _, r := range results {
		for _, c := range r.Conflicts {
			if c.Hard() {
				n++
				break
			}
		}
	}
	return n
}
