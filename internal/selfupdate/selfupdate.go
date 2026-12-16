// Package selfupdate replaces the running modharbor binary with a release
// published on GitHub.
package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	// DefaultAPI is the GitHub API root.
	DefaultAPI = "https://api.github.com"
	// Repo is the repository whose releases are installed.
	Repo = "MohammadMD1383/modharbor"

	maxArchive = 256 << 20
)

// Release is the subset of a GitHub release modharbor needs.
type Release struct {
	TagName string  `json:"tag_name"`
	Assets  []Asset `json:"assets"`
}

// Asset is one downloadable release file.
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// Client talks to the GitHub releases API.
type Client struct {
	API   string
	HTTP  *http.Client
	Token string
	UA    string
}

// NewClient builds a client. GITHUB_TOKEN, when set, authenticates requests
// so the much higher authenticated rate limit applies.
func NewClient(api, ua string) *Client {
	if api == "" {
		api = DefaultAPI
	}
	return &Client{
		API:   strings.TrimRight(api, "/"),
		HTTP:  &http.Client{Timeout: 5 * time.Minute},
		Token: os.Getenv("GITHUB_TOKEN"),
		UA:    ua,
	}
}

// RateLimitError is returned when GitHub refuses a request because the
// caller exceeded its API rate limit.
type RateLimitError struct{ Reset string }

func (e *RateLimitError) Error() string {
	msg := "GitHub API rate limit exceeded"
	if e.Reset != "" {
		msg += " (resets at " + e.Reset + ")"
	}
	return msg + "; set GITHUB_TOKEN to a GitHub personal access token and retry"
}

func (c *Client) get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.UA)
	req.Header.Set("Accept", "application/vnd.github+json")
	if c.Token != "" && strings.HasPrefix(url, c.API) {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		if resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.StatusCode == http.StatusTooManyRequests {
			reset := ""
			if s := resp.Header.Get("X-RateLimit-Reset"); s != "" {
				var sec int64
				if _, err := fmt.Sscan(s, &sec); err == nil {
					reset = time.Unix(sec, 0).Local().Format("15:04 MST")
				}
			}
			resp.Body.Close()
			return nil, &RateLimitError{Reset: reset}
		}
	}
	return resp, nil
}

// Latest returns the latest published release.
func (c *Client) Latest(ctx context.Context) (*Release, error) {
	return c.release(ctx, c.API+"/repos/"+Repo+"/releases/latest")
}

// ByTag returns the release for a tag such as "v0.4.0".
func (c *Client) ByTag(ctx context.Context, tag string) (*Release, error) {
	return c.release(ctx, c.API+"/repos/"+Repo+"/releases/tags/"+tag)
}

func (c *Client) release(ctx context.Context, url string) (*Release, error) {
	resp, err := c.get(ctx, url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("release not found on GitHub (%s)", path.Base(url))
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub returned %s while looking up the release", resp.Status)
	}
	var rel Release
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("could not read the GitHub release: %w", err)
	}
	return &rel, nil
}

// NormalizeTag turns "0.4.0" or "v0.4.0" into "v0.4.0".
func NormalizeTag(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	return v
}

// ArchiveName is the goreleaser archive for a release on goos/goarch.
func ArchiveName(tag, goos, goarch string) string {
	ext := "tar.gz"
	if goos == "windows" {
		ext = "zip"
	}
	return fmt.Sprintf("modharbor_%s_%s_%s.%s", strings.TrimPrefix(tag, "v"), goos, goarch, ext)
}

// SelectAsset picks the archive for goos/goarch and the checksums file.
func SelectAsset(rel *Release, goos, goarch string) (archive Asset, checksums Asset, err error) {
	want := ArchiveName(rel.TagName, goos, goarch)
	var haveArchive, haveSums bool
	for _, a := range rel.Assets {
		switch a.Name {
		case want:
			archive, haveArchive = a, true
		case "checksums.txt":
			checksums, haveSums = a, true
		}
	}
	if !haveArchive {
		return archive, checksums, fmt.Errorf("release %s has no archive for %s/%s (expected %s)", rel.TagName, goos, goarch, want)
	}
	if !haveSums {
		return archive, checksums, fmt.Errorf("release %s has no checksums.txt; refusing to install an unverified download", rel.TagName)
	}
	return archive, checksums, nil
}

