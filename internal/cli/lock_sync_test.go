package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/MohammadMD1383/modharbor/internal/config"
	"github.com/MohammadMD1383/modharbor/internal/hashutil"
	"github.com/MohammadMD1383/modharbor/internal/lockfile"
)

// jarCacheDir is the jar cache of the environment writeTestConfig set up.
func jarCacheDir(t *testing.T) string {
	t.Helper()
	p, err := config.DefaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p.JarCacheDir, os.Getenv("XDG_DATA_HOME")) || os.Getenv("XDG_DATA_HOME") == "" {
		t.Fatalf("jar cache %s is outside the test's data dir", p.JarCacheDir)
	}
	return p.JarCacheDir
}

// lockedInstance builds an instance holding the new sodium jar (known to the
// fake Modrinth by hash) and a private jar it has never heard of, and locks it.
func lockedInstance(t *testing.T) (fx *fakeModrinth, inst string, private []byte) {
	t.Helper()
	const instID = "26.3-fabric-mod"
	fx = newFakeModrinth(t)
	private = fabricJar(t, "mytweaks", "My Tweaks", "1.0.0", "")
	mcDir, inst := newTestInstance(t, instID, map[string][]byte{
		sodiumNewFile:   []byte(sodiumNewJar),
		"my-tweaks.jar": private,
	})
	writeTestConfig(t, mcDir, fx.API())
	if out, err := captureCLI(t, "lock", instID); err != nil {
		t.Fatalf("lock: %v\n%s", err, out)
	}
	return fx, inst, private
}

func readLock(t *testing.T, inst string) *lockfile.Lock {
	t.Helper()
	l, err := lockfile.Read(lockfile.Path(inst))
	if err != nil {
		t.Fatalf("read lock: %v", err)
	}
	return l
}

func TestLockPinsInstalledJars(t *testing.T) {
	_, inst, private := lockedInstance(t)
	l := readLock(t, inst)
	if len(l.Mods) != 2 {
		t.Fatalf("lock has %d entries, want 2: %+v", len(l.Mods), l.Mods)
	}
	local, ok := l.Find("my-tweaks.jar")
	if !ok || !local.Local || local.URL != "" {
		t.Errorf("private jar entry = %+v, want local with no url", local)
	}
	if local.SHA512 != hashutil.SHA512Bytes(private) || local.Size != int64(len(private)) {
		t.Errorf("private jar digest/size wrong: %+v", local)
	}
	sod, ok := l.Find(sodiumNewFile)
	if !ok {
		t.Fatal("sodium is not in the lock")
	}
	want := lockfile.Mod{
		File: sodiumNewFile, Title: sodiumTitle, Provider: "modrinth",
		ProjectID: sodiumProjectID, VersionID: sodiumNewID, VersionNumber: sodiumNewNo,
		SHA1: hashutil.SHA1Bytes([]byte(sodiumNewJar)), SHA512: hashutil.SHA512Bytes([]byte(sodiumNewJar)),
		Size: int64(len(sodiumNewJar)),
	}
	got := sod
	got.URL = ""
	if got != want {
		t.Errorf("sodium entry =\n %+v\nwant\n %+v", got, want)
	}
	if !strings.HasSuffix(sod.URL, "/files/"+sodiumNewFile) {
		t.Errorf("sodium url = %q", sod.URL)
	}

	// Locking an unchanged folder again is a byte-for-byte no-op.
	before, _ := os.ReadFile(lockfile.Path(inst))
	out, err := captureCLI(t, "lock", "26.3-fabric-mod", "--json")
	if err != nil {
		t.Fatalf("relock: %v\n%s", err, out)
	}
	var res lockJSON
	decodeJSON(t, out, &res)
	if res.Changed || res.Mods != 2 || res.Local != 1 {
		t.Errorf("relock result = %+v", res)
	}
	after, _ := os.ReadFile(lockfile.Path(inst))
	if string(before) != string(after) {
		t.Error("relocking an unchanged instance changed the lock")
	}
}

func TestSyncInSyncIsNoop(t *testing.T) {
	fx, inst, _ := lockedInstance(t)
	before := snapshotDir(t, modsDirOf(inst))
	out, err := captureCLI(t, "sync", "26.3-fabric-mod", "--yes", "--json")
	if err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	var res syncJSON
	decodeJSON(t, out, &res)
	if !res.InSync || res.Unchanged != 2 {
		t.Errorf("result = %+v", res)
	}
	assertDirUnchanged(t, before, snapshotDir(t, modsDirOf(inst)))
	if fx.downloads() != 0 {
		t.Errorf("an in-sync instance downloaded %d jar(s)", fx.downloads())
	}
}

