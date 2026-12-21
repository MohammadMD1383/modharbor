package cli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohammadMD1383/modharbor/internal/ui"
)

// scriptPrompts pretends a terminal is attached and answers the n-th prompter
// the command creates with answers[n]. Scripted prompters always take the
// numbered path, so these tests drive the same choices the picker makes.
func scriptPrompts(t *testing.T, answers ...string) {
	t.Helper()
	origI, origP := interactive, newPrompter
	interactive = func() bool { return true }
	n := 0
	newPrompter = func(assume bool) *ui.Prompter {
		a := ""
		if n < len(answers) {
			a = answers[n]
		}
		n++
		return ui.NewPrompterIO(strings.NewReader(a), io.Discard, assume)
	}
	t.Cleanup(func() { interactive, newPrompter = origI, origP })
}

func TestRemoveWithoutArgsPicksFromInstalledMods(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, inst := newTestInstance(t, instID, map[string][]byte{
		sodiumOldFile: []byte(sodiumOldJar),
		lithiumFile:   []byte(lithiumJar),
	})
	writeTestConfig(t, mcDir, fx.API())
	// The list is sorted by name: 1 Lithium, 2 Sodium. Then confirm.
	scriptPrompts(t, "2\n", "y\n")

	out, err := captureCLI(t, "remove", "-i", instID)
	if err != nil {
		t.Fatalf("remove: %v\n%s", err, out)
	}
	mods := filepath.Join(inst, "mods")
	if _, err := os.Stat(filepath.Join(mods, sodiumOldFile)); !os.IsNotExist(err) {
		t.Errorf("picked jar still installed (err=%v)\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(mods, backupDirName, removedBucket, sodiumOldFile)); err != nil {
		t.Errorf("picked jar not backed up: %v", err)
	}
	if _, err := os.Stat(filepath.Join(mods, lithiumFile)); err != nil {
		t.Errorf("unpicked jar removed: %v", err)
	}
}

func TestRemoveWithoutArgsDefaultsToNothing(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, inst := newTestInstance(t, instID, map[string][]byte{sodiumOldFile: []byte(sodiumOldJar)})
	writeTestConfig(t, mcDir, fx.API())
	before := snapshotDir(t, filepath.Join(inst, "mods"))
	// Pressing enter keeps the default selection, which is empty.
	scriptPrompts(t, "\n", "y\n")

	out, err := captureCLI(t, "remove", "-i", instID)
	if err != nil {
		t.Fatalf("remove: %v\n%s", err, out)
	}
	mustContain(t, out, "nothing was removed")
	assertDirUnchanged(t, before, snapshotDir(t, filepath.Join(inst, "mods")))
}

func TestRemoveWithoutArgsNeedsATerminal(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, inst := newTestInstance(t, instID, map[string][]byte{sodiumOldFile: []byte(sodiumOldJar)})
	writeTestConfig(t, mcDir, fx.API())
	orig := interactive
	interactive = func() bool { return false }
	t.Cleanup(func() { interactive = orig })

	for _, args := range [][]string{{"remove", "-i", instID}, {"remove", "-i", instID, "--yes"}} {
		if out, err := captureCLI(t, args...); err == nil {
			t.Errorf("%v succeeded without a terminal\n%s", args, out)
		}
	}
	if _, err := os.Stat(filepath.Join(inst, "mods", sodiumOldFile)); err != nil {
		t.Errorf("jar removed: %v", err)
	}
}

func TestAddWithoutArgsSearchesAndInstallsThePick(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, inst := newTestInstance(t, instID, nil)
	writeTestConfig(t, mcDir, fx.API())
	fx.searchHits = []map[string]any{
		{"project_id": lithiumProjectID, "slug": lithiumSlug, "title": lithiumTitle},
		{"project_id": sodiumProjectID, "slug": sodiumSlug, "title": sodiumTitle},
	}
	// The search query, then pick the second result.
	scriptPrompts(t, "rendering\n", "2\n")

	out, err := captureCLI(t, "add", "-i", instID)
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(inst, "mods", sodiumNewFile)); err != nil {
		t.Errorf("picked project not installed: %v\n%s", err, out)
	}
	mustContain(t, out, "installed 1 mod(s)")
}

func TestAddWithoutArgsStopsOnEmptySearch(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, instID, nil)
	writeTestConfig(t, mcDir, fx.API())
	scriptPrompts(t, "\n")

	out, err := captureCLI(t, "add", "-i", instID)
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	mustContain(t, out, "nothing was installed")
	if fx.downloads() != 0 {
		t.Error("downloaded something")
	}
}

func TestAddWithoutArgsNeedsATerminal(t *testing.T) {
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, "26.3-fabric-mod", nil)
	writeTestConfig(t, mcDir, fx.API())
	orig := interactive
	interactive = func() bool { return false }
	t.Cleanup(func() { interactive = orig })

	out, err := captureCLI(t, "add", "-i", "26.3-fabric-mod")
	if err == nil || !strings.Contains(err.Error(), "no project given") {
		t.Fatalf("err = %v\n%s", err, out)
	}
}

// A name that is not a slug and matches several projects is asked about,
// with the top hit (what --yes would install) preselected.
func TestAddAmbiguousNameAsks(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, inst := newTestInstance(t, instID, nil)
	writeTestConfig(t, mcDir, fx.API())
	fx.searchHits = []map[string]any{
		{"project_id": lithiumProjectID, "slug": lithiumSlug, "title": lithiumTitle},
		{"project_id": sodiumProjectID, "slug": sodiumSlug, "title": sodiumTitle},
	}
	// "-1" drops the preselected top hit, "2" picks Sodium.
	scriptPrompts(t, "2 -1\n")

	out, err := captureCLI(t, "add", "render", instID)
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(inst, "mods", sodiumNewFile)); err != nil {
		t.Errorf("picked project not installed: %v\n%s", err, out)
	}

	// An exact slug never asks, or even searches.
	before := fx.searches()
	if out, err := captureCLI(t, "add", lithiumSlug, instID, "--dry-run"); err == nil {
		t.Fatalf("add lithium (no builds) succeeded\n%s", out)
	}
	if fx.searches() != before {
		t.Error("an exact slug was searched for")
	}
}
