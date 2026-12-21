package cli

import (
	"archive/zip"
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// envJar builds a Fabric jar that declares an environment ("client",
// "server" or "*").
func envJar(t *testing.T, modID, env string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("fabric.mod.json")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(w, `{"schemaVersion":1,"id":%q,"version":"1.0","name":%q,"environment":%q}`, modID, modID, env)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// sideInstance holds sodium (Modrinth: required on both), a client-only jar
// Modrinth does not know, and a jar that declares nothing at all.
func sideInstance(t *testing.T, id string) (fx *fakeModrinth, mcDir string) {
	t.Helper()
	fx = newFakeModrinth(t)
	mcDir, _ = newTestInstance(t, id, map[string][]byte{
		sodiumOldFile:        []byte(sodiumOldJar),
		"minimap-1.0.jar":    envJar(t, "minimap", "client"),
		"unknownmod-1.0.jar": fabricJar(t, "unknownmod", "Unknown Mod", "1.0", ""),
	})
	writeTestConfig(t, mcDir, fx.API())
	return fx, mcDir
}

func TestListShowsSideColumn(t *testing.T) {
	const instID = "26.3-fabric-mod"
	sideInstance(t, instID)

	out, err := captureCLI(t, "list", instID)
	if err != nil {
		t.Fatalf("list: %v\n%s", err, out)
	}
	mustContain(t, out, "SIDE")
	if line := lineWith(out, sodiumTitle); !strings.Contains(line, "both") {
		t.Errorf("sodium row lacks side \"both\": %q", line)
	}
	if line := lineWith(out, "minimap"); !strings.Contains(line, "client") {
		t.Errorf("minimap row lacks side \"client\": %q", line)
	}
	if line := lineWith(out, "Unknown Mod"); !strings.Contains(line, "?") {
		t.Errorf("unknown mod row lacks side \"?\": %q", line)
	}
}

func TestListJSONIncludesSide(t *testing.T) {
	const instID = "26.3-fabric-mod"
	sideInstance(t, instID)

	out, err := captureCLI(t, "list", instID, "--json")
	if err != nil {
		t.Fatalf("list --json: %v\n%s", err, out)
	}
	var got scanJSON
	decodeJSON(t, out, &got)
	sides := map[string]string{}
	for _, m := range got.Mods {
		sides[m.FileName] = m.Side
	}
	want := map[string]string{
		sodiumOldFile:        "both",
		"minimap-1.0.jar":    "client",
		"unknownmod-1.0.jar": "unknown",
	}
	for file, w := range want {
		if sides[file] != w {
			t.Errorf("%s side = %q, want %q", file, sides[file], w)
		}
	}

	// Offline, the Modrinth answer comes from the state cache the first run
	// filled in.
	out, err = captureCLI(t, "list", instID, "--json", "--offline")
	if err != nil {
		t.Fatalf("list --json --offline: %v\n%s", err, out)
	}
	got = scanJSON{}
	decodeJSON(t, out, &got)
	for _, m := range got.Mods {
		if m.FileName == sodiumOldFile && m.Side != "both" {
			t.Errorf("offline sodium side = %q, want both", m.Side)
		}
	}
}

func TestMigrateSideServerSkipsClientOnlyMods(t *testing.T) {
	_, mcDir := sideInstance(t, "26.3-client")
	addInstance(t, mcDir, "26.3-server")

	out, err := captureCLI(t, "migrate", "26.3-client", "26.3-server",
		"--side", "server", "--copy-unknown", "--dry-run")
	if err != nil {
		t.Fatalf("migrate: %v\n%s", err, out)
	}
	if line := lineWith(out, "minimap"); !strings.Contains(line, "client-only mod; not needed on a server") {
		t.Errorf("minimap not reported as a client-only skip: %q\n%s", line, out)
	}
	mustContain(t, out, "not for this side")
	mustNotContain(t, out, "need a manual decision")

	// --side both keeps it.
	out, err = captureCLI(t, "migrate", "26.3-client", "26.3-server", "--copy-unknown", "--dry-run")
	if err != nil {
		t.Fatalf("migrate: %v\n%s", err, out)
	}
	mustNotContain(t, out, "client-only")
}

func TestMigrateRejectsUnknownSide(t *testing.T) {
	_, mcDir := sideInstance(t, "26.3-client")
	addInstance(t, mcDir, "26.3-server")
	out, err := captureCLI(t, "migrate", "26.3-client", "26.3-server", "--side", "moon", "--dry-run")
	if err == nil {
		t.Fatalf("migrate --side moon succeeded\n%s", out)
	}
}

func TestExportSideServerJSON(t *testing.T) {
	const instID = "26.3-fabric-mod"
	sideInstance(t, instID)
	dir := filepath.Join(t.TempDir(), "packs")

	out, err := captureCLI(t, "export", dir, instID, "--side", "server", "--json", "--include-overrides=false")
	if err != nil {
		t.Fatalf("export: %v\n%s", err, out)
	}
	var got exportJSON
	decodeJSON(t, out, &got)
	if got.Side != "server" {
		t.Errorf("side = %q, want server", got.Side)
	}
	if len(got.Skipped) != 1 || got.Skipped[0].File != "minimap-1.0.jar" ||
		!strings.Contains(got.Skipped[0].Reason, "client-only") {
		t.Errorf("skipped = %+v, want only minimap-1.0.jar as client-only", got.Skipped)
	}
	// sodium by URL, the undeclared jar as an override.
	if got.Resolved != 1 || got.Overrides != 1 {
		t.Errorf("resolved=%d overrides=%d, want 1 and 1", got.Resolved, got.Overrides)
	}
}
