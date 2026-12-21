// Package jarcache is a content-addressed store of verified mod jars.
//
// Every jar modharbor downloads is kept once, under its SHA-512, in
// <data dir>/jars/<first two hex digits>/<sha512>. Installing a jar the cache
// already holds is a hard link from the cache into mods/ (a copy when the two
// live on different filesystems, or when the filesystem has no hard links), so
// a second instance with the same mod costs no bandwidth and no disk.
//
// A hard-linked jar in mods/ shares its inode with the cache entry. Anything
// that later wrote to that jar in place would therefore silently change the
// cached bytes too. modharbor never does that: every jar it writes lands in a
// temporary file and is renamed over the destination, which replaces the
// directory entry rather than the shared inode. The cache still re-hashes an
// entry every time it serves one, and drops it when the bytes no longer match
// the name, so a jar edited behind modharbor's back can never be installed as
// the file it used to be.
package jarcache

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Cache is a content-addressed jar store rooted at a directory.
//
// A nil *Cache is valid and behaves as a cache that never hits and stores
// nothing, which is how a disabled cache is represented.
type Cache struct {
	dir string
}

// New returns a cache rooted at dir. Nothing is created until the first Put.
func New(dir string) *Cache {
	if dir == "" {
		return nil
	}
	return &Cache{dir: dir}
}

// Dir is the cache's root directory, or "" for a nil cache.
func (c *Cache) Dir() string {
	if c == nil {
		return ""
	}
	return c.dir
}

// ErrOffline is returned when a jar has to be downloaded but the run is
// offline and the cache does not hold it.
var ErrOffline = errors.New("not in the jar cache, and --offline forbids downloading it")

// normalise lower-cases a digest and strips a "sha512:" prefix. Anything that
// is not 128 hex digits is rejected as "".
func normalise(sha string) string {
	sha = strings.ToLower(strings.TrimSpace(sha))
	sha = strings.TrimPrefix(sha, "sha512:")
	if len(sha) != 128 {
		return ""
	}
	for _, r := range sha {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return ""
		}
	}
	return sha
}

// Path is where the entry for sha512 lives, whether or not it exists.
func (c *Cache) Path(sha string) string {
	sha = normalise(sha)
	if c == nil || sha == "" {
		return ""
	}
	return filepath.Join(c.dir, sha[:2], sha)
}

// Get returns the path of a verified entry for sha512.
//
// The entry is re-hashed on every call. One whose bytes no longer match its
// name is removed and reported as a miss, so the caller falls back to a fresh
// download instead of installing a corrupt jar.
func (c *Cache) Get(sha string) (string, bool) {
	p := c.Path(sha)
	if p == "" {
		return "", false
	}
	got, err := fileSHA512(p)
	if err != nil {
		return "", false
	}
	if got != normalise(sha) {
		_ = os.Remove(p)
		return "", false
	}
	return p, true
}

