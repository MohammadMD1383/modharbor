package cli

import (
	"path/filepath"
	"testing"
)

// Regression: a missing ~/.minecraft surfaced as a bare
// "stat ...: no such file or directory".
func TestMissingMinecraftDirFailsWithGuidance(t *testing.T) {
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, "26.3-fabric-mod", nil)
	writeTestConfig(t, mcDir, fx.API())
	missing := filepath.Join(t.TempDir(), "nope")

	for _, args := range [][]string{
		{"--minecraft", missing, "instances"},
		{"--minecraft", missing, "list", "26.3-fabric-mod"},
	} {
		out, err := captureCLI(t, args...)
		if err == nil {
			t.Fatalf("%v succeeded with a missing Minecraft folder\n%s", args, out)
		}
		mustContain(t, err.Error(), "no Minecraft folder at")
		mustContain(t, err.Error(), "--minecraft <path>")
	}
}
