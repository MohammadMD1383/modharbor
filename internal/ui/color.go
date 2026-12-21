package ui

import (
	"os"
	"strings"
	"sync/atomic"
)

// ANSI control sequences.
const (
	Reset     = "\x1b[0m"
	BoldSeq   = "\x1b[1m"
	DimSeq    = "\x1b[2m"
	ItalicSeq = "\x1b[3m"
	UnderSeq  = "\x1b[4m"
)

// Bold renders s in bold.
func Bold(s string) string { return wrapSeq(BoldSeq, s) }

// Dim renders s dimmed.
func Dim(s string) string { return wrapSeq(DimSeq, s) }

// Italic renders s in italics.
func Italic(s string) string { return wrapSeq(ItalicSeq, s) }

// Underline renders s underlined.
func Underline(s string) string { return wrapSeq(UnderSeq, s) }

func wrapSeq(seq, s string) string {
	if !ColorEnabled() {
		return s
	}
	return seq + s + Reset
}

// colorEnabled is the resolved flag; nil means "auto-detect on first use".
// It is an atomic pointer because Spinner/Progress read it from background
// goroutines while tests (and InitColor) may write it concurrently.
var colorEnabled atomic.Pointer[bool]

// SetColorEnabled forces colour output on or off.
func SetColorEnabled(on bool) {
	v := on
	colorEnabled.Store(&v)
}

// ColorEnabled reports whether ANSI colour should be emitted.
func ColorEnabled() bool {
	if v := colorEnabled.Load(); v != nil {
		return *v
	}
	return autoDetectColor()
}

// InitColor resolves colour support once, at startup.
//
// quiet suppresses decorative output; explicit reflects --color/--no-color so
// the user's explicit choice always wins over auto-detection.
func InitColor(quiet, explicit bool) {
	// An explicit --color outranks both auto-detection and --quiet: --quiet is
	// about noise, and answering someone who asked for colour with grey text is
	// worse than ignoring --quiet.
	if explicit {
		SetColorEnabled(true)
		return
	}
	SetColorEnabled(autoDetectColor() && !quiet)
}

func autoDetectColor() bool {
	// Honour the community NO_COLOR convention and TERM=dumb.
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		return false
	}
	if t := os.Getenv("TERM"); t == "" || t == "dumb" {
		return false
	}
	// Respect CLICOLOR_FORCE for CI environments that want colour.
	if os.Getenv("CLICOLOR_FORCE") == "1" {
		return true
	}
	return IsTerminal(os.Stdout)
}

// IsTerminal reports whether f is attached to a character device.
func IsTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// IsInteractive reports whether we can safely prompt the user.
func IsInteractive() bool {
	return IsTerminal(os.Stdin) && !isEnvSet("MODHARBOR_NONINTERACTIVE")
}

func isEnvSet(name string) bool {
	v, ok := os.LookupEnv(name)
	if !ok {
		return false
	}
	switch strings.ToLower(v) {
	case "", "0", "false", "no":
		return false
	}
	return true
}

// ─── Text measurement ───────────────────────────────────────────────────────

// VisibleWidth returns the display width of s, ignoring ANSI escape sequences.
func VisibleWidth(s string) int {
	n := 0
	inEsc := false
	for _, r := range s {
		switch {
		case inEsc:
			if r == 'm' || (r >= 'A' && r <= 'Z') {
				inEsc = false
			}
		case r == 0x1b:
			inEsc = true
		default:
			n += RuneWidth(r)
		}
	}
	return n
}

