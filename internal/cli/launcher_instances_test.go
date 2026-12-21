package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// writePrismInstance creates a Prism Launcher instance holding one jar and
// returns the instances folder and the instance folder.
func writePrismInstance(t *testing.T, folder, mc string) (instancesDir, dir string) {
	t.Helper()
	data := t.TempDir()
	instancesDir = filepath.Join(data, "instances")
	dir = filepath.Join(instancesDir, folder)
	mods := filepath.Join(dir, ".minecraft", "mods")
	if err := os.MkdirAll(mods, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		filepath.Join(data, "prismlauncher.cfg"): "[General]\nInstanceDir=instances\n",
		filepath.Join(dir, "instance.cfg"):       "[General]\nname=" + folder + "\n",
		filepath.Join(dir, "mmc-pack.json"): `{"formatVersion":1,"components":[` +
			`{"uid":"net.minecraft","version":"` + mc + `"},` +
			`{"uid":"net.fabricmc.fabric-loader","version":"0.16.10"}]}`,
		filepath.Join(mods, sodiumOldFile): sodiumOldJar,
	}
	for p, body := range files {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return instancesDir, dir
}

// Prism instances appear in `instances` next to the versions/<id> ones,
// labelled with their launcher, and every command can pick one by id or path.
func TestLauncherInstancesAreListedAndResolvable(t *testing.T) {
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, "26.3-fabric-mod", nil)
	writeTestConfig(t, mcDir, fx.API())
	instancesDir, dir := writePrismInstance(t, "Cozy Pack", sodiumGameVsn)
	t.Setenv("MODHARBOR_INSTANCE_ROOTS", instancesDir)

	out, err := captureCLI(t, "instances", "--json")
	if err != nil {
		t.Fatalf("instances --json: %v\n%s", err, out)
	}
	var doc struct {
		Instances []struct {
			ID, MCVersion, Loader, Launcher, Path string
			Mods                                  int
		} `json:"instances"`
	}
	decodeJSON(t, out, &doc)
	rows := doc.Instances
	if len(rows) != 2 {
		t.Fatalf("got %d instances, want 2: %s", len(rows), out)
	}
	cozy := rows[1] // rows are sorted by id
	if cozy.ID != "Cozy Pack" || cozy.Launcher != "Prism" || cozy.MCVersion != sodiumGameVsn ||
		cozy.Loader != "fabric" || cozy.Mods != 1 || cozy.Path != filepath.Join(dir, ".minecraft") {
		t.Errorf("Prism row = %+v", cozy)
	}

	out, err = captureCLI(t, "instances")
	if err != nil {
		t.Fatalf("instances: %v\n%s", err, out)
	}
	mustContain(t, out, "Cozy Pack", "Prism", "26.3-fabric-mod")

	for _, ref := range []string{"cozy", dir, filepath.Join(dir, ".minecraft")} {
		out, err := captureCLI(t, "list", ref, "--json")
		if err != nil {
			t.Fatalf("list %s: %v\n%s", ref, err, out)
		}
		var got scanJSON
		decodeJSON(t, out, &got)
		if got.MCVersion != sodiumGameVsn || got.Loader != "fabric" || got.Total != 1 {
			t.Errorf("list %s: mc=%q loader=%q total=%d", ref, got.MCVersion, got.Loader, got.Total)
		}
	}
}

// With no Minecraft folder at all, launcher instances are still usable.
func TestLauncherInstancesWithoutMinecraftDir(t *testing.T) {
	fx := newFakeModrinth(t)
	writeTestConfig(t, filepath.Join(t.TempDir(), "missing"), fx.API())
	instancesDir, _ := writePrismInstance(t, "Solo", sodiumGameVsn)

	out, err := captureCLI(t, "config", "set", "instanceRoots", instancesDir)
	if err != nil {
		t.Fatalf("config set: %v\n%s", err, out)
	}
	out, err = captureCLI(t, "config", "get", "instanceRoots")
	if err != nil {
		t.Fatalf("config get: %v\n%s", err, out)
	}
	mustContain(t, out, instancesDir)

	out, err = captureCLI(t, "list", "solo", "--json")
	if err != nil {
		t.Fatalf("list solo: %v\n%s", err, out)
	}
	var got scanJSON
	decodeJSON(t, out, &got)
	if got.Instance != "Solo" || got.Total != 1 {
		t.Errorf("list solo: instance=%q total=%d", got.Instance, got.Total)
	}
}
