package ui

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// Prompter asks the user questions, degrading to safe defaults when stdin
// is not a TTY (CI, pipes, --yes).
type Prompter struct {
	r      *bufio.Reader
	w      io.Writer
	assume bool
	// scripted marks a prompter built over explicit I/O: it always asks,
	// whether or not a terminal is attached.
	scripted bool
}

// NewPrompter builds a prompter. When assume is true every question returns
// the default, which is what --non-interactive does.
func NewPrompter(assume bool) *Prompter {
	return &Prompter{r: bufio.NewReader(os.Stdin), w: os.Stdout, assume: assume}
}

// NewPrompterIO builds a Prompter over an arbitrary reader and writer, so
// tests can answer prompts without a terminal.
func NewPrompterIO(r io.Reader, w io.Writer, assume bool) *Prompter {
	return &Prompter{r: bufio.NewReader(r), w: w, assume: assume, scripted: true}
}

// usePicker reports whether this prompter should use the arrow-key picker:
// it must be talking to the real terminal, not to explicit test I/O.
func (p *Prompter) usePicker() bool {
	return !p.scripted && p.w == io.Writer(os.Stdout) && pickerSupported()
}

func (p *Prompter) readLine() (string, bool) {
	line, err := p.r.ReadString('\n')
	if err != nil && line == "" {
		return "", false
	}
	return strings.TrimSpace(line), true
}

func (p *Prompter) ask(prompt, def string) string {
	if p.assume || (!p.scripted && !IsInteractive()) {
		return def
	}
	// Leading blank lines belong before the "?" marker. Printing the marker
	// first left a stray "? " line above every multi-line prompt.
	body := strings.TrimLeft(prompt, "\n")
	lead := prompt[:len(prompt)-len(body)]
	s := lead + "  " + paint(Palette.Brand, "?") + " " + strings.TrimSpace(body)
	if def != "" {
		s += " " + paint(Palette.Faint, "["+def+"]")
	}
	s += paint(Palette.Faint, " › ")
	_, _ = fmt.Fprint(p.w, s)
	line, ok := p.readLine()
	if !ok || line == "" {
		_, _ = fmt.Fprintln(p.w)
		return def
	}
	return line
}

// Confirm asks a yes/no question. Default is used on empty input.
func (p *Prompter) Confirm(prompt string, def bool) bool {
	suffix := "y/N"
	if def {
		suffix = "Y/n"
	}
	ans := strings.ToLower(p.ask(prompt+" ("+suffix+")", ""))
	switch ans {
	case "y", "yes":
		return true
	case "n", "no":
		return false
	}
	return def
}

// Input asks for a free-form value.
func (p *Prompter) Input(prompt, def string) string {
	return p.ask(prompt, def)
}

// Int asks for a whole number, re-prompting until valid.
func (p *Prompter) Int(prompt string, def int) int {
	for {
		s := p.ask(prompt, strconv.Itoa(def))
		if s == "" {
			return def
		}
		if n, err := strconv.Atoi(s); err == nil {
			return n
		}
		Warn("  %q is not a number", s)
	}
}

// Select asks for one of options and returns its index (0-based). When
// non-interactive it returns def.
//
// On a terminal that supports it this is the arrow-key picker, and -1 means
// the user cancelled it; otherwise it is a numbered menu.
func (p *Prompter) Select(prompt string, options []string, def int) int {
	if p.assume || (!p.scripted && !IsInteractive()) {
		return def
	}
	if len(options) == 0 {
		return -1
	}
	if p.usePicker() {
		Blank()
		if chosen, ok, err := runPicker(os.Stdin, os.Stdout, prompt, options, false, nil, def); err == nil {
			if !ok || len(chosen) == 0 {
				return -1
			}
			return chosen[0]
		}
	}
	Blank()
	Line("  " + Bold(prompt))
	for i, o := range options {
		Line(fmt.Sprintf("    %s %s", paint(Palette.Brand, PadLeft(strconv.Itoa(i+1), 2)), o))
	}
	idx := p.Int("  choice", def+1) - 1
	if idx < 0 || idx >= len(options) {
		return def
	}
	return idx
}

