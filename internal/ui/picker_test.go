package ui

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestDecodeKeys(t *testing.T) {
	cases := []struct {
		in   string
		want []keyEvent
	}{
		{"\x1b[A\x1b[B", []keyEvent{{kind: keyUp}, {kind: keyDown}}},
		{"\x1bOA\x1bOB", []keyEvent{{kind: keyUp}, {kind: keyDown}}},
		{"\x1b[5~\x1b[6~\x1b[H\x1b[F\x1b[1~\x1b[4~", []keyEvent{
			{kind: keyPgUp}, {kind: keyPgDn}, {kind: keyHome}, {kind: keyEnd}, {kind: keyHome}, {kind: keyEnd}}},
		{"\x1b[1;5A", []keyEvent{{kind: keyUp}}},
		{"\x1b", []keyEvent{{kind: keyEsc}}},
		{"\x1b\x1b", []keyEvent{{kind: keyEsc}, {kind: keyEsc}}},
		{"\r", []keyEvent{{kind: keyEnter}}},
		{"\r\n", []keyEvent{{kind: keyEnter}}},
		{"\n", []keyEvent{{kind: keyEnter}}},
		{" \t", []keyEvent{{kind: keySpace}, {kind: keyTab}}},
		{"\x7f\x08", []keyEvent{{kind: keyBackspace}, {kind: keyBackspace}}},
		{"\x03", []keyEvent{{kind: keyCancel}}},
		{"\x0e\x10\x15", []keyEvent{{kind: keyDown}, {kind: keyUp}, {kind: keyCtrlU}}},
		{"jé", []keyEvent{{kind: keyRune, r: 'j'}, {kind: keyRune, r: 'é'}}},
		// Unknown sequences and Alt+key vanish instead of becoming text.
		{"\x1b[3~x", []keyEvent{{kind: keyRune, r: 'x'}}},
		{"\x1bx", nil},
		// A sequence cut off at the end of a read is dropped, not misread.
		{"\x1b[1;", nil},
	}
	for _, c := range cases {
		if got := decodeKeys([]byte(c.in)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("decodeKeys(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func keys(s string) []keyEvent { return decodeKeys([]byte(s)) }

func feed(p *picker, s string) {
	for _, k := range keys(s) {
		p.update(k)
	}
}

func TestPickerMultiSelect(t *testing.T) {
	items := []string{"Sodium", "Lithium", "Iris", "Mod Menu"}
	cases := []struct {
		name  string
		def   []bool
		input string
		want  []int
		ok    bool
	}{
		{"enter keeps defaults", []bool{true, false, true, false}, "\r", []int{0, 2}, true},
		{"space toggles the highlighted row", nil, " \x1b[B\x1b[B \r", []int{0, 2}, true},
		{"j and k move", nil, "jj k \r", []int{1, 2}, true},
		{"up wraps to the bottom", nil, "\x1b[A \r", []int{3}, true},
		{"a selects all", nil, "a\r", []int{0, 1, 2, 3}, true},
		{"n clears", []bool{true, true, true, true}, "n\r", nil, true},
		{"tab toggles and moves", nil, "\t\t\r", []int{0, 1}, true},
		{"esc cancels", []bool{true, true, true, true}, "\x1b", nil, false},
		{"q cancels", nil, " q", nil, false},
		{"ctrl-c cancels", nil, " \x03", nil, false},
		{"end and home", nil, "\x1b[F \x1b[H \r", []int{0, 3}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := newPicker("pick", items, true, c.def, 0)
			p.view(80, 20)
			feed(p, c.input)
			if !p.done && !p.cancelled {
				t.Fatal("picker did not finish")
			}
			if got := p.result(); !reflect.DeepEqual(got, c.want) {
				t.Errorf("result = %v, want %v", got, c.want)
			}
			if p.done != c.ok {
				t.Errorf("accepted = %v, want %v", p.done, c.ok)
			}
		})
	}
}

func TestPickerFilter(t *testing.T) {
	items := []string{"Sodium", "Lithium", "Iris", "Indium"}
	p := newPicker("pick", items, true, nil, 0)

	// Typing a letter that is not a command starts a filter with it.
	feed(p, "ium")
	if !p.filtering || string(p.filter) != "ium" {
		t.Fatalf("filter = %q (filtering %v)", string(p.filter), p.filtering)
	}
	if !reflect.DeepEqual(p.visible, []int{0, 1, 3}) {
		t.Fatalf("visible = %v", p.visible)
	}
	// While filtering, letters are text: "n" filters rather than clearing.
	feed(p, "\x7f\x7f\x7fin")
	if !reflect.DeepEqual(p.visible, []int{3}) {
		t.Fatalf("visible after 'in' = %v", p.visible)
	}
	// Space toggles the highlighted match.
	feed(p, " ")
	// Esc clears the filter but keeps the selection and the picker open.
	feed(p, "\x1b")
	if p.cancelled || p.filtering || len(p.filter) != 0 || len(p.visible) != 4 {
		t.Fatalf("esc did not just clear the filter: %+v", p)
	}
	feed(p, "\r")
	if got := p.result(); !reflect.DeepEqual(got, []int{3}) {
		t.Fatalf("result = %v, want [3]", got)
	}
}

func TestPickerSlashFiltersCommandLetters(t *testing.T) {
	p := newPicker("pick", []string{"Sodium", "Jade", "Konkrete"}, true, nil, 0)
	feed(p, "/j")
	if !reflect.DeepEqual(p.visible, []int{1}) {
		t.Fatalf("visible = %v, want [1]", p.visible)
	}
	// Backspace on an empty filter leaves filter mode.
	feed(p, "\x7f\x7f")
	if p.filtering {
		t.Fatal("backspace on an empty filter should leave filter mode")
	}
	feed(p, "a\r")
	if got := p.result(); !reflect.DeepEqual(got, []int{0, 1, 2}) {
		t.Fatalf("result = %v", got)
	}
}

func TestPickerAllNoneRespectFilter(t *testing.T) {
	p := newPicker("pick", []string{"Sodium", "Lithium", "Iris"}, true, nil, 0)
	// Enter ends the typing but keeps the filter; a then selects only the
	// matches, and a second Enter accepts.
	feed(p, "iu\r")
	if p.done || p.filtering || string(p.filter) != "iu" {
		t.Fatalf("enter while filtering: done=%v filtering=%v filter=%q", p.done, p.filtering, string(p.filter))
	}
	feed(p, "a\r")
	if got := p.result(); !reflect.DeepEqual(got, []int{0, 1}) {
		t.Fatalf("result = %v, want [0 1]", got)
	}
}

func TestPickerSingleSelect(t *testing.T) {
	items := []string{"alpha", "beta", "gamma"}
	p := newPicker("one", items, false, nil, 1)
	feed(p, "\x1b[B\r")
	if got := p.result(); !reflect.DeepEqual(got, []int{2}) {
		t.Fatalf("result = %v, want [2]", got)
	}
	// Space does not select in single mode, and a/n are no-ops.
	p = newPicker("one", items, false, nil, 0)
	feed(p, " an")
	if p.done || p.cancelled {
		t.Fatal("single select finished on space/a/n")
	}
	// Filtering to nothing makes enter a no-op rather than returning nothing.
	feed(p, "/zzz\r")
	if p.done {
		t.Fatal("enter accepted with no matches")
	}
	feed(p, "\x7f\x7f\x7fa\r") // filter "a": alpha, beta, gamma all match; cursor kept
	if got := p.result(); len(got) != 1 {
		t.Fatalf("result = %v", got)
	}
}

func TestPickerViewScrollsAndFits(t *testing.T) {
	SetColorEnabled(false)
	t.Cleanup(func() { SetColorEnabled(false) })
	items := make([]string, 50)
	for i := range items {
		items[i] = strings.Repeat("x", 200)
	}
	p := newPicker("pick", items, true, nil, 0)
	feed(p, "\x1b[F")
	lines := p.view(40, 10)
	if len(lines) > 10 {
		t.Fatalf("view used %d lines, limit 10", len(lines))
	}
	for _, l := range lines {
		if VisibleWidth(l) > 39 {
			t.Errorf("line wider than the terminal: %q", l)
		}
	}
	if !strings.Contains(lines[len(lines)-2], "❯") {
		t.Errorf("cursor row not drawn at the bottom after End:\n%s", strings.Join(lines, "\n"))
	}
	if !strings.Contains(lines[len(lines)-1], "50/50") {
		t.Errorf("footer lacks position: %q", lines[len(lines)-1])
	}
	// Page up moves by the rows drawn.
	feed(p, "\x1b[5~")
	if p.cursor != 49-p.page {
		t.Errorf("page up: cursor %d, page %d", p.cursor, p.page)
	}
}

func TestPickerSummary(t *testing.T) {
	SetColorEnabled(false)
	p := newPicker("Select mods", []string{"a", "b", "c"}, true, []bool{true, false, true}, 0)
	feed(p, "\r")
	if s := p.summary(80); !strings.Contains(s, "Select mods › 2 selected") {
		t.Errorf("summary = %q", s)
	}
	p = newPicker("Pick", []string{"\x1b[1mbold\x1b[0m"}, false, nil, 0)
	feed(p, "\r")
	if s := p.summary(80); !strings.HasSuffix(s, "› bold") {
		t.Errorf("summary = %q", s)
	}
	p = newPicker("Pick", []string{"a"}, false, nil, 0)
	feed(p, "q")
	if s := p.summary(80); !strings.HasSuffix(s, "cancelled") {
		t.Errorf("summary = %q", s)
	}
}

func TestTruncateANSIKeepsEscapesAndResets(t *testing.T) {
	s := "\x1b[31mredredred\x1b[0m"
	got := truncateANSI(s, 5)
	if VisibleWidth(got) != 5 || !strings.HasPrefix(got, "\x1b[31m") || !strings.HasSuffix(got, Reset) {
		t.Errorf("truncateANSI = %q", got)
	}
	if truncateANSI("short", 10) != "short" {
		t.Error("short string changed")
	}
}

func TestFrameRedrawsInPlace(t *testing.T) {
	var b bytes.Buffer
	f := &frame{w: &b}
	f.draw([]string{"a", "b", "c"})
	b.Reset()
	f.draw([]string{"d"})
	if got := b.String(); got != "\r\x1b[2A\x1b[Jd" {
		t.Errorf("redraw = %q", got)
	}
	b.Reset()
	f.clear()
	if got := b.String(); got != "\r\x1b[J" {
		t.Errorf("clear = %q", got)
	}
}

// A scripted prompter never takes the picker path, even with a terminal
// attached, so CLI tests stay deterministic.
func TestScriptedPrompterNeverUsesPicker(t *testing.T) {
	var out bytes.Buffer
	p := NewPrompterIO(strings.NewReader("2\n"), &out, false)
	if p.usePicker() {
		t.Fatal("scripted prompter would use the picker")
	}
	if got := p.Select("pick", []string{"a", "b", "c"}, 0); got != 1 {
		t.Fatalf("Select = %d, want 1", got)
	}
}
