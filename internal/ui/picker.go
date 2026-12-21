package ui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The picker is a keyboard-driven list for Prompter.Select and
// Prompter.MultiSelect. It runs only on a real terminal that can be put into
// raw mode; everywhere else the numbered prompt in prompt.go answers instead.
//
// It is split in three so the interesting parts are testable without a
// terminal: decodeKeys turns raw input bytes into key events, picker is a
// pure state machine updated by those events and rendered by view, and
// runPicker is the thin loop that owns the terminal.

// ─── keys ───────────────────────────────────────────────────────────────────

type keyKind int

const (
	keyNone keyKind = iota
	keyRune
	keyUp
	keyDown
	keyLeft
	keyRight
	keyPgUp
	keyPgDn
	keyHome
	keyEnd
	keyEnter
	keyEsc
	keySpace
	keyTab
	keyBackspace
	keyCtrlU
	keyCancel // ctrl-c, ctrl-d
)

type keyEvent struct {
	kind keyKind
	r    rune
}

// decodeKeys turns one read from a raw-mode terminal into key events.
//
// A terminal writes each key's escape sequence in a single write, so a lone
// ESC at the end of a read is the Escape key rather than the start of a
// sequence still in flight. Unknown sequences are swallowed whole instead of
// leaking their bytes into the filter as text.
func decodeKeys(b []byte) []keyEvent {
	var out []keyEvent
	for len(b) > 0 {
		c := b[0]
		if c == 0x1b {
			k, n := decodeEscape(b)
			if k.kind != keyNone {
				out = append(out, k)
			}
			b = b[n:]
			continue
		}
		n := 1
		var k keyEvent
		switch {
		case c == '\r' || c == '\n':
			k.kind = keyEnter
			// A CR LF pair is one Enter, not two.
			if c == '\r' && len(b) > 1 && b[1] == '\n' {
				n = 2
			}
		case c == ' ':
			k.kind = keySpace
		case c == '\t':
			k.kind = keyTab
		case c == 0x7f || c == 0x08:
			k.kind = keyBackspace
		case c == 0x03 || c == 0x04:
			k.kind = keyCancel
		case c == 0x0e: // ctrl-n
			k.kind = keyDown
		case c == 0x10: // ctrl-p
			k.kind = keyUp
		case c == 0x15: // ctrl-u
			k.kind = keyCtrlU
		case c < 0x20:
			// Other control characters mean nothing here.
		default:
			r, size := utf8.DecodeRune(b)
			n = size
			if r != utf8.RuneError && unicode.IsPrint(r) {
				k = keyEvent{kind: keyRune, r: r}
			}
		}
		if k.kind != keyNone {
			out = append(out, k)
		}
		b = b[n:]
	}
	return out
}

// decodeEscape decodes the escape sequence at the start of b and reports how
// many bytes it used.
func decodeEscape(b []byte) (keyEvent, int) {
	if len(b) == 1 || b[1] == 0x1b {
		return keyEvent{kind: keyEsc}, 1
	}
	switch b[1] {
	case '[':
		// CSI: parameter bytes 0x30-0x3F, intermediates 0x20-0x2F, then
		// one final byte 0x40-0x7E.
		i := 2
		for i < len(b) && b[i] >= 0x20 && b[i] <= 0x3f {
			i++
		}
		if i >= len(b) {
			return keyEvent{}, len(b)
		}
		params, final := string(b[2:i]), b[i]
		k := keyEvent{}
		switch final {
		case 'A':
			k.kind = keyUp
		case 'B':
			k.kind = keyDown
		case 'C':
			k.kind = keyRight
		case 'D':
			k.kind = keyLeft
		case 'H':
			k.kind = keyHome
		case 'F':
			k.kind = keyEnd
		case 'Z': // shift-tab
			k.kind = keyUp
		case '~':
			switch params {
			case "1", "7":
				k.kind = keyHome
			case "4", "8":
				k.kind = keyEnd
			case "5":
				k.kind = keyPgUp
			case "6":
				k.kind = keyPgDn
			}
		}
		return k, i + 1
	case 'O':
		// SS3, sent for arrows in application cursor mode.
		if len(b) < 3 {
			return keyEvent{}, len(b)
		}
		k := keyEvent{}
		switch b[2] {
		case 'A':
			k.kind = keyUp
		case 'B':
			k.kind = keyDown
		case 'C':
			k.kind = keyRight
		case 'D':
			k.kind = keyLeft
		case 'H':
			k.kind = keyHome
		case 'F':
			k.kind = keyEnd
		}
		return k, 3
	}
	// Alt+key. Ignored rather than read as Escape, which would cancel.
	_, size := utf8.DecodeRune(b[1:])
	return keyEvent{}, 1 + size
}

