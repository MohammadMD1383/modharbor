package migrate

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MohammadMD1383/modharbor/internal/hashutil"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
)

// rangeFixture serves real jars, so the range pass can read what each build
// declares.
type rangeFixture struct {
	*fakeMR
	blobs map[string][]byte
	day   int
}

func newRangeFixture(t *testing.T) *rangeFixture {
	rf := &rangeFixture{fakeMR: newFakeMR(t), blobs: map[string][]byte{}}
	rf.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, ok := rf.blobs[strings.TrimPrefix(r.URL.Path, "/cdn/")]; ok {
			_, _ = w.Write(b)
			return
		}
		rf.handle(w, r)
	})
	return rf
}

func fabricJarBytes(t *testing.T, modID, version, depends string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("fabric.mod.json")
	if err != nil {
		t.Fatal(err)
	}
	if depends == "" {
		depends = "{}"
	}
	_, _ = w.Write([]byte(`{"schemaVersion":1,"id":` + jsonStr(modID) + `,"name":` + jsonStr(modID) +
		`,"version":` + jsonStr(version) + `,"depends":` + depends + "}"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// add publishes one build; later calls are newer.
func (rf *rangeFixture) add(t *testing.T, project, mc, number, depends string) []byte {
	t.Helper()
	body := fabricJarBytes(t, project, number, depends)
	sha1 := hashutil.SHA1Bytes(body)
	rf.day++
	v := modrinth.Version{
		ID: "ver-" + project + "-" + mc + "-" + number, ProjectID: project, VersionNumber: number,
		VersionType: "release", Loaders: []string{"fabric"}, GameVersions: []string{mc},
		DatePublished: time.Date(2026, 1, rf.day, 0, 0, 0, 0, time.UTC),
		Files: []modrinth.File{{
			Filename: project + "-" + number + "+" + mc + ".jar", Primary: true, Size: int64(len(body)),
			Hashes: map[string]string{"sha1": sha1, "sha512": hashutil.SHA512Bytes(body)},
			URL:    rf.srv.URL + "/cdn/" + sha1,
		}},
	}
	rf.projects[project] = modrinth.Project{ID: project, Slug: project, Title: project}
	rf.versions[project] = append(rf.versions[project], v)
	rf.byHash[sha1] = v
	rf.cdn[sha1] = rf.srv.URL + "/cdn/" + sha1
	rf.blobs[sha1] = body
	return body
}

func writeBytes(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func resultFor(t *testing.T, rep *Report, title string) Result {
	t.Helper()
	for _, r := range rep.Results {
		if r.ProjectID == title {
			return r
		}
	}
	t.Fatalf("no result for %s in %+v", title, rep.Results)
	return Result{}
}

// The newest build for the target needs a newer loader than the instance has
// (makeInstance installs Fabric Loader 0.19.5): an older build that accepts
// it is installed instead, and the dry run still previews the newest.
func TestMigrateHoldsBackABuildThatNeedsANewerLoader(t *testing.T) {
	rf := newRangeFixture(t)
	old := rf.add(t, "kotlin", "26.2", "1.0.0", "")
	rf.add(t, "kotlin", "26.3", "1.1.0", `{"fabricloader":">=0.15"}`)
	rf.add(t, "kotlin", "26.3", "1.2.0", `{"fabricloader":">=0.20"}`)

	root := t.TempDir()
	src := makeInstance(t, root, "26.2-fabric-mod", "26.2", instance.TypeFabric)
	dst := makeInstance(t, root, "26.3-fabric-mod", "26.3", instance.TypeFabric)
	writeBytes(t, src.ModsDirOrDefault()+"/kotlin-1.0.0.jar", old)

	preview, err := newEngine(t, rf.fakeMR).Run(context.Background(), src, dst, Options{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := resultFor(t, preview, "kotlin").TargetVersion; got != "1.2.0" {
		t.Errorf("dry run previews %s, want the newest build 1.2.0", got)
	}

	rep, err := newEngine(t, rf.fakeMR).Run(context.Background(), src, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	r := resultFor(t, rep, "kotlin")
	if r.Action != ActionInstall || r.TargetVersion != "1.1.0" {
		t.Fatalf("got %s %s, want install 1.1.0 (%+v)", r.Action, r.TargetVersion, r)
	}
	if !strings.Contains(r.Warning, "fabricloader >=0.20") {
		t.Errorf("Warning = %q, want it to name the loader range", r.Warning)
	}
	if _, err := hashutil.SHA1File(dst.ModsDirOrDefault() + "/" + r.TargetFile); err != nil {
		t.Errorf("held-back build not installed: %v", err)
	}
}

// When no build fits the loader, a new mod is skipped with the reason rather
// than installed into a game that will refuse to start.
func TestMigrateSkipsWhenNoBuildFitsTheLoader(t *testing.T) {
	rf := newRangeFixture(t)
	old := rf.add(t, "kotlin", "26.2", "1.0.0", "")
	rf.add(t, "kotlin", "26.3", "1.2.0", `{"fabricloader":">=0.20"}`)

	root := t.TempDir()
	src := makeInstance(t, root, "26.2-fabric-mod", "26.2", instance.TypeFabric)
	dst := makeInstance(t, root, "26.3-fabric-mod", "26.3", instance.TypeFabric)
	writeBytes(t, src.ModsDirOrDefault()+"/kotlin-1.0.0.jar", old)

	rep, err := newEngine(t, rf.fakeMR).Run(context.Background(), src, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	r := resultFor(t, rep, "kotlin")
	if r.Action != ActionSkip || !strings.Contains(r.Reason, "fabricloader >=0.20") {
		t.Fatalf("got %s %q, want a skip naming the loader range", r.Action, r.Reason)
	}
	if files, _ := instance.ModFiles(dst.ModsDirOrDefault()); len(files) != 0 {
		t.Errorf("target has %v, want nothing installed", files)
	}
}

// One mod's range on another: iris needs sodium 0.6.x, so the newest sodium
// (0.7.0) is held back to 0.6.2.
func TestMigrateHoldsBackADependencyToFitARange(t *testing.T) {
	rf := newRangeFixture(t)
	oldSodium := rf.add(t, "sodium", "26.2", "0.6.0", "")
	oldIris := rf.add(t, "iris", "26.2", "1.0.0", `{"sodium":"0.6.x"}`)
	rf.add(t, "sodium", "26.3", "0.6.2", "")
	rf.add(t, "sodium", "26.3", "0.7.0", "")
	rf.add(t, "iris", "26.3", "1.1.0", `{"sodium":"0.6.x"}`)

	root := t.TempDir()
	src := makeInstance(t, root, "26.2-fabric-mod", "26.2", instance.TypeFabric)
	dst := makeInstance(t, root, "26.3-fabric-mod", "26.3", instance.TypeFabric)
	writeBytes(t, src.ModsDirOrDefault()+"/sodium.jar", oldSodium)
	writeBytes(t, src.ModsDirOrDefault()+"/iris.jar", oldIris)

	rep, err := newEngine(t, rf.fakeMR).Run(context.Background(), src, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := resultFor(t, rep, "sodium").TargetVersion; got != "0.6.2" {
		t.Errorf("sodium %s, want 0.6.2 to satisfy iris's 0.6.x", got)
	}
	if got := resultFor(t, rep, "iris").TargetVersion; got != "1.1.0" {
		t.Errorf("iris %s, want 1.1.0", got)
	}
}

// An in-place update never trades the installed jar for an older one: when
// the only newer build needs a newer loader, the mod is kept as it is.
func TestUpdateKeepsTheInstalledJarWhenNoNewerBuildFits(t *testing.T) {
	rf := newRangeFixture(t)
	installed := rf.add(t, "kotlin", "26.3", "1.1.0", `{"fabricloader":">=0.15"}`)
	rf.add(t, "kotlin", "26.3", "1.0.9-older-but-newer-date", `{"fabricloader":">=0.15"}`)
	rf.add(t, "kotlin", "26.3", "1.2.0", `{"fabricloader":">=0.20"}`)
	// Make the "older" build sort below the installed one.
	vs := rf.versions["kotlin"]
	vs[1].DatePublished = vs[0].DatePublished.Add(-time.Hour)
	rf.versions["kotlin"] = vs

	root := t.TempDir()
	inst := makeInstance(t, root, "26.3-fabric-mod", "26.3", instance.TypeFabric)
	writeBytes(t, inst.ModsDirOrDefault()+"/kotlin-1.1.0+26.3.jar", installed)

	rep, err := newEngine(t, rf.fakeMR).Run(context.Background(), inst, inst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	r := resultFor(t, rep, "kotlin")
	if r.Action != ActionKeep || !strings.Contains(r.Warning, "fabricloader >=0.20") {
		t.Fatalf("got %s %q, want keep with a warning naming the loader range", r.Action, r.Warning)
	}
	files, _ := instance.ModFiles(inst.ModsDirOrDefault())
	if len(files) != 1 || !strings.HasSuffix(files[0], "kotlin-1.1.0+26.3.jar") {
		t.Errorf("mods = %v, want only the installed jar", files)
	}
}
