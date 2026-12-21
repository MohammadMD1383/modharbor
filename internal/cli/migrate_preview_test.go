package cli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohammadMD1383/modharbor/internal/ui"
)

// answerPrompts makes the CLI believe it is interactive and feeds answer to
// every prompt.
func answerPrompts(t *testing.T, answer string) {
	t.Helper()
	origI, origP := interactive, newPrompter
	interactive = func() bool { return true }
	newPrompter = func(assume bool) *ui.Prompter {
		return ui.NewPrompterIO(strings.NewReader(answer), io.Discard, assume)
	}
	t.Cleanup(func() { interactive, newPrompter = origI, origP })
}

// addInstance creates another Fabric instance next to an existing one.
func addInstance(t *testing.T, mcDir, id string) string {
	t.Helper()
	inst := filepath.Join(mcDir, "versions", id)
	if err := os.MkdirAll(filepath.Join(inst, "mods"), 0o755); err != nil {
		t.Fatal(err)
	}
	doc := `{"id":"` + id + `","mainClass":"net.fabricmc.loader.impl.launch.knot.KnotClient",` +
		`"libraries":[{"name":"net.fabricmc:fabric-loader:0.16.0"}]}`
	if err := os.WriteFile(filepath.Join(inst, id+".json"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	return inst
}

// Regression: the interactive preview ran the engine without DryRun, so every
// jar was downloaded into the target before "Apply these changes?" was asked,
// and answering "no" printed "nothing was changed" over a modified folder.
func TestMigrateDeclinedPreviewWritesNothing(t *testing.T) {
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, "26.3-src", map[string][]byte{
		sodiumOldFile: []byte(sodiumOldJar),
	})
	dst := addInstance(t, mcDir, "26.3-fabric-mod")
	writeTestConfig(t, mcDir, fx.API())
	before := snapshotDir(t, filepath.Join(dst, "mods"))

	answerPrompts(t, "n\n")
	out, err := captureCLI(t, "migrate", "26.3-src", "26.3-fabric-mod")
	if err != nil {
		t.Fatalf("migrate: %v\n%s", err, out)
	}
	// The preview resolves the mod set, which reads the candidate jars into
	// a scratch directory; the target must not change.
	assertDirUnchanged(t, before, snapshotDir(t, filepath.Join(dst, "mods")))
	mustContain(t, out, "nothing was changed")
}

// Accepting the same preview applies it.
func TestMigrateAcceptedPreviewApplies(t *testing.T) {
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, "26.3-src", map[string][]byte{
		sodiumOldFile: []byte(sodiumOldJar),
	})
	dst := addInstance(t, mcDir, "26.3-fabric-mod")
	writeTestConfig(t, mcDir, fx.API())

	answerPrompts(t, "y\n")
	out, err := captureCLI(t, "migrate", "26.3-src", "26.3-fabric-mod")
	if err != nil {
		t.Fatalf("migrate: %v\n%s", err, out)
	}
	if fx.downloads() == 0 {
		t.Errorf("accepted migrate downloaded nothing\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dst, "mods", sodiumNewFile)); err != nil {
		t.Errorf("%s not installed: %v\n%s", sodiumNewFile, err, out)
	}
}