// ─── model ──────────────────────────────────────────────────────────────────

// picker is the selection state. It knows nothing about terminals.
type picker struct {
	title string
	items []string // display text, may contain ANSI colour
	keys  []string // lower-cased plain text, for filtering
	multi bool
	sel   []bool

	visible []int // indices into items that match the filter
	cursor  int   // position within visible
	offset  int   // first visible row drawn
	page    int   // rows drawn by the last view, for page up/down

	filter    []rune
	filtering bool

	done      bool
	cancelled bool
}

func newPicker(title string, items []string, multi bool, def []bool, start int) *picker {
	p := &picker{
		title: title,
		items: items,
		keys:  make([]string, len(items)),
		multi: multi,
		sel:   make([]bool, len(items)),
		page:  10,
	}
	for i, it := range items {
		p.keys[i] = strings.ToLower(stripANSI(it))
	}
	copy(p.sel, def)
	p.refilter()
	if start > 0 && start < len(p.visible) {
		p.cursor = start
	}
	return p
}

// refilter recomputes the visible rows, keeping the highlighted item when it
// still matches.
func (p *picker) refilter() {
	cur := -1
	if p.cursor < len(p.visible) {
		cur = p.visible[p.cursor]
	}
	q := strings.ToLower(string(p.filter))
	p.visible = p.visible[:0]
	for i, k := range p.keys {
		if q == "" || strings.Contains(k, q) {
			p.visible = append(p.visible, i)
		}
	}
	p.cursor = 0
	for vi, i := range p.visible {
		if i == cur {
			p.cursor = vi
			break
		}
	}
}

func (p *picker) move(d int, wrap bool) {
	n := len(p.visible)
	if n == 0 {
		return
	}
	c := p.cursor + d
	switch {
	case wrap:
		c = ((c % n) + n) % n
	case c < 0:
		c = 0
	case c >= n:
		c = n - 1
	}
	p.cursor = c
}

func (p *picker) toggle() {
	if !p.multi || len(p.visible) == 0 {
		return
	}
	i := p.visible[p.cursor]
	p.sel[i] = !p.sel[i]
}

func (p *picker) setVisible(on bool) {
	if !p.multi {
		return
	}
	for _, i := range p.visible {
		p.sel[i] = on
	}
}

func (p *picker) clearFilter() {
	p.filter = nil
	p.filtering = false
	p.refilter()
}

// update applies one key.
func (p *picker) update(k keyEvent) {
	if p.done || p.cancelled {
		return
	}
	switch k.kind {
	case keyCancel:
		p.cancelled = true
	case keyEnter:
		// In a multi-select, Enter while typing a filter only ends the
		// typing, so a, n and j/k can act on the filtered rows. A single
		// select has nothing left to do with them, so it accepts at once.
		if p.multi && p.filtering {
			p.filtering = false
			return
		}
		if !p.multi && len(p.visible) == 0 {
			return
		}
		p.done = true
	case keyUp:
		p.move(-1, true)
	case keyDown:
		p.move(1, true)
	case keyPgUp:
		p.move(-p.page, false)
	case keyPgDn:
		p.move(p.page, false)
	case keyHome:
		p.cursor = 0
	case keyEnd:
		p.move(len(p.visible), false)
	case keySpace:
		p.toggle()
	case keyTab:
		p.toggle()
		p.move(1, true)
	case keyBackspace:
		if len(p.filter) > 0 {
			p.filter = p.filter[:len(p.filter)-1]
			p.refilter()
		} else {
			p.filtering = false
		}
	case keyCtrlU:
		p.filter = nil
		p.refilter()
	case keyEsc:
		if p.filtering || len(p.filter) > 0 {
			p.clearFilter()
			return
		}
		p.cancelled = true
	case keyRune:
		if p.filtering {
			p.filter = append(p.filter, k.r)
			p.refilter()
			return
		}
		switch k.r {
		case 'j':
			p.move(1, true)
		case 'k':
			p.move(-1, true)
		case 'g':
			p.cursor = 0
		case 'G':
			p.move(len(p.visible), false)
		case 'q':
			p.cancelled = true
		case 'a':
			p.setVisible(true)
		case 'n':
			p.setVisible(false)
		case '/':
			p.filtering = true
		default:
			// Any other printable key starts a filter with itself.
			p.filtering = true
			p.filter = append(p.filter, k.r)
			p.refilter()
		}
	}
}