func TestSyncDownloadsMissingJar(t *testing.T) {
	fx, inst, _ := lockedInstance(t)
	mods := modsDirOf(inst)
	if err := os.Remove(filepath.Join(mods, sodiumNewFile)); err != nil {
		t.Fatal(err)
	}
	// Empty the jar cache so the only way back is the pinned URL.
	if err := os.RemoveAll(jarCacheDir(t)); err != nil {
		t.Fatal(err)
	}

	// A dry run reports the download and changes nothing.
	before := snapshotDir(t, mods)
	out, err := captureCLI(t, "sync", "26.3-fabric-mod", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("sync --dry-run: %v\n%s", err, out)
	}
	var plan syncJSON
	decodeJSON(t, out, &plan)
	if plan.InSync || len(plan.Install) != 1 || plan.Install[0].Source != sourceDownload {
		t.Errorf("dry-run plan = %+v", plan)
	}
	assertDirUnchanged(t, before, snapshotDir(t, mods))
	if fx.downloads() != 0 {
		t.Fatalf("dry run downloaded %d jar(s)", fx.downloads())
	}

	out, err = captureCLI(t, "sync", "26.3-fabric-mod", "--yes")
	if err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	body, err := os.ReadFile(filepath.Join(mods, sodiumNewFile))
	if err != nil || string(body) != sodiumNewJar {
		t.Fatalf("sodium not restored: %q, %v\n%s", body, err, out)
	}
	if fx.downloads() != 1 {
		t.Errorf("downloads = %d, want 1", fx.downloads())
	}

	// The download went into the jar cache: the next restore is a cache hit,
	// and works offline.
	if err := os.Remove(filepath.Join(mods, sodiumNewFile)); err != nil {
		t.Fatal(err)
	}
	out, err = captureCLI(t, "sync", "26.3-fabric-mod", "--yes", "--offline", "--json")
	if err != nil {
		t.Fatalf("offline sync: %v\n%s", err, out)
	}
	var res syncJSON
	decodeJSON(t, out, &res)
	if len(res.Install) != 1 || res.Install[0].Source != sourceCache {
		t.Errorf("offline sync = %+v, want one install from the cache", res)
	}
	if fx.downloads() != 1 {
		t.Errorf("a cache hit downloaded again (downloads = %d)", fx.downloads())
	}
	if body, _ := os.ReadFile(filepath.Join(mods, sodiumNewFile)); string(body) != sodiumNewJar {
		t.Errorf("restored content = %q", body)
	}
}

