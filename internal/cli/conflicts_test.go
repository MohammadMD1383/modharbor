package cli

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MohammadMD1383/modharbor/internal/compat"
	"github.com/MohammadMD1383/modharbor/internal/hashutil"
	"github.com/MohammadMD1383/modharbor/internal/migrate"
)

// rawFabricJar builds a jar whose fabric.mod.json carries extra top-level
// fields (`"breaks":{...}`, `"conflicts":{...}`, `"depends":{...}`).
func rawFabricJar(t *testing.T, modID, name, version, extra string) []byte {
	t.Helper()
	if extra != "" {
		extra = "," + extra
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("fabric.mod.json")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(w, `{"schemaVersion":1,"id":%q,"name":%q,"version":%q%s}`, modID, name, version, extra)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// catalogBuild is one published build in a catalogFake.
type catalogBuild struct {
	number string
	jar    []byte
	deps   []map[string]any
}

// catalogFake serves a small Modrinth catalogue for MC 26.3 / Fabric:
// projects by slug and id, version lists (newest first), hash lookups and
// jar downloads.
type catalogFake struct {
	*httptest.Server
	titles   map[string]string
	builds   map[string][]catalogBuild // slug -> oldest first
	mu       sync.Mutex
	requests []string
}

func newCatalogFake(t *testing.T) *catalogFake {
	t.Helper()
	f := &catalogFake{titles: map[string]string{}, builds: map[string][]catalogBuild{}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

// publish adds a build; later calls are newer.
func (f *catalogFake) publish(slug, title, number string, jar []byte, deps ...map[string]any) []byte {
	f.titles[slug] = title
	f.builds[slug] = append(f.builds[slug], catalogBuild{number: number, jar: jar, deps: deps})
	return jar
}

func (f *catalogFake) version(slug string, i int) map[string]any {
	b := f.builds[slug][i]
	name := slug + "-" + b.number + ".jar"
	deps := b.deps
	if deps == nil {
		deps = []map[string]any{}
	}
	return map[string]any{
		"id": "v-" + slug + "-" + b.number, "project_id": slug, "name": b.number, "version_number": b.number,
		"version_type": "release", "game_versions": []string{"26.3"}, "loaders": []string{"fabric"},
		"date_published": time.Date(2026, 1, 1+i, 0, 0, 0, 0, time.UTC).Format(time.RFC3339),
		"dependencies":   deps,
		"files": []any{map[string]any{
			"hashes": map[string]string{"sha1": hashutil.SHA1Bytes(b.jar), "sha512": hashutil.SHA512Bytes(b.jar)},
			"url":    f.URL + "/files/" + name, "filename": name, "primary": true, "size": len(b.jar),
		}},
	}
}

func (f *catalogFake) serve(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	f.mu.Lock()
	f.requests = append(f.requests, p)
	f.mu.Unlock()
	switch {
	case strings.HasPrefix(p, "/files/"):
		for slug, bs := range f.builds {
			for _, b := range bs {
				if p == "/files/"+slug+"-"+b.number+".jar" {
					_, _ = w.Write(b.jar)
					return
				}
			}
		}
	case strings.HasPrefix(p, "/v2/version_file/"):
		sha := strings.TrimPrefix(p, "/v2/version_file/")
		for slug, bs := range f.builds {
			for i, b := range bs {
				if hashutil.SHA1Bytes(b.jar) == sha {
					writeJSON(w, f.version(slug, i))
					return
				}
			}
		}
	case strings.HasSuffix(p, "/version") && strings.HasPrefix(p, "/v2/project/"):
		slug := strings.TrimSuffix(strings.TrimPrefix(p, "/v2/project/"), "/version")
		if bs, ok := f.builds[slug]; ok {
			out := []any{}
			for i := len(bs) - 1; i >= 0; i-- {
				out = append(out, f.version(slug, i))
			}
			writeJSON(w, out)
			return
		}
	case strings.HasPrefix(p, "/v2/project/"):
		slug := strings.TrimPrefix(p, "/v2/project/")
		if title, ok := f.titles[slug]; ok {
			writeJSON(w, map[string]any{"id": slug, "slug": slug, "title": title, "project_type": "mod",
				"loaders": []string{"fabric"}, "game_versions": []string{"26.3"}})
			return
		}
	case p == "/v2/search":
		writeJSON(w, map[string]any{"hits": []any{}, "offset": 0, "limit": 20, "total_hits": 0})
		return
	}
	http.NotFound(w, r)
}

func TestDoctorReportsDeclaredConflicts(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, instID, map[string][]byte{
		"sodium-0.8.9.jar": rawFabricJar(t, "sodium", "Sodium", "0.8.9", ""),
		"iris-1.9.0.jar":   rawFabricJar(t, "iris", "Iris", "1.9.0", `"breaks":{"sodium":"<0.9"}`),
		"zoom-1.0.0.jar":   rawFabricJar(t, "zoom", "Zoom", "1.0.0", `"conflicts":{"sodium":"*"}`),
		"fine-1.0.0.jar":   rawFabricJar(t, "fine", "Fine", "1.0.0", `"breaks":{"sodium":">=1.0"}`),
	})
	writeTestConfig(t, mcDir, fx.API())

	code, stdout, _ := executeCLI(t, "doctor", instID)
	if code != 1 {
		t.Errorf("doctor exit = %d, want 1 for a hard conflict\n%s", code, stdout)
	}
	mustContain(t, stdout,
		"Iris and Sodium cannot run together",
		"Iris 1.9.0 breaks sodium <0.9 (installed: 0.8.9) (fabric.mod.json)",
		`remove one of them (`+"`"+`modharbor remove "Sodium"`+"`",
		"Sodium conflicts with Zoom",
		"Zoom 1.0.0 conflicts with sodium (installed: 0.8.9)",
	)
	mustNotContain(t, stdout, "Fine")

	code, stdout, _ = executeCLI(t, "doctor", instID, "--json")
	if code != 1 {
		t.Errorf("doctor --json exit = %d", code)
	}
	var rep struct {
		Conflicts []compat.Issue `json:"conflicts"`
		Findings  []struct {
			Severity string `json:"severity"`
			Title    string `json:"title"`
		} `json:"findings"`
	}
	decodeJSON(t, stdout, &rep)
	if len(rep.Conflicts) != 2 {
		t.Fatalf("conflicts = %+v", rep.Conflicts)
	}
	byMod := map[string]compat.Issue{}
	for _, c := range rep.Conflicts {
		byMod[c.Mod] = c
	}
	if c := byMod["Iris"]; c.Kind != compat.Breaks || c.With != "Sodium" || c.Range != "<0.9" || c.WithVersion != "0.8.9" || c.Source != "fabric.mod.json" {
		t.Errorf("Iris conflict = %+v", c)
	}
	if c := byMod["Zoom"]; c.Kind != compat.Conflicts {
		t.Errorf("Zoom conflict = %+v", c)
	}
	sev := map[string]string{}
	for _, f := range rep.Findings {
		sev[f.Title] = f.Severity
	}
	if sev["Iris and Sodium cannot run together"] != sevError || sev["Sodium conflicts with Zoom"] != sevWarn {
		t.Errorf("severities = %v", sev)
	}
}

func TestConflictFixSuggestsAnUpdateOutsideTheRange(t *testing.T) {
	issues := []compat.Issue{{Mod: "Iris", With: "Sodium", Kind: compat.Breaks, Range: "<0.9"}}
	updates := []migrate.Result{{Title: "Sodium", ProjectID: "AANobbMI", TargetVersion: "0.9.1"}}
	want := "update Sodium to 0.9.1, which is outside <0.9 (`modharbor update --include AANobbMI`)"
	if got := conflictFix(issues, updates); got != want {
		t.Errorf("fix = %q\nwant  %q", got, want)
	}
	// An update still inside the range does not help.
	updates[0].TargetVersion = "0.8.10"
	if got := conflictFix(issues, updates); !strings.HasPrefix(got, "remove one of them") {
		t.Errorf("fix = %q", got)
	}
}

// add holds a new mod back to a build that does not break what is installed,
// without asking.
func TestAddHoldsBackABuildThatBreaksAnInstalledMod(t *testing.T) {
	fx := newCatalogFake(t)
	fx.publish("iris", "Iris", "1.9.0", rawFabricJar(t, "iris", "Iris", "1.9.0", ""))
	fx.publish("iris", "Iris", "2.0.0", rawFabricJar(t, "iris", "Iris", "2.0.0", `"breaks":{"sodium":"<0.9"}`))
	mcDir, inst := newTestInstance(t, "26.3-fabric-mod", map[string][]byte{
		"sodium-0.8.9.jar": rawFabricJar(t, "sodium", "Sodium", "0.8.9", ""),
	})
	writeTestConfig(t, mcDir, fx.URL+"/v2")

	out, err := captureCLI(t, "add", "iris", "26.3-fabric-mod", "--yes")
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	mustContain(t, out, "held back: Iris 2.0.0 breaks sodium <0.9 (installed: 0.8.9)")
	if _, err := os.Stat(filepath.Join(inst, "mods", "iris-1.9.0.jar")); err != nil {
		t.Errorf("iris 1.9.0 not installed\n%s", out)
	}
}

func conflictingAddFixture(t *testing.T) (*catalogFake, string, string) {
	t.Helper()
	fx := newCatalogFake(t)
	fx.publish("iris", "Iris", "2.0.0", rawFabricJar(t, "iris", "Iris", "2.0.0", `"breaks":{"sodium":"<0.9"}`))
	mcDir, inst := newTestInstance(t, "26.3-fabric-mod", map[string][]byte{
		"sodium-0.8.9.jar": rawFabricJar(t, "sodium", "Sodium", "0.8.9", ""),
	})
	writeTestConfig(t, mcDir, fx.URL+"/v2")
	return fx, mcDir, inst
}

// No build avoids the conflict: interactively, add asks, and "no" installs
// nothing.
func TestAddAsksBeforeInstallingAConflictingMod(t *testing.T) {
	_, _, inst := conflictingAddFixture(t)
	answerPrompts(t, "n\n")
	out, err := captureCLI(t, "add", "iris", "26.3-fabric-mod")
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	mustContain(t, out, "Iris conflicts with what is installed or planned", "Iris 2.0.0 breaks sodium <0.9 (installed: 0.8.9)", "Iris left out")
	if _, err := os.Stat(filepath.Join(inst, "mods", "iris-2.0.0.jar")); err == nil {
		t.Error("iris was installed after the user declined")
	}
}

func TestAddInstallsAConflictingModWhenConfirmed(t *testing.T) {
	_, _, inst := conflictingAddFixture(t)
	answerPrompts(t, "y\n")
	out, err := captureCLI(t, "add", "iris", "26.3-fabric-mod")
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(inst, "mods", "iris-2.0.0.jar")); err != nil {
		t.Errorf("iris not installed after the user confirmed\n%s", out)
	}
	mustContain(t, out, "conflict: Iris 2.0.0 breaks sodium <0.9")
}

// Non-interactive add (here --json) installs with the conflict in its output.
func TestAddJSONListsConflicts(t *testing.T) {
	_, _, _ = conflictingAddFixture(t)
	out, err := captureCLI(t, "add", "iris", "26.3-fabric-mod", "--json")
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	var rep struct {
		Mods []struct {
			Name      string         `json:"name"`
			Conflicts []compat.Issue `json:"conflicts"`
		} `json:"mods"`
	}
	decodeJSON(t, out, &rep)
	if len(rep.Mods) != 1 || len(rep.Mods[0].Conflicts) != 1 {
		t.Fatalf("mods = %+v", rep.Mods)
	}
	if c := rep.Mods[0].Conflicts[0]; c.Kind != compat.Breaks || c.With != "Sodium" || c.Range != "<0.9" {
		t.Errorf("conflict = %+v", c)
	}
}

// A Modrinth "incompatible" dependency between two projects added together is
// reported too, before anything is downloaded in a dry run.
func TestAddDryRunReportsModrinthIncompatibility(t *testing.T) {
	fx := newCatalogFake(t)
	fx.publish("alpha", "Alpha", "1.0", rawFabricJar(t, "alpha", "Alpha", "1.0", ""),
		map[string]any{"project_id": "beta", "dependency_type": "incompatible"})
	fx.publish("beta", "Beta", "1.0", rawFabricJar(t, "beta", "Beta", "1.0", ""))
	mcDir, _ := newTestInstance(t, "26.3-fabric-mod", nil)
	writeTestConfig(t, mcDir, fx.URL+"/v2")

	out, err := captureCLI(t, "add", "alpha", "beta", "26.3-fabric-mod", "--dry-run")
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	mustContain(t, out, "conflict: Alpha 1.0 is marked incompatible with Beta on Modrinth")
	for _, p := range fx.requests {
		if strings.HasPrefix(p, "/files/") {
			t.Errorf("dry run downloaded %s", p)
		}
	}
}

// update --dry-run resolves the set: Iris is offered only up to the newest
// build that accepts the installed Sodium, with the constraint shown.
func TestUpdateDryRunShowsHeldBackBuilds(t *testing.T) {
	fx := newCatalogFake(t)
	sodium := fx.publish("sodium", "Sodium", "0.8.9", rawFabricJar(t, "sodium", "Sodium", "0.8.9", ""))
	iris := fx.publish("iris", "Iris", "1.11.2", rawFabricJar(t, "iris", "Iris", "1.11.2", `"depends":{"sodium":"0.8.x"}`))
	fx.publish("iris", "Iris", "1.11.3", rawFabricJar(t, "iris", "Iris", "1.11.3", `"depends":{"sodium":"0.8.x"}`))
	fx.publish("iris", "Iris", "1.11.4", rawFabricJar(t, "iris", "Iris", "1.11.4", `"depends":{"sodium":"0.9.x"}`))
	mcDir, inst := newTestInstance(t, "26.3-fabric-mod", map[string][]byte{
		"sodium-0.8.9.jar": sodium,
		"iris-1.11.2.jar":  iris,
	})
	writeTestConfig(t, mcDir, fx.URL+"/v2")
	before := snapshotDir(t, filepath.Join(inst, "mods"))

	out, err := captureCLI(t, "update", "26.3-fabric-mod", "--dry-run")
	if err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	mustContain(t, out, "1.11.3", "held back: Iris 1.11.4 needs sodium 0.9.x (installed: 0.8.9)")
	mustNotContain(t, out, "1.11.4  ")
	assertDirUnchanged(t, before, snapshotDir(t, filepath.Join(inst, "mods")))

	out, err = captureCLI(t, "update", "26.3-fabric-mod", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("update --json: %v\n%s", err, out)
	}
	var rep outdatedJSON
	decodeJSON(t, out, &rep)
	found := false
	for _, u := range rep.Updates {
		if u.Mod == "Iris" && u.Available == "1.11.3" && strings.Contains(u.Warning, "needs sodium 0.9.x") {
			found = true
		}
	}
	if !found {
		t.Errorf("updates = %+v", rep.Updates)
	}
}

// migrate --json lists the conflicts left in the resolved set.
func TestMigrateJSONListsConflicts(t *testing.T) {
	fx := newCatalogFake(t)
	oldA := fx.publish("alpha", "Alpha", "1.0", rawFabricJar(t, "alpha", "Alpha", "1.0", ""))
	beta := fx.publish("beta", "Beta", "1.0", rawFabricJar(t, "beta", "Beta", "1.0", ""))
	fx.publish("alpha", "Alpha", "2.0", rawFabricJar(t, "alpha", "Alpha", "2.0", `"conflicts":{"beta":"*"}`))
	mcDir, _ := newTestInstance(t, "26.3-src", map[string][]byte{"alpha-1.0.jar": oldA, "beta-1.0.jar": beta})
	addInstance(t, mcDir, "26.3-fabric-mod")
	writeTestConfig(t, mcDir, fx.URL+"/v2")

	out, err := captureCLI(t, "migrate", "26.3-src", "26.3-fabric-mod", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("migrate: %v\n%s", err, out)
	}
	var rep migrationJSON
	decodeJSON(t, out, &rep)
	if len(rep.Conflicts) != 1 || rep.Conflicts[0].Mod != "Alpha" || rep.Conflicts[0].Kind != compat.Conflicts {
		t.Fatalf("conflicts = %+v\n%s", rep.Conflicts, out)
	}
}
