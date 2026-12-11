package cli

import (
	"archive/zip"
	"bytes"
	"testing"
)

// zipWith builds an in-memory zip archive with the given entries.
func zipWith(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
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
	return buf.Bytes()
}

// Regression: a garbage file named broken.jar was matched by name to an
// unrelated Modrinth project, and doctor then said that project had no build.
// It must be reported as a corrupt jar and never name-matched.
func TestCorruptJarIsReportedNotNameMatched(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, instID, map[string][]byte{
		"sodium-9.9.9.jar": []byte("garbage, not a zip\n"),
	})
	writeTestConfig(t, mcDir, fx.API())

	out, err := captureCLI(t, "scan", instID, "--json")
	if err != nil {
		t.Fatalf("scan --json: %v\n%s", err, out)
	}
	var rep scanJSON
	decodeJSON(t, out, &rep)
	if len(rep.Mods) != 1 {
		t.Fatalf("mods = %+v", rep.Mods)
	}
	m := rep.Mods[0]
	if !m.Corrupt {
		t.Errorf("corrupt = false, want true\n%s", out)
	}
	if m.ProjectID != "" {
		t.Errorf("a corrupt file was matched to project %q by name", m.ProjectID)
	}

	out, _ = captureCLI(t, "doctor", instID)
	mustContain(t, out, "sodium-9.9.9.jar is not a readable jar")
}
