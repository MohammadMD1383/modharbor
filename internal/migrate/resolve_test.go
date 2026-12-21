package migrate

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohammadMD1383/modharbor/internal/compat"
	"github.com/MohammadMD1383/modharbor/internal/hashutil"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
	"github.com/MohammadMD1383/modharbor/internal/store"
)

// addRaw publishes a build whose fabric.mod.json carries extra top-level
// fields, such as `"breaks":{"b":"*"}`.
func (rf *rangeFixture) addRaw(t *testing.T, project, mc, number, extra string) []byte {
	t.Helper()
	body := rf.add(t, project, mc, number, "")
	// Rewrite the jar with the extra fields and re-register it.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("fabric.mod.json")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(`{"schemaVersion":1,"id":` + jsonStr(project) + `,"name":` + jsonStr(project) +
		`,"version":` + jsonStr(number) + `,` + extra + `}`))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	rf.replaceLast(t, project, body, buf.Bytes())
	return buf.Bytes()
}

// replaceLast swaps the jar of the project's newest published build.
func (rf *rangeFixture) replaceLast(t *testing.T, project string, old, body []byte) {
	t.Helper()
	vs := rf.versions[project]
	v := vs[len(vs)-1]
	oldSHA := v.Files[0].SHA1()
	delete(rf.byHash, oldSHA)
	delete(rf.blobs, oldSHA)
	delete(rf.cdn, oldSHA)
	sha1 := hashutil.SHA1Bytes(body)
	v.Files[0].Hashes = map[string]string{"sha1": sha1, "sha512": hashutil.SHA512Bytes(body)}
	v.Files[0].Size = int64(len(body))
	v.Files[0].URL = rf.srv.URL + "/cdn/" + sha1
	vs[len(vs)-1] = v
	rf.byHash[sha1] = v
	rf.cdn[sha1] = rf.srv.URL + "/cdn/" + sha1
	rf.blobs[sha1] = body
	_ = old
}

// setDeps sets the Modrinth dependencies of the project's newest build.
func (rf *rangeFixture) setDeps(project string, deps ...modrinth.Dependency) {
	vs := rf.versions[project]
	vs[len(vs)-1].Dependencies = deps
	rf.byHash[vs[len(vs)-1].Files[0].SHA1()] = vs[len(vs)-1]
}

func irisSodiumFixture(t *testing.T, newIrisNeeds string) (*rangeFixture, *instance.Info, *instance.Info) {
	t.Helper()
	rf := newRangeFixture(t)
	oldSodium := rf.add(t, "sodium", "26.0", "0.7.0", "")
	oldIris := rf.add(t, "iris", "26.0", "1.10.0", `{"sodium":"0.7.x"}`)
	rf.add(t, "sodium", "26.1", "0.8.8", "")
	rf.add(t, "sodium", "26.1", "0.8.9", "")
	rf.add(t, "iris", "26.1", "1.11.3", `{"sodium":"0.8.x"}`)
	rf.add(t, "iris", "26.1", "1.11.4", `{"sodium":"`+newIrisNeeds+`"}`)

	root := t.TempDir()
	src := makeInstance(t, root, "26.0-fabric-mod", "26.0", instance.TypeFabric)
	dst := makeInstance(t, root, "26.1-fabric-mod", "26.1", instance.TypeFabric)
	writeBytes(t, filepath.Join(src.ModsDirOrDefault(), "sodium.jar"), oldSodium)
	writeBytes(t, filepath.Join(src.ModsDirOrDefault(), "iris.jar"), oldIris)
	return rf, src, dst
}

