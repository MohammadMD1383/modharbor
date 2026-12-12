package config

import (
	"os"
	"path/filepath"
	"testing"
)

// Regression: on Windows the official launcher and TLauncher keep the game in
// %APPDATA%\.minecraft, which auto-detection never looked at.
func TestDefaultMinecraftDirFindsAppData(t *testing.T) {
	home, appData := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", appData)
	t.Setenv("MODHARBOR_MINECRAFT_DIR", "")
	want := filepath.Join(appData, ".minecraft")
	if err := os.MkdirAll(filepath.Join(want, "versions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := DefaultMinecraftDir(); got != want {
		t.Errorf("DefaultMinecraftDir() = %q, want %q", got, want)
	}
}

func TestDefaultMinecraftDirFallsBackToAppDataWhenNothingExists(t *testing.T) {
	home, appData := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", appData)
	t.Setenv("MODHARBOR_MINECRAFT_DIR", "")
	if got, want := DefaultMinecraftDir(), filepath.Join(appData, ".minecraft"); got != want {
		t.Errorf("DefaultMinecraftDir() = %q, want %q", got, want)
	}
}