// MultiSelect shows a numbered list and returns the chosen indices. def is
// the selection used when the user just presses enter, or when input is
// unavailable.
//
// Typed numbers choose exactly those items ("1,3", "2-4"); they used to
// toggle the pre-selected defaults, so typing every number deselected
// everything. Prefix a number with "-" or "!" to drop it from the default
// selection instead ("-2"). "all" and "none" are also accepted.
//
// On a terminal that supports raw input the arrow-key picker replaces the
// numbered list; ok is false when the user cancels it. A scripted prompter
// (NewPrompterIO) always uses the numbered list.
func (p *Prompter) MultiSelect(prompt string, options []string, def []bool) ([]int, bool) {
	if p.assume || (!p.scripted && !IsInteractive()) {
		return selectedIndices(def, len(options)), true
	}
	if len(options) > 0 && p.usePicker() {
		Blank()
		if chosen, ok, err := runPicker(os.Stdin, os.Stdout, prompt, options, true, def, 0); err == nil {
			return chosen, ok
		}
	}

	Blank()
	Line("  " + Bold(prompt))
	for i, o := range options {
		Line(fmt.Sprintf("    %s %s", paint(Palette.Brand, PadLeft(strconv.Itoa(i+1), 2)), o))
	}
	for {
		_, _ = fmt.Fprintf(p.w, "  %s choose (e.g. 1,3 or 2-4), %s drop one, %s all › ",
			paint(Palette.Brand, "numbers"), paint(Palette.Brand, "-n"), paint(Palette.Brand, "enter"))
		raw, ok := p.readLine()
		if !ok || strings.TrimSpace(raw) == "" {
			return selectedIndices(def, len(options)), true
		}
		sel, err := ParseSelection(raw, len(options), def)
		if err != nil {
			Warn("  %v", err)
			continue
		}
		return selectedIndices(sel, len(options)), true
	}
}

// ParseSelection interprets a MultiSelect answer for n options. Plain numbers
// and ranges select exactly those items; "-n" / "!n" remove items from def;
// mixing both selects the listed items minus the removed ones.
func ParseSelection(raw string, n int, def []bool) ([]bool, error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	sel := make([]bool, n)
	switch raw {
	case "all", "a", "*":
		for i := range sel {
			sel[i] = true
		}
		return sel, nil
	case "none", "0":
		return sel, nil
	}
	var picked, dropped []int
	for _, tok := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ' ' || r == ',' || r == '+' || r == ';'
	}) {
		neg := false
		if strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "!") {
			neg = true
			tok = tok[1:]
		}
		lo, hi, err := parseRange(tok, n)
		if err != nil {
			return nil, err
		}
		for i := lo; i <= hi; i++ {
			if neg {
				dropped = append(dropped, i-1)
			} else {
				picked = append(picked, i-1)
			}
		}
	}
	if len(picked) == 0 {
		copy(sel, def)
	}
	for _, i := range picked {
		sel[i] = true
	}
	for _, i := range dropped {
		sel[i] = false
	}
	return sel, nil
}

func parseRange(tok string, n int) (int, int, error) {
	lo, hi := tok, tok
	if a, b, ok := strings.Cut(tok, "-"); ok {
		lo, hi = a, b
	}
	l, err1 := strconv.Atoi(lo)
	h, err2 := strconv.Atoi(hi)
	if err1 != nil || err2 != nil {
		return 0, 0, fmt.Errorf("%q is not a number or range", tok)
	}
	if l > h {
		l, h = h, l
	}
	if l < 1 || h > n {
		return 0, 0, fmt.Errorf("%q is out of range (1-%d)", tok, n)
	}
	return l, h, nil
}

func selectedIndices(sel []bool, n int) []int {
	var out []int
	for i, s := range sel {
		if s && i < n {
			out = append(out, i)
		}
	}
	return out
}

// Secret reads a value without echoing (used for API keys).
func (p *Prompter) Secret(prompt string) string {
	if p.assume || !IsInteractive() {
		return ""
	}
	_, _ = fmt.Fprintf(p.w, "  %s %s › ", paint(Palette.Brand, "?"), prompt)
	v, err := readPassword()
	if err != nil {
		_, _ = fmt.Fprintln(p.w)
		return ""
	}
	_, _ = fmt.Fprintln(p.w)
	return v
}
