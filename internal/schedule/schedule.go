// Package schedule registers a periodic `modharbor watch --once` run with the
// operating system's own scheduler: a systemd user timer on Linux (or a crontab
// line where systemd is not running), a launchd agent on macOS, and Task
// Scheduler on Windows.
//
// Everything is planned before anything happens. Install and Remove return a
// Plan — files to write or delete and commands to run — which Apply carries
// out and --dry-run simply prints. The unit-file, plist and schtasks builders
// are pure functions, and System's home directories and command runner are
// fields, so tests exercise every backend without touching the real scheduler
// or the real home directory.
package schedule

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// MinEvery is the shortest interval a schedule accepts. A background check
// nobody is watching has no business polling Modrinth more often than this.
const MinEvery = 15 * time.Minute

// NamePrefix starts every job name, which is how Status finds them again.
const NamePrefix = "modharbor-check-"

// launchdLabelPrefix namespaces launchd labels in reverse-DNS form.
const launchdLabelPrefix = "io.github.mohammadmd1383."

// Job is one scheduled check.
type Job struct {
	// Instance names the instance; it determines the job name.
	Instance string
	// Every is the interval between runs.
	Every time.Duration
	// Exe is the absolute path of the modharbor binary to run.
	Exe string
	// Args follow Exe, e.g. watch --once --notify <instance>.
	Args []string
}

// Name is the job's scheduler-visible name.
func (j Job) Name() string { return JobName(j.Instance) }

// Validate checks the interval.
func (j Job) Validate() error {
	if j.Every < MinEvery {
		return fmt.Errorf("--every %s is below the %s minimum for a scheduled check", j.Every, MinEvery)
	}
	if j.Every%time.Minute != 0 {
		return fmt.Errorf("--every %s must be a whole number of minutes", j.Every)
	}
	if j.Exe == "" {
		return errors.New("no executable path for the scheduled command")
	}
	return nil
}

// JobName derives the job name for an instance.
func JobName(instance string) string { return NamePrefix + Slug(instance) }

// Slug turns an instance id into something every scheduler accepts as a name:
// lowercase letters, digits, dot, underscore and dash. When characters had to
// be replaced, a short hash of the original is appended so "My Pack" and
// "my-pack" do not end up sharing one job.
func Slug(s string) string {
	var b strings.Builder
	lossy := false
	dash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_':
			b.WriteRune(r)
			dash = false
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + ('a' - 'A'))
			lossy = true
			dash = false
		case r == '-':
			if !dash {
				b.WriteRune(r)
			}
			dash = true
		default:
			lossy = true
			if !dash {
				b.WriteByte('-')
			}
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-.")
	if len(out) > 48 {
		out = strings.Trim(out[:48], "-.")
		lossy = true
	}
	if out == "" {
		out = "instance"
		lossy = s != ""
	}
	if lossy {
		h := fnv.New32a()
		_, _ = h.Write([]byte(s))
		out += fmt.Sprintf("-%06x", h.Sum32()&0xffffff)
	}
	return out
}

// ─── plans ───────────────────────────────────────────────────────────────────

// StepKind says what a Step does.
type StepKind int

// Step kinds.
const (
	// StepWrite writes Content to Path.
	StepWrite StepKind = iota
	// StepRemove deletes Path; a file that is already gone is fine.
	StepRemove
	// StepRun runs Argv.
	StepRun
	// StepNote is advice for the user, such as a crontab line to add.
	StepNote
)

// Step is one action of a Plan.
type Step struct {
	Kind    StepKind
	Path    string
	Content string
	Argv    []string
	// IgnoreError marks a command whose failure is expected and harmless,
	// such as unloading a job that is not loaded.
	IgnoreError bool
	// Fallback runs instead when Argv fails.
	Fallback []string
	Text     string
}

// Plan is everything Install or Remove would do.
type Plan struct {
	// Backend is "systemd", "cron", "launchd" or "schtasks".
	Backend string
	Name    string
	Steps   []Step
}

// Notes returns the advice steps' text.
func (p Plan) Notes() []string {
	var out []string
	for _, s := range p.Steps {
		if s.Kind == StepNote {
			out = append(out, s.Text)
		}
	}
	return out
}

