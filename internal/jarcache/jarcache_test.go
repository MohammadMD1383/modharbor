package jarcache

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func sum(b string) string {
	s := sha512.Sum512([]byte(b))
	return hex.EncodeToString(s[:])
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPutThenGetHits(t *testing.T) {
	c := New(filepath.Join(t.TempDir(), "jars"))
	src := filepath.Join(t.TempDir(), "a.jar")
	write(t, src, "alpha")

	got, err := c.Put(src, sum("alpha"))
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got != sum("alpha") {
		t.Fatalf("Put returned %s", got)
	}
	p, ok := c.Get(sum("alpha"))
	if !ok {
		t.Fatal("Get missed an entry that was just put")
	}
	if read(t, p) != "alpha" {
		t.Errorf("entry content = %q", read(t, p))
	}

	dest := filepath.Join(t.TempDir(), "mods", "a.jar")
	hit, err := c.Link(sum("alpha"), dest)
	if err != nil || !hit {
		t.Fatalf("Link = %v, %v", hit, err)
	}
	if read(t, dest) != "alpha" {
		t.Errorf("linked content = %q", read(t, dest))
	}
}

func TestMissOnUnknownDigest(t *testing.T) {
	c := New(t.TempDir())
	if _, ok := c.Get(sum("nothing")); ok {
		t.Fatal("Get hit on an empty cache")
	}
	hit, err := c.Link(sum("nothing"), filepath.Join(t.TempDir(), "x.jar"))
	if hit || err != nil {
		t.Fatalf("Link = %v, %v; want a clean miss", hit, err)
	}
	if _, ok := c.Get("not-a-digest"); ok {
		t.Fatal("Get accepted a malformed digest")
	}
	var nilCache *Cache
	if _, ok := nilCache.Get(sum("x")); ok {
		t.Fatal("a nil (disabled) cache hit")
	}
	if _, err := nilCache.Put("/does/not/matter", ""); err != nil {
		t.Fatalf("a nil cache's Put must be a no-op: %v", err)
	}
}

func TestPutRejectsWrongDigest(t *testing.T) {
	c := New(t.TempDir())
	src := filepath.Join(t.TempDir(), "a.jar")
	write(t, src, "alpha")
	if _, err := c.Put(src, sum("beta")); err == nil {
		t.Fatal("Put stored a file under a digest it does not have")
	}
	if c.Has(sum("beta")) || c.Has(sum("alpha")) {
		t.Fatal("a rejected Put left an entry behind")
	}
}

func TestCorruptEntryIsRejectedAndDropped(t *testing.T) {
	c := New(t.TempDir())
	// An entry whose bytes do not match its name: a jar edited in place,
	// or disk corruption.
	write(t, c.Path(sum("alpha")), "tampered")

	if _, ok := c.Get(sum("alpha")); ok {
		t.Fatal("Get served an entry whose bytes do not match its digest")
	}
	if c.Has(sum("alpha")) {
		t.Error("the corrupt entry was not removed")
	}

	// Fetch falls back to the download instead of installing the bad bytes.
	write(t, c.Path(sum("alpha")), "tampered")
	dest := filepath.Join(t.TempDir(), "a.jar")
	downloaded := false
	ctx := WithCache(context.Background(), c, false)
	hit, err := Fetch(ctx, sum("alpha"), dest, func() error {
		downloaded = true
		write(t, dest, "alpha")
		return nil
	})
	if err != nil || hit || !downloaded {
		t.Fatalf("Fetch = hit %v, err %v, downloaded %v", hit, err, downloaded)
	}
	if read(t, dest) != "alpha" {
		t.Errorf("dest = %q", read(t, dest))
	}
	if p, ok := c.Get(sum("alpha")); !ok || read(t, p) != "alpha" {
		t.Error("the fresh download did not replace the corrupt entry")
	}
}

func TestFetchHitSkipsDownload(t *testing.T) {
	c := New(t.TempDir())
	src := filepath.Join(t.TempDir(), "a.jar")
	write(t, src, "alpha")
	if _, err := c.Put(src, ""); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "a.jar")
	// Offline too: a hit needs no network.
	ctx := WithCache(context.Background(), c, true)
	hit, err := Fetch(ctx, sum("alpha"), dest, func() error {
		t.Fatal("downloaded although the cache had the jar")
		return nil
	})
	if err != nil || !hit {
		t.Fatalf("Fetch = %v, %v", hit, err)
	}
	if read(t, dest) != "alpha" {
		t.Errorf("dest = %q", read(t, dest))
	}
}

