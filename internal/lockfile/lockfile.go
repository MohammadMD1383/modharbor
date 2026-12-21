// Package lockfile reads, writes and compares modharbor.lock, the per-instance
// record of exactly which jars an instance's mods/ folder should hold.
//
// The lock lives in the instance folder, next to mods/. It is plain,
// deterministic JSON (entries sorted by file name, no timestamps) so that it
// diffs cleanly and can be committed to git or handed to a friend.
package lockfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// FileName is the lock's name inside the instance folder.
const FileName = "modharbor.lock"

// Version is the format version this build writes and the newest it reads.
const Version = 1

// Lock is the document.
type Lock struct {
	// LockfileVersion guards against reading a newer, incompatible format.
	LockfileVersion int `json:"lockfileVersion"`
	// Minecraft and Loader describe the instance the lock was written for.
	// They are informational: sync does not refuse a different instance.
	Minecraft string `json:"minecraft,omitempty"`
	Loader    string `json:"loader,omitempty"`
	// Mods are the pinned jars, sorted by file name.
	Mods []Mod `json:"mods"`
}

// Mod pins one jar.
type Mod struct {
	// File is the jar's name inside mods/.
	File string `json:"file"`
	// Title is the human-readable mod name, for people reading the lock.
	Title string `json:"title,omitempty"`
	// Provider is where the jar can be downloaded from ("modrinth").
	Provider string `json:"provider,omitempty"`
	// ProjectID, VersionID and VersionNumber identify the upstream release.
	ProjectID     string `json:"projectId,omitempty"`
	VersionID     string `json:"versionId,omitempty"`
	VersionNumber string `json:"versionNumber,omitempty"`
	// SHA1 and SHA512 are the jar's digests. SHA512 is authoritative.
	SHA1   string `json:"sha1"`
	SHA512 string `json:"sha512"`
	// Size is the jar's length in bytes.
	Size int64 `json:"size"`
	// URL is a direct download link for exactly these bytes.
	URL string `json:"url,omitempty"`
	// Local marks a jar with no known upstream file (a private build, or a
	// jar only matched by name). sync can restore it from the jar cache but
	// never downloads it.
	Local bool `json:"local,omitempty"`
}

// Path is the lock's location for an instance folder.
func Path(instanceDir string) string { return filepath.Join(instanceDir, FileName) }

// Exists reports whether instanceDir has a lock.
func Exists(instanceDir string) bool {
	fi, err := os.Stat(Path(instanceDir))
	return err == nil && fi.Mode().IsRegular()
}

// Read loads and validates a lock.
func Read(path string) (*Lock, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var l Lock
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	l.Normalise()
	if err := l.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &l, nil
}

// Validate checks that the lock is safe to act on. A lock can come from
// someone else, so every file name must stay inside mods/ and every URL must
// be one modharbor is willing to fetch.
func (l *Lock) Validate() error {
	if l.LockfileVersion < 1 {
		return errors.New("missing lockfileVersion")
	}
	if l.LockfileVersion > Version {
		return fmt.Errorf("lockfileVersion %d is newer than this modharbor understands (%d); update modharbor", l.LockfileVersion, Version)
	}
	seen := map[string]bool{}
	for i, m := range l.Mods {
		if err := checkFileName(m.File); err != nil {
			return fmt.Errorf("mods[%d]: %w", i, err)
		}
		key := foldName(m.File)
		if seen[key] {
			return fmt.Errorf("mods[%d]: %s is listed twice", i, m.File)
		}
		seen[key] = true
		if !isHex(m.SHA512, 128) {
			return fmt.Errorf("mods[%d] (%s): sha512 must be 128 hex digits", i, m.File)
		}
		if m.SHA1 != "" && !isHex(m.SHA1, 40) {
			return fmt.Errorf("mods[%d] (%s): sha1 must be 40 hex digits", i, m.File)
		}
		if m.URL != "" {
			if err := CheckURL(m.URL); err != nil {
				return fmt.Errorf("mods[%d] (%s): %w", i, m.File, err)
			}
		}
	}
	return nil
}

// checkFileName rejects anything but a plain jar name.
func checkFileName(name string) error {
	switch {
	case name == "":
		return errors.New("empty file name")
	case strings.ContainsAny(name, `/\:`) || name == "." || name == ".." || strings.HasPrefix(name, "."):
		return fmt.Errorf("file name %q must be a plain name inside mods/", name)
	case !strings.HasSuffix(strings.ToLower(name), ".jar"):
		return fmt.Errorf("file name %q is not a .jar", name)
	}
	return nil
}

// CheckURL accepts https URLs, and plain http only for a loopback host.
func CheckURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid url %q: %w", raw, err)
	}
	if u.Scheme == "https" && u.Host != "" {
		return nil
	}
	host := u.Hostname()
	if u.Scheme == "http" {
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return fmt.Errorf("url %q is not https", raw)
}

func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// foldName is the comparison key for file names: case-insensitive where the
// filesystem usually is.
func foldName(n string) string {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.ToLower(n)
	}
	return n
}

// Normalise sorts the entries and lower-cases the digests so that the same
// folder always produces the same bytes.
func (l *Lock) Normalise() {
	if l.LockfileVersion == 0 {
		l.LockfileVersion = Version
	}
	for i := range l.Mods {
		l.Mods[i].SHA1 = strings.ToLower(l.Mods[i].SHA1)
		l.Mods[i].SHA512 = strings.ToLower(l.Mods[i].SHA512)
	}
	sort.Slice(l.Mods, func(i, j int) bool { return l.Mods[i].File < l.Mods[j].File })
	if l.Mods == nil {
		l.Mods = []Mod{}
	}
}

// Marshal renders the lock exactly as Write stores it.
func (l *Lock) Marshal() ([]byte, error) {
	l.Normalise()
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Write stores the lock atomically.
func Write(path string, l *Lock) error {
	l.Normalise()
	if err := l.Validate(); err != nil {
		return err
	}
	b, err := l.Marshal()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".modharbor-lock-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, 0o644); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// Find returns the entry for a file name.
func (l *Lock) Find(file string) (Mod, bool) {
	key := foldName(file)
	for _, m := range l.Mods {
		if foldName(m.File) == key {
			return m, true
		}
	}
	return Mod{}, false
}

// Plan is the difference between a lock and a mods folder.
type Plan struct {
	// OK are pinned jars already present with the right bytes.
	OK []Mod
	// Missing are pinned jars with no file of that name.
	Missing []Mod
	// Mismatch are pinned jars whose file exists with different bytes.
	Mismatch []Mod
	// Extra are jar names in mods/ that the lock does not list.
	Extra []string
}

// InSync reports whether nothing needs to change.
func (p Plan) InSync() bool {
	return len(p.Missing) == 0 && len(p.Mismatch) == 0 && len(p.Extra) == 0
}

// Diff compares the lock with present, which maps every jar name in mods/ to
// its SHA-512.
func Diff(l *Lock, present map[string]string) Plan {
	var p Plan
	byKey := map[string]string{}
	for name := range present {
		byKey[foldName(name)] = name
	}
	pinned := map[string]bool{}
	for _, m := range l.Mods {
		key := foldName(m.File)
		pinned[key] = true
		name, ok := byKey[key]
		switch {
		case !ok:
			p.Missing = append(p.Missing, m)
		case strings.EqualFold(present[name], m.SHA512):
			p.OK = append(p.OK, m)
		default:
			p.Mismatch = append(p.Mismatch, m)
		}
	}
	for name := range present {
		if !pinned[foldName(name)] {
			p.Extra = append(p.Extra, name)
		}
	}
	sort.Strings(p.Extra)
	return p
}