// System is the machine a plan is made for and applied to.
type System struct {
	GOOS string
	// Home is the user's home directory (launchd agents live under it).
	Home string
	// ConfigHome is $XDG_CONFIG_HOME, or Home/.config (systemd user units).
	ConfigHome string
	// UID is the user id (launchctl domain, cron's D-Bus address).
	UID int
	// Run executes a command and returns its combined output.
	Run func(ctx context.Context, argv ...string) ([]byte, error)
	// LookPath finds a program on PATH.
	LookPath func(string) (string, error)
}

// Local describes the running system.
func Local() (*System, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("finding the home directory: %w", err)
	}
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		cfg = filepath.Join(home, ".config")
	}
	return &System{
		GOOS:       runtime.GOOS,
		Home:       home,
		ConfigHome: cfg,
		UID:        os.Getuid(),
		Run:        execRun,
		LookPath:   exec.LookPath,
	}, nil
}

func execRun(ctx context.Context, argv ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
}

// ErrNotInstalled reports that there is no schedule to remove.
var ErrNotInstalled = errors.New("no scheduled check is installed")

// Install plans registering j.
func (s *System) Install(ctx context.Context, j Job) (Plan, error) {
	if err := j.Validate(); err != nil {
		return Plan{}, err
	}
	name := j.Name()
	switch s.GOOS {
	case "darwin":
		path := s.launchdPlistPath(name)
		label := launchdLabelPrefix + name
		logPath := filepath.Join(s.Home, "Library", "Logs", name+".log")
		domain := fmt.Sprintf("gui/%d", s.UID)
		return Plan{Backend: "launchd", Name: name, Steps: []Step{
			{Kind: StepWrite, Path: path, Content: LaunchdPlist(label, j, logPath)},
			// Unload any previous version first so a reinstall picks up the
			// new interval; failing because nothing was loaded is the
			// normal first-install case.
			{Kind: StepRun, Argv: []string{"launchctl", "bootout", domain + "/" + label}, IgnoreError: true},
			{Kind: StepRun, Argv: []string{"launchctl", "bootstrap", domain, path},
				Fallback: []string{"launchctl", "load", "-w", path}},
		}}, nil

	case "windows":
		argv, err := SchtasksCreateArgs(name, j)
		if err != nil {
			return Plan{}, err
		}
		return Plan{Backend: "schtasks", Name: name, Steps: []Step{{Kind: StepRun, Argv: argv}}}, nil

	default:
		if !s.systemdUserAvailable(ctx) {
			line, err := CrontabLine(name, j, s.UID)
			if err != nil {
				return Plan{}, err
			}
			return Plan{Backend: "cron", Name: name, Steps: []Step{{Kind: StepNote, Text: line}}}, nil
		}
		service, timer := SystemdUnits(name, j)
		dir := s.systemdDir()
		return Plan{Backend: "systemd", Name: name, Steps: []Step{
			{Kind: StepWrite, Path: filepath.Join(dir, name+".service"), Content: service},
			{Kind: StepWrite, Path: filepath.Join(dir, name+".timer"), Content: timer},
			{Kind: StepRun, Argv: []string{"systemctl", "--user", "daemon-reload"}},
			{Kind: StepRun, Argv: []string{"systemctl", "--user", "enable", "--now", name + ".timer"}},
		}}, nil
	}
}

// Remove plans unregistering the job for instance.
func (s *System) Remove(ctx context.Context, instance string) (Plan, error) {
	name := JobName(instance)
	switch s.GOOS {
	case "darwin":
		path := s.launchdPlistPath(name)
		if !exists(path) {
			return Plan{}, fmt.Errorf("%w for %s (no %s)", ErrNotInstalled, instance, path)
		}
		return Plan{Backend: "launchd", Name: name, Steps: []Step{
			{Kind: StepRun, Argv: []string{"launchctl", "bootout", fmt.Sprintf("gui/%d/%s%s", s.UID, launchdLabelPrefix, name)},
				IgnoreError: true},
			{Kind: StepRemove, Path: path},
		}}, nil

	case "windows":
		return Plan{Backend: "schtasks", Name: name, Steps: []Step{
			{Kind: StepRun, Argv: []string{"schtasks", "/Delete", "/F", "/TN", name}},
		}}, nil

	default:
		dir := s.systemdDir()
		service := filepath.Join(dir, name+".service")
		timer := filepath.Join(dir, name+".timer")
		if !exists(service) && !exists(timer) {
			note := fmt.Sprintf("no systemd timer for %s; if you added a crontab line instead, remove the one ending in `# %s` with `crontab -e`", instance, name)
			plan := Plan{Backend: "cron", Name: name, Steps: []Step{{Kind: StepNote, Text: note}}}
			return plan, fmt.Errorf("%w for %s", ErrNotInstalled, instance)
		}
		return Plan{Backend: "systemd", Name: name, Steps: []Step{
			{Kind: StepRun, Argv: []string{"systemctl", "--user", "disable", "--now", name + ".timer"}, IgnoreError: true},
			{Kind: StepRemove, Path: timer},
			{Kind: StepRemove, Path: service},
			{Kind: StepRun, Argv: []string{"systemctl", "--user", "daemon-reload"}, IgnoreError: true},
		}}, nil
	}
}

