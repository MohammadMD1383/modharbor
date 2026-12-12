package cli

import (
	"strings"
	"testing"
)

// "cache forget <sha1>" was registered as a command named "<sha1>", so the
// documented invocation failed with: unknown command "forget".
func TestCacheForgetIsInvocable(t *testing.T) {
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, "26.3-fabric-mod", nil)
	writeTestConfig(t, mcDir, fx.API())

	_, err := captureCLI(t, "cache", "forget", "0123456789abcdef0123456789abcdef01234567")
	if err == nil {
		t.Fatal("forgetting an unknown hash succeeded")
	}
	if strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("cache forget is not a command: %v", err)
	}
	mustContain(t, err.Error(), "no cached entry")
}
