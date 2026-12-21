package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohammadMD1383/modharbor/internal/app"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/loadermeta"
)

// fakeFabricMeta serves the two Fabric meta endpoints upgrade uses.
func fakeFabricMeta(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/versions/loader/26.3":
			_, _ = w.Write([]byte(`[{"loader":{"version":"0.17.0-beta.1","stable":false}},{"loader":{"version":"0.16.9","stable":true}}]`))
		case strings.HasPrefix(r.URL.Path, "/versions/loader/26.3/0.16.9/profile/json"):
			_, _ = w.Write([]byte(`{"id":"fabric-loader-0.16.9-26.3","inheritsFrom":"26.3","mainClass":"net.fabricmc.loader.impl.launch.knot.KnotClient","libraries":[{"name":"net.fabricmc:fabric-loader:0.16.9"}]}`))
		default:
			http.Error(w, "[]", http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	prev := newLoaderMeta
	newLoaderMeta = func(*app.App) *loadermeta.Client {
		c := loadermeta.New(srv.Client())
		c.Base = map[loadermeta.Loader]string{loadermeta.Fabric: srv.URL}
		return c
	}
	t.Cleanup(func() { newLoaderMeta = prev })
}

func upgradeFixture(t *testing.T) (mcDir string) {
	t.Helper()
	fx := newFakeModrinth(t)
	mcDir, _ = newTestInstance(t, "26.2-fabric-mod", map[string][]byte{
		sodiumOldFile: []byte(sodiumOldJar),
		lithiumFile:   []byte(lithiumJar),
	})
	writeTestConfig(t, mcDir, fx.API())
	fakeFabricMeta(t)
	return mcDir
}

func TestUpgradeCheckReportsBlockers(t *testing.T) {
	mcDir := upgradeFixture(t)
	code, stdout, stderr := executeCLI(t, "upgrade", "26.2-fabric-mod", "--to", "26.3", "--check", "--json")
	if code != 1 {
		t.Fatalf("exit %d, want 1 while a mod is blocked\n%s\n%s", code, stdout, stderr)
	}
	var out upgradeJSON
	decodeJSON(t, stdout, &out)
	if out.Ready != 1 || out.Total != 2 || len(out.Blocked) != 1 || out.Blocked[0].Title != lithiumTitle {
		t.Fatalf("unexpected readiness: %+v", out)
	}
	if _, err := os.Stat(filepath.Join(mcDir, "versions", "26.3-fabric-mod")); !os.IsNotExist(err) {
		t.Fatalf("--check created the target instance")
	}
}

func TestUpgradeDryRunCreatesNothing(t *testing.T) {
	mcDir := upgradeFixture(t)
	out, err := captureCLI(t, "upgrade", "26.2-fabric-mod", "--to", "26.3", "--dry-run")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	mustContain(t, out, "1/2 mods are ready for 26.3", "will create 26.3-fabric-mod", "0.16.9")
	if _, err := os.Stat(filepath.Join(mcDir, "versions", "26.3-fabric-mod")); !os.IsNotExist(err) {
		t.Fatalf("--dry-run created the target instance")
	}
}

func TestUpgradeCreatesInstanceAndMigrates(t *testing.T) {
	mcDir := upgradeFixture(t)
	if err := os.WriteFile(filepath.Join(mcDir, "launcher_profiles.json"),
		[]byte(`{"profiles":{"keep":{"name":"keep"}},"version":3}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(mcDir, "versions", "26.2-fabric-mod")
	before := snapshotDir(t, src)

	code, stdout, stderr := executeCLI(t, "upgrade", "26.2-fabric-mod", "--to", "26.3", "--yes", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
	}
	var out upgradeJSON
	decodeJSON(t, stdout, &out)
	if !out.TargetCreated || out.Target != "26.3-fabric-mod" {
		t.Fatalf("unexpected result: %+v", out)
	}
	dst := filepath.Join(mcDir, "versions", "26.3-fabric-mod")
	if _, err := os.Stat(filepath.Join(dst, "mods", sodiumNewFile)); err != nil {
		t.Fatalf("sodium was not migrated: %v", err)
	}
	var vj map[string]any
	b, err := os.ReadFile(filepath.Join(dst, "26.3-fabric-mod.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &vj); err != nil || vj["id"] != "26.3-fabric-mod" || vj["inheritsFrom"] != "26.3" {
		t.Fatalf("bad version json: %s", b)
	}
	inst, err := instance.Load(dst)
	if err != nil || inst.MCVersion != "26.3" || inst.Type != instance.TypeFabric {
		t.Fatalf("created instance does not load as Fabric 26.3: %+v %v", inst, err)
	}
	assertDirUnchanged(t, before, snapshotDir(t, src))

	lp, _ := os.ReadFile(filepath.Join(mcDir, "launcher_profiles.json"))
	mustContain(t, string(lp), `"keep"`, `"modharbor-26.3-fabric-mod"`, `"version": 3`)
}

func TestUpgradeRefusesWithoutTerminal(t *testing.T) {
	upgradeFixture(t)
	prev := interactive
	interactive = func() bool { return false }
	t.Cleanup(func() { interactive = prev })
	code, stdout, stderr := executeCLI(t, "upgrade", "26.2-fabric-mod", "--to", "26.3")
	if code == 0 || !strings.Contains(stderr, "--yes") {
		t.Fatalf("exit %d, stderr %q stdout %q", code, stderr, stdout)
	}
}

func TestUpgradeForgePrintsLauncherSteps(t *testing.T) {
	dir := t.TempDir()
	src := &instance.Info{ID: "26.2-forge", Path: filepath.Join(dir, "versions", "26.2-forge"), MCVersion: "26.2", Type: instance.TypeForge}
	_, err := planCreation(context.Background(), loadermeta.New(nil), nil, src, "26.3", "", "")
	var steps *launcherSteps
	if !errors.As(err, &steps) || len(steps.steps) != 3 || !strings.Contains(steps.steps[2], "--into 26.3-forge") {
		t.Fatalf("want launcher steps, got %v", err)
	}
}

func TestUpgradedID(t *testing.T) {
	cases := map[string]string{"26.3-fabric-mod": "26.4-fabric-mod", "Fabric 26.3": "Fabric 26.4", "my pack": "my pack-26.4"}
	for id, want := range cases {
		got := upgradedID(&instance.Info{ID: id, MCVersion: "26.3", Path: "/x/" + id}, "26.4")
		if got != want {
			t.Errorf("upgradedID(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestMMCFilesForNewInstance(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "instance.cfg")
	_ = os.WriteFile(cfg, []byte("InstanceType=OneSix\nname=Old\ntotalTimePlayed=999\niconKey=flame\n"), 0o644)
	got := string(mmcCfgFor(cfg, "New"))
	mustContain(t, got, "InstanceType=OneSix", "iconKey=flame", "name=New")
	mustNotContain(t, got, "Old", "totalTimePlayed")

	var pack struct {
		Components []struct{ UID, Version string } `json:"components"`
	}
	if err := json.Unmarshal(mmcPackFor("quilt", "26.4", "0.29.0"), &pack); err != nil {
		t.Fatal(err)
	}
	if len(pack.Components) != 2 || pack.Components[0].Version != "26.4" || pack.Components[1].UID != "org.quiltmc.quilt-loader" {
		t.Fatalf("bad mmc-pack: %+v", pack)
	}
}
