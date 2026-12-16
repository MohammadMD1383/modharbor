package cli

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/MohammadMD1383/modharbor/internal/version"
)

type fakeRelease struct {
	srv       *httptest.Server
	mu        sync.Mutex
	downloads []string
	corrupt   bool
	rateLimit bool
	auth      []string
}

func releaseArchive(t *testing.T, goos string, payload []byte) (string, []byte) {
	t.Helper()
	bin := "modharbor"
	var buf bytes.Buffer
	if goos == "windows" {
		bin = "modharbor.exe"
		zw := zip.NewWriter(&buf)
		w, _ := zw.Create(bin)
		_, _ = w.Write(payload)
		_ = zw.Close()
	} else {
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		_ = tw.WriteHeader(&tar.Header{Name: bin, Mode: 0o755, Size: int64(len(payload)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(payload)
		_ = tw.Close()
		_ = gz.Close()
	}
	return bin, buf.Bytes()
}

// newFakeRelease serves releases/latest and releases/tags/<tag> for v0.4.0,
// with one archive per platform, plus checksums.txt.
func newFakeRelease(t *testing.T) *fakeRelease {
	t.Helper()
	f := &fakeRelease{}
	mux := http.NewServeMux()
	var archives = map[string][]byte{}
	var sums strings.Builder
	for _, p := range [][2]string{{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "amd64"}, {"darwin", "arm64"}, {"windows", "amd64"}, {"windows", "arm64"}} {
		ext := "tar.gz"
		if p[0] == "windows" {
			ext = "zip"
		}
		name := fmt.Sprintf("modharbor_0.4.0_%s_%s.%s", p[0], p[1], ext)
		_, data := releaseArchive(t, p[0], []byte("NEW-BINARY-"+p[0]+"-"+p[1]))
		archives[name] = data
		sum := sha256.Sum256(data)
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(sum[:]), name)
	}
	release := func() map[string]any {
		assets := []map[string]any{{"name": "checksums.txt", "browser_download_url": f.srv.URL + "/dl/checksums.txt"}}
		for name, data := range archives {
			assets = append(assets, map[string]any{"name": name, "browser_download_url": f.srv.URL + "/dl/" + name, "size": len(data)})
		}
		return map[string]any{"tag_name": "v0.4.0", "assets": assets}
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		limited := f.rateLimit
		corrupt := f.corrupt
		if strings.HasPrefix(r.URL.Path, "/dl/") {
			f.downloads = append(f.downloads, strings.TrimPrefix(r.URL.Path, "/dl/"))
		}
		f.mu.Unlock()
		if limited {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch {
		case r.URL.Path == "/repos/MohammadMD1383/modharbor/releases/latest",
			r.URL.Path == "/repos/MohammadMD1383/modharbor/releases/tags/v0.4.0":
			_ = json.NewEncoder(w).Encode(release())
		case r.URL.Path == "/dl/checksums.txt":
			_, _ = w.Write([]byte(sums.String()))
		case strings.HasPrefix(r.URL.Path, "/dl/"):
			data, ok := archives[strings.TrimPrefix(r.URL.Path, "/dl/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			if corrupt {
				data = append([]byte("tampered"), data...)
			}
			_, _ = w.Write(data)
		default:
			http.NotFound(w, r)
		}
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeRelease) downloaded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.downloads...)
}

// fakeInstall writes a stand-in executable and points self-update at it.
func fakeInstall(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "modharbor"
	if runtime.GOOS == "windows" {
		name = "modharbor.exe"
	}
	exe := filepath.Join(dir, name)
	if err := os.WriteFile(exe, []byte("OLD-BINARY"), 0o750); err != nil {
		t.Fatal(err)
	}
	prevExe, prevAPI, prevVer := executablePath, selfUpdateAPI, version.Version
	executablePath = func() (string, error) { return exe, nil }
	t.Cleanup(func() { executablePath, selfUpdateAPI, version.Version = prevExe, prevAPI, prevVer })
	return exe
}

func useRelease(t *testing.T, f *fakeRelease, current string) {
	t.Helper()
	selfUpdateAPI = f.srv.URL
	version.Version = current
	t.Setenv("GITHUB_TOKEN", "")
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func wantBinary() string {
	return "NEW-BINARY-" + runtime.GOOS + "-" + runtime.GOARCH
}

func TestSelfUpdateInstallsTheArchiveForThisPlatform(t *testing.T) {
	f := newFakeRelease(t)
	exe := fakeInstall(t, filepath.Join(t.TempDir(), "bin"))
	useRelease(t, f, "0.3.0")

	out, err := captureCLI(t, "self-update", "--yes")
	if err != nil {
		t.Fatalf("self-update: %v\n%s", err, out)
	}
	if got := readFile(t, exe); got != wantBinary() {
		t.Errorf("installed %q, want %q", got, wantBinary())
	}
	ext := "tar.gz"
	if runtime.GOOS == "windows" {
		ext = "zip"
	}
	want := fmt.Sprintf("modharbor_0.4.0_%s_%s.%s", runtime.GOOS, runtime.GOARCH, ext)
	for _, d := range f.downloaded() {
		if d != "checksums.txt" && d != want {
			t.Errorf("downloaded %s, want only %s", d, want)
		}
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(exe)
		if fi.Mode().Perm() != 0o750 {
			t.Errorf("mode = %o, want 750 preserved", fi.Mode().Perm())
		}
	}
	// On Windows the replaced executable stays as <exe>.old until the next run.
	wantFiles := 1
	if runtime.GOOS == "windows" {
		wantFiles = 2
		if got := readFile(t, exe+".old"); got != "OLD-BINARY" {
			t.Errorf(".old = %q, want the previous binary", got)
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(exe))
	if len(entries) != wantFiles {
		t.Errorf("leftover files in install dir: %v", entries)
	}
}

func TestSelfUpdateAbortsOnChecksumMismatch(t *testing.T) {
	f := newFakeRelease(t)
	f.corrupt = true
	exe := fakeInstall(t, filepath.Join(t.TempDir(), "bin"))
	useRelease(t, f, "0.3.0")

	out, err := captureCLI(t, "self-update", "--yes")
	if err == nil {
		t.Fatalf("expected a checksum error, got success:\n%s", out)
	}
	if !strings.Contains(err.Error(), "checksum mismatch") {
		t.Errorf("error = %v, want checksum mismatch", err)
	}
	if got := readFile(t, exe); got != "OLD-BINARY" {
		t.Errorf("binary changed to %q despite mismatch", got)
	}
}

func TestSelfUpdateCheckExitCodes(t *testing.T) {
	f := newFakeRelease(t)
	fakeInstall(t, filepath.Join(t.TempDir(), "bin"))
	useRelease(t, f, "0.3.0")

	code, stdout, _ := executeCLI(t, "self-update", "--check")
	if code != 1 || !strings.Contains(stdout, "v0.4.0 is available") {
		t.Errorf("outdated --check: code %d, out %q; want 1 and availability", code, stdout)
	}
	code, stdout, _ = executeCLI(t, "self-update", "--check", "--json")
	var res selfUpdateResult
	decodeJSON(t, stdout, &res)
	if code != 1 || !res.UpdateAvailable {
		t.Errorf("outdated --check --json: code %d, %+v", code, res)
	}

	version.Version = "0.4.0"
	code, stdout, _ = executeCLI(t, "self-update", "--check")
	if code != 0 || !strings.Contains(stdout, "up to date") {
		t.Errorf("current --check: code %d, out %q; want 0 and up to date", code, stdout)
	}
	if len(f.downloaded()) != 0 {
		t.Errorf("--check downloaded %v", f.downloaded())
	}
}

func TestSelfUpdateUpToDateChangesNothing(t *testing.T) {
	f := newFakeRelease(t)
	exe := fakeInstall(t, filepath.Join(t.TempDir(), "bin"))
	useRelease(t, f, "0.4.0")
	out, err := captureCLI(t, "self-update", "--yes")
	if err != nil {
		t.Fatalf("self-update: %v\n%s", err, out)
	}
	if !strings.Contains(out, "already installed") {
		t.Errorf("output %q does not say it is already installed", out)
	}
	if readFile(t, exe) != "OLD-BINARY" || len(f.downloaded()) != 0 {
		t.Errorf("up-to-date run changed the binary or downloaded %v", f.downloaded())
	}
}

func TestSelfUpdateRefusesPackageManagedBinary(t *testing.T) {
	f := newFakeRelease(t)
	for _, tc := range []struct{ dir, hint string }{
		{filepath.Join("homebrew", "Cellar", "modharbor", "0.3.0", "bin"), "brew upgrade modharbor"},
		{filepath.Join("scoop", "apps", "modharbor", "current"), "scoop update modharbor"},
	} {
		exe := fakeInstall(t, filepath.Join(t.TempDir(), tc.dir))
		useRelease(t, f, "0.3.0")
		code, stdout, stderr := executeCLI(t, "self-update", "--yes")
		if code == 0 {
			t.Errorf("%s: expected refusal, exit 0\n%s%s", tc.dir, stdout, stderr)
		}
		if !strings.Contains(stdout+stderr, tc.hint) {
			t.Errorf("%s: output does not suggest %q:\n%s%s", tc.dir, tc.hint, stdout, stderr)
		}
		if readFile(t, exe) != "OLD-BINARY" {
			t.Errorf("%s: package-managed binary was replaced", tc.dir)
		}
	}

	gopath := t.TempDir()
	exe := fakeInstall(t, filepath.Join(gopath, "bin"))
	useRelease(t, f, "0.3.0")
	t.Setenv("GOPATH", gopath)
	t.Setenv("GOBIN", "")
	code, stdout, stderr := executeCLI(t, "self-update", "--yes")
	if code == 0 || !strings.Contains(stdout+stderr, "go install") {
		t.Errorf("GOPATH/bin: code %d, output:\n%s%s", code, stdout, stderr)
	}
	if readFile(t, exe) != "OLD-BINARY" {
		t.Error("go install binary was replaced")
	}

	// --force overrides the refusal.
	if out, err := captureCLI(t, "self-update", "--yes", "--force"); err != nil {
		t.Fatalf("--force: %v\n%s", err, out)
	}
	if readFile(t, exe) != wantBinary() {
		t.Error("--force did not replace the binary")
	}
}

func TestSelfUpdateDevBuildNeedsVersion(t *testing.T) {
	f := newFakeRelease(t)
	exe := fakeInstall(t, filepath.Join(t.TempDir(), "bin"))
	useRelease(t, f, "dev")

	if _, err := captureCLI(t, "self-update", "--yes"); err == nil || !strings.Contains(err.Error(), "--version") {
		t.Errorf("dev build: err = %v, want refusal mentioning --version", err)
	}
	if readFile(t, exe) != "OLD-BINARY" {
		t.Fatal("dev build was replaced without --version")
	}
	if out, err := captureCLI(t, "self-update", "--yes", "--version", "v0.4.0"); err != nil {
		t.Fatalf("dev build with --version: %v\n%s", err, out)
	}
	if readFile(t, exe) != wantBinary() {
		t.Error("--version did not install the requested release")
	}
}

func TestSelfUpdateReportsRateLimitAndSendsToken(t *testing.T) {
	f := newFakeRelease(t)
	fakeInstall(t, filepath.Join(t.TempDir(), "bin"))
	useRelease(t, f, "0.3.0")
	f.rateLimit = true
	_, err := captureCLI(t, "self-update", "--check")
	if err == nil || !strings.Contains(err.Error(), "rate limit") || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
		t.Errorf("err = %v, want a rate limit error mentioning GITHUB_TOKEN", err)
	}

	f.rateLimit = false
	t.Setenv("GITHUB_TOKEN", "tok123")
	_, _, _ = executeCLI(t, "self-update", "--check")
	f.mu.Lock()
	defer f.mu.Unlock()
	found := false
	for _, a := range f.auth {
		if a == "Bearer tok123" {
			found = true
		}
	}
	if !found {
		t.Errorf("GITHUB_TOKEN was not sent: %v", f.auth)
	}
}

func TestSelfUpdateReportsNoWritePermission(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission bits are not enforced here")
	}
	f := newFakeRelease(t)
	dir := filepath.Join(t.TempDir(), "bin")
	exe := fakeInstall(t, dir)
	useRelease(t, f, "0.3.0")
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	_, err := captureCLI(t, "self-update", "--yes")
	if err == nil || !strings.Contains(err.Error(), "no write permission") {
		t.Errorf("err = %v, want no write permission", err)
	}
	if readFile(t, exe) != "OLD-BINARY" {
		t.Error("binary changed")
	}
}
