package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// Regression: remove deleted without a backup, and deleted without asking
// when no terminal was attached.
func TestRemoveRequiresYesWithoutATerminal(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, inst := newTestInstance(t, instID, map[string][]byte{sodiumOldFile: []byte(sodiumOldJar)})
	writeTestConfig(t, mcDir, fx.API())
	orig := interactive
	interactive = func() bool { return false }
	t.Cleanup(func() { interactive = orig })

	out, err := captureCLI(t, "remove", sodiumSlug, instID)
	if err == nil {
		t.Fatalf("remove without --yes and without a terminal succeeded\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(inst, "mods", sodiumOldFile)); err != nil {
		t.Errorf("the jar was removed anyway: %v", err)
	}
}

func TestRemoveMovesToBackupByDefault(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, inst := newTestInstance(t, instID, map[string][]byte{sodiumOldFile: []byte(sodiumOldJar)})
	writeTestConfig(t, mcDir, fx.API())

	if out, err := captureCLI(t, "remove", sodiumSlug, instID, "--yes"); err != nil {
		t.Fatalf("remove: %v\n%s", err, out)
	}
	mods := filepath.Join(inst, "mods")
	if _, err := os.Stat(filepath.Join(mods, sodiumOldFile)); !os.IsNotExist(err) {
		t.Errorf("jar still in mods/ (err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(mods, backupDirName, removedBucket, sodiumOldFile)); err != nil {
		t.Errorf("jar not kept in the removed/ backup: %v", err)
	}
}

func TestRemovePurgeDeletes(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, inst := newTestInstance(t, instID, map[string][]byte{sodiumOldFile: []byte(sodiumOldJar)})
	writeTestConfig(t, mcDir, fx.API())

	if out, err := captureCLI(t, "remove", sodiumSlug, instID, "--yes", "--purge"); err != nil {
		t.Fatalf("remove --purge: %v\n%s", err, out)
	}
	mods := filepath.Join(inst, "mods")
	if _, err := os.Stat(filepath.Join(mods, backupDirName, removedBucket, sodiumOldFile)); !os.IsNotExist(err) {
		t.Errorf("--purge kept a backup (err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(mods, sodiumOldFile)); !os.IsNotExist(err) {
		t.Errorf("jar still in mods/ (err=%v)", err)
	}
}

func TestRemoveInteractiveDeclineKeepsTheJar(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, inst := newTestInstance(t, instID, map[string][]byte{sodiumOldFile: []byte(sodiumOldJar)})
	writeTestConfig(t, mcDir, fx.API())

	answerPrompts(t, "n\n")
	out, err := captureCLI(t, "remove", sodiumSlug, instID)
	if err != nil {
		t.Fatalf("remove: %v\n%s", err, out)
	}
	mustContain(t, out, "nothing was removed")
	if _, err := os.Stat(filepath.Join(inst, "mods", sodiumOldFile)); err != nil {
		t.Errorf("declined remove still removed the jar: %v", err)
	}
}
