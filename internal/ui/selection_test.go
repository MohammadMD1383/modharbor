package ui

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestParseSelection(t *testing.T) {
	all := []bool{true, true, true, true}
	cases := []struct {
		in   string
		want []bool
	}{
		// Typing every number selects every item (issue #32: it used to
		// toggle all four defaults off).
		{"1,2,3,4", []bool{true, true, true, true}},
		{"1 3", []bool{true, false, true, false}},
		{"2-4", []bool{false, true, true, true}},
		{"-2", []bool{true, false, true, true}},
		{"!1 !4", []bool{false, true, true, false}},
		{"1-3 -2", []bool{true, false, true, false}},
		{"none", []bool{false, false, false, false}},
		{"all", []bool{true, true, true, true}},
	}
	for _, c := range cases {
		got, err := ParseSelection(c.in, 4, all)
		if err != nil {
			t.Fatalf("%q: %v", c.in, err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q = %v, want %v", c.in, got, c.want)
		}
	}
	for _, bad := range []string{"5", "x", "0-2"} {
		if _, err := ParseSelection(bad, 4, all); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
}

func TestMultiSelectScripted(t *testing.T) {
	var out bytes.Buffer
	p := NewPrompterIO(strings.NewReader("9\n1,2\n"), &out, false)
	got, _ := p.MultiSelect("pick", []string{"a", "b", "c"}, []bool{true, true, true})
	if !reflect.DeepEqual(got, []int{0, 1}) {
		t.Fatalf("got %v", got)
	}
	p = NewPrompterIO(strings.NewReader("\n"), &out, false)
	got, _ = p.MultiSelect("pick", []string{"a", "b"}, []bool{true, true})
	if !reflect.DeepEqual(got, []int{0, 1}) {
		t.Fatalf("enter: got %v", got)
	}
}

func TestVisibleWidthWide(t *testing.T) {
	cases := map[string]int{"Jade 🔍": 7, "abc": 3, "é": 1, "e\u0301": 1, "日本": 4, "❤️": 1, "\x1b[1mhi\x1b[0m": 2}
	for s, want := range cases {
		if got := VisibleWidth(s); got != want {
			t.Errorf("VisibleWidth(%q) = %d, want %d", s, got, want)
		}
	}
	if got := Truncate("日本語テキスト", 5); VisibleWidth(got) > 5 {
		t.Errorf("Truncate overflowed: %q", got)
	}
}
