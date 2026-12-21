package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MohammadMD1383/modharbor/internal/app"
	"github.com/MohammadMD1383/modharbor/internal/config"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/notify"
	"github.com/MohammadMD1383/modharbor/internal/schedule"
	"github.com/MohammadMD1383/modharbor/internal/store"
)

// fakeDesktop records notifications instead of showing them.
type fakeDesktop struct {
	mu          sync.Mutex
	msgs        []notify.Message
	fail        error
	unavailable bool
}

func (f *fakeDesktop) Available() error {
	if f.unavailable {
		return &notify.UnavailableError{GOOS: "linux", Tried: []string{"notify-send", "gdbus"}}
	}
	return nil
}

func (f *fakeDesktop) Notify(_ context.Context, m notify.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.msgs = append(f.msgs, m)
	return nil
}

func (f *fakeDesktop) sent() []notify.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]notify.Message(nil), f.msgs...)
}

// useFakeDesktop makes every --notify in the test talk to a recorder, so no
// test can put a real notification on the developer's screen.
func useFakeDesktop(t *testing.T) *fakeDesktop {
	t.Helper()
	f := &fakeDesktop{}
	orig := newDesktopNotifier
	newDesktopNotifier = func() desktopNotifier { return f }
	t.Cleanup(func() { newDesktopNotifier = orig })
	return f
}

// freshProcess rebuilds the App from disk, the way a separate scheduled run
// would see it: nothing carried over in memory, only what was persisted.
func freshProcess(t *testing.T) (*app.App, *instance.Info) {
	t.Helper()
	cfg, paths, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, paths)
	inst, err := a.ResolveInstance(watchFixtureID)
	if err != nil {
		t.Fatal(err)
	}
	return a, inst
}

func TestWatchOnceNotifiesOnlyWhenSomethingNewAppears(t *testing.T) {
	env := newWatchEnv(t, watchFixtureBase)
	out := captureUI(t)
	desk := &fakeDesktop{}
	sinks := &watchSinks{desktop: desk}
	ctx := context.Background()

	// First run ever: the pending update is news.
	if err := watchOnce(ctx, env.app, env.inst, sinks); err != nil {
		t.Fatal(err)
	}
	msgs := desk.sent()
	if len(msgs) != 1 {
		t.Fatalf("first run sent %d notifications, want 1", len(msgs))
	}
	if msgs[0].Title != "1 mod update available for "+watchFixtureID || !strings.Contains(msgs[0].Body, watchFixtureBase) {
		t.Errorf("notification = %+v", msgs[0])
	}
	if !strings.Contains(out.String(), "first check") {
		t.Errorf("first run should say so:\n%s", out.String())
	}

	// A second, separate run with nothing new upstream stays quiet.
	a2, inst2 := freshProcess(t)
	if err := watchOnce(ctx, a2, inst2, sinks); err != nil {
		t.Fatal(err)
	}
	if n := len(desk.sent()); n != 1 {
		t.Errorf("unchanged run notified again (%d total)", n)
	}
	if !strings.Contains(out.String(), "no change since the last check") {
		t.Errorf("unchanged run output:\n%s", out.String())
	}

	// A release drops; the next run reports exactly that.
	env.stub.publish(watchFixtureNext)
	a3, inst3 := freshProcess(t)
	if err := watchOnce(ctx, a3, inst3, sinks); err != nil {
		t.Fatal(err)
	}
	msgs = desk.sent()
	if len(msgs) != 2 || !strings.Contains(msgs[1].Body, watchFixtureNext) {
		t.Fatalf("after a release, notifications = %+v", msgs)
	}
	if !strings.Contains(out.String(), "changed since the last check") {
		t.Errorf("changed run output:\n%s", out.String())
	}
}