// Progress receives download progress.
type Progress interface {
	Start(name string, size int64)
	Add(n int)
}

type nopProgress struct{}

func (nopProgress) Start(string, int64) {}
func (nopProgress) Add(int)             {}

// Download fetches url fully into memory, reporting progress.
func (c *Client) Download(ctx context.Context, a Asset, p Progress) ([]byte, error) {
	if p == nil {
		p = nopProgress{}
	}
	resp, err := c.get(ctx, a.URL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("downloading %s: server returned %s", a.Name, resp.Status)
	}
	size := resp.ContentLength
	if size <= 0 {
		size = a.Size
	}
	p.Start(a.Name, size)
	var buf []byte
	chunk := make([]byte, 32<<10)
	for {
		n, rerr := resp.Body.Read(chunk)
		if n > 0 {
			buf = append(buf, chunk[:n]...)
			if len(buf) > maxArchive {
				return nil, fmt.Errorf("downloading %s: file is larger than %d MiB", a.Name, maxArchive>>20)
			}
			p.Add(n)
		}
		if rerr == io.EOF {
			return buf, nil
		}
		if rerr != nil {
			return nil, fmt.Errorf("downloading %s: %w", a.Name, rerr)
		}
	}
}

// VerifyChecksum checks data against the entry for name in checksums.txt.
func VerifyChecksum(checksums []byte, name string, data []byte) error {
	want := ""
	for _, line := range strings.Split(string(checksums), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			want = strings.ToLower(fields[0])
			break
		}
	}
	if want == "" {
		return fmt.Errorf("checksums.txt has no entry for %s; aborting", name)
	}
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	if got != want {
		return fmt.Errorf("checksum mismatch for %s: expected %s, got %s; aborting, the binary was not changed", name, want, got)
	}
	return nil
}

// ExtractBinary returns the modharbor executable from a release archive.
func ExtractBinary(name string, data []byte, goos string) ([]byte, error) {
	binName := "modharbor"
	if goos == "windows" {
		binName = "modharbor.exe"
	}
	if strings.HasSuffix(name, ".zip") {
		zr, err := zip.NewReader(strings.NewReader(string(data)), int64(len(data)))
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", name, err)
		}
		for _, f := range zr.File {
			if path.Base(f.Name) == binName && !f.FileInfo().IsDir() {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return io.ReadAll(io.LimitReader(rc, maxArchive))
			}
		}
		return nil, fmt.Errorf("%s does not contain %s", name, binName)
	}
	gz, err := gzip.NewReader(strings.NewReader(string(data)))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", name, err)
		}
		if h.Typeflag == tar.TypeReg && path.Base(h.Name) == binName {
			return io.ReadAll(io.LimitReader(tr, maxArchive))
		}
	}
	return nil, fmt.Errorf("%s does not contain %s", name, binName)
}

// PackageManager describes an installation owned by a package manager.
type PackageManager struct {
	Name    string
	Command string
}

