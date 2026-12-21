package migrate

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/side"
)

// writeEnvJar writes a Fabric jar that declares an environment.
func writeEnvJar(t *testing.T, dir, name, modID, env string) string {
	t.Helper()
	body := `{"schemaVersion":1,"id":` + jsonStr(modID) + `,"version":"1.0","name":` + jsonStr(modID)
	if env != "" {
		body += `,"environment":` + jsonStr(env)
	}
	body += `}`
	path := filepath.Join(dir, name)
	writeZipFile(t, path, map[string]string{"fabric.mod.json": body})
	return path
}

// sideFixture builds a source instance holding:
//
//	minimap   Modrinth says client-only
//	lithium   Modrinth says both
//	ledger    Modrinth says "unknown", the jar says server
//	hud       not on Modrinth, the jar says client
//	private   not on Modrinth, the jar says nothing
func sideFixture(t *testing.T) (*fakeMR, *instance.Info, *instance.Info) {
	t.Helper()
	f := newFakeMR(t)
	f.addMod("minimap", "minimap", "Minimap", "26.3", "2.0", "fabric")
	f.addMod("lithium", "lithium", "Lithium", "26.3", "0.2", "fabric")
	f.addMod("ledger", "ledger", "Ledger", "26.3", "1.3", "fabric")
	setSides := func(id, client, server string) {
		p := f.projects[id]
		p.ClientSide, p.ServerSide = client, server
		f.projects[id] = p
	}
	setSides("minimap", "required", "unsupported")
	setSides("lithium", "optional", "optional")
	setSides("ledger", "unknown", "unknown")

	root := t.TempDir()
	src := makeInstance(t, root, "26.2-fabric-mod", "26.2", instance.TypeFabric)
	dst := makeInstance(t, root, "26.3-server", "26.3", instance.TypeFabric)
	mods := src.ModsDirOrDefault()

	f.registerJarHash(t, writeEnvJar(t, mods, "minimap-1.0.jar", "minimap", ""), "minimap")
	f.registerJarHash(t, writeEnvJar(t, mods, "lithium-0.1.jar", "lithium", "client"), "lithium")
	f.registerJarHash(t, writeEnvJar(t, mods, "ledger-1.2.jar", "ledger", "server"), "ledger")
	writeEnvJar(t, mods, "hud-1.0.jar", "hud", "client")
	writeEnvJar(t, mods, "private-1.0.jar", "private", "")
	return f, src, dst
}

func resultsByFile(rep *Report) map[string]Result {
	out := map[string]Result{}
	for _, r := range rep.Results {
		out[r.SourceFile] = r
	}
	return out
}

func TestMigrateSideServerSkipsClientOnlyMods(t *testing.T) {
	f, src, dst := sideFixture(t)
	rep, err := newEngine(t, f).Run(context.Background(), src, dst,
		Options{DryRun: true, CopyUnknown: true, Side: side.Server})
	if err != nil {
		t.Fatal(err)
	}
	got := resultsByFile(rep)

	for _, file := range []string{"minimap-1.0.jar", "hud-1.0.jar"} {
		r := got[file]
		if r.Action != ActionSkip || !strings.Contains(r.Reason, "client-only") {
			t.Errorf("%s: action %q reason %q, want skip as client-only", file, r.Action, r.Reason)
		}
	}
	// Modrinth's "both" outranks the jar's "client".
	if r := got["lithium-0.1.jar"]; r.Action != ActionInstall {
		t.Errorf("lithium: action %q (%s), want install", r.Action, r.Reason)
	}
	if r := got["ledger-1.2.jar"]; r.Action != ActionInstall {
		t.Errorf("ledger: action %q (%s), want install", r.Action, r.Reason)
	}
	// Unknown side is kept.
	if r := got["private-1.0.jar"]; r.Action != ActionCopy {
		t.Errorf("private: action %q (%s), want copy", r.Action, r.Reason)
	}
	if rep.Skipped != 2 {
		t.Errorf("Skipped = %d, want 2", rep.Skipped)
	}
}

func TestMigrateSideClientSkipsServerOnlyMods(t *testing.T) {
	f, src, dst := sideFixture(t)
	rep, err := newEngine(t, f).Run(context.Background(), src, dst,
		Options{DryRun: true, CopyUnknown: true, Side: side.Client})
	if err != nil {
		t.Fatal(err)
	}
	got := resultsByFile(rep)
	// Modrinth says "unknown", so the jar's "server" decides.
	if r := got["ledger-1.2.jar"]; r.Action != ActionSkip || !strings.Contains(r.Reason, "server-only") {
		t.Errorf("ledger: action %q reason %q, want skip as server-only", r.Action, r.Reason)
	}
	for _, file := range []string{"minimap-1.0.jar", "lithium-0.1.jar"} {
		if r := got[file]; r.Action != ActionInstall {
			t.Errorf("%s: action %q (%s), want install", file, r.Action, r.Reason)
		}
	}
	if r := got["hud-1.0.jar"]; r.Action != ActionCopy {
		t.Errorf("hud: action %q (%s), want copy", r.Action, r.Reason)
	}
}

func TestMigrateSideBothFiltersNothing(t *testing.T) {
	for _, s := range []side.Side{"", side.Both} {
		f, src, dst := sideFixture(t)
		rep, err := newEngine(t, f).Run(context.Background(), src, dst,
			Options{DryRun: true, CopyUnknown: true, Side: s})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Skipped != 0 {
			t.Errorf("side %q: Skipped = %d, want 0 (%+v)", s, rep.Skipped, rep.Results)
		}
		if rep.Installed != 3 || rep.Copied != 2 {
			t.Errorf("side %q: Installed=%d Copied=%d, want 3 and 2", s, rep.Installed, rep.Copied)
		}
	}
}
