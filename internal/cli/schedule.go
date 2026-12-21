package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MohammadMD1383/modharbor/internal/schedule"
	"github.com/MohammadMD1383/modharbor/internal/ui"
	"github.com/spf13/cobra"
)

// scheduleDefaultEvery is how often a scheduled check runs by default. Mod
// releases are not urgent; four checks a day is plenty and costs Modrinth
// almost nothing.
const scheduleDefaultEvery = 6 * time.Hour

// Seams for tests: the scheduler being driven and the path of the binary it
// will run. Production uses the real system and os.Executable.
var (
	newScheduleSystem  = schedule.Local
	scheduleExecutable = os.Executable
)

func newScheduleCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "schedule",
		Short: "Check for mod updates in the background on a timer",
		Long: strings.TrimSpace(`
Register a periodic ` + "`modharbor watch --once --notify`" + ` with the operating
system's scheduler, so update checks happen without a terminal open:

  Linux    a systemd user timer in ~/.config/systemd/user (or, without a
           systemd user session, a crontab line for you to add)
  macOS    a launchd agent in ~/Library/LaunchAgents
  Windows  a Task Scheduler task

Each run compares the result with the previous run and notifies only when new
updates appear. The scheduled command uses the absolute path of the modharbor
binary that installed it, so reinstall the schedule if you move the binary.
`),
		Example: examples(`
  modharbor schedule install --every 6h
  modharbor schedule install 26.3-fabric-mod --dry-run
  modharbor schedule status
  modharbor schedule remove 26.3-fabric-mod
`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runScheduleStatus(cmd) },
	}
	cmd.AddCommand(newScheduleInstallCmd(), newScheduleRemoveCmd(), &cobra.Command{
		Use:   "status",
		Short: "List the scheduled update checks",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return runScheduleStatus(cmd) },
	})
	return cmd
}