func TestSyncRestoresLocalJarFromCacheOnly(t *testing.T) {
	_, inst, private := lockedInstance(t)
	mods := modsDirOf(inst)
	if err := os.Remove(filepath.Join(mods, "my-tweaks.jar")); err != nil {
		t.Fatal(err)
	}
	// lock put the private jar in the cache, so it can come back.
	if out, err := captureCLI(t, "sync", "26.3-fabric-mod", "--yes", "--offline"); err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	if body, _ := os.ReadFile(filepath.Join(mods, "my-tweaks.jar")); string(body) != string(private) {
		t.Fatal("local jar not restored from the cache")
	}

	// Without the cache a local jar is a clear error, and mods/ is untouched.
	if err := os.Remove(filepath.Join(mods, "my-tweaks.jar")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(jarCacheDir(t)); err != nil {
		t.Fatal(err)
	}
	before := snapshotDir(t, mods)
	out, err := captureCLI(t, "sync", "26.3-fabric-mod", "--yes")
	if err == nil {
		t.Fatalf("sync succeeded without the local jar\n%s", out)
	}
	mustContain(t, err.Error(), "my-tweaks.jar", "local")
	assertDirUnchanged(t, before, snapshotDir(t, mods))
}

func TestSyncBacksUpExtraJarAndRollbackRestoresIt(t *testing.T) {
	_, inst, _ := lockedInstance(t)
	mods := modsDirOf(inst)
	extra := fabricJar(t, "extra", "Extra", "1.0.0", "")
	if err := os.WriteFile(filepath.Join(mods, "extra.jar"), extra, 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := captureCLI(t, "sync", "26.3-fabric-mod", "--yes", "--json")
	if err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	var res syncJSON
	decodeJSON(t, out, &res)
	if len(res.BackedUp) != 1 || res.BackedUp[0] != "extra.jar" || res.Snapshot == "" {
		t.Fatalf("result = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(mods, "extra.jar")); !os.IsNotExist(err) {
		t.Fatalf("extra jar still in mods/ (err=%v)", err)
	}
	backup := filepath.Join(mods, backupDirName, res.Snapshot, "extra.jar")
	if body, err := os.ReadFile(backup); err != nil || string(body) != string(extra) {
		t.Fatalf("extra jar not in the snapshot: %v", err)
	}

	if out, err := captureCLI(t, "rollback", "26.3-fabric-mod", "--yes"); err != nil {
		t.Fatalf("rollback: %v\n%s", err, out)
	}
	if body, err := os.ReadFile(filepath.Join(mods, "extra.jar")); err != nil || string(body) != string(extra) {
		t.Fatalf("rollback did not restore the extra jar: %v", err)
	}
}

func TestSyncReplacesHashMismatch(t *testing.T) {
	fx, inst, _ := lockedInstance(t)
	mods := modsDirOf(inst)
	target := filepath.Join(mods, sodiumNewFile)
	// Replace the file rather than writing through it: the jar in mods/ may
	// be a hard link into the jar cache.
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("tampered build"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := captureCLI(t, "sync", "26.3-fabric-mod", "--yes", "--json")
	if err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	var res syncJSON
	decodeJSON(t, out, &res)
	if len(res.Install) != 1 || !res.Install[0].Replaces || len(res.BackedUp) != 1 {
		t.Errorf("result = %+v", res)
	}
	if body, _ := os.ReadFile(target); string(body) != sodiumNewJar {
		t.Errorf("mismatched jar not replaced: %q", body)
	}
	backup := filepath.Join(mods, backupDirName, res.Snapshot, sodiumNewFile)
	if body, _ := os.ReadFile(backup); string(body) != "tampered build" {
		t.Errorf("the mismatched jar was not kept in the snapshot: %q", body)
	}
	if fx.downloads() != 0 {
		t.Errorf("downloads = %d; lock put the jar in the cache", fx.downloads())
	}
}

func TestSyncFailedDownloadChangesNothing(t *testing.T) {
	fx, inst, _ := lockedInstance(t)
	mods := modsDirOf(inst)
	if err := os.Remove(filepath.Join(mods, sodiumNewFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mods, "extra.jar"), []byte("extra"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(jarCacheDir(t)); err != nil {
		t.Fatal(err)
	}
	fx.failFiles = true

	before := snapshotDir(t, mods)
	if out, err := captureCLI(t, "sync", "26.3-fabric-mod", "--yes"); err == nil {
		t.Fatalf("sync succeeded although the download failed\n%s", out)
	}
	assertDirUnchanged(t, before, snapshotDir(t, mods))
}

func TestSyncWithoutLockFails(t *testing.T) {
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, "26.3-fabric-mod", map[string][]byte{sodiumNewFile: []byte(sodiumNewJar)})
	writeTestConfig(t, mcDir, fx.API())
	_, err := captureCLI(t, "sync", "26.3-fabric-mod", "--yes")
	if err == nil || !strings.Contains(err.Error(), "modharbor lock") {
		t.Fatalf("err = %v, want a hint to run modharbor lock", err)
	}
}

// update refreshes an existing lock, and leaves an instance without one alone.
func TestUpdateRefreshesExistingLock(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, inst := newTestInstance(t, instID, map[string][]byte{
		sodiumOldFile: []byte(sodiumOldJar),
	})
	writeTestConfig(t, mcDir, fx.API())
	if out, err := captureCLI(t, "update", instID, "--all"); err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	if lockfile.Exists(inst) {
		t.Fatal("update created a lock in an instance that had none")
	}

	// Put the old jar back, lock it, and update again.
	mods := modsDirOf(inst)
	if err := os.Remove(filepath.Join(mods, sodiumNewFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mods, sodiumOldFile), []byte(sodiumOldJar), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := captureCLI(t, "lock", instID); err != nil {
		t.Fatalf("lock: %v\n%s", err, out)
	}
	if _, ok := readLock(t, inst).Find(sodiumOldFile); !ok {
		t.Fatal("lock does not pin the old jar")
	}
	if out, err := captureCLI(t, "update", instID, "--all"); err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	l := readLock(t, inst)
	if _, ok := l.Find(sodiumOldFile); ok {
		t.Error("the refreshed lock still pins the replaced jar")
	}
	m, ok := l.Find(sodiumNewFile)
	if !ok || m.VersionID != sodiumNewID || m.SHA512 != hashutil.SHA512Bytes([]byte(sodiumNewJar)) {
		t.Errorf("refreshed lock entry = %+v", m)
	}
}

// update installs from the jar cache by hard link, and a second instance
// getting the same jar costs no download.
func TestUpdateUsesJarCache(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, inst := newTestInstance(t, instID, map[string][]byte{
		sodiumOldFile: []byte(sodiumOldJar),
	})
	writeTestConfig(t, mcDir, fx.API())
	if out, err := captureCLI(t, "update", instID, "--all"); err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	n := fx.downloads()
	if n == 0 {
		t.Fatal("update downloaded nothing")
	}
	sum := hashutil.SHA512Bytes([]byte(sodiumNewJar))
	cached := filepath.Join(jarCacheDir(t), sum[:2], sum)
	body, err := os.ReadFile(cached)
	if err != nil || string(body) != sodiumNewJar {
		t.Fatalf("the update's download is not in the jar cache: %v", err)
	}

	// Undo and update again: the jar comes from the cache.
	mods := modsDirOf(inst)
	if err := os.Remove(filepath.Join(mods, sodiumNewFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mods, sodiumOldFile), []byte(sodiumOldJar), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := captureCLI(t, "update", instID, "--all"); err != nil {
		t.Fatalf("second update: %v\n%s", err, out)
	}
	if fx.downloads() != n {
		t.Errorf("second update downloaded again: %d -> %d", n, fx.downloads())
	}
	a, _ := os.Stat(filepath.Join(mods, sodiumNewFile))
	b, _ := os.Stat(cached)
	if a == nil || b == nil {
		t.Fatal("jar missing")
	}
	// The test's temp dirs share one filesystem, so on Linux the install
	// must be a hard link into the cache, not a second copy.
	if runtime.GOOS == "linux" && !os.SameFile(a, b) {
		t.Error("installed jar is a copy, not a hard link to the cache entry")
	}
}

func TestJarCacheCanBeDisabled(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, instID, map[string][]byte{
		sodiumOldFile: []byte(sodiumOldJar),
	})
	writeTestConfig(t, mcDir, fx.API())
	if out, err := captureCLI(t, "config", "set", "disableJarCache", "true"); err != nil {
		t.Fatalf("config set: %v\n%s", err, out)
	}
	if out, err := captureCLI(t, "update", instID, "--all"); err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	if _, err := os.Stat(jarCacheDir(t)); !os.IsNotExist(err) {
		t.Errorf("a disabled jar cache was written (err=%v)", err)
	}
}

func TestCachePruneRemovesUnreferencedJars(t *testing.T) {
	_, inst, _ := lockedInstance(t)
	out, err := captureCLI(t, "cache", "info", "--json")
	if err != nil {
		t.Fatalf("cache info: %v\n%s", err, out)
	}
	var info struct {
		Jars struct {
			Entries int   `json:"entries"`
			Bytes   int64 `json:"bytes"`
		} `json:"jars"`
	}
	decodeJSON(t, out, &info)
	if info.Jars.Entries != 2 || info.Jars.Bytes == 0 {
		t.Fatalf("cache info jars = %+v, want the two locked jars", info.Jars)
	}

	// Everything is referenced by mods/ and the lock: nothing to prune.
	out, err = captureCLI(t, "cache", "prune", "--json")
	if err != nil {
		t.Fatalf("prune: %v\n%s", err, out)
	}
	var res struct {
		JarsRemoved int `json:"jarsRemoved"`
	}
	decodeJSON(t, out, &res)
	if res.JarsRemoved != 0 {
		t.Fatalf("pruned %d referenced jar(s)", res.JarsRemoved)
	}

	// Drop the private jar from both mods/ and the lock: now it is garbage.
	if err := os.Remove(filepath.Join(modsDirOf(inst), "my-tweaks.jar")); err != nil {
		t.Fatal(err)
	}
	if out, err := captureCLI(t, "lock", "26.3-fabric-mod"); err != nil {
		t.Fatalf("lock: %v\n%s", err, out)
	}
	out, err = captureCLI(t, "cache", "prune", "--json")
	if err != nil {
		t.Fatalf("prune: %v\n%s", err, out)
	}
	decodeJSON(t, out, &res)
	if res.JarsRemoved != 1 {
		t.Errorf("pruned %d jar(s), want 1", res.JarsRemoved)
	}
	sum := hashutil.SHA512Bytes([]byte(sodiumNewJar))
	if _, err := os.Stat(filepath.Join(jarCacheDir(t), sum[:2], sum)); err != nil {
		t.Errorf("prune removed the jar still in use: %v", err)
	}
}
