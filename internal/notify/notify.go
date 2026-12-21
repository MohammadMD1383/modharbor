// Package notify delivers "updates are available" messages outside the
// terminal: desktop notifications through the platform's own tools, and
// webhooks for people who run servers.
//
// Nothing here links a GUI library. Each platform already ships a command that
// can post a notification, so the package only has to build the right argv for
// it. Command construction is pure (see Commands) so it can be tested on any
// OS, and the text of a notification is always passed as data — an argv
// element or an environment variable — never spliced into a script. Mod names
// come from third-party metadata and must not be able to run code.
package notify

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"
)

// AppName is how notifications identify their sender.
const AppName = "modharbor"

// Message is one notification.
type Message struct {
	Title string
	Body  string
}

// Command is a process to run: argv plus any extra environment variables
// (KEY=value), which are added to the inherited environment.
type Command struct {
	Name string
	Args []string
	Env  []string
}

// Argv returns the command line as a slice, for display and tests.
func (c Command) Argv() []string { return append([]string{c.Name}, c.Args...) }

// Length caps. Notification servers truncate long text anyway; capping here
// keeps a pathological mod list from producing a multi-kilobyte argv.
const (
	maxTitle = 120
	maxBody  = 1000
)

// Windows environment variables that carry the text into the toast script.
const (
	EnvTitle = "MODHARBOR_NOTIFY_TITLE"
	EnvBody  = "MODHARBOR_NOTIFY_BODY"
)

// Commands returns the commands that can post msg on goos, in order of
// preference. The caller tries each whose program exists until one succeeds.
// An unsupported OS yields none.
func Commands(goos string, msg Message) []Command {
	title := clean(msg.Title, maxTitle, false)
	body := clean(msg.Body, maxBody, true)

	switch goos {
	case "darwin":
		return []Command{darwinCommand(title, body)}
	case "windows":
		return []Command{windowsCommand(title, body)}
	case "linux", "freebsd", "openbsd", "netbsd", "dragonfly", "solaris", "illumos":
		return []Command{notifySendCommand(title, body), gdbusCommand(title, body)}
	}
	return nil
}

// notifySendCommand posts through libnotify. The "--" stops option parsing so a
// title that starts with a dash is still a title. The body is escaped because
// most notification servers render a small HTML subset in it, and a mod called
// "<b>" should be shown, not interpreted.
func notifySendCommand(title, body string) Command {
	return Command{
		Name: "notify-send",
		Args: []string{"--app-name=" + AppName, "--", title, markupEscape(body)},
	}
}

// gdbusCommand calls the freedesktop notification service directly, for
// systems that have a notification daemon but not libnotify's CLI.
//
// gdbus parses each argument as GVariant text, so the strings are written as
// GVariant string literals. Even an unescaped value could only ever become a
// string here (the method signature fixes the type), but quoting keeps text
// that happens to look like a literal from being reinterpreted.
func gdbusCommand(title, body string) Command {
	return Command{
		Name: "gdbus",
		Args: []string{
			"call", "--session",
			"--dest", "org.freedesktop.Notifications",
			"--object-path", "/org/freedesktop/Notifications",
			"--method", "org.freedesktop.Notifications.Notify",
			gvariantString(AppName), // app_name
			"0",                     // replaces_id
			gvariantString(""),      // app_icon
			gvariantString(title),   // summary
			gvariantString(markupEscape(body)),
			"[]",   // actions
			"{}",   // hints
			"8000", // expire_timeout, ms
		},
	}
}

// darwinScript reads the text from its own argv, so the AppleScript source is a
// constant and no escaping of untrusted text is needed at all.
var darwinScript = []string{
	"on run argv",
	"display notification (item 2 of argv) with title (item 1 of argv)",
	"end run",
}

func darwinCommand(title, body string) Command {
	args := make([]string, 0, 2*len(darwinScript)+2)
	for _, line := range darwinScript {
		args = append(args, "-e", line)
	}
	return Command{Name: "osascript", Args: append(args, title, body)}
}

// windowsScript posts a toast with the WinRT API that ships with Windows
// PowerShell 5.1, so no module such as BurntToast is needed. The text arrives
// in environment variables and is inserted with CreateTextNode, which escapes
// it as XML; the script itself never changes, whatever the mod names are.
//
// The AppUserModelID is PowerShell's own: an unregistered id would make Windows
// drop the toast silently.
const windowsScript = `$ErrorActionPreference = 'Stop'
[void][Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime]
[void][Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime]
$xml = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02)
$text = $xml.GetElementsByTagName('text')
[void]$text.Item(0).AppendChild($xml.CreateTextNode([string]$env:` + EnvTitle + `))
[void]$text.Item(1).AppendChild($xml.CreateTextNode([string]$env:` + EnvBody + `))
$toast = [Windows.UI.Notifications.ToastNotification]::new($xml)
$app = '{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe'
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($app).Show($toast)
`