// DetectPackageManager reports whether exe looks managed by Homebrew, Scoop,
// pacman/AUR or `go install`. probePacman reports whether pacman owns a path;
// nil uses the real pacman.
func DetectPackageManager(exe, goos string, env func(string) string, probePacman func(string) bool) *PackageManager {
	p := strings.ReplaceAll(exe, "\\", "/")
	lower := strings.ToLower(p)
	switch {
	case strings.Contains(p, "/Cellar/") || strings.Contains(p, "/homebrew/") || strings.Contains(lower, "/linuxbrew/"):
		return &PackageManager{Name: "Homebrew", Command: "brew upgrade modharbor"}
	case strings.Contains(lower, "/scoop/apps/") || strings.Contains(lower, "/scoop/shims/"):
		return &PackageManager{Name: "Scoop", Command: "scoop update modharbor"}
	}
	if goos == "linux" && (strings.HasPrefix(p, "/usr/bin/") || strings.HasPrefix(p, "/usr/local/bin/")) {
		if probePacman == nil {
			probePacman = pacmanOwns
		}
		if probePacman(exe) || strings.HasPrefix(p, "/usr/bin/") && pacmanPresent() {
			if probePacman(exe) {
				return &PackageManager{Name: "pacman", Command: "sudo pacman -Syu modharbor   (or your AUR helper, e.g. yay -Syu modharbor)"}
			}
		}
	}
	for _, dir := range goBinDirs(env) {
		if dir != "" && sameDir(filepath.Dir(exe), dir) {
			return &PackageManager{Name: "go install", Command: "go install github.com/MohammadMD1383/modharbor/cmd/modharbor@latest"}
		}
	}
	return nil
}

func goBinDirs(env func(string) string) []string {
	var dirs []string
	if g := env("GOBIN"); g != "" {
		dirs = append(dirs, g)
	}
	if gp := env("GOPATH"); gp != "" {
		for _, d := range filepath.SplitList(gp) {
			dirs = append(dirs, filepath.Join(d, "bin"))
		}
	} else if home := env("HOME"); home != "" {
		dirs = append(dirs, filepath.Join(home, "go", "bin"))
	}
	if up := env("USERPROFILE"); up != "" && env("GOPATH") == "" {
		dirs = append(dirs, filepath.Join(up, "go", "bin"))
	}
	return dirs
}

func sameDir(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	if ra, err := filepath.EvalSymlinks(a); err == nil {
		a = ra
	}
	if rb, err := filepath.EvalSymlinks(b); err == nil {
		b = rb
	}
	return a == b
}

func pacmanPresent() bool {
	_, err := exec.LookPath("pacman")
	return err == nil
}

func pacmanOwns(exe string) bool {
	if !pacmanPresent() {
		return false
	}
	return exec.Command("pacman", "-Qo", exe).Run() == nil
}

// PermissionError means the binary's directory is not writable.
type PermissionError struct {
	Path string
	Err  error
}

func (e *PermissionError) Error() string {
	return fmt.Sprintf("no write permission for %s: %v; re-run with elevated privileges (for example sudo) or install the new release manually", filepath.Dir(e.Path), e.Err)
}

func (e *PermissionError) Unwrap() error { return e.Err }

// CleanupOld removes the "<exe>.old" left behind by a previous update on
// Windows. It is best effort.
func CleanupOld(exe string) {
	_ = os.Remove(exe + ".old")
}

// Replace swaps the executable at exe for data, atomically where the OS
// allows it, keeping the existing file permissions.
func Replace(exe string, data []byte, goos string) error {
	info, err := os.Stat(exe)
	if err != nil {
		return err
	}
	mode := info.Mode().Perm()
	dir := filepath.Dir(exe)
	tmp, err := os.CreateTemp(dir, ".modharbor-update-*")
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return &PermissionError{Path: exe, Err: err}
		}
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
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
	if err := os.Chmod(tmpName, mode); err != nil {
		return err
	}

	if goos == "windows" {
		// Windows cannot overwrite a running executable, but it can rename
		// it. Move the old one aside; the next run deletes it.
		old := exe + ".old"
		_ = os.Remove(old)
		if err := os.Rename(exe, old); err != nil {
			if errors.Is(err, os.ErrPermission) {
				return &PermissionError{Path: exe, Err: err}
			}
			return err
		}
		if err := os.Rename(tmpName, exe); err != nil {
			_ = os.Rename(old, exe)
			if errors.Is(err, os.ErrPermission) {
				return &PermissionError{Path: exe, Err: err}
			}
			return err
		}
		cleanup = false
		return nil
	}

	if err := os.Rename(tmpName, exe); err != nil {
		if errors.Is(err, os.ErrPermission) {
			return &PermissionError{Path: exe, Err: err}
		}
		return err
	}
	cleanup = false
	return nil
}
