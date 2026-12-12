package cli

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// writeTestPack writes an empty .mrpack whose manifest declares deps.
func writeTestPack(t *testing.T, deps map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pack.mrpack")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("modrinth.index.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(w).Encode(map[string]any{
		"formatVersion": 1, "game": "minecraft", "versionId": "1", "name": "Test",
		"files": []any{}, "dependencies": deps,
	}); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// Importing a pack built for another Minecraft version or loader used to
// succeed and leave jars the game cannot load.
func TestImportRefusesAPackForAnotherVersionOrLoader(t *testing.T) {
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, "26.3-fabric-mod", nil)
	writeTestConfig(t, mcDir, fx.API())

	wrongMC := writeTestPack(t, map[string]string{"minecraft": "1.20.1", "fabric-loader": "0.16.0"})
	wrongLoader := writeTestPack(t, map[string]string{"minecraft": "26.3", "neoforge": "26.3.0"})
	fits := writeTestPack(t, map[string]string{"minecraft": "26.3", "fabric-loader": "0.16.0"})

	for _, tc := range []struct{ pack, want string }{
		{wrongMC, "this pack is for Minecraft 1.20.1"},
		{wrongLoader, "this pack needs neoforge"},
	} {
		for _, extra := range [][]string{{"--dry-run"}, {"--yes"}} {
			args := append([]string{"import", tc.pack, "26.3-fabric-mod"}, extra...)
			out, err := captureCLI(t, args...)
			if err == nil {
				t.Fatalf("%v succeeded\n%s", args, out)
			}
			mustContain(t, err.Error(), tc.want, "--force")
		}
		if out, err := captureCLI(t, "import", tc.pack, "26.3-fabric-mod", "--yes", "--force"); err != nil {
			t.Errorf("--force did not override: %v\n%s", err, out)
		}
	}
	if out, err := captureCLI(t, "import", fits, "26.3-fabric-mod", "--yes"); err != nil {
		t.Errorf("matching pack refused: %v\n%s", err, out)
	}
}
