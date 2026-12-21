package lockfile

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var (
	shaA = strings.Repeat("a", 128)
	shaB = strings.Repeat("b", 128)
	shaC = strings.Repeat("c", 128)
)

func TestWriteReadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	in := &Lock{
		LockfileVersion: Version,
		Minecraft:       "26.3",
		Loader:          "fabric",
		Mods: []Mod{
			{File: "zeta.jar", SHA1: strings.Repeat("1", 40), SHA512: strings.ToUpper(shaB), Size: 3, Local: true},
			{File: "alpha.jar", Provider: "modrinth", ProjectID: "P", VersionID: "V", VersionNumber: "1.0",
				SHA1: strings.Repeat("2", 40), SHA512: shaA, Size: 5, URL: "https://cdn.modrinth.com/data/x/alpha.jar"},
		},
	}
	if err := Write(Path(dir), in); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if !Exists(dir) {
		t.Fatal("Exists = false after Write")
	}
	out, err := Read(Path(dir))
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if out.Mods[0].File != "alpha.jar" || out.Mods[1].SHA512 != shaB {
		t.Errorf("entries were not sorted and normalised: %+v", out.Mods)
	}
	if !reflect.DeepEqual(in, out) {
		t.Errorf("round trip changed the lock:\n in  %+v\n out %+v", in, out)
	}

	// The same lock must always serialise to the same bytes.
	first, _ := os.ReadFile(Path(dir))
	if err := Write(Path(dir), out); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(Path(dir))
	if string(first) != string(second) {
		t.Error("rewriting an unchanged lock changed its bytes")
	}
}

func TestValidateRejectsUnsafeLocks(t *testing.T) {
	good := Mod{File: "a.jar", SHA512: shaA}
	cases := map[string]Mod{
		"traversal":    {File: "../evil.jar", SHA512: shaA},
		"subdir":       {File: "sub/evil.jar", SHA512: shaA},
		"backslash":    {File: `..\evil.jar`, SHA512: shaA},
		"hidden":       {File: ".modharbor-backup.jar", SHA512: shaA},
		"not a jar":    {File: "evil.sh", SHA512: shaA},
		"no sha512":    {File: "a.jar"},
		"bad sha512":   {File: "a.jar", SHA512: "zz"},
		"plain http":   {File: "a.jar", SHA512: shaA, URL: "http://example.com/a.jar"},
		"file scheme":  {File: "a.jar", SHA512: shaA, URL: "file:///etc/passwd"},
		"bad sha1 len": {File: "a.jar", SHA512: shaA, SHA1: "abc"},
	}
	for name, m := range cases {
		l := &Lock{LockfileVersion: Version, Mods: []Mod{m}}
		if err := l.Validate(); err == nil {
			t.Errorf("%s: Validate accepted %+v", name, m)
		}
	}
	dup := &Lock{LockfileVersion: Version, Mods: []Mod{good, good}}
	if err := dup.Validate(); err == nil {
		t.Error("Validate accepted a file listed twice")
	}
	future := &Lock{LockfileVersion: Version + 1}
	if err := future.Validate(); err == nil {
		t.Error("Validate accepted a newer lockfileVersion")
	}
	loop := &Lock{LockfileVersion: Version, Mods: []Mod{{File: "a.jar", SHA512: shaA, URL: "http://127.0.0.1:8080/a.jar"}}}
	if err := loop.Validate(); err != nil {
		t.Errorf("loopback http rejected: %v", err)
	}
}

func TestDiff(t *testing.T) {
	l := &Lock{LockfileVersion: Version, Mods: []Mod{
		{File: "ok.jar", SHA512: shaA},
		{File: "missing.jar", SHA512: shaB},
		{File: "changed.jar", SHA512: shaC},
	}}
	p := Diff(l, map[string]string{
		"ok.jar":      shaA,
		"changed.jar": shaA,
		"extra.jar":   shaB,
	})
	if len(p.OK) != 1 || p.OK[0].File != "ok.jar" {
		t.Errorf("OK = %+v", p.OK)
	}
	if len(p.Missing) != 1 || p.Missing[0].File != "missing.jar" {
		t.Errorf("Missing = %+v", p.Missing)
	}
	if len(p.Mismatch) != 1 || p.Mismatch[0].File != "changed.jar" {
		t.Errorf("Mismatch = %+v", p.Mismatch)
	}
	if !reflect.DeepEqual(p.Extra, []string{"extra.jar"}) {
		t.Errorf("Extra = %v", p.Extra)
	}
	if p.InSync() {
		t.Error("InSync = true")
	}
	if !Diff(l, map[string]string{"ok.jar": shaA, "missing.jar": shaB, "changed.jar": shaC}).InSync() {
		t.Error("an exact match is not InSync")
	}
}

func TestReadMissingIsNotExist(t *testing.T) {
	_, err := Read(filepath.Join(t.TempDir(), FileName))
	if !os.IsNotExist(err) {
		t.Fatalf("err = %v", err)
	}
}
