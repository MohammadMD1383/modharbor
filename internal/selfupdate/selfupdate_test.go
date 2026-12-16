package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestArchiveNamePerPlatform(t *testing.T) {
	cases := map[[2]string]string{
		{"linux", "amd64"}:   "modharbor_0.4.0_linux_amd64.tar.gz",
		{"linux", "arm64"}:   "modharbor_0.4.0_linux_arm64.tar.gz",
		{"darwin", "arm64"}:  "modharbor_0.4.0_darwin_arm64.tar.gz",
		{"windows", "amd64"}: "modharbor_0.4.0_windows_amd64.zip",
	}
	for p, want := range cases {
		if got := ArchiveName("v0.4.0", p[0], p[1]); got != want {
			t.Errorf("ArchiveName(%s/%s) = %s, want %s", p[0], p[1], got, want)
		}
	}
}

func TestSelectAssetPicksPlatformArchive(t *testing.T) {
	rel := &Release{TagName: "v0.4.0", Assets: []Asset{
		{Name: "modharbor_0.4.0_linux_amd64.tar.gz"},
		{Name: "modharbor_0.4.0_linux_arm64.tar.gz"},
		{Name: "modharbor_0.4.0_windows_arm64.zip"},
		{Name: "checksums.txt"},
	}}
	a, c, err := SelectAsset(rel, "linux", "arm64")
	if err != nil || a.Name != "modharbor_0.4.0_linux_arm64.tar.gz" || c.Name != "checksums.txt" {
		t.Errorf("linux/arm64: %s %s %v", a.Name, c.Name, err)
	}
	a, _, err = SelectAsset(rel, "windows", "arm64")
	if err != nil || a.Name != "modharbor_0.4.0_windows_arm64.zip" {
		t.Errorf("windows/arm64: %s %v", a.Name, err)
	}
	if _, _, err := SelectAsset(rel, "darwin", "amd64"); err == nil {
		t.Error("missing archive should be an error")
	}
	rel.Assets = rel.Assets[:3]
	if _, _, err := SelectAsset(rel, "linux", "amd64"); err == nil {
		t.Error("missing checksums.txt should be an error")
	}
}

func TestVerifyChecksum(t *testing.T) {
	data := []byte("archive")
	sum := sha256.Sum256(data)
	sums := fmt.Sprintf("%s  modharbor_0.4.0_linux_amd64.tar.gz\n", hex.EncodeToString(sum[:]))
	if err := VerifyChecksum([]byte(sums), "modharbor_0.4.0_linux_amd64.tar.gz", data); err != nil {
		t.Errorf("valid checksum rejected: %v", err)
	}
	if err := VerifyChecksum([]byte(sums), "modharbor_0.4.0_linux_amd64.tar.gz", []byte("other")); err == nil {
		t.Error("mismatch accepted")
	}
	if err := VerifyChecksum([]byte(sums), "missing.tar.gz", data); err == nil {
		t.Error("missing entry accepted")
	}
}

func TestExtractBinary(t *testing.T) {
	var tb bytes.Buffer
	gz := gzip.NewWriter(&tb)
	tw := tar.NewWriter(gz)
	for _, f := range []struct{ name, body string }{{"README.md", "readme"}, {"modharbor", "ELF"}} {
		_ = tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o755, Size: int64(len(f.body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(f.body))
	}
	_ = tw.Close()
	_ = gz.Close()
	if got, err := ExtractBinary("modharbor_0.4.0_linux_amd64.tar.gz", tb.Bytes(), "linux"); err != nil || string(got) != "ELF" {
		t.Errorf("tar: %q %v", got, err)
	}

	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	w, _ := zw.Create("modharbor.exe")
	_, _ = w.Write([]byte("PE"))
	_ = zw.Close()
	if got, err := ExtractBinary("modharbor_0.4.0_windows_amd64.zip", zb.Bytes(), "windows"); err != nil || string(got) != "PE" {
		t.Errorf("zip: %q %v", got, err)
	}
}

func TestReplaceKeepsPermissionsAndIsAtomic(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "modharbor")
	if err := os.WriteFile(exe, []byte("old"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := Replace(exe, []byte("new"), "linux"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(exe)
	fi, _ := os.Stat(exe)
	if string(got) != "new" {
		t.Errorf("content = %q", got)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o750 {
		t.Errorf("mode = %o, want 750", fi.Mode().Perm())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("temp file left behind: %v", entries)
	}
}

func TestWindowsReplaceMovesOldAsideAndNextRunCleansIt(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "modharbor.exe")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Replace(exe, []byte("new"), "windows"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(exe); string(got) != "new" {
		t.Errorf("exe = %q", got)
	}
	if got, err := os.ReadFile(exe + ".old"); err != nil || string(got) != "old" {
		t.Errorf(".old = %q %v", got, err)
	}
	CleanupOld(exe)
	if _, err := os.Stat(exe + ".old"); !os.IsNotExist(err) {
		t.Error(".old not cleaned up")
	}
}

func TestDetectPackageManager(t *testing.T) {
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	noPacman := func(string) bool { return false }
	cases := []struct {
		exe, goos, want string
		env             map[string]string
	}{
		{"/opt/homebrew/Cellar/modharbor/0.3.0/bin/modharbor", "darwin", "Homebrew", nil},
		{`C:\Users\me\scoop\apps\modharbor\current\modharbor.exe`, "windows", "Scoop", nil},
		{"/home/me/go/bin/modharbor", "linux", "go install", map[string]string{"HOME": "/home/me"}},
		{"/custom/gobin/modharbor", "linux", "go install", map[string]string{"GOBIN": "/custom/gobin", "HOME": "/home/me"}},
		{"/home/me/.local/bin/modharbor", "linux", "", map[string]string{"HOME": "/home/me"}},
		{"/usr/local/bin/modharbor", "linux", "", map[string]string{"HOME": "/home/me"}},
	}
	for _, c := range cases {
		got := DetectPackageManager(c.exe, c.goos, env(c.env), noPacman)
		name := ""
		if got != nil {
			name = got.Name
		}
		if name != c.want {
			t.Errorf("%s: got %q, want %q", c.exe, name, c.want)
		}
	}
	if got := DetectPackageManager("/usr/bin/modharbor", "linux", env(nil), func(string) bool { return true }); got == nil || got.Name != "pacman" {
		t.Errorf("/usr/bin owned by pacman: %+v", got)
	}
	if got := DetectPackageManager("/usr/bin/modharbor", "linux", env(nil), noPacman); got != nil {
		t.Errorf("/usr/bin not owned by pacman: %+v", got)
	}
}
