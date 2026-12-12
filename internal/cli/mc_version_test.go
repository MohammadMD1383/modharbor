package cli

import (
	"strings"
	"testing"
)

// An instance whose Minecraft version cannot be detected must not be updated:
// without a game version every query offers the newest build for any
// Minecraft release.
func TestUnknownMCVersionRefusesToPickBuilds(t *testing.T) {
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, "fabric-custom", map[string][]byte{
		"a.jar": fabricJar(t, "a", "A", "1.0.0", ""),
	})
	writeTestConfig(t, mcDir, fx.API())

	for _, args := range [][]string{
		{"outdated", "fabric-custom"},
		{"update", "fabric-custom", "--dry-run"},
		{"add", "sodium", "fabric-custom", "--dry-run"},
	} {
		out, err := captureCLI(t, args...)
		if err == nil {
			t.Fatalf("%v succeeded without a known Minecraft version\n%s", args, out)
		}
		mustContain(t, err.Error(), "cannot tell which Minecraft version", "--mc-version")
	}
	if n := fx.downloads(); n != 0 {
		t.Errorf("downloaded %d files", n)
	}

	// --mc-version supplies it, and the command then runs.
	out, err := captureCLI(t, "outdated", "fabric-custom", "--mc-version", "26.3")
	if err != nil && strings.Contains(err.Error(), "cannot tell which Minecraft version") {
		t.Fatalf("--mc-version was ignored: %v\n%s", err, out)
	}
}
