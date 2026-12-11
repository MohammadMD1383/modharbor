package cli

import (
	"strings"
	"testing"
)

// Regression: update's plan table was fed every engine result, so mods that
// were already current and jars with no upstream match were listed as "to
// update" and counted. Only the real update may appear.
func TestUpdateDryRunTableListsOnlyRealUpdates(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, instID, map[string][]byte{
		sodiumOldFile:      []byte(sodiumOldJar),
		"frobnitz-1.0.jar": fabricJar(t, "frobnitz", "Frobnitz Local Tweaks", "1.0", ""),
	})
	writeTestConfig(t, mcDir, fx.API())

	out, err := captureCLI(t, "update", instID, "--dry-run")
	if err != nil {
		t.Fatalf("update --dry-run: %v\n%s", err, out)
	}
	if strings.Contains(out, "2 ") && strings.Contains(out, "to update") && strings.Contains(out, "Frobnitz") {
		t.Errorf("the unmatched jar was listed as an update\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "Frobnitz") && strings.Contains(line, "→") {
			t.Errorf("unmatched jar shown as an update row: %q\n%s", line, out)
		}
		if strings.Contains(line, "to update") && !strings.Contains(line, "1") {
			t.Errorf("update count line = %q, want 1\n%s", line, out)
		}
	}
	mustContain(t, out, "Sodium")
}