func TestWatchOnceRetriesAFailedDeliveryNextRun(t *testing.T) {
	env := newWatchEnv(t, watchFixtureBase)
	captureUI(t)
	desk := &fakeDesktop{fail: errors.New("daemon crashed")}
	sinks := &watchSinks{desktop: desk}
	ctx := context.Background()

	if err := watchOnce(ctx, env.app, env.inst, sinks); err != nil {
		t.Fatal(err)
	}
	st, _ := env.app.State()
	if _, ok := st.Watch(env.inst.Path); ok {
		t.Fatal("a check whose notification failed was remembered; the next run would never retry it")
	}

	desk.fail = nil
	a2, inst2 := freshProcess(t)
	if err := watchOnce(ctx, a2, inst2, sinks); err != nil {
		t.Fatal(err)
	}
	if n := len(desk.sent()); n != 1 {
		t.Errorf("retry sent %d notifications, want 1", n)
	}
	st2, _ := a2.State()
	if rec, ok := st2.Watch(inst2.Path); !ok || len(rec.Updates) != 1 || rec.InstanceID != watchFixtureID {
		t.Errorf("record after successful delivery = %+v, %v", rec, ok)
	}
}

func TestWatchOncePostsWebhook(t *testing.T) {
	env := newWatchEnv(t, watchFixtureBase)
	captureUI(t)

	var (
		mu     sync.Mutex
		bodies [][]byte
	)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, b)
		mu.Unlock()
	}))
	defer hook.Close()

	sinks, err := newWatchSinks(env.app, false, hook.URL+"/h", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := watchOnce(context.Background(), env.app, env.inst, sinks); err != nil {
		t.Fatal(err)
	}
	if err := watchOnce(context.Background(), env.app, env.inst, sinks); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("webhook called %d times, want 1 (the second run had nothing new)", len(bodies))
	}
	var p struct {
		Instance string          `json:"instance"`
		Updates  []notify.Update `json:"updates"`
	}
	if err := json.Unmarshal(bodies[0], &p); err != nil {
		t.Fatal(err)
	}
	if p.Instance != watchFixtureID || len(p.Updates) != 1 || p.Updates[0].Available != watchFixtureBase {
		t.Errorf("payload = %s", bodies[0])
	}
}

func TestWatchLoopNotifiesOnChangeNotEveryCycle(t *testing.T) {
	env := newWatchEnv(t, watchFixtureBase)
	out := captureUI(t)
	desk := &fakeDesktop{}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runWatchLoop(ctx, env.app, env.inst, 5*time.Millisecond, &watchSinks{desktop: desk})
	}()

	waitFor(t, "the baseline notification", func() bool { return len(desk.sent()) == 1 })
	before := env.stub.cycleCount()
	waitFor(t, "more cycles", func() bool { return env.stub.cycleCount() >= before+3 })
	if n := len(desk.sent()); n != 1 {
		t.Fatalf("unchanged cycles sent notifications: %d", n)
	}

	env.stub.publish(watchFixtureNext)
	waitFor(t, "the change notification", func() bool { return len(desk.sent()) == 2 })
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(desk.sent()[1].Body, watchFixtureNext) {
		t.Errorf("second notification = %+v", desk.sent()[1])
	}
	_ = out
}

func TestWatchCompareFlagsOnlyUnseenUpdates(t *testing.T) {
	env := newWatchEnv(t, watchFixtureBase)
	captureUI(t)
	res, err := watchCycle(context.Background(), env.app, env.inst)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()

	r, changed := watchCompare(env.inst, res, store.WatchRecord{}, false, now)
	if !changed || len(r.New) != 1 {
		t.Errorf("first compare: changed=%v new=%v", changed, r.New)
	}

	if err := saveWatchRecord(env.app, env.inst, res, store.WatchRecord{}, true, now); err != nil {
		t.Fatal(err)
	}
	prev, had := loadWatchRecord(env.app, env.inst)
	r, changed = watchCompare(env.inst, res, prev, had, now)
	if changed || len(r.New) != 0 || len(r.Updates) != 1 {
		t.Errorf("same result again: changed=%v new=%v updates=%v", changed, r.New, r.Updates)
	}

	// The set shrinking (an update was installed) is a change with nothing new
	// in it, which must not notify.
	prev.Signature = "something else"
	prev.Updates = append(prev.Updates, "other\t1\tother.jar")
	r, changed = watchCompare(env.inst, res, prev, true, now)
	if !changed || len(r.New) != 0 {
		t.Errorf("shrunk set: changed=%v new=%v", changed, r.New)
	}
}

