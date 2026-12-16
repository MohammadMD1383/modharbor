package cli

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/MohammadMD1383/modharbor/internal/ui"
)

// fakeTerminal makes every spinner animate, as it would on a real terminal,
// so tests can observe spinners that pipes would otherwise switch off.
func fakeTerminal(t *testing.T) {
	t.Helper()
	restore := ui.SetSpinnerTerminalForTest(func(io.Writer) bool { return true })
	t.Cleanup(func() {
		restore()
		ui.SetColorEnabled(false)
	})
}

// recordPrompts answers every prompt with answer and records how many
// spinners were still animating at the moment each question was asked.
type promptRecord struct {
	questions []string
	active    []int
}

func recordPrompts(t *testing.T, answer string) *promptRecord {
	t.Helper()
	rec := &promptRecord{}
	origI, origP := interactive, newPrompter
	interactive = func() bool { return true }
	newPrompter = func(assume bool) *ui.Prompter {
		return ui.NewPrompterIO(&observingReader{
			r: strings.NewReader(answer),
			before: func() {
				rec.active = append(rec.active, ui.ActiveLiveLines())
			},
		}, &promptWriter{rec: rec}, assume)
	}
	t.Cleanup(func() { interactive, newPrompter = origI, origP })
	return rec
}

// promptWriter collects the text of each question written to it.
type promptWriter struct{ rec *promptRecord }

func (w *promptWriter) Write(b []byte) (int, error) {
	w.rec.questions = append(w.rec.questions, string(b))
	return len(b), nil
}

// observingReader runs before the first time the prompt reads an answer,
// which is after the question has been printed and while it waits for input.
type observingReader struct {
	r      io.Reader
	before func()
	seen   bool
}

func (o *observingReader) Read(p []byte) (int, error) {
	if !o.seen {
		o.seen = true
		o.before()
	}
	return o.r.Read(p)
}

func (r *promptRecord) assertQuiet(t *testing.T, out string) {
	t.Helper()
	if len(r.active) == 0 {
		t.Fatalf("no prompt was asked\n%s", out)
	}
	for i, n := range r.active {
		if n != 0 {
			t.Errorf("%d spinner(s) still animating while prompt %d (%q) waited for an answer\n%s",
				n, i+1, strings.TrimSpace(r.questions[min(i, len(r.questions)-1)]), out)
		}
	}
	if n := ui.ActiveLiveLines(); n != 0 {
		t.Errorf("%d spinner(s) still animating after the command finished\n%s", n, out)
	}
}

// Regression: migrate built its planning spinner eagerly and nothing ever
// stopped it, so on a terminal the spinner kept erasing the
// "Apply these changes?" question while it waited for an answer.
func TestMigratePromptNotErasedBySpinner(t *testing.T) {
	for _, answer := range []string{"y\n", "n\n"} {
		t.Run(fmt.Sprintf("answer=%q", strings.TrimSpace(answer)), func(t *testing.T) {
			fx := newFakeModrinth(t)
			mcDir, _ := newTestInstance(t, "26.3-src", map[string][]byte{
				sodiumOldFile: []byte(sodiumOldJar),
			})
			addInstance(t, mcDir, "26.3-fabric-mod")
			writeTestConfig(t, mcDir, fx.API())

			fakeTerminal(t)
			rec := recordPrompts(t, answer)
			_, stderr := captureStreams(t, func() {
				ui.SetColorEnabled(true)
				root := newRootCmd()
				root.SetArgs([]string{"--color", "migrate", "26.3-src", "26.3-fabric-mod"})
				if err := root.Execute(); err != nil {
					t.Errorf("migrate: %v", err)
				}
			})
			rec.assertQuiet(t, stderr)
		})
	}
}

// The same spinner leaked from update, where it kept animating over the
// selection menu and the final summary.
func TestUpdatePromptNotErasedBySpinner(t *testing.T) {
	fx := newFakeModrinth(t)
	mcDir, inst := newTestInstance(t, "26.3-src", map[string][]byte{
		sodiumOldFile: []byte(sodiumOldJar),
	})
	_ = mcDir
	writeTestConfig(t, mcDir, fx.API())

	fakeTerminal(t)
	rec := recordPrompts(t, "\n")
	_, stderr := captureStreams(t, func() {
		ui.SetColorEnabled(true)
		root := newRootCmd()
		root.SetArgs([]string{"--color", "update", "26.3-src"})
		if err := root.Execute(); err != nil {
			t.Errorf("update: %v", err)
		}
	})
	_ = inst
	if len(rec.active) == 0 {
		// update only asks when something is updatable; make that visible
		// instead of silently passing.
		t.Skipf("update asked no question in this fixture\n%s", stderr)
	}
	rec.assertQuiet(t, stderr)
}

// A run with nothing to plan, and a run that fails, must not leave a spinner
// animating either.
func TestPlanningSpinnerStoppedOnEmptyAndError(t *testing.T) {
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, "26.3-empty", map[string][]byte{})
	addInstance(t, mcDir, "26.3-target")
	writeTestConfig(t, mcDir, fx.API())

	fakeTerminal(t)
	for _, args := range [][]string{
		{"migrate", "26.3-empty", "26.3-target", "--yes"},
		{"migrate", "26.3-empty", "no-such-instance", "--yes"},
		{"update", "26.3-empty", "--yes"},
	} {
		captureStreams(t, func() {
			ui.SetColorEnabled(true)
			root := newRootCmd()
			root.SetArgs(append([]string{"--color"}, args...))
			_ = root.Execute()
		})
		if n := ui.ActiveLiveLines(); n != 0 {
			t.Errorf("%v left %d spinner(s) running", args, n)
		}
	}
}
