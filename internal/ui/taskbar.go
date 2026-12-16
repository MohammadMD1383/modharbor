package ui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// TaskBar is the shared live progress line for long operations: a phase
// label, a determinate bar with done/total, the current item (a mod title),
// and, while a file is downloading, its bytes, speed and ETA.
//
// It draws one line on stderr and redraws it in place. It disables itself
// when stderr is not a terminal, when colour is off (--no-color, --quiet,
// NO_COLOR), and in CI, so redirected output stays clean. Every method is
// safe on a nil *TaskBar and safe for concurrent use.
//
// Callers must Stop it before printing results or asking a question: a live
// line that keeps redrawing erases whatever is printed after it, which is
// how the old "planning" spinner hid the migrate confirmation.
type TaskBar struct {
	mu       sync.Mutex
	w        io.Writer
	enabled  bool
	phase    string
	done     int
	total    int
	item     string
	file     bool
	bytes    int64
	size     int64
	fileFrom time.Time
	last     time.Time
	drawn    bool
	stopped  bool
	now      func() time.Time
}

// LiveProgressAllowed reports whether live progress may be drawn: stderr is
// a terminal, colour is enabled, and the process is not running in CI.
func LiveProgressAllowed() bool {
	if os.Getenv("CI") != "" {
		return false
	}
	return ColorEnabled() && spinnerTerminal(os.Stderr)
}

// NewTaskBar starts a live progress line labelled phase.
func NewTaskBar(phase string) *TaskBar {
	return newTaskBar(os.Stderr, phase, LiveProgressAllowed())
}

// newTaskBar builds a bar over an explicit writer, for tests.
func newTaskBar(w io.Writer, phase string, enabled bool) *TaskBar {
	b := &TaskBar{w: w, phase: phase, enabled: enabled, now: time.Now}
	if enabled {
		activeTaskBars.Add(1)
	}
	b.mu.Lock()
	b.renderLocked(true)
	b.mu.Unlock()
	return b
}

// Step reports done of total items finished, and the item now in progress.
// phase replaces the phase label in the same redraw.
func (b *TaskBar) Step(phase string, done, total int, item string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if phase != "" {
		b.phase = phase
	}
	b.done, b.total, b.item = done, total, item
	b.file = false
	b.renderLocked(true)
}

// StartFile begins tracking a download of the named item. size is the
// expected byte count, or 0 when it is unknown.
func (b *TaskBar) StartFile(phase string, done, total int, item string, size int64) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if phase != "" {
		b.phase = phase
	}
	b.done, b.total, b.item = done, total, item
	b.file = true
	b.bytes, b.size = 0, size
	b.fileFrom = b.now()
	b.renderLocked(true)
}

// AddBytes records n more bytes of the current download.
func (b *TaskBar) AddBytes(n int64) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.file {
		return
	}
	b.bytes += n
	b.renderLocked(false)
}

// Stop erases the live line. It is idempotent.
func (b *TaskBar) Stop() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopped {
		return
	}
	b.stopped = true
	if b.enabled {
		activeTaskBars.Add(-1)
	}
	if b.enabled && b.drawn {
		_, _ = fmt.Fprint(b.w, "\r\033[2K")
		b.drawn = false
	}
}

// renderLocked redraws the line. Byte updates are throttled to ~20 per
// second; step changes always draw.
func (b *TaskBar) renderLocked(force bool) {
	if !b.enabled || b.stopped {
		return
	}
	now := b.now()
	if !force && now.Sub(b.last) < 50*time.Millisecond {
		return
	}
	b.last = now

	frac := 0.0
	if b.total > 0 {
		frac = float64(b.done) / float64(b.total)
	}
	if b.file && b.size > 0 {
		// Within a step, let the current file's bytes fill its share.
		part := float64(b.bytes) / float64(b.size)
		if part > 1 {
			part = 1
		}
		if b.total > 0 {
			frac += part / float64(b.total)
		} else {
			frac = part
		}
	}
	if frac > 1 {
		frac = 1
	}
	if frac < 0 {
		frac = 0
	}

	const width = 20
	filled := int(frac*float64(width) + 0.5)
	bar := strings.Repeat(barFull, filled) + strings.Repeat(barEmpty, width-filled)

	var sb strings.Builder
	sb.WriteString(paint(Palette.Brand, fmt.Sprintf("%-12s", Truncate(b.phase, 12))))
	sb.WriteString(" ")
	sb.WriteString(paint(Palette.OK, bar))
	sb.WriteString(paint(Palette.Muted, fmt.Sprintf(" %3.0f%%", frac*100)))
	if b.total > 0 {
		sb.WriteString(paint(Palette.Muted, fmt.Sprintf(" %d/%d", b.done, b.total)))
	}
	if b.item != "" {
		sb.WriteString("  ")
		sb.WriteString(Truncate(b.item, 28))
	}
	if b.file {
		sb.WriteString(paint(Palette.Faint, b.transferTextLocked(now)))
	}
	line := sb.String()
	if cols := Width(); cols > 1 {
		line = Truncate(line, cols-1)
	}
	_, _ = fmt.Fprintf(b.w, "\r\033[2K%s", line)
	b.drawn = true
}

// transferTextLocked formats "  1.2 MB/4.0 MB  2.1 MB/s  ETA 3.0s".
func (b *TaskBar) transferTextLocked(now time.Time) string {
	var parts []string
	if b.size > 0 {
		parts = append(parts, HumanBytes(b.bytes)+"/"+HumanBytes(b.size))
	} else if b.bytes > 0 {
		parts = append(parts, HumanBytes(b.bytes))
	}
	if el := now.Sub(b.fileFrom).Seconds(); el > 0.15 && b.bytes > 0 {
		rate := float64(b.bytes) / el
		parts = append(parts, HumanRate(rate))
		if b.size > b.bytes && rate > 0 {
			parts = append(parts, "ETA "+HumanDuration(float64(b.size-b.bytes)/rate))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "  " + strings.Join(parts, "  ")
}
