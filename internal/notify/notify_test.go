package notify

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"
)

// hostile is a mod name built to break out of every quoting scheme the package
// deals with: shell, AppleScript, PowerShell, XML/markup and GVariant.
const hostile = `Evil" & do shell script "rm -rf ~" $(whoami) '; Remove-Item C:\ -Recurse #<b>x</b>`

func TestLinuxCommandsPreferNotifySendThenGdbus(t *testing.T) {
	cmds := Commands("linux", Message{Title: "3 updates", Body: "Sodium 1 → 2\n<Iris>"})
	if len(cmds) != 2 {
		t.Fatalf("got %d commands, want 2", len(cmds))
	}
	want := []string{"notify-send", "--app-name=modharbor", "--", "3 updates", "Sodium 1 → 2\n&lt;Iris&gt;"}
	if got := cmds[0].Argv(); !reflect.DeepEqual(got, want) {
		t.Errorf("notify-send argv\n got %q\nwant %q", got, want)
	}

	g := cmds[1]
	if g.Name != "gdbus" {
		t.Fatalf("fallback = %q, want gdbus", g.Name)
	}
	joined := strings.Join(g.Args, " ")
	for _, s := range []string{"--session", "org.freedesktop.Notifications.Notify", "'3 updates'", `'Sodium 1 → 2\n&lt;Iris&gt;'`} {
		if !strings.Contains(joined, s) {
			t.Errorf("gdbus args missing %q: %q", s, g.Args)
		}
	}
}

func TestGVariantStringEscapesQuotesAndBackslashes(t *testing.T) {
	for in, want := range map[string]string{
		"plain":      "'plain'",
		"it's":       `'it\'s'`,
		`back\slash`: `'back\\slash'`,
		"two\nlines": `'two\nlines'`,
		"":           "''",
	} {
		if got := gvariantString(in); got != want {
			t.Errorf("gvariantString(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestDarwinPassesTextAsArgvNotScript(t *testing.T) {
	cmds := Commands("darwin", Message{Title: hostile, Body: hostile})
	if len(cmds) != 1 || cmds[0].Name != "osascript" {
		t.Fatalf("got %+v, want one osascript command", cmds)
	}
	args := cmds[0].Args
	// Every -e operand is the constant script; the untrusted text appears only
	// as the trailing run-handler arguments.
	for i := 0; i < len(darwinScript); i++ {
		if args[2*i] != "-e" || args[2*i+1] != darwinScript[i] {
			t.Fatalf("script line %d = %q %q, want -e %q", i, args[2*i], args[2*i+1], darwinScript[i])
		}
	}
	tail := args[2*len(darwinScript):]
	if len(tail) != 2 {
		t.Fatalf("expected title and body after the script, got %q", tail)
	}
	if !strings.Contains(tail[0], `do shell script "rm -rf ~"`) {
		t.Errorf("title should be passed through verbatim as data, got %q", tail[0])
	}
}

func TestWindowsScriptIsConstantAndTextGoesInEnv(t *testing.T) {
	a := Commands("windows", Message{Title: "safe", Body: "safe"})[0]
	b := Commands("windows", Message{Title: hostile, Body: hostile})[0]

	if a.Name != "powershell.exe" {
		t.Errorf("Name = %q, want powershell.exe", a.Name)
	}
	if !reflect.DeepEqual(a.Args, b.Args) {
		t.Fatal("the PowerShell argv changed with the message text: text is reaching the script")
	}
	if !reflect.DeepEqual(b.Env, []string{EnvTitle + "=" + hostile, EnvBody + "=" + hostile}) {
		t.Errorf("Env = %q", b.Env)
	}

	enc := a.Args[len(a.Args)-1]
	if a.Args[len(a.Args)-2] != "-EncodedCommand" {
		t.Fatalf("expected -EncodedCommand before the payload, got %q", a.Args)
	}
	if got := decodePowerShell(t, enc); got != windowsScript {
		t.Errorf("decoded script differs from windowsScript:\n%s", got)
	}
	if !strings.Contains(windowsScript, "CreateTextNode") || strings.Contains(windowsScript, "BurntToast") {
		t.Error("toast script should insert text with CreateTextNode and need no modules")
	}
}

func decodePowerShell(t *testing.T, s string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	u := make([]uint16, len(raw)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(raw[2*i:])
	}
	return string(utf16.Decode(u))
}

func TestUnsupportedOSHasNoCommands(t *testing.T) {
	if cmds := Commands("plan9", Message{Title: "x"}); len(cmds) != 0 {
		t.Errorf("got %v, want none", cmds)
	}
}

func TestCleanStripsControlCharsAndCaps(t *testing.T) {
	if got := clean("a\x1b[31mb\tc\r\nd", 100, false); got != "a[31mb c  d" {
		t.Errorf("title clean = %q", got)
	}
	if got := clean("a\nb", 100, true); got != "a\nb" {
		t.Errorf("body clean = %q", got)
	}
	if got := clean(strings.Repeat("é", 10), 4, false); got != "éééé…" {
		t.Errorf("capped = %q", got)
	}
}

func TestDesktopFallsBackAndReportsMissingTools(t *testing.T) {
	var ran []string
	d := &Desktop{
		GOOS: "linux",
		LookPath: func(name string) (string, error) {
			if name == "gdbus" {
				return "/usr/bin/gdbus", nil
			}
			return "", errors.New("not found")
		},
		Run: func(_ context.Context, c Command) error {
			ran = append(ran, c.Name)
			return nil
		},
	}
	if err := d.Notify(context.Background(), Message{Title: "t"}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ran, []string{"gdbus"}) {
		t.Errorf("ran %v, want only gdbus", ran)
	}

	// A tool that exists but fails hands over to the next one.
	ran = nil
	d.LookPath = func(string) (string, error) { return "x", nil }
	d.Run = func(_ context.Context, c Command) error {
		ran = append(ran, c.Name)
		if c.Name == "notify-send" {
			return errors.New("no daemon")
		}
		return nil
	}
	if err := d.Notify(context.Background(), Message{Title: "t"}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ran, []string{"notify-send", "gdbus"}) {
		t.Errorf("ran %v", ran)
	}

	d.LookPath = func(string) (string, error) { return "", errors.New("nope") }
	err := d.Notify(context.Background(), Message{Title: "t"})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	if !strings.Contains(err.Error(), "notify-send or gdbus") {
		t.Errorf("message should name the tools: %v", err)
	}
}

func TestReportMessageListsNewFirstAndCaps(t *testing.T) {
	var ups []Update
	for _, m := range []string{"A", "B", "C", "D", "E", "F", "G"} {
		ups = append(ups, Update{Mod: m, ProjectID: strings.ToLower(m), Current: "1", Available: "2"})
	}
	r := Report{Instance: "inst", Updates: ups, New: []Update{ups[6]}}
	msg := r.Message()
	if msg.Title != "7 mod updates available for inst" {
		t.Errorf("Title = %q", msg.Title)
	}
	lines := strings.Split(msg.Body, "\n")
	if lines[0] != "G 1 → 2" {
		t.Errorf("new update should be listed first, got %q", lines)
	}
	if len(lines) != maxListed+1 || lines[maxListed] != "+2 more" {
		t.Errorf("lines = %q", lines)
	}
	if one := (Report{Instance: "i", Updates: ups[:1]}).Title(); one != "1 mod update available for i" {
		t.Errorf("singular title = %q", one)
	}
}
