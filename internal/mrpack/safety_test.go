package mrpack

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeRelPathRejectsEscapes(t *testing.T) {
	bad := []string{
		"overrides/../../evil.txt",
		"../evil.txt",
		"mods/../../evil.jar",
		`mods\..\..\evil.jar`,
		`overrides\..\..\..\evil`,
		"/etc/passwd",
		`\windows\evil`,
		"C:/Windows/evil.dll",
		`C:\evil`,
		"",
		".",
	}
	for _, p := range bad {
		if got, err := safeRelPath(p); err == nil {
			t.Errorf("safeRelPath(%q) = %q, want an error", p, got)
		}
	}
	good := map[string]string{
		"mods/sodium.jar":              "mods/sodium.jar",
		`mods\sodium.jar`:              "mods/sodium.jar",
		"./overrides/config/a.json":    "overrides/config/a.json",
		"overrides/config//b.json":     "overrides/config/b.json",
		"overrides/a..b/notparent.txt": "overrides/a..b/notparent.txt",
	}
	for in, want := range good {
		got, err := safeRelPath(in)
		if err != nil || got != want {
			t.Errorf("safeRelPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestCheckDownloadURLAllowList(t *testing.T) {
	ok := []string{
		"https://cdn.modrinth.com/data/AANobbMI/versions/x/sodium.jar",
		"https://github.com/o/r/releases/download/v1/x.jar",
		"https://raw.githubusercontent.com/o/r/main/x.jar",
		"https://gitlab.com/o/r/-/raw/main/x.jar",
		"http://127.0.0.1:8080/x.jar",
		"http://localhost/x.jar",
	}
	for _, u := range ok {
		if err := checkDownloadURL(u); err != nil {
			t.Errorf("checkDownloadURL(%q) = %v, want nil", u, err)
		}
	}
	bad := []string{
		"https://evil.example.com/x.jar",
		"http://cdn.modrinth.com/x.jar", // spec hosts need https
		"https://cdn.modrinth.com.evil.example/x.jar",
		"file:///etc/passwd",
		"ftp://github.com/x.jar",
	}
	for _, u := range bad {
		if err := checkDownloadURL(u); err == nil {
			t.Errorf("checkDownloadURL(%q) = nil, want an error", u)
		}
	}
}

// writeRawPack builds an archive byte for byte, so entries can carry names
// that a well-behaved writer would never produce.
func writeRawPack(t *testing.T, entries map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "evil.mrpack")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

const safeIndex = `{"formatVersion":1,"game":"minecraft","versionId":"1","name":"evil","files":[],"dependencies":{"minecraft":"26.1"}}`

// Regression: an override entry named "overrides/../../x" was written outside
// the instance directory on import.
func TestLoadRejectsZipSlipOverride(t *testing.T) {
	root := t.TempDir()
	victim := filepath.Join(root, "victim.txt")
	p := writeRawPack(t, map[string]string{
		IndexName:                       safeIndex,
		"overrides/../../../victim.txt": "pwned",
	})
	pack, err := Load(p)
	if err == nil {
		inst := filepath.Join(root, "a", "b", "inst")
		_, _, ierr := Install(context.Background(), nil, pack, filepath.Join(inst, "mods"), inst, true)
		t.Fatalf("Load accepted a traversal entry (install err: %v)", ierr)
	}
	if !strings.Contains(err.Error(), "escapes") {
		t.Errorf("error = %v, want it to name the escape", err)
	}
	if _, statErr := os.Stat(victim); statErr == nil {
		t.Fatal("a file was written outside the instance")
	}
}

func TestLoadRejectsBackslashManifestPath(t *testing.T) {
	idx := `{"formatVersion":1,"game":"minecraft","versionId":"1","name":"evil","files":[` +
		`{"path":"mods\\..\\..\\evil.jar","hashes":{"sha1":"00"},"downloads":["https://cdn.modrinth.com/x.jar"],"fileSize":1}` +
		`],"dependencies":{"minecraft":"26.1"}}`
	p := writeRawPack(t, map[string]string{IndexName: idx})
	if _, err := Load(p); err == nil {
		t.Fatal("Load accepted a backslash traversal path")
	}
}

func TestInstallRefusesDisallowedDownloadHost(t *testing.T) {
	isolateEnv(t)
	idx := `{"formatVersion":1,"game":"minecraft","versionId":"1","name":"evil","files":[` +
		`{"path":"mods/x.jar","hashes":{"sha1":"0000000000000000000000000000000000000000"},"downloads":["https://evil.example.com/x.jar"],"fileSize":1}` +
		`],"dependencies":{"minecraft":"26.1"}}`
	pack, err := Load(writeRawPack(t, map[string]string{IndexName: idx}))
	if err != nil {
		t.Fatal(err)
	}
	inst := t.TempDir()
	_, _, err = Install(context.Background(), nil, pack, filepath.Join(inst, "mods"), inst, false)
	if err == nil || !strings.Contains(err.Error(), "allow-list") {
		t.Fatalf("Install err = %v, want an allow-list refusal", err)
	}
}