// Apply carries out a plan. Notes are left for the caller to print.
func (s *System) Apply(ctx context.Context, p Plan) error {
	for _, st := range p.Steps {
		switch st.Kind {
		case StepWrite:
			if err := os.MkdirAll(filepath.Dir(st.Path), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(st.Path, []byte(st.Content), 0o644); err != nil {
				return err
			}
		case StepRemove:
			if err := os.Remove(st.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		case StepRun:
			out, err := s.Run(ctx, st.Argv...)
			if err != nil && len(st.Fallback) > 0 {
				out, err = s.Run(ctx, st.Fallback...)
			}
			if err != nil && !st.IgnoreError {
				return commandError(st.Argv, out, err)
			}
		}
	}
	return nil
}

func commandError(argv []string, out []byte, err error) error {
	msg := strings.TrimSpace(string(out))
	if msg != "" {
		return fmt.Errorf("%s failed: %v: %s", strings.Join(argv, " "), err, msg)
	}
	return fmt.Errorf("%s failed: %v", strings.Join(argv, " "), err)
}

// Entry is one installed schedule found by Status.
type Entry struct {
	Name  string `json:"name"`
	Path  string `json:"path,omitempty"`
	Every string `json:"every,omitempty"`
	State string `json:"state,omitempty"`
}

// Status lists installed schedules and the backend they belong to.
func (s *System) Status(ctx context.Context) (string, []Entry, error) {
	switch s.GOOS {
	case "darwin":
		paths, _ := filepath.Glob(filepath.Join(s.Home, "Library", "LaunchAgents", launchdLabelPrefix+NamePrefix+"*.plist"))
		sort.Strings(paths)
		var out []Entry
		for _, p := range paths {
			name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(p), launchdLabelPrefix), ".plist")
			e := Entry{Name: name, Path: p, State: "loaded"}
			if b, err := os.ReadFile(p); err == nil {
				if m := reStartInterval.FindSubmatch(b); m != nil {
					if secs, err := strconv.Atoi(string(m[1])); err == nil {
						e.Every = (time.Duration(secs) * time.Second).String()
					}
				}
			}
			if _, err := s.Run(ctx, "launchctl", "print", fmt.Sprintf("gui/%d/%s%s", s.UID, launchdLabelPrefix, name)); err != nil {
				e.State = "not loaded"
			}
			out = append(out, e)
		}
		return "launchd", out, nil

	case "windows":
		raw, err := s.Run(ctx, "schtasks", "/Query", "/FO", "CSV", "/NH")
		if err != nil {
			return "schtasks", nil, commandError([]string{"schtasks", "/Query"}, raw, err)
		}
		return "schtasks", parseSchtasksCSV(raw), nil

	default:
		paths, _ := filepath.Glob(filepath.Join(s.systemdDir(), NamePrefix+"*.timer"))
		sort.Strings(paths)
		var out []Entry
		for _, p := range paths {
			name := strings.TrimSuffix(filepath.Base(p), ".timer")
			e := Entry{Name: name, Path: p}
			if b, err := os.ReadFile(p); err == nil {
				if m := reOnUnitActive.FindSubmatch(b); m != nil {
					e.Every = string(m[1])
				}
			}
			// is-active prints the state and exits non-zero for anything but
			// "active", so the output is what matters, not the exit code.
			state, _ := s.Run(ctx, "systemctl", "--user", "is-active", name+".timer")
			e.State = strings.TrimSpace(string(state))
			out = append(out, e)
		}
		backend := "systemd"
		if len(out) == 0 && !s.systemdUserAvailable(ctx) {
			backend = "cron"
		}
		return backend, out, nil
	}
}