func TestFetchOfflineMissFails(t *testing.T) {
	ctx := WithCache(context.Background(), New(t.TempDir()), true)
	_, err := Fetch(ctx, sum("alpha"), filepath.Join(t.TempDir(), "a.jar"), func() error {
		t.Fatal("downloaded while offline")
		return nil
	})
	if !errors.Is(err, ErrOffline) {
		t.Fatalf("err = %v, want ErrOffline", err)
	}
}

func TestLinkSharesTheInodeWhenPossible(t *testing.T) {
	root := t.TempDir()
	c := New(filepath.Join(root, "jars"))
	src := filepath.Join(root, "src.jar")
	write(t, src, "alpha")
	if _, err := c.Put(src, ""); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "mods", "a.jar")
	if _, err := c.Link(sum("alpha"), dest); err != nil {
		t.Fatal(err)
	}
	a, _ := os.Stat(dest)
	b, _ := os.Stat(c.Path(sum("alpha")))
	if !os.SameFile(a, b) {
		t.Skip("filesystem has no hard links")
	}

	// Replacing the installed jar must go through a rename, leaving the
	// shared cached bytes alone.
	other := filepath.Join(root, "other.jar")
	write(t, other, "beta")
	if err := Place(other, dest); err != nil {
		t.Fatal(err)
	}
	if read(t, dest) != "beta" {
		t.Errorf("dest = %q", read(t, dest))
	}
	if p, ok := c.Get(sum("alpha")); !ok || read(t, p) != "alpha" {
		t.Error("replacing a hard-linked jar changed the cached bytes")
	}
}

func TestLinkFallsBackToCopy(t *testing.T) {
	orig := linkFile
	linkFile = func(string, string) error { return &os.LinkError{Op: "link", Err: errors.New("cross-device link")} }
	t.Cleanup(func() { linkFile = orig })

	c := New(t.TempDir())
	src := filepath.Join(t.TempDir(), "a.jar")
	write(t, src, "alpha")
	if _, err := c.Put(src, ""); err != nil {
		t.Fatalf("Put without hard links: %v", err)
	}
	dest := filepath.Join(t.TempDir(), "a.jar")
	hit, err := c.Link(sum("alpha"), dest)
	if err != nil || !hit {
		t.Fatalf("Link = %v, %v", hit, err)
	}
	a, _ := os.Stat(dest)
	b, _ := os.Stat(c.Path(sum("alpha")))
	if os.SameFile(a, b) {
		t.Error("the copy fallback produced a hard link")
	}
	if read(t, dest) != "alpha" {
		t.Errorf("dest = %q", read(t, dest))
	}
}

func TestPlaceOverSameInodeLeavesNoTemp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX rename semantics")
	}
	dir := t.TempDir()
	a := filepath.Join(dir, "a.jar")
	write(t, a, "alpha")
	b := filepath.Join(dir, "b.jar")
	if err := os.Link(a, b); err != nil {
		t.Skip("no hard links")
	}
	if err := Place(a, b); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		names := []string{}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("directory holds %v, want only a.jar and b.jar", names)
	}
}

func TestPruneKeepsReferencedEntries(t *testing.T) {
	c := New(t.TempDir())
	for _, body := range []string{"keep", "drop1", "drop2"} {
		src := filepath.Join(t.TempDir(), body+".jar")
		write(t, src, body)
		if _, err := c.Put(src, ""); err != nil {
			t.Fatal(err)
		}
	}
	st, _ := c.Stats()
	if st.Entries != 3 || st.Bytes != int64(len("keep")+len("drop1")+len("drop2")) {
		t.Fatalf("stats = %+v", st)
	}
	removed, freed, err := c.Prune(map[string]bool{sum("keep"): true})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 || freed != int64(len("drop1")+len("drop2")) {
		t.Errorf("Prune = %d, %d", removed, freed)
	}
	if !c.Has(sum("keep")) || c.Has(sum("drop1")) || c.Has(sum("drop2")) {
		t.Error("prune removed the wrong entries")
	}
}
