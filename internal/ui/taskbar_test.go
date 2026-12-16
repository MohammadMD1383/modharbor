package ui

import (
	"bytes"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

var ansiSeq = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")

func plain(s string) string { return ansiSeq.ReplaceAllString(s, "") }

func TestTaskBarRendersStepsAndItem(t *testing.T) {
	var buf bytes.Buffer
	b := newTaskBar(&buf, "planning", true)
	b.Step("", 3, 12, "Sodium")
	b.Stop()
	out := buf.String()
	if !strings.Contains(out, "\r\033[2K") {
		t.Errorf("progress does not redraw in place: %q", out)
	}
	text := plain(out)
	for _, want := range []string{"planning", "3/12", "Sodium", "25%"} {
		if !strings.Contains(text, want) {
			t.Errorf("progress line %q lacks %q", text, want)
		}
	}
	if !strings.HasSuffix(out, "\r\033[2K") {
		t.Errorf("Stop did not clear the line: %q", out)
	}
	if n := ActiveLiveLines(); n != 0 {
		t.Errorf("%d live line(s) after Stop", n)
	}
}

func TestTaskBarRendersDownloadBytesSpeedAndETA(t *testing.T) {
	var buf bytes.Buffer
	b := newTaskBar(&buf, "downloading", true)
	start := time.Unix(0, 0)
	now := start
	b.now = func() time.Time { return now }
	b.StartFile("", 2, 8, "Lithium", 4_000_000)
	now = start.Add(time.Second)
	b.AddBytes(1_000_000)
	b.mu.Lock()
	b.renderLocked(true)
	b.mu.Unlock()
	text := plain(buf.String())
	for _, want := range []string{"downloading", "2/8", "Lithium", "1.0 MB/4.0 MB", "1.0 MB/s", "ETA 3.0s"} {
		if !strings.Contains(text, want) {
			t.Errorf("download line %q lacks %q", text, want)
		}
	}
	b.Stop()
}

func TestTaskBarUnknownSizeShowsBytesOnly(t *testing.T) {
	var buf bytes.Buffer
	b := newTaskBar(&buf, "downloading", true)
	start := time.Unix(0, 0)
	now := start
	b.now = func() time.Time { return now }
	b.StartFile("", 0, 3, "Mod", 0)
	now = start.Add(time.Second)
	b.AddBytes(500_000)
	b.mu.Lock()
	b.renderLocked(true)
	b.mu.Unlock()
	text := plain(buf.String())
	if !strings.Contains(text, "500.0 kB") || strings.Contains(text, "ETA") {
		t.Errorf("unknown size should show bytes but no ETA: %q", text)
	}
	b.Stop()
}

func TestTaskBarDisabledWritesNothing(t *testing.T) {
	var buf bytes.Buffer
	b := newTaskBar(&buf, "planning", false)
	b.Step("", 1, 2, "Sodium")
	b.StartFile("", 1, 2, "Sodium", 10)
	b.AddBytes(5)
	b.Stop()
	if buf.Len() != 0 {
		t.Errorf("disabled bar wrote %q", buf.String())
	}
	var nilBar *TaskBar
	nilBar.Step("", 1, 1, "x")
	nilBar.StartFile("", 0, 1, "x", 1)
	nilBar.AddBytes(1)
	nilBar.Stop()
}

func TestLiveProgressDisabledOffTerminalInCIAndWithoutColour(t *testing.T) {
	restore := SetSpinnerTerminalForTest(func(io.Writer) bool { return true })
	defer restore()
	SetColorEnabled(true)
	defer SetColorEnabled(false)

	t.Setenv("CI", "")
	os.Unsetenv("CI")
	if !LiveProgressAllowed() {
		t.Fatal("live progress not allowed on a colour terminal outside CI")
	}

	t.Setenv("CI", "true")
	if LiveProgressAllowed() {
		t.Error("live progress allowed in CI")
	}
	os.Unsetenv("CI")

	SetColorEnabled(false)
	if LiveProgressAllowed() {
		t.Error("live progress allowed with colour off (--no-color/--quiet)")
	}
	SetColorEnabled(true)

	restore2 := SetSpinnerTerminalForTest(func(io.Writer) bool { return false })
	defer restore2()
	if LiveProgressAllowed() {
		t.Error("live progress allowed when stderr is not a terminal")
	}

	// A bar built through the public constructor on a non-terminal stderr
	// must not count as live.
	b := NewTaskBar("planning")
	b.Step("", 1, 2, "Sodium")
	if n := ActiveLiveLines(); n != 0 {
		t.Errorf("non-terminal bar is live (%d)", n)
	}
	b.Stop()
}