// result returns the chosen item indices: every selected item for a
// multi-select, the highlighted one for a single select.
func (p *picker) result() []int {
	if p.cancelled {
		return nil
	}
	if !p.multi {
		if len(p.visible) == 0 {
			return nil
		}
		return []int{p.visible[p.cursor]}
	}
	return selectedIndices(p.sel, len(p.items))
}

func (p *picker) selectedCount() int {
	n := 0
	for _, s := range p.sel {
		if s {
			n++
		}
	}
	return n
}

// view renders the picker as lines no wider than width-1 cells, using at most
// rows lines.
func (p *picker) view(width, rows int) []string {
	if width < 20 {
		width = 20
	}
	fit := func(s string) string { return truncateANSI(s, width-1) }

	head := "  " + paint(Palette.Brand, "?") + " " + Bold(p.title)
	if p.multi {
		head += Faint(fmt.Sprintf("  %d of %d selected", p.selectedCount(), len(p.items)))
	}
	lines := []string{fit(head)}
	if p.filtering || len(p.filter) > 0 {
		f := "  " + paint(Palette.Accent, "/") + " " + string(p.filter)
		if p.filtering {
			f += paint(Palette.Faint, "▏")
		}
		f += Faint(fmt.Sprintf("  %d match", len(p.visible)))
		if len(p.visible) != 1 {
			f += Faint("es")
		}
		lines = append(lines, fit(f))
	}

	h := rows - len(lines) - 1
	if h < 3 {
		h = 3
	}
	if h > len(p.visible) {
		h = len(p.visible)
	}
	p.page = max(1, h)
	if p.cursor < p.offset {
		p.offset = p.cursor
	}
	if p.cursor >= p.offset+h {
		p.offset = p.cursor - h + 1
	}
	if p.offset > len(p.visible)-h {
		p.offset = max(0, len(p.visible)-h)
	}

	if len(p.visible) == 0 {
		lines = append(lines, fit("    "+Faint("no matches")))
	}
	for r := p.offset; r < p.offset+h; r++ {
		i := p.visible[r]
		mark := "  "
		if r == p.cursor {
			mark = paint(Palette.Brand, "❯") + " "
		}
		box := ""
		if p.multi {
			box = paint(Palette.Faint, "○") + " "
			if p.sel[i] {
				box = paint(Palette.OK, "◉") + " "
			}
		}
		lines = append(lines, fit("  "+mark+box+p.items[i]))
	}

	var help string
	switch {
	case p.multi && p.filtering:
		help = "↑↓ move · space toggle · enter done filtering · esc clear filter"
	case p.multi:
		help = "↑↓ move · space toggle · a all · n none · type to filter · enter accept · esc cancel"
	default:
		help = "↑↓ move · type to filter · enter choose · esc cancel"
	}
	if len(p.visible) > h {
		help = fmt.Sprintf("%d/%d · ", p.cursor+1, len(p.visible)) + help
	}
	lines = append(lines, fit("  "+Faint(help)))
	return lines
}

// summary is the single line left in the scrollback once the picker closes.
func (p *picker) summary(width int) string {
	head := "  " + paint(Palette.Brand, "?") + " " + p.title + paint(Palette.Faint, " › ")
	var ans string
	switch {
	case p.cancelled:
		ans = Faint("cancelled")
	case !p.multi:
		if r := p.result(); len(r) == 1 {
			ans = Brand(strings.TrimSpace(stripANSI(p.items[r[0]])))
		}
	default:
		r := p.result()
		switch {
		case len(r) == 0:
			ans = Faint("none")
		case len(r) == len(p.items) && len(r) > 1:
			ans = Brand(fmt.Sprintf("all %d", len(r)))
		default:
			ans = Brand(fmt.Sprintf("%d selected", len(r)))
		}
	}
	return truncateANSI(head+ans, max(20, width)-1)
}

