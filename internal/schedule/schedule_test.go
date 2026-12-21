package schedule

import (
	"context"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fakeSystem is a System whose home is a temp dir and whose commands are
// recorded, never run. No test in this package may reach the real scheduler.
type fakeSystem struct {
	*System
	ran [][]string
	// fail makes commands whose argv starts with the key fail.
	fail map[string]bool
	// out is returned for commands whose joined argv starts with the key.
	out map[string]string
}

func newFake(t *testing.T, goos string, systemd bool) *fakeSystem {
	t.Helper()
	home := t.TempDir()
	f := &fakeSystem{fail: map[string]bool{}, out: map[string]string{}}
	f.System = &System{
		GOOS:       goos,
		Home:       home,
		ConfigHome: filepath.Join(home, ".config"),
		UID:        1000,
		LookPath: func(name string) (string, error) {
			if name == "systemctl" && !systemd {
				return "", errors.New("not found")
			}
			return "/usr/bin/" + name, nil
		},
		Run: func(_ context.Context, argv ...string) ([]byte, error) {
			f.ran = append(f.ran, argv)
			joined := strings.Join(argv, " ")
			for k := range f.fail {
				if strings.HasPrefix(joined, k) {
					return []byte("boom"), errors.New("exit status 1")
				}
			}
			for k, v := range f.out {
				if strings.HasPrefix(joined, k) {
					return []byte(v), nil
				}
			}
			return nil, nil
		},
	}
	return f
}

func job() Job {
	return Job{
		Instance: "26.3-fabric-mod",
		Every:    6 * time.Hour,
		Exe:      "/opt/mod harbor/modharbor",
		Args:     []string{"watch", "--once", "--notify", "26.3-fabric-mod"},
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"26.3-fabric-mod": "26.3-fabric-mod",
		"a--b":            "a-b",
	} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
	// Lossy conversions get a hash so different ids never share a job.
	a, b := Slug("My Pack"), Slug("my-pack")
	if a == b || !strings.HasPrefix(a, "my-pack-") {
		t.Errorf("Slug(My Pack) = %q, Slug(my-pack) = %q", a, b)
	}
	for _, s := range []string{"../../etc/passwd", "a/b\\c", "", "日本語"} {
		got := Slug(s)
		if strings.ContainsAny(got, `/\ `) || got == "" || strings.HasPrefix(got, ".") {
			t.Errorf("Slug(%q) = %q is not a safe file name", s, got)
		}
	}
}

func TestValidate(t *testing.T) {
	j := job()
	j.Every = 5 * time.Minute
	if j.Validate() == nil {
		t.Error("5m accepted")
	}
	j.Every = 90*time.Minute + time.Second
	if j.Validate() == nil {
		t.Error("non-whole-minute interval accepted")
	}
}

func TestSystemdUnits(t *testing.T) {
	j := job()
	j.Instance = "100% $HOME"
	j.Args = append(j.Args, `quo"te\`)
	service, timer := SystemdUnits("modharbor-check-x", j)

	wantExec := `ExecStart="/opt/mod harbor/modharbor" "watch" "--once" "--notify" "26.3-fabric-mod" "quo\"te\\"`
	if !strings.Contains(service, wantExec+"\n") {
		t.Errorf("service ExecStart wrong:\n%s\nwant line %s", service, wantExec)
	}
	if !strings.Contains(service, "Type=oneshot") {
		t.Error("service should be oneshot")
	}
	if !strings.Contains(service, "Description=modharbor update check for 100%% $HOME") {
		t.Errorf("description must escape %% specifiers:\n%s", service)
	}
	for _, want := range []string{"OnUnitActiveSec=6h\n", "Unit=modharbor-check-x.service\n", "WantedBy=timers.target\n", "OnBootSec=5min\n"} {
		if !strings.Contains(timer, want) {
			t.Errorf("timer missing %q:\n%s", want, timer)
		}
	}
	if got := systemdSpan(90 * time.Minute); got != "90min" {
		t.Errorf("systemdSpan(90m) = %q", got)
	}
	if got := systemdQuote("50%$x"); got != `"50%%$$x"` {
		t.Errorf("systemdQuote = %s", got)
	}
}

func TestInstallSystemdWritesUnitsAndEnablesTimer(t *testing.T) {
	f := newFake(t, "linux", true)
	ctx := context.Background()
	p, err := f.Install(ctx, job())
	if err != nil {
		t.Fatal(err)
	}
	if p.Backend != "systemd" || p.Name != "modharbor-check-26.3-fabric-mod" {
		t.Fatalf("plan = %+v", p)
	}
	// Planning probes systemd but runs nothing that changes anything.
	if !reflect.DeepEqual(f.ran, [][]string{{"systemctl", "--user", "show-environment"}}) {
		t.Errorf("planning ran %v", f.ran)
	}
	unitDir := filepath.Join(f.ConfigHome, "systemd", "user")
	if _, err := os.Stat(unitDir); !os.IsNotExist(err) {
		t.Fatal("planning wrote files")
	}

	f.ran = nil
	if err := f.Apply(ctx, p); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".service", ".timer"} {
		if _, err := os.Stat(filepath.Join(unitDir, p.Name+ext)); err != nil {
			t.Errorf("%s not written: %v", ext, err)
		}
	}
	want := [][]string{
		{"systemctl", "--user", "daemon-reload"},
		{"systemctl", "--user", "enable", "--now", p.Name + ".timer"},
	}
	if !reflect.DeepEqual(f.ran, want) {
		t.Errorf("ran %v, want %v", f.ran, want)
	}

	// Status finds it and reads the interval back.
	f.out["systemctl --user is-active"] = "active\n"
	backend, entries, err := f.Status(ctx)
	if err != nil || backend != "systemd" || len(entries) != 1 {
		t.Fatalf("Status = %s %v %v", backend, entries, err)
	}
	if e := entries[0]; e.Name != p.Name || e.Every != "6h" || e.State != "active" {
		t.Errorf("entry = %+v", e)
	}

	// Remove disables, deletes both files, reloads.
	rp, err := f.Remove(ctx, "26.3-fabric-mod")
	if err != nil {
		t.Fatal(err)
	}
	f.ran = nil
	if err := f.Apply(ctx, rp); err != nil {
		t.Fatal(err)
	}
	if matches, _ := filepath.Glob(filepath.Join(unitDir, "*")); len(matches) != 0 {
		t.Errorf("files left behind: %v", matches)
	}
	if f.ran[0][2] != "disable" {
		t.Errorf("remove ran %v", f.ran)
	}
	if _, err := f.Remove(ctx, "26.3-fabric-mod"); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("second remove err = %v, want ErrNotInstalled", err)
	}
}

func TestInstallWithoutSystemdPrintsCrontabLine(t *testing.T) {
	f := newFake(t, "linux", true)
	f.fail["systemctl --user show-environment"] = true
	p, err := f.Install(context.Background(), job())
	if err != nil {
		t.Fatal(err)
	}
	if p.Backend != "cron" || len(p.Notes()) != 1 {
		t.Fatalf("plan = %+v", p)
	}
	line := p.Notes()[0]
	for _, want := range []string{
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
		"'/opt/mod harbor/modharbor' watch --once --notify 26.3-fabric-mod",
		"# modharbor-check-26.3-fabric-mod",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("crontab line %q missing %q", line, want)
		}
	}
	if fields := strings.Fields(line); !strings.HasSuffix(fields[1], "/6") {
		t.Errorf("6h schedule should set the hour field: %q", line)
	}
	if err := f.Apply(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if matches, _ := filepath.Glob(filepath.Join(f.Home, "*")); len(matches) != 0 {
		t.Errorf("cron fallback wrote files: %v", matches)
	}
}

func TestCronSpec(t *testing.T) {
	for d, fields := range map[time.Duration]int{
		15 * time.Minute: 5, 30 * time.Minute: 5, time.Hour: 5,
		2 * time.Hour: 5, 6 * time.Hour: 5, 24 * time.Hour: 5,
	} {
		spec, err := cronSpec("n", d)
		if err != nil || len(strings.Fields(spec)) != fields {
			t.Errorf("cronSpec(%s) = %q, %v", d, spec, err)
		}
	}
	if s, _ := cronSpec("n", 30*time.Minute); !strings.HasSuffix(s, "/30 * * * *") {
		t.Errorf("30m spec = %q", s)
	}
	if s, _ := cronSpec("n", 6*time.Hour); !strings.Contains(s, "-23/6 * * *") {
		t.Errorf("6h spec = %q", s)
	}
	for _, d := range []time.Duration{45 * time.Minute, 5 * time.Hour, 48 * time.Hour} {
		if _, err := cronSpec("n", d); err == nil {
			t.Errorf("cronSpec(%s) should be rejected", d)
		}
	}
	if got := shellQuote("it's"); got != `'it'\''s'` {
		t.Errorf("shellQuote = %s", got)
	}
	line, _ := CrontabLine("n", Job{Every: time.Hour, Exe: "/x", Args: []string{"50%"}}, 1)
	if !strings.Contains(line, `50\%`) {
		t.Errorf("%% must be escaped for cron: %s", line)
	}
}

func TestLaunchdPlistIsValidXMLAndEscapes(t *testing.T) {
	j := job()
	j.Args = append(j.Args, "<a&b>")
	s := LaunchdPlist("io.github.mohammadmd1383.modharbor-check-x", j, "/Users/me/Library/Logs/x.log")
	dec := xml.NewDecoder(strings.NewReader(s))
	dec.Strict = true
	var strs []string
	inString := false
	for {
		tok, err := dec.Token()
		if err != nil {
			if err.Error() != "EOF" {
				t.Fatalf("invalid XML: %v\n%s", err, s)
			}
			break
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			inString = tok.Name.Local == "string"
		case xml.CharData:
			if inString {
				strs = append(strs, string(tok))
			}
		case xml.EndElement:
			inString = false
		}
	}
	wantArgs := []string{"/opt/mod harbor/modharbor", "watch", "--once", "--notify", "26.3-fabric-mod", "<a&b>"}
	if !reflect.DeepEqual(strs[1:1+len(wantArgs)], wantArgs) {
		t.Errorf("ProgramArguments = %q", strs)
	}
	if !strings.Contains(s, "<key>StartInterval</key>\n\t<integer>21600</integer>") {
		t.Errorf("StartInterval missing:\n%s", s)
	}
}

func TestInstallLaunchd(t *testing.T) {
	f := newFake(t, "darwin", false)
	ctx := context.Background()
	p, err := f.Install(ctx, job())
	if err != nil {
		t.Fatal(err)
	}
	if len(f.ran) != 0 {
		t.Errorf("planning ran %v", f.ran)
	}
	plist := filepath.Join(f.Home, "Library", "LaunchAgents", "io.github.mohammadmd1383.modharbor-check-26.3-fabric-mod.plist")
	// bootstrap fails (e.g. an old macOS); the load fallback takes over.
	f.fail["launchctl bootstrap"] = true
	f.fail["launchctl bootout"] = true
	if err := f.Apply(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(plist); err != nil {
		t.Fatalf("plist not written: %v", err)
	}
	want := [][]string{
		{"launchctl", "bootout", "gui/1000/io.github.mohammadmd1383.modharbor-check-26.3-fabric-mod"},
		{"launchctl", "bootstrap", "gui/1000", plist},
		{"launchctl", "load", "-w", plist},
	}
	if !reflect.DeepEqual(f.ran, want) {
		t.Errorf("ran %v\nwant %v", f.ran, want)
	}

	_, entries, _ := f.Status(ctx)
	if len(entries) != 1 || entries[0].Every != "6h0m0s" {
		t.Errorf("status = %+v", entries)
	}

	rp, err := f.Remove(ctx, "26.3-fabric-mod")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Apply(ctx, rp); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(plist); !os.IsNotExist(err) {
		t.Error("plist not removed")
	}
}

func TestSchtasksCreateArgs(t *testing.T) {
	j := job()
	j.Exe = `C:\Program Files\modharbor\modharbor.exe`
	j.Args = []string{"watch", "--once", "--notify", `My "Pack"`}
	argv, err := SchtasksCreateArgs("modharbor-check-my-pack", j)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"schtasks", "/Create", "/F", "/TN", "modharbor-check-my-pack",
		"/SC", "MINUTE", "/MO", "360",
		"/TR", `"C:\Program Files\modharbor\modharbor.exe" watch --once --notify "My \"Pack\""`,
	}
	if !reflect.DeepEqual(argv, want) {
		t.Errorf("argv\n got %q\nwant %q", argv, want)
	}

	j.Every = 48 * time.Hour
	argv, _ = SchtasksCreateArgs("n", j)
	if strings.Join(argv[5:9], " ") != "/SC DAILY /MO 2" {
		t.Errorf("48h = %q", argv)
	}
	j.Every = 25 * time.Hour
	if _, err := SchtasksCreateArgs("n", j); err == nil {
		t.Error("25h should be rejected on Windows")
	}
	j.Every = time.Hour
	j.Exe = `C:\` + strings.Repeat("x", 300) + `.exe`
	if _, err := SchtasksCreateArgs("n", j); err == nil {
		t.Error("an over-long /TR should be rejected")
	}
}

func TestWindowsArgQuoting(t *testing.T) {
	for in, want := range map[string]string{
		"plain":     "plain",
		"":          `""`,
		"a b":       `"a b"`,
		`a"b`:       `"a\"b"`,
		`C:\dir\ x`: `"C:\dir\ x"`,
		`trail\ x\`: `"trail\ x\\"`,
	} {
		if got := windowsArg(in, false); got != want {
			t.Errorf("windowsArg(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestInstallAndStatusOnWindows(t *testing.T) {
	f := newFake(t, "windows", false)
	ctx := context.Background()
	p, err := f.Install(ctx, job())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Apply(ctx, p); err != nil {
		t.Fatal(err)
	}
	if len(f.ran) != 1 || f.ran[0][1] != "/Create" {
		t.Errorf("ran %v", f.ran)
	}

	f.out["schtasks /Query"] = `"\Microsoft\Other","N/A","Ready"
"\modharbor-check-26.3-fabric-mod","12/22/2026 6:00:00 AM","Ready"
"\modharbor-check-26.3-fabric-mod","N/A","Ready"
`
	_, entries, err := f.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name != "modharbor-check-26.3-fabric-mod" || entries[0].State != "Ready" {
		t.Errorf("entries = %+v", entries)
	}

	rp, _ := f.Remove(ctx, "26.3-fabric-mod")
	if want := []string{"schtasks", "/Delete", "/F", "/TN", "modharbor-check-26.3-fabric-mod"}; !reflect.DeepEqual(rp.Steps[0].Argv, want) {
		t.Errorf("remove argv = %q", rp.Steps[0].Argv)
	}
}
