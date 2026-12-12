package cli

import "testing"

// link and unlink document "<mod> <project> [instance]" and "<mod> [instance]",
// but read the first argument as the instance. Both orders must now work.
func TestLinkAndUnlinkTakeTheInstanceLast(t *testing.T) {
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, "26.3-fabric-mod", map[string][]byte{
		"custom-1.0.jar": fabricJar(t, "custom", "Custom", "1.0", ""),
	})
	writeTestConfig(t, mcDir, fx.API())

	for _, args := range [][]string{
		{"link", "custom", "sodium", "26.3-fabric-mod"},
		{"unlink", "custom", "26.3-fabric-mod"},
		{"link", "custom", "sodium", "26.3"},
		{"unlink", "custom", "26.3"},
		// The pre-0.3 order keeps working.
		{"link", "26.3-fabric-mod", "custom", "sodium"},
		{"unlink", "26.3-fabric-mod", "custom"},
	} {
		if out, err := captureCLI(t, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
}