func newScheduleInstallCmd() *cobra.Command {
	var (
		every   time.Duration
		dryRun  bool
		desktop bool
	)
	cmd := &cobra.Command{
		Use:   "install [instance]",
		Short: "Run a background update check for an instance on a timer",
		Long: strings.TrimSpace(`
Register a periodic update check for one instance. Running it again replaces
the existing schedule, which is how to change the interval.

The check posts a desktop notification when new updates appear; pass
--notify=false on a headless server and set a webhook with
` + "`modharbor config set notify.webhook <url>`" + ` instead. --dry-run prints the files
and commands without touching anything.
`),
		Example: examples(`
  modharbor schedule install
  modharbor schedule install 26.3-fabric-mod --every 12h
  modharbor schedule install --notify=false --every 1h
  modharbor schedule install --dry-run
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

			exe, err := scheduleExecutablePath()
			if err != nil {
				return fail("%v", err)
			}
			ref := inst.ID
			if given := pickInstanceArg(args); given != "" {
				// A directory given on the command line stays a directory, made
				// absolute: the scheduler does not run in this shell's cwd.
				if fi, err := os.Stat(given); err == nil && fi.IsDir() {
					if abs, err := filepath.Abs(given); err == nil {
						ref = abs
					}
				}
			}
			job := schedule.Job{
				Instance: inst.ID,
				Every:    every,
				Exe:      exe,
				Args:     scheduledWatchArgs(ref, desktop),
			}

			sys, err := newScheduleSystem()
			if err != nil {
				return fail("%v", err)
			}
			plan, err := sys.Install(cmd.Context(), job)
			if err != nil {
				return fail("%v", err)
			}
			if dryRun || plan.Backend == "cron" {
				return renderSchedulePlan(plan, true)
			}
			if err := sys.Apply(cmd.Context(), plan); err != nil {
				return fail("%v", err)
			}
			if flagJSON {
				return renderSchedulePlan(plan, false)
			}
			ui.Blank()
			ui.Success("scheduled an update check for %s every %s (%s)", ui.Bold(inst.ID), every, plan.Backend)
			if strings.Contains(exe, "go-build") {
				ui.Warn("the schedule runs %s, which looks like a temporary `go run` build", exe)
			}
			ui.Hint("check it with `modharbor schedule status`; remove it with `modharbor schedule remove %s`", inst.ID)
			ui.Blank()
			return nil
		},
	}
	f := cmd.Flags()
	f.DurationVar(&every, "every", scheduleDefaultEvery, "how often to check, minimum "+schedule.MinEvery.String())
	f.BoolVar(&dryRun, "dry-run", false, "print the files and commands without installing anything")
	f.BoolVar(&desktop, "notify", true, "show desktop notifications (use --notify=false with a webhook on servers)")
	return cmd
}

func newScheduleRemoveCmd() *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "remove [instance]",
		Short: "Remove the background update check for an instance",
		Example: examples(`
  modharbor schedule remove
  modharbor schedule remove 26.3-fabric-mod --dry-run
`),
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := bootstrap()
			if err != nil {
				return fail("%v", err)
			}
			// The instance may already be gone, which is a common reason to
			// remove its schedule, so a reference that no longer resolves is
			// used as written.
			id := pickInstanceArg(args)
			if id == "" {
				id = a.Config.DefaultInstance
			}
			if inst, err := a.ResolveInstance(id); err == nil {
				id = inst.ID
			}
			if id == "" {
				return fail("no instance given and no defaultInstance configured")
			}

			sys, err := newScheduleSystem()
			if err != nil {
				return fail("%v", err)
			}
			plan, err := sys.Remove(cmd.Context(), id)
			if err != nil {
				if errors.Is(err, schedule.ErrNotInstalled) && !flagJSON {
					for _, n := range plan.Notes() {
						ui.Note("%s", n)
					}
				}
				return fail("%v", err)
			}
			if dryRun {
				return renderSchedulePlan(plan, true)
			}
			if err := sys.Apply(cmd.Context(), plan); err != nil {
				return fail("%v", err)
			}
			if flagJSON {
				return renderSchedulePlan(plan, false)
			}
			ui.Blank()
			ui.Success("removed the scheduled update check for %s", ui.Bold(id))
			ui.Blank()
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the files and commands without removing anything")
	return cmd
}

// scheduledWatchArgs is the command line a scheduler runs. Global flags that
// change which config, Minecraft directory or channel this invocation used
// are carried over, so the background check sees the same world.
func scheduledWatchArgs(ref string, desktop bool) []string {
	args := []string{"watch", "--once", "--no-color"}
	if desktop {
		args = append(args, "--notify")
	}
	if flagConfig != "" {
		if abs, err := filepath.Abs(flagConfig); err == nil {
			args = append(args, "--config", abs)
		}
	}
	if flagMinecraft != "" {
		if abs, err := filepath.Abs(expandHome(flagMinecraft)); err == nil {
			args = append(args, "--minecraft", abs)
		}
	}
	if flagChannel != "" {
		args = append(args, "--channel", flagChannel)
	}
	if flagMCVersion != "" {
		args = append(args, "--mc-version", flagMCVersion)
	}
	if flagLoader != "" {
		args = append(args, "--loader", flagLoader)
	}
	if strings.HasPrefix(ref, "-") {
		args = append(args, "--")
	}
	return append(args, ref)
}

// scheduleExecutablePath is the absolute, symlink-resolved path of the running
// binary. Resolving symlinks pins the real file, so a package manager's shim
// that later points elsewhere does not silently change what runs.
func scheduleExecutablePath() (string, error) {
	exe, err := scheduleExecutable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Abs(exe)
}

type scheduleStepJSON struct {
	Action  string   `json:"action"`
	Path    string   `json:"path,omitempty"`
	Argv    []string `json:"argv,omitempty"`
	Content string   `json:"content,omitempty"`
	Text    string   `json:"text,omitempty"`
}

type schedulePlanJSON struct {
	Backend string             `json:"backend"`
	Name    string             `json:"name"`
	DryRun  bool               `json:"dryRun"`
	Steps   []scheduleStepJSON `json:"steps"`
}

// renderSchedulePlan prints a plan: as a preview with file contents when
// preview is set, as a record of what was done otherwise.
func renderSchedulePlan(p schedule.Plan, preview bool) error {
	if flagJSON {
		out := schedulePlanJSON{Backend: p.Backend, Name: p.Name, DryRun: preview, Steps: []scheduleStepJSON{}}
		for _, s := range p.Steps {
			j := scheduleStepJSON{Path: s.Path, Argv: s.Argv, Content: s.Content, Text: s.Text}
			switch s.Kind {
			case schedule.StepWrite:
				j.Action = "write"
			case schedule.StepRemove:
				j.Action = "remove"
			case schedule.StepRun:
				j.Action = "run"
			case schedule.StepNote:
				j.Action = "note"
			}
			out.Steps = append(out.Steps, j)
		}
		return printJSON(out)
	}

	ui.Blank()
	if p.Backend == "cron" {
		ui.Info("no systemd user session found; add this line with `crontab -e`:")
		ui.Blank()
		for _, n := range p.Notes() {
			ui.Line("  " + n)
		}
		ui.Blank()
		return nil
	}

	ui.Info("%s schedule %s; dry run, nothing was changed", p.Backend, ui.Bold(p.Name))
	for _, s := range p.Steps {
		ui.Blank()
		switch s.Kind {
		case schedule.StepWrite:
			ui.Line("  would write " + ui.Path(s.Path) + ":")
			for _, l := range strings.Split(strings.TrimRight(s.Content, "\n"), "\n") {
				ui.Line("    " + ui.Faint(l))
			}
		case schedule.StepRemove:
			ui.Line("  would delete " + ui.Path(s.Path))
		case schedule.StepRun:
			ui.Line("  would run: " + strings.Join(s.Argv, " "))
			if len(s.Fallback) > 0 {
				ui.Line("    " + ui.Faint("falling back to: "+strings.Join(s.Fallback, " ")))
			}
		case schedule.StepNote:
			ui.Line("  " + s.Text)
		}
	}
	ui.Blank()
	return nil
}

func runScheduleStatus(cmd *cobra.Command) error {
	sys, err := newScheduleSystem()
	if err != nil {
		return fail("%v", err)
	}
	backend, entries, err := sys.Status(cmd.Context())
	if err != nil {
		return fail("%v", err)
	}
	if flagJSON {
		if entries == nil {
			entries = []schedule.Entry{}
		}
		return printJSON(scheduleStatusJSON{Backend: backend, Schedules: entries})
	}

	ui.Blank()
	if len(entries) == 0 {
		if backend == "cron" {
			ui.Info("no systemd user session; look for lines ending in `# %s...` in `crontab -l`", schedule.NamePrefix)
		} else {
			ui.Info("no scheduled update checks (%s)", backend)
		}
		ui.Hint("add one with `modharbor schedule install [instance]`")
		ui.Blank()
		return nil
	}
	ui.Info("%d scheduled update check(s) (%s)", len(entries), backend)
	ui.Blank()
	l := ui.NewList()
	for _, e := range entries {
		var detail []string
		if e.Every != "" {
			detail = append(detail, "every "+e.Every)
		}
		if e.State != "" {
			detail = append(detail, e.State)
		}
		if e.Path != "" {
			detail = append(detail, ui.Path(e.Path))
		}
		l.Add(e.Name, strings.Join(detail, ui.Faint(" · ")))
	}
	l.Render()
	ui.Blank()
	return nil
}