// RuneWidth is the number of terminal cells r occupies: 0 for combining
// marks, joiners and variation selectors, 2 for East Asian wide characters
// and emoji, 1 otherwise. Counting every rune as one cell misaligned table
// rows for mods whose names contain an emoji, such as "Jade 🔍".
func RuneWidth(r rune) int {
	switch {
	case r == 0 || r == 0x200B || r == 0x200C || r == 0x200D || r == 0x2060:
		return 0
	case r >= 0x0300 && r <= 0x036F, r >= 0x1AB0 && r <= 0x1AFF,
		r >= 0x1DC0 && r <= 0x1DFF, r >= 0x20D0 && r <= 0x20FF,
		r >= 0xFE00 && r <= 0xFE0F, r >= 0xFE20 && r <= 0xFE2F,
		r >= 0xE0100 && r <= 0xE01EF, r >= 0x1F3FB && r <= 0x1F3FF:
		return 0
	case r < 0x1100:
		return 1
	case r <= 0x115F, // Hangul Jamo
		r == 0x2329 || r == 0x232A,
		r >= 0x231A && r <= 0x231B, r >= 0x23E9 && r <= 0x23EC,
		r == 0x23F0 || r == 0x23F3, r >= 0x25FD && r <= 0x25FE,
		r >= 0x2614 && r <= 0x2615, r >= 0x2648 && r <= 0x2653,
		r == 0x267F || r == 0x2693 || r == 0x26A1 || r == 0x26AA || r == 0x26AB,
		r == 0x26BD || r == 0x26BE || r == 0x26C4 || r == 0x26C5 || r == 0x26CE,
		r == 0x26D4 || r == 0x26EA || r == 0x26F2 || r == 0x26F3 || r == 0x26F5,
		r == 0x26FA || r == 0x26FD || r == 0x2705 || r == 0x270A || r == 0x270B,
		r == 0x2728 || r == 0x274C || r == 0x274E, r >= 0x2753 && r <= 0x2755,
		r == 0x2757, r >= 0x2795 && r <= 0x2797, r == 0x27B0 || r == 0x27BF,
		r == 0x2B1B || r == 0x2B1C || r == 0x2B50 || r == 0x2B55,
		r >= 0x2E80 && r <= 0x303E, r >= 0x3041 && r <= 0x33FF,
		r >= 0x3400 && r <= 0x4DBF, r >= 0x4E00 && r <= 0x9FFF,
		r >= 0xA000 && r <= 0xA4CF, r >= 0xA960 && r <= 0xA97F,
		r >= 0xAC00 && r <= 0xD7A3, r >= 0xF900 && r <= 0xFAFF,
		r >= 0xFE10 && r <= 0xFE19, r >= 0xFE30 && r <= 0xFE6F,
		r >= 0xFF00 && r <= 0xFF60, r >= 0xFFE0 && r <= 0xFFE6,
		r >= 0x16FE0 && r <= 0x18AFF, r >= 0x1B000 && r <= 0x1B2FF,
		r == 0x1F004 || r == 0x1F0CF || r == 0x1F18E, r >= 0x1F191 && r <= 0x1F19A,
		r >= 0x1F200 && r <= 0x1F251, r >= 0x1F300 && r <= 0x1F64F,
		r >= 0x1F680 && r <= 0x1F6FF, r >= 0x1F7E0 && r <= 0x1F7EB,
		r >= 0x1F90C && r <= 0x1F9FF, r >= 0x1FA70 && r <= 0x1FAFF,
		r >= 0x20000 && r <= 0x3FFFD:
		return 2
	}
	return 1
}

// Pad right-pads s with spaces to reach n visible cells.
func Pad(s string, n int) string {
	d := n - VisibleWidth(s)
	if d <= 0 {
		return s
	}
	return s + strings.Repeat(" ", d)
}

// PadLeft left-pads s with spaces to reach n visible cells.
func PadLeft(s string, n int) string {
	d := n - VisibleWidth(s)
	if d <= 0 {
		return s
	}
	return strings.Repeat(" ", d) + s
}

// Truncate shortens s to at most n visible cells, appending an ellipsis.
func Truncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if VisibleWidth(s) <= n {
		return s
	}
	if n == 1 {
		return "…"
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := RuneWidth(r)
		if w+rw > n-1 {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String() + "…"
}