// Has reports whether an entry exists for sha512, without verifying it.
func (c *Cache) Has(sha string) bool {
	p := c.Path(sha)
	if p == "" {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// Put stores the file at src under its SHA-512 and returns that digest.
//
// When want is non-empty the file must hash to it, or nothing is stored and
// an error is returned. The entry is a hard link to src when possible (so the
// jar in mods/ and the cache share one copy on disk), and a copy otherwise.
// An entry that already exists is left alone.
func (c *Cache) Put(src, want string) (string, error) {
	if c == nil {
		return "", nil
	}
	got, err := fileSHA512(src)
	if err != nil {
		return "", err
	}
	if w := strings.TrimSpace(want); w != "" && normalise(w) != got {
		return "", fmt.Errorf("checksum mismatch for %s: expected sha512 %s, got %s",
			filepath.Base(src), strings.ToLower(w), got)
	}
	if _, ok := c.Get(got); ok {
		return got, nil
	}
	if err := Place(src, c.Path(got)); err != nil {
		return "", fmt.Errorf("caching %s: %w", filepath.Base(src), err)
	}
	return got, nil
}

// Link installs the verified entry for sha512 at dest. It reports false, with
// no error, when the cache has no valid entry.
func (c *Cache) Link(sha, dest string) (bool, error) {
	p, ok := c.Get(sha)
	if !ok {
		return false, nil
	}
	if err := Place(p, dest); err != nil {
		return false, err
	}
	return true, nil
}

// Place puts src at dest atomically: a hard link, falling back to a copy,
// is created under a temporary name in dest's directory and renamed over
// dest. dest is never opened for writing, so when it is itself a hard link
// into the cache the cached bytes are untouched.
func Place(src, dest string) error {
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := tempName(dir)
	if err != nil {
		return err
	}
	if err := linkFile(src, tmp); err != nil {
		if err := copyFile(src, tmp); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	// Renaming one hard link of a file onto another link of the same file is
	// a successful no-op on POSIX that leaves the source name behind.
	_ = os.Remove(tmp)
	return syncDir(dir)
}

// linkFile is os.Link, replaceable by tests that need the copy fallback.
var linkFile = os.Link

// tempName reserves an unused name in dir and returns it without leaving a
// file there.
func tempName(dir string) (string, error) {
	f, err := os.CreateTemp(dir, ".modharbor-link-*")
	if err != nil {
		return "", err
	}
	name := f.Name()
	f.Close()
	if err := os.Remove(name); err != nil {
		return "", err
	}
	return name, nil
}

// copyFile writes a fresh copy of src at dst (which must not exist).
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Entry is one cached jar.
type Entry struct {
	SHA512 string
	Path   string
	Size   int64
}

// Entries lists every entry in the cache. A missing cache is empty.
func (c *Cache) Entries() ([]Entry, error) {
	if c == nil {
		return nil, nil
	}
	var out []Entry
	err := filepath.WalkDir(c.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() || normalise(d.Name()) == "" {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		out = append(out, Entry{SHA512: d.Name(), Path: p, Size: fi.Size()})
		return nil
	})
	return out, err
}

// Stats summarises the cache.
type Stats struct {
	Dir     string `json:"dir"`
	Entries int    `json:"entries"`
	Bytes   int64  `json:"bytes"`
}

// Stats counts the entries and their total size. Hard-linked entries are
// counted at full size even though mods/ shares the blocks.
func (c *Cache) Stats() (Stats, error) {
	st := Stats{Dir: c.Dir()}
	entries, err := c.Entries()
	for _, e := range entries {
		st.Entries++
		st.Bytes += e.Size
	}
	return st, err
}

// Prune removes every entry whose digest keep does not contain and reports
// how many were removed and the bytes they held. Leftover temporary files
// from an interrupted Put are removed as well.
func (c *Cache) Prune(keep map[string]bool) (removed int, freed int64, err error) {
	entries, err := c.Entries()
	if err != nil {
		return 0, 0, err
	}
	for _, e := range entries {
		if keep[e.SHA512] {
			continue
		}
		if rmErr := os.Remove(e.Path); rmErr != nil {
			if err == nil {
				err = rmErr
			}
			continue
		}
		removed++
		freed += e.Size
	}
	if c != nil {
		stray, _ := filepath.Glob(filepath.Join(c.dir, "*", ".modharbor-*"))
		for _, s := range stray {
			_ = os.Remove(s)
		}
	}
	return removed, freed, err
}

// fileSHA512 hashes a file.
func fileSHA512(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha512.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// FileSHA512 hashes the file at path with SHA-512.
func FileSHA512(path string) (string, error) { return fileSHA512(path) }

// syncDir makes a rename into dir durable. Windows cannot fsync a directory
// and does not need to.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	_ = f.Sync()
	return nil
}

// ─── context plumbing ───────────────────────────────────────────────────────

type ctxKey struct{}

type ctxVal struct {
	cache   *Cache
	offline bool
}

// WithCache attaches c (which may be nil, meaning "disabled") and the offline
// flag to ctx, for the download paths in migrate, mrpack and the CLI.
func WithCache(ctx context.Context, c *Cache, offline bool) context.Context {
	return context.WithValue(ctx, ctxKey{}, ctxVal{cache: c, offline: offline})
}

// From returns the cache attached to ctx, or nil.
func From(ctx context.Context) *Cache {
	v, _ := ctx.Value(ctxKey{}).(ctxVal)
	return v.cache
}

// Offline reports whether ctx forbids network downloads.
func Offline(ctx context.Context) bool {
	v, _ := ctx.Value(ctxKey{}).(ctxVal)
	return v.offline
}

// Fetch puts the jar with digest sha512 at dest.
//
// A verified cache entry is linked into place without touching the network.
// Otherwise download is called, which must write dest atomically and verify
// it; the result is then stored in the cache. Storing is best-effort: a cache
// that cannot be written never fails an install. hit reports whether the
// cache served the file.
func Fetch(ctx context.Context, sha, dest string, download func() error) (hit bool, err error) {
	c := From(ctx)
	if c != nil && normalise(sha) != "" {
		if ok, err := c.Link(sha, dest); err == nil && ok {
			return true, nil
		}
	}
	if Offline(ctx) {
		return false, fmt.Errorf("%s: %w", filepath.Base(dest), ErrOffline)
	}
	if err := download(); err != nil {
		return false, err
	}
	if c != nil {
		_, _ = c.Put(dest, sha)
	}
	return false, nil
}
