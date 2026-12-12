package instance

import (
	"os"
	"path/filepath"
	"testing"
)

// The official launcher and TLauncher keep mods in <.minecraft>/mods unless a
// profile sets its own game directory. That folder used to be rejected
// ("resolve instance: file does not exist"); its version now comes from the
// most recently used modded profile.
func TestSharedGameDirectoryIsAnInstance(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".minecraft")
	writeInstance(t, root, "fabric-loader-0.16.10-1.21.1",
		[]string{"net.fabricmc:fabric-loader:0.16.10", "net.fabricmc:intermediary:1.21.1"}, "")
	writeInstance(t, root, "fabric-loader-0.16.10-1.21.4",
		[]string{"net.fabricmc:fabric-loader:0.16.10", "net.fabricmc:intermediary:1.21.4"}, "")
	writeInstance(t, root, "1.21.4", nil, "net.minecraft.client.main.Main")
	writeJSON(t, filepath.Join(root, "launcher_profiles.json"), map[string]any{
		"profiles": map[string]any{
			"a": map[string]any{"lastVersionId": "fabric-loader-0.16.10-1.21.1", "lastUsed": "2026-12-10T10:00:00.000Z"},
			"b": map[string]any{"lastVersionId": "fabric-loader-0.16.10-1.21.4", "lastUsed": "2026-12-11T10:00:00.000Z",
				"gameDir": filepath.Join(root, "elsewhere")},
			"c": map[string]any{"lastVersionId": "1.21.4", "lastUsed": "2026-12-12T10:00:00.000Z"},
			"d": map[string]any{"lastVersionId": "latest-release"},
		},
	})
	if err := os.MkdirAll(filepath.Join(root, "mods"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "mods", "a.jar"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	inst, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	// Profile b uses another game directory and c is vanilla, so a wins.
	if inst.MCVersion != "1.21.1" || inst.Type != TypeFabric || inst.LoaderVersion != "0.16.10" {
		t.Errorf("got MC %q %s %q, want 1.21.1 fabric 0.16.10", inst.MCVersion, inst.Type, inst.LoaderVersion)
	}
	if inst.ModsDir != filepath.Join(root, "mods") || inst.ModCount != 1 {
		t.Errorf("ModsDir %s count %d", inst.ModsDir, inst.ModCount)
	}

	all, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 4 || all[0].ID != ".minecraft" {
		ids := []string{}
		for _, i := range all {
			ids = append(ids, i.ID)
		}
		t.Errorf("Discover = %v, want .minecraft first plus the three versions", ids)
	}
	if got, err := Resolve(root, ".minecraft"); err != nil || got.Path != root {
		t.Errorf("Resolve(.minecraft) = %v, %v", got, err)
	}
}
