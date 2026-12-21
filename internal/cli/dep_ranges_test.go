package cli

import (
	"strings"
	"testing"
)

// Regression: deps/doctor only checked that a dependency was present, so Iris
// needing Sodium 0.9.x next to Sodium 0.8.9 was reported as fine.
func TestDependencyVersionRangesAreChecked(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, instID, map[string][]byte{
		"sodium-0.8.9.jar": fabricJar(t, "sodium", "Sodium", "0.8.9+mc26.3", `{}`),
		"iris-1.9.0.jar":   fabricJar(t, "iris", "Iris", "1.9.0", `{"sodium":"0.9.x"}`),
		"zoom-1.0.0.jar":   fabricJar(t, "zoom", "Zoom", "1.0.0", `{"sodium":">=0.8"}`),
	})
	writeTestConfig(t, mcDir, fx.API())

	out, err := captureCLI(t, "deps", instID, "--json")
	if err != nil {
		t.Fatalf("deps --json: %v\n%s", err, out)
	}
	var doc struct {
		SchemaVersion int      `json:"schemaVersion"`
		Dependencies  []depRow `json:"dependencies"`
	}
	decodeJSON(t, out, &doc)
	if doc.SchemaVersion != JSONSchemaVersion {
		t.Fatalf("schemaVersion = %d", doc.SchemaVersion)
	}
	got := map[string]depRow{}
	for _, r := range doc.Dependencies {
		got[r.Mod+"->"+r.Dep] = r
	}
	if r := got["Iris->sodium"]; r.Satisfied || r.Installed != "0.8.9+mc26.3" {
		t.Errorf("Iris->sodium = %+v, want unsatisfied with installed 0.8.9+mc26.3", r)
	}
	if r := got["Zoom->sodium"]; !r.Satisfied {
		t.Errorf("Zoom->sodium = %+v, want satisfied", r)
	}

	code, stdout, _ := executeCLI(t, "doctor", instID, "--json")
	if code != 1 {
		t.Errorf("doctor exit = %d, want 1 for a version mismatch", code)
	}
	if !strings.Contains(stdout, "Iris needs a different version of sodium") || !strings.Contains(stdout, "0.9.x") {
		t.Errorf("doctor did not report the range mismatch:\n%s", stdout)
	}
}