func windowsCommand(title, body string) Command {
	return Command{
		// powershell.exe, not pwsh: the WinRT type projection the script relies
		// on exists only in Windows PowerShell.
		Name: "powershell.exe",
		Args: []string{
			"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
			"-WindowStyle", "Hidden",
			"-EncodedCommand", EncodePowerShell(windowsScript),
		},
		Env: []string{EnvTitle + "=" + title, EnvBody + "=" + body},
	}
}

// EncodePowerShell encodes a script for -EncodedCommand: base64 of UTF-16LE.
func EncodePowerShell(script string) string {
	u := utf16.Encode([]rune(script))
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, u)
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

// gvariantString renders s as a GVariant text-format string literal.
func gvariantString(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '\'':
			b.WriteString(`\'`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// markupEscape escapes the characters the freedesktop body markup subset
// gives meaning to.
func markupEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// clean drops control characters (keeping newlines in bodies) and caps the
// length on a rune boundary.
func clean(s string, max int, keepNewlines bool) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n >= max {
			b.WriteString("…")
			break
		}
		switch {
		case r == '\n' && keepNewlines:
		case r == '\t' || r == '\n' || r == '\r':
			r = ' '
		case r < 0x20 || r == 0x7f:
			continue
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

// ─── delivery ────────────────────────────────────────────────────────────────

// UnavailableError reports that none of the platform's notification tools is
// installed.
type UnavailableError struct {
	GOOS  string
	Tried []string
}

func (e *UnavailableError) Error() string {
	if len(e.Tried) == 0 {
		return fmt.Sprintf("desktop notifications are not supported on %s", e.GOOS)
	}
	return fmt.Sprintf("desktop notifications need %s, which was not found on PATH", strings.Join(e.Tried, " or "))
}

// ErrUnavailable matches any UnavailableError with errors.Is.
var ErrUnavailable = errors.New("desktop notifications unavailable")

// Is lets errors.Is(err, ErrUnavailable) match.
func (e *UnavailableError) Is(target error) bool { return target == ErrUnavailable }

// Desktop posts desktop notifications. Its process hooks are fields so tests
// can observe the argv without anything appearing on screen.
type Desktop struct {
	GOOS     string
	LookPath func(string) (string, error)
	Run      func(ctx context.Context, c Command) error
}

// NewDesktop returns a Desktop for the running system.
func NewDesktop() *Desktop {
	return &Desktop{GOOS: runtime.GOOS, LookPath: exec.LookPath, Run: RunCommand}
}

// runTimeout bounds one notification attempt. A notification daemon that hangs
// must not stall a scheduled check forever.
const runTimeout = 20 * time.Second

// Notify posts msg with the first available tool, falling back to the next one
// if a tool exists but fails. It returns an UnavailableError when no tool is
// installed at all.
func (d *Desktop) Notify(ctx context.Context, msg Message) error {
	cmds := Commands(d.GOOS, msg)
	var (
		names   []string
		lastErr error
		found   bool
	)
	for _, c := range cmds {
		names = append(names, c.Name)
		if _, err := d.LookPath(c.Name); err != nil {
			continue
		}
		found = true
		if err := d.Run(ctx, c); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	if !found {
		return &UnavailableError{GOOS: d.GOOS, Tried: names}
	}
	return lastErr
}

// Available reports, without posting anything, whether any of the platform's
// notification tools is installed. It returns an UnavailableError when none is.
func (d *Desktop) Available() error {
	cmds := Commands(d.GOOS, Message{})
	names := make([]string, 0, len(cmds))
	for _, c := range cmds {
		if _, err := d.LookPath(c.Name); err == nil {
			return nil
		}
		names = append(names, c.Name)
	}
	return &UnavailableError{GOOS: d.GOOS, Tried: names}
}

// RunCommand runs c with its extra environment and a timeout, folding the
// tool's stderr into the error so a failure says why.
func RunCommand(ctx context.Context, c Command) error {
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Env = append(os.Environ(), c.Env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("%s: %w: %s", c.Name, err, msg)
		}
		return fmt.Errorf("%s: %w", c.Name, err)
	}
	return nil
}