var (
	reStartInterval = regexp.MustCompile(`<key>StartInterval</key>\s*<integer>(\d+)</integer>`)
	reOnUnitActive  = regexp.MustCompile(`(?m)^OnUnitActiveSec=(\S+)`)
)

func parseSchtasksCSV(raw []byte) []Entry {
	r := csv.NewReader(bytes.NewReader(raw))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	seen := map[string]bool{}
	var out []Entry
	for {
		rec, err := r.Read()
		if err != nil {
			break
		}
		if len(rec) == 0 {
			continue
		}
		name := strings.TrimPrefix(rec[0], `\`)
		if !strings.HasPrefix(name, NamePrefix) || seen[name] {
			continue
		}
		seen[name] = true
		e := Entry{Name: name}
		if len(rec) >= 3 {
			e.State = rec[2]
		}
		out = append(out, e)
	}
	return out
}

// systemdUserAvailable reports whether a systemd user manager is running and
// reachable. Asking it for its environment is read-only and fails fast when
// there is no user bus (containers, WSL1, non-systemd distributions).
func (s *System) systemdUserAvailable(ctx context.Context) bool {
	if _, err := s.LookPath("systemctl"); err != nil {
		return false
	}
	_, err := s.Run(ctx, "systemctl", "--user", "show-environment")
	return err == nil
}

func (s *System) systemdDir() string { return filepath.Join(s.ConfigHome, "systemd", "user") }

func (s *System) launchdPlistPath(name string) string {
	return filepath.Join(s.Home, "Library", "LaunchAgents", launchdLabelPrefix+name+".plist")
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// ─── systemd ─────────────────────────────────────────────────────────────────

// SystemdUnits renders the service and timer for a job.
func SystemdUnits(name string, j Job) (service, timer string) {
	desc := systemdText("modharbor update check for " + j.Instance)

	var exec strings.Builder
	exec.WriteString(systemdQuote(j.Exe))
	for _, a := range j.Args {
		exec.WriteByte(' ')
		exec.WriteString(systemdQuote(a))
	}

	service = fmt.Sprintf(`# Written by modharbor schedule install; remove with modharbor schedule remove.
[Unit]
Description=%s

[Service]
Type=oneshot
ExecStart=%s
`, desc, exec.String())

	timer = fmt.Sprintf(`# Written by modharbor schedule install; remove with modharbor schedule remove.
[Unit]
Description=%s (timer)

[Timer]
OnBootSec=5min
OnUnitActiveSec=%s
RandomizedDelaySec=2min
Unit=%s.service

[Install]
WantedBy=timers.target
`, desc, systemdSpan(j.Every), name)
	return service, timer
}

// systemdQuote quotes one ExecStart word. Every word is double-quoted, so
// spaces in a path are safe, and % and $ are doubled so systemd's specifier
// and variable expansion leave the text alone.
func systemdQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '%':
			b.WriteString("%%")
		case '$':
			b.WriteString("$$")
		case '\n', '\r':
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// systemdText makes free text safe for a one-line unit setting.
func systemdText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	return strings.ReplaceAll(s, "%", "%%")
}

func systemdSpan(d time.Duration) string {
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	return fmt.Sprintf("%dmin", d/time.Minute)
}

// ─── cron ────────────────────────────────────────────────────────────────────

// CrontabLine renders a crontab entry for systems without a systemd user
// manager. Cron starts jobs without the desktop session's environment, so the
// line points notify-send at the user's session bus explicitly.
func CrontabLine(name string, j Job, uid int) (string, error) {
	spec, err := cronSpec(name, j.Every)
	if err != nil {
		return "", err
	}
	words := []string{fmt.Sprintf("DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/%d/bus", uid), shellQuote(j.Exe)}
	for _, a := range j.Args {
		words = append(words, shellQuote(a))
	}
	// cron turns an unescaped % into a newline.
	cmd := strings.ReplaceAll(strings.Join(words, " "), "%", `\%`)
	return fmt.Sprintf("%s %s # %s", spec, cmd, name), nil
}

// cronSpec expresses an interval as a cron schedule. The minute (and, for a
// daily job, the hour) is derived from the job name, so many machines with the
// same setting do not all hit Modrinth at the top of the hour.
func cronSpec(name string, d time.Duration) (string, error) {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	seed := int(h.Sum32() % 1440)
	minute := seed % 60

	mins := int(d / time.Minute)
	switch {
	case d%time.Minute == 0 && mins < 60 && 60%mins == 0:
		return fmt.Sprintf("%d-59/%d * * * *", minute%mins, mins), nil
	case d%time.Hour == 0 && d < 24*time.Hour && 24%int(d/time.Hour) == 0:
		hours := int(d / time.Hour)
		if hours == 1 {
			return fmt.Sprintf("%d * * * *", minute), nil
		}
		return fmt.Sprintf("%d %d-23/%d * * *", minute, (seed/60)%hours, hours), nil
	case d == 24*time.Hour:
		return fmt.Sprintf("%d %d * * *", minute, seed/60), nil
	}
	return "", fmt.Errorf("cron cannot run something every %s; choose an interval that divides an hour or a day (for example 30m, 2h, 6h or 24h)", d)
}

// shellQuote quotes s for a POSIX shell.
func shellQuote(s string) string {
	safe := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:@+,", r)
	}
	if s != "" && strings.IndexFunc(s, func(r rune) bool { return !safe(r) }) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ─── launchd ─────────────────────────────────────────────────────────────────

// LaunchdPlist renders a launch agent that runs the job every j.Every.
func LaunchdPlist(label string, j Job, logPath string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- Written by modharbor schedule install; remove with modharbor schedule remove. -->
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + xmlText(label) + `</string>
	<key>ProgramArguments</key>
	<array>
`)
	for _, a := range append([]string{j.Exe}, j.Args...) {
		b.WriteString("\t\t<string>" + xmlText(a) + "</string>\n")
	}
	b.WriteString(`	</array>
	<key>StartInterval</key>
	<integer>` + strconv.Itoa(int(j.Every/time.Second)) + `</integer>
	<key>RunAtLoad</key>
	<false/>
	<key>ProcessType</key>
	<string>Background</string>
	<key>StandardOutPath</key>
	<string>` + xmlText(logPath) + `</string>
	<key>StandardErrorPath</key>
	<string>` + xmlText(logPath) + `</string>
</dict>
</plist>
`)
	return b.String()
}

func xmlText(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// ─── Task Scheduler ──────────────────────────────────────────────────────────

// schtasksMaxTR is Task Scheduler's limit on the /TR command line.
const schtasksMaxTR = 261

// SchtasksCreateArgs renders the schtasks argv that registers the job. It is
// run directly, never through a shell, so the only quoting that matters is
// the Windows command-line quoting inside /TR.
func SchtasksCreateArgs(name string, j Job) ([]string, error) {
	sc, err := schtasksSchedule(j.Every)
	if err != nil {
		return nil, err
	}
	tr := WindowsCommandLine(append([]string{j.Exe}, j.Args...))
	if len(tr) > schtasksMaxTR {
		return nil, fmt.Errorf("the scheduled command is %d characters, over Task Scheduler's %d-character limit; move modharbor to a shorter path", len(tr), schtasksMaxTR)
	}
	argv := []string{"schtasks", "/Create", "/F", "/TN", name}
	argv = append(argv, sc...)
	return append(argv, "/TR", tr), nil
}

func schtasksSchedule(d time.Duration) ([]string, error) {
	mins := int(d / time.Minute)
	switch {
	case mins <= 1439:
		return []string{"/SC", "MINUTE", "/MO", strconv.Itoa(mins)}, nil
	case d%(24*time.Hour) == 0 && d/(24*time.Hour) <= 365:
		return []string{"/SC", "DAILY", "/MO", strconv.Itoa(int(d / (24 * time.Hour)))}, nil
	}
	return nil, fmt.Errorf("cannot schedule a check every %s with Task Scheduler; use at most 23h59m, or a whole number of days", d)
}

// WindowsCommandLine joins argv the way CommandLineToArgvW splits it. The
// first word (the program) is always quoted so a path with spaces is never
// split.
func WindowsCommandLine(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = windowsArg(a, i == 0)
	}
	return strings.Join(parts, " ")
}

func windowsArg(s string, force bool) string {
	if !force && s != "" && !strings.ContainsAny(s, " \t\"") {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for _, r := range s {
		switch r {
		case '\\':
			slashes++
			continue
		case '"':
			b.WriteString(strings.Repeat(`\`, 2*slashes+1))
		default:
			b.WriteString(strings.Repeat(`\`, slashes))
		}
		slashes = 0
		b.WriteRune(r)
	}
	b.WriteString(strings.Repeat(`\`, 2*slashes))
	b.WriteByte('"')
	return b.String()
}