func TestWatchFlagValidation(t *testing.T) {
	isolateUserEnv(t)
	useFakeDesktop(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"watch", "--once", "--every", "2h"}, "--every has no effect with --once"},
		{[]string{"watch", "--webhook-format", "ntfy"}, "--webhook-format needs --webhook"},
		{[]string{"watch", "--webhook", "ftp://example.org/x"}, "http"},
		{[]string{"watch", "--webhook", "https://example.org/x", "--webhook-format", "slack"}, "unknown webhook format"},
	} {
		_, err := captureCLI(t, tc.args...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: err = %v, want it to mention %q", tc.args, err, tc.want)
		}
	}
}

func TestWatchOnceJSONThroughCLI(t *testing.T) {
	newWatchEnv(t, watchFixtureBase)
	desk := useFakeDesktop(t)

	var lines []map[string]any
	for i := 0; i < 2; i++ {
		out, err := captureCLI(t, "watch", watchFixtureID, "--once", "--notify", "--json")
		if err != nil {
			t.Fatalf("run %d: %v\n%s", i, err, out)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &m); err != nil {
			t.Fatalf("run %d output is not one JSON line: %v\n%s", i, err, out)
		}
		lines = append(lines, m)
	}
	if lines[0]["changed"] != true || lines[1]["changed"] != false {
		t.Errorf("changed flags = %v, %v; want true then false", lines[0]["changed"], lines[1]["changed"])
	}
	if n := len(desk.sent()); n != 1 {
		t.Errorf("sent %d notifications over two runs, want 1", n)
	}
}

func TestWatchNotifyWithoutToolWarnsOnceAndKeepsGoing(t *testing.T) {
	newWatchEnv(t, watchFixtureBase)
	desk := useFakeDesktop(t)
	desk.unavailable = true

	code, stdout, stderr := executeCLI(t, "watch", watchFixtureID, "--once", "--notify")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
	}
	if n := strings.Count(stderr, "notify-send or gdbus"); n != 1 {
		t.Errorf("warning printed %d times, want once:\n%s", n, stderr)
	}
	if !strings.Contains(stdout, "first check") {
		t.Errorf("the check itself should still run:\n%s", stdout)
	}
}

// ─── schedule ────────────────────────────────────────────────────────────────

// fakeScheduler swaps in a System rooted in temp dirs whose commands are only
// recorded, so these tests never reach systemctl or the real home directory.
type fakeScheduler struct {
	sys *schedule.System
	mu  sync.Mutex
	ran [][]string
}

func useFakeScheduler(t *testing.T, goos string) *fakeScheduler {
	t.Helper()
	if runtime.GOOS == "windows" && goos != "windows" {
		// The fake executable is a Unix path, which filepath.Abs on a
		// Windows host turns into a drive path.
		t.Skip("simulates a Unix scheduler with Unix paths")
	}
	home := t.TempDir()
	f := &fakeScheduler{}
	f.sys = &schedule.System{
		GOOS:       goos,
		Home:       home,
		ConfigHome: filepath.Join(home, ".config"),
		UID:        1000,
		LookPath:   func(name string) (string, error) { return "/usr/bin/" + name, nil },
		Run: func(_ context.Context, argv ...string) ([]byte, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.ran = append(f.ran, argv)
			return []byte("active\n"), nil
		},
	}
	origSys, origExe := newScheduleSystem, scheduleExecutable
	newScheduleSystem = func() (*schedule.System, error) { return f.sys, nil }
	scheduleExecutable = func() (string, error) { return "/opt/modharbor/bin/modharbor", nil }
	t.Cleanup(func() { newScheduleSystem, scheduleExecutable = origSys, origExe })
	return f
}