// ─── terminal loop ──────────────────────────────────────────────────────────

// pickerSupported reports whether the interactive picker can run: both ends
// must be terminals, and TERM=dumb (or MODHARBOR_NO_PICKER) opts out.
func pickerSupported() bool {
	if os.Getenv("TERM") == "dumb" || isEnvSet("MODHARBOR_NO_PICKER") {
		return false
	}
	return IsTerminal(os.Stdin) && IsTerminal(os.Stdout)
}

// pickerRows is how many lines the picker may use.
func pickerRows() int {
	h := Height()
	if h <= 0 {
		return 14
	}
	return max(6, min(h-1, 24))
}

// frame redraws a block of lines in place.
type frame struct {
	w     io.Writer
	lines int
}

func (f *frame) rewind(b *strings.Builder) {
	if f.lines > 0 {
		b.WriteString("\r")
		if f.lines > 1 {
			fmt.Fprintf(b, "\x1b[%dA", f.lines-1)
		}
	}
	b.WriteString("\x1b[J")
}

func (f *frame) draw(lines []string) {
	var b strings.Builder
	f.rewind(&b)
	b.WriteString(strings.Join(lines, "\r\n"))
	f.lines = len(lines)
	_, _ = io.WriteString(f.w, b.String())
}

func (f *frame) clear() {
	var b strings.Builder
	f.rewind(&b)
	f.lines = 0
	_, _ = io.WriteString(f.w, b.String())
}

// runPicker shows the picker on the terminal and returns the chosen indices.
// ok is false when the user cancelled. An error means the terminal could not
// be put into raw mode and nothing was drawn, so the caller can fall back to
// the numbered prompt.
func runPicker(in, out *os.File, title string, items []string, multi bool, def []bool, start int) (chosen []int, ok bool, err error) {
	restore, err := makeRaw(in, out)
	if err != nil {
		return nil, false, err
	}
	// The terminal is restored on every way out, a panic included: a shell
	// left in raw mode with a hidden cursor is unusable.
	defer func() {
		_, _ = io.WriteString(out, "\x1b[?25h")
		restore()
	}()
	_, _ = io.WriteString(out, "\x1b[?25l")

	m := newPicker(title, items, multi, def, start)
	f := &frame{w: out}
	buf := make([]byte, 256)
	for !m.done && !m.cancelled {
		f.draw(m.view(Width(), pickerRows()))
		n, rerr := in.Read(buf)
		if rerr != nil {
			m.cancelled = true
			break
		}
		for _, k := range decodeKeys(buf[:n]) {
			m.update(k)
			if m.done || m.cancelled {
				break
			}
		}
	}
	f.clear()
	_, _ = io.WriteString(out, m.summary(Width())+"\r\n")
	if m.cancelled {
		return nil, false, nil
	}
	return m.result(), true, nil
}

// ─── text helpers ───────────────────────────────────────────────────────────

// stripANSI removes escape sequences, leaving the visible text.
func stripANSI(s string) string {
	if !strings.Contains(s, "\x1b") {
		return s
	}
	var b strings.Builder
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
			b.WriteRune(r)
		}
	}
	return b.String()
}

// truncateANSI is Truncate for coloured text: escape sequences are copied
// through without counting towards the width, and a cut line is reset so its
// colour does not bleed into the next.
func truncateANSI(s string, n int) string {
	if VisibleWidth(s) <= n {
		return s
	}
	if n <= 0 {
		return ""
	}
	var b strings.Builder
	w := 0
	inEsc, sawEsc := false, false
	for _, r := range s {
		switch {
		case inEsc:
			b.WriteRune(r)
			if r == 'm' || (r >= 'A' && r <= 'Z') {
				inEsc = false
			}
			continue
		case r == 0x1b:
			inEsc, sawEsc = true, true
			b.WriteRune(r)
			continue
		}
		rw := RuneWidth(r)
		if w+rw > n-1 {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	b.WriteString("…")
	if sawEsc {
		b.WriteString(Reset)
	}
	return b.String()
}