// Issue #11's acceptance case: Iris 1.11.4 requires Sodium 0.9.x and the
// newest Sodium for MC 26.1 is 0.8.9. The resolved set is Iris 1.11.3 with
// Sodium 0.8.9, the dry run already shows it with the constraint that held
// Iris back, and the real run installs exactly that.
func TestMigrateResolvesIrisAgainstTheNewestSodium(t *testing.T) {
	rf, src, dst := irisSodiumFixture(t, "0.9.x")

	eng := newEngine(t, rf.fakeMR)
	defer eng.Close()
	preview, err := eng.Run(context.Background(), src, dst, Options{DryRun: true, ResolveDryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !preview.Resolved {
		t.Error("the dry run did not resolve the set")
	}
	iris := resultFor(t, preview, "iris")
	if iris.TargetVersion != "1.11.3" || iris.Action != ActionInstall {
		t.Fatalf("dry run picks iris %s (%s), want install 1.11.3", iris.TargetVersion, iris.Action)
	}
	want := "held back: iris 1.11.4 needs sodium 0.9.x (planned: 0.8.9), but no sodium build for MC 26.1 matches (newest: 0.8.9)"
	if iris.Warning != want {
		t.Errorf("Warning = %q\nwant      %q", iris.Warning, want)
	}
	if got := resultFor(t, preview, "sodium").TargetVersion; got != "0.8.9" {
		t.Errorf("sodium %s, want 0.8.9", got)
	}
	if files, _ := instance.ModFiles(dst.ModsDirOrDefault()); len(files) != 0 {
		t.Fatalf("the dry run wrote %v", files)
	}

	rep, err := eng.Run(context.Background(), src, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := resultFor(t, rep, "iris").TargetVersion; got != "1.11.3" {
		t.Errorf("real run iris %s, want 1.11.3", got)
	}
	var names []string
	files, _ := instance.ModFiles(dst.ModsDirOrDefault())
	for _, f := range files {
		names = append(names, filepath.Base(f))
	}
	if got := strings.Join(names, ","); got != "iris-1.11.3+26.1.jar,sodium-0.8.9+26.1.jar" {
		t.Errorf("installed %s", got)
	}
	if eng.jarDir != "" {
		t.Errorf("the real run left its scratch directory %s", eng.jarDir)
	}
}

// Without ResolveDryRun a dry run downloads nothing and previews the newest
// builds, as before.
func TestDryRunWithoutResolveDownloadsNothing(t *testing.T) {
	rf, src, dst := irisSodiumFixture(t, "0.9.x")
	eng := newEngine(t, rf.fakeMR)
	rep, err := eng.Run(context.Background(), src, dst, Options{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Resolved || eng.jarDir != "" {
		t.Errorf("resolved %v jarDir %q", rep.Resolved, eng.jarDir)
	}
	if got := resultFor(t, rep, "iris").TargetVersion; got != "1.11.4" {
		t.Errorf("iris %s, want the newest 1.11.4", got)
	}
}

// When no Iris build fits, Iris is skipped and the reason says why; Sodium is
// still installed.
func TestMigrateExplainsAnUnsatisfiableSet(t *testing.T) {
	rf := newRangeFixture(t)
	oldSodium := rf.add(t, "sodium", "26.0", "0.7.0", "")
	oldIris := rf.add(t, "iris", "26.0", "1.10.0", `{"sodium":"0.7.x"}`)
	rf.add(t, "sodium", "26.1", "0.8.9", "")
	rf.add(t, "iris", "26.1", "1.11.3", `{"sodium":"0.9.x"}`)
	rf.add(t, "iris", "26.1", "1.11.4", `{"sodium":"0.9.x"}`)
	root := t.TempDir()
	src := makeInstance(t, root, "26.0-fabric-mod", "26.0", instance.TypeFabric)
	dst := makeInstance(t, root, "26.1-fabric-mod", "26.1", instance.TypeFabric)
	writeBytes(t, filepath.Join(src.ModsDirOrDefault(), "sodium.jar"), oldSodium)
	writeBytes(t, filepath.Join(src.ModsDirOrDefault(), "iris.jar"), oldIris)

	rep, err := newEngine(t, rf.fakeMR).Run(context.Background(), src, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	iris := resultFor(t, rep, "iris")
	if iris.Action != ActionSkip {
		t.Fatalf("iris %s, want skip", iris.Action)
	}
	if !strings.Contains(iris.Reason, "iris 1.11.4 needs sodium 0.9.x") ||
		!strings.Contains(iris.Reason, "no sodium build for MC 26.1 matches (newest: 0.8.9)") {
		t.Errorf("Reason = %q", iris.Reason)
	}
	if s := resultFor(t, rep, "sodium"); s.Action != ActionInstall || s.TargetVersion != "0.8.9" {
		t.Errorf("sodium %s %s", s.Action, s.TargetVersion)
	}
}

// A jar's "breaks" is avoided: the newest A breaks the B the plan installs,
// so an older A is installed.
func TestMigrateAvoidsABreaksDeclaration(t *testing.T) {
	rf := newRangeFixture(t)
	oldA := rf.add(t, "alpha", "26.0", "1.0", "")
	oldB := rf.add(t, "beta", "26.0", "1.0", "")
	rf.add(t, "beta", "26.1", "1.5", "")
	rf.add(t, "alpha", "26.1", "2.0", "")
	rf.addRaw(t, "alpha", "26.1", "2.1", `"breaks":{"beta":"<2"}`)
	root := t.TempDir()
	src := makeInstance(t, root, "26.0-fabric-mod", "26.0", instance.TypeFabric)
	dst := makeInstance(t, root, "26.1-fabric-mod", "26.1", instance.TypeFabric)
	writeBytes(t, filepath.Join(src.ModsDirOrDefault(), "a.jar"), oldA)
	writeBytes(t, filepath.Join(src.ModsDirOrDefault(), "b.jar"), oldB)

	rep, err := newEngine(t, rf.fakeMR).Run(context.Background(), src, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	a := resultFor(t, rep, "alpha")
	if a.TargetVersion != "2.0" || !strings.Contains(a.Warning, "alpha 2.1 breaks beta <2") {
		t.Errorf("alpha %s %q", a.TargetVersion, a.Warning)
	}
}

// Modrinth "incompatible" dependencies are honoured, including against a jar
// already in the target that the plan does not touch.
func TestMigrateHonoursModrinthIncompatibleAgainstInstalledJars(t *testing.T) {
	rf := newRangeFixture(t)
	oldA := rf.add(t, "alpha", "26.0", "1.0", "")
	rf.add(t, "alpha", "26.1", "2.0", "")
	rf.add(t, "alpha", "26.1", "2.1", "")
	rf.setDeps("alpha", modrinth.Dependency{ProjectID: "gamma", DependencyType: "incompatible"})
	gamma := rf.add(t, "gamma", "26.1", "1.0", "")

	root := t.TempDir()
	src := makeInstance(t, root, "26.0-fabric-mod", "26.0", instance.TypeFabric)
	dst := makeInstance(t, root, "26.1-fabric-mod", "26.1", instance.TypeFabric)
	writeBytes(t, filepath.Join(src.ModsDirOrDefault(), "a.jar"), oldA)
	writeBytes(t, filepath.Join(dst.ModsDirOrDefault(), "gamma.jar"), gamma)

	eng, st := newEngineWithStore(t, rf.fakeMR)
	// gamma.jar is known from an earlier scan.
	st.Put(store.Resolution{SHA1: hashutil.SHA1Bytes(gamma), Provider: "modrinth", ProjectID: "gamma", Method: "hash", Confidence: 1})
	rep, err := eng.Run(context.Background(), src, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	a := resultFor(t, rep, "alpha")
	if a.TargetVersion != "2.0" || !strings.Contains(a.Warning, "marked incompatible with gamma on Modrinth") {
		t.Errorf("alpha %s %q", a.TargetVersion, a.Warning)
	}
}

// An update narrowed with --include still has to fit the mods it leaves
// alone: Sodium stays at 0.8.9, so Iris only updates to the newest build that
// accepts it.
func TestUpdateWithIncludeFitsTheModsLeftAlone(t *testing.T) {
	rf := newRangeFixture(t)
	sodium := rf.add(t, "sodium", "26.1", "0.8.9", "")
	iris := rf.add(t, "iris", "26.1", "1.11.2", `{"sodium":"0.8.x"}`)
	rf.add(t, "iris", "26.1", "1.11.3", `{"sodium":"0.8.x"}`)
	rf.add(t, "iris", "26.1", "1.11.4", `{"sodium":"0.9.x"}`)
	rf.add(t, "sodium", "26.1", "0.9.0", "")

	root := t.TempDir()
	inst := makeInstance(t, root, "26.1-fabric-mod", "26.1", instance.TypeFabric)
	writeBytes(t, filepath.Join(inst.ModsDirOrDefault(), "sodium-0.8.9.jar"), sodium)
	writeBytes(t, filepath.Join(inst.ModsDirOrDefault(), "iris-1.11.2.jar"), iris)

	rep, err := newEngine(t, rf.fakeMR).Run(context.Background(), inst, inst, Options{Include: []string{"iris"}})
	if err != nil {
		t.Fatal(err)
	}
	r := resultFor(t, rep, "iris")
	if r.Action != ActionReplace || r.TargetVersion != "1.11.3" {
		t.Fatalf("iris %s %s, want replace with 1.11.3 (%q)", r.Action, r.TargetVersion, r.Warning)
	}
	if !strings.Contains(r.Warning, "iris 1.11.4 needs sodium 0.9.x (installed: 0.8.9)") {
		t.Errorf("Warning = %q", r.Warning)
	}
}

// Soft conflicts (Fabric "conflicts") do not change the picks but are
// reported on the result.
func TestMigrateReportsSoftConflicts(t *testing.T) {
	rf := newRangeFixture(t)
	oldA := rf.add(t, "alpha", "26.0", "1.0", "")
	oldB := rf.add(t, "beta", "26.0", "1.0", "")
	rf.add(t, "beta", "26.1", "1.5", "")
	rf.addRaw(t, "alpha", "26.1", "2.0", `"conflicts":{"beta":"*"}`)
	root := t.TempDir()
	src := makeInstance(t, root, "26.0-fabric-mod", "26.0", instance.TypeFabric)
	dst := makeInstance(t, root, "26.1-fabric-mod", "26.1", instance.TypeFabric)
	writeBytes(t, filepath.Join(src.ModsDirOrDefault(), "a.jar"), oldA)
	writeBytes(t, filepath.Join(src.ModsDirOrDefault(), "b.jar"), oldB)

	rep, err := newEngine(t, rf.fakeMR).Run(context.Background(), src, dst, Options{DryRun: true, ResolveDryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	a := resultFor(t, rep, "alpha")
	if a.TargetVersion != "2.0" || len(a.Conflicts) != 1 || a.Conflicts[0].Kind != compat.Conflicts {
		t.Fatalf("alpha %s conflicts %+v", a.TargetVersion, a.Conflicts)
	}
	if !strings.Contains(a.Warning, "alpha 2.0 conflicts with beta") {
		t.Errorf("Warning = %q", a.Warning)
	}
}

func TestCloseRemovesTheScratchDirectory(t *testing.T) {
	rf, src, dst := irisSodiumFixture(t, "0.9.x")
	eng := newEngine(t, rf.fakeMR)
	if _, err := eng.Run(context.Background(), src, dst, Options{DryRun: true, ResolveDryRun: true}); err != nil {
		t.Fatal(err)
	}
	dir := eng.jarDir
	if dir == "" {
		t.Fatal("no scratch directory")
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("%s still exists", dir)
	}
}