func (f *fakeScheduler) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, a := range f.ran {
		out = append(out, strings.Join(a, " "))
	}
	return out
}

func TestScheduleInstallStatusRemoveSystemd(t *testing.T) {
	newWatchEnv(t, watchFixtureBase)
	f := useFakeScheduler(t, "linux")
	unitDir := filepath.Join(f.sys.ConfigHome, "systemd", "user")
	name := "modharbor-check-" + watchFixtureID

	// Dry run: prints the unit, writes and enables nothing.
	out, err := captureCLI(t, "schedule", "install", watchFixtureID, "--every", "2h", "--dry-run")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"would write", "OnUnitActiveSec=2h", `"/opt/modharbor/bin/modharbor" "watch" "--once"`, "would run: systemctl --user enable --now " + name + ".timer"} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run output missing %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(unitDir); !os.IsNotExist(err) {
		t.Fatal("--dry-run wrote unit files")
	}
	if got := f.commands(); !reflect.DeepEqual(got, []string{"systemctl --user show-environment"}) {
		t.Errorf("--dry-run ran %v", got)
	}

	// The real thing, still inside temp dirs with a recording runner.
	if out, err := captureCLI(t, "schedule", "install", watchFixtureID, "--every", "2h"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	service, err := os.ReadFile(filepath.Join(unitDir, name+".service"))
	if err != nil {
		t.Fatal(err)
	}
	wantExec := `ExecStart="/opt/modharbor/bin/modharbor" "watch" "--once" "--no-color" "--notify" "` + watchFixtureID + `"`
	if !strings.Contains(string(service), wantExec) {
		t.Errorf("service:\n%s\nwant %s", service, wantExec)
	}
	cmds := f.commands()
	if cmds[len(cmds)-1] != "systemctl --user enable --now "+name+".timer" {
		t.Errorf("commands = %v", cmds)
	}

	out, err = captureCLI(t, "schedule", "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Backend   string           `json:"backend"`
		Schedules []schedule.Entry `json:"schedules"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if st.Backend != "systemd" || len(st.Schedules) != 1 || st.Schedules[0].Every != "2h" {
		t.Errorf("status = %+v", st)
	}

	if out, err := captureCLI(t, "schedule", "remove", watchFixtureID); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if left, _ := filepath.Glob(filepath.Join(unitDir, "*")); len(left) != 0 {
		t.Errorf("remove left %v", left)
	}
}

func TestScheduleInstallWindowsDryRunJSON(t *testing.T) {
	newWatchEnv(t, watchFixtureBase)
	f := useFakeScheduler(t, "windows")

	out, err := captureCLI(t, "schedule", "install", watchFixtureID, "--dry-run", "--json", "--notify=false")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var p schedulePlanJSON
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if p.Backend != "schtasks" || !p.DryRun || len(p.Steps) != 1 {
		t.Fatalf("plan = %+v", p)
	}
	argv := strings.Join(p.Steps[0].Argv, " ")
	if !strings.Contains(argv, "/SC MINUTE /MO 360") || strings.Contains(argv, "--notify") {
		t.Errorf("argv = %s", argv)
	}
	if len(f.commands()) != 0 {
		t.Errorf("dry run ran %v", f.commands())
	}
}

func TestScheduleRejectsShortInterval(t *testing.T) {
	newWatchEnv(t, watchFixtureBase)
	useFakeScheduler(t, "linux")
	_, err := captureCLI(t, "schedule", "install", watchFixtureID, "--every", "5m")
	if err == nil || !strings.Contains(err.Error(), "minimum") {
		t.Errorf("err = %v", err)
	}
}
