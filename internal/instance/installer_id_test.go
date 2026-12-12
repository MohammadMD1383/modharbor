package instance

import (
	"path/filepath"
	"strings"
	"testing"
)

// The official Fabric and Quilt installers (and TLauncher's Fabric builds)
// write "fabric-loader-<loader>-<mc>" with inheritsFrom set to the game
// version. The game version used to come out empty, so every update query
// dropped its game-version filter and offered builds for any Minecraft.
func TestMCVersionFromLoaderInstallers(t *testing.T) {
	cases := []struct {
		name, id, inherits string
		libs               []string
		want               string
	}{
		{"fabric installer", "fabric-loader-0.16.10-1.21.1", "1.21.1",
			[]string{"net.fabricmc:fabric-loader:0.16.10", "net.fabricmc:intermediary:1.21.1"}, "1.21.1"},
		{"fabric, intermediary only", "my-modded", "",
			[]string{"net.fabricmc:fabric-loader:0.16.10", "net.fabricmc:intermediary:1.20.4"}, "1.20.4"},
		{"fabric, inheritsFrom only", "my-modded", "1.21.4",
			[]string{"net.fabricmc:fabric-loader:0.16.10"}, "1.21.4"},
		{"fabric, id only", "fabric-loader-0.16.10-26.1", "",
			[]string{"net.fabricmc:fabric-loader:0.16.10"}, "26.1"},
		{"quilt installer", "quilt-loader-0.27.1-1.21.1", "",
			[]string{"org.quiltmc:quilt-loader:0.27.1", "org.quiltmc:hashed:1.21.1"}, "1.21.1"},
		{"forge", "1.20.1-forge-47.2.0", "1.20.1",
			[]string{"net.minecraftforge:forge:1.20.1-47.2.0"}, "1.20.1"},
		{"neoforge", "neoforge-21.1.77", "",
			[]string{"net.neoforged:neoforge:21.1.77"}, "1.21.1"},
		{"neoforge x.0", "neoforge-21.0.167", "",
			[]string{"net.neoforged:neoforge:21.0.167"}, "1.21"},
		{"loader version is not a game version", "fabric-custom", "fabric-loader-0.16.10-1.21.1",
			[]string{"net.fabricmc:fabric-loader:0.16.10"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "versions", tc.id)
			writeInstance(t, root, tc.id, tc.libs, "net.fabricmc.loader.impl.launch.knot.KnotClient")
			if tc.inherits != "" {
				type lib struct {
					Name string `json:"name"`
				}
				var libs []lib
				for _, l := range tc.libs {
					libs = append(libs, lib{l})
				}
				writeJSON(t, filepath.Join(dir, tc.id+".json"), map[string]any{
					"id": tc.id, "inheritsFrom": tc.inherits, "libraries": libs,
					"mainClass": "net.fabricmc.loader.impl.launch.knot.KnotClient",
				})
			}
			inst, err := Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			if inst.MCVersion != tc.want {
				t.Errorf("MCVersion = %q, want %q", inst.MCVersion, tc.want)
			}
		})
	}
}

// An ambiguous short reference must not silently pick the first instance.
func TestResolveRejectsAmbiguousShortRefs(t *testing.T) {
	root := t.TempDir()
	for _, id := range []string{"fabric-loader-0.16.10-1.21.1", "fabric-loader-0.16.10-1.21.4"} {
		writeInstance(t, root, id, []string{"net.fabricmc:fabric-loader:0.16.10"}, "")
	}
	if inst, err := Resolve(root, "1.21.4"); err != nil || inst.ID != "fabric-loader-0.16.10-1.21.4" {
		t.Errorf("Resolve(1.21.4) = %v, %v", inst, err)
	}
	if !Matches(root, "1.21.1") {
		t.Error("Matches(1.21.1) = false, want a unique fragment match")
	}
	for _, ref := range []string{"1.21", "fabric"} {
		inst, err := Resolve(root, ref)
		if err == nil {
			t.Errorf("Resolve(%q) picked %s, want an ambiguity error", ref, inst.ID)
			continue
		}
		if !strings.Contains(err.Error(), "fabric-loader-0.16.10-1.21.4") {
			t.Errorf("Resolve(%q) error = %v, want it to list the candidates", ref, err)
		}
		if Matches(root, ref) {
			t.Errorf("Matches(%q) = true for an ambiguous ref", ref)
		}
	}
}
