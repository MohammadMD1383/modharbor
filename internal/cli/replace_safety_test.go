package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// Regression: a replace moved the old jar into the backup before downloading
// its replacement, so a failed download left the mod missing from mods/.
func TestUpdateWithFailedDownloadKeepsTheOldJar(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	fx.failFiles = true
	mcDir, inst := newTestInstance(t, instID, map[string][]byte{
		sodiumOldFile: []byte(sodiumOldJar),
	})
	writeTestConfig(t, mcDir, fx.API())

	out, err := captureCLI(t, "update", instID, "--all")
	if err == nil {
		t.Fatalf("update succeeded although every download failed\n%s", out)
	}
	body, rerr := os.ReadFile(filepath.Join(inst, "mods", sodiumOldFile))
	if rerr != nil {
		t.Fatalf("the old jar is gone from mods/ after a failed update: %v\n%s", rerr, out)
	}
	if string(body) != sodiumOldJar {
		t.Errorf("old jar content = %q", body)
	}
}

// A successful replace still backs up the old jar and removes it from mods/.
func TestUpdateReplaceBacksUpAndRemovesOld(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, inst := newTestInstance(t, instID, map[string][]byte{
		sodiumOldFile: []byte(sodiumOldJar),
	})
	writeTestConfig(t, mcDir, fx.API())

	if out, err := captureCLI(t, "update", instID, "--all"); err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	mods := filepath.Join(inst, "mods")
	if _, err := os.Stat(filepath.Join(mods, sodiumOldFile)); !os.IsNotExist(err) {
		t.Errorf("old jar still in mods/ (err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(mods, sodiumNewFile)); err != nil {
		t.Errorf("new jar missing: %v", err)
	}
	matches, _ := filepath.Glob(filepath.Join(mods, backupDirName, "*", sodiumOldFile))
	if len(matches) != 1 {
		t.Errorf("backup copies of the old jar = %v, want exactly one", matches)
	}
}

// Regression: add overwrote a same-named jar already in mods/ with no copy kept.
func TestAddBacksUpASameNamedJar(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, inst := newTestInstance(t, instID, map[string][]byte{
		sodiumNewFile: []byte("my locally patched build"),
	})
	writeTestConfig(t, mcDir, fx.API())

	if out, err := captureCLI(t, "add", sodiumSlug, instID, "--yes"); err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	matches, _ := filepath.Glob(filepath.Join(inst, "mods", backupDirName, "*", sodiumNewFile))
	if len(matches) != 1 {
		t.Fatalf("backups = %v, want the overwritten jar kept once", matches)
	}
	if body, _ := os.ReadFile(matches[0]); string(body) != "my locally patched build" {
		t.Errorf("backup content = %q", body)
	}
}
