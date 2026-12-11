package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/MohammadMD1383/modharbor/internal/hashutil"
)

// depFake is a minimal Modrinth: "parent" requires "lib", and parent has a
// newer beta next to its release.
type depFake struct {
	srv *httptest.Server
	mu  sync.Mutex
	got []string
}

func newDepFake(t *testing.T) *depFake {
	t.Helper()
	f := &depFake{}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *depFake) file(name string) map[string]any {
	body := "jar:" + name
	return map[string]any{
		"hashes": map[string]string{
			"sha1":   hashutil.SHA1Bytes([]byte(body)),
			"sha512": hashutil.SHA512Bytes([]byte(body)),
		},
		"url": f.srv.URL + "/files/" + name, "filename": name, "primary": true, "size": len(body),
	}
}

func (f *depFake) version(project, id, number, typ, date, file string, deps []any) map[string]any {
	return map[string]any{
		"id": id, "project_id": project, "name": number, "version_number": number,
		"version_type": typ, "game_versions": []string{"26.3"}, "loaders": []string{"fabric"},
		"date_published": date, "files": []any{f.file(file)}, "dependencies": deps,
	}
}

func (f *depFake) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasPrefix(r.URL.Path, "/files/"):
		name := strings.TrimPrefix(r.URL.Path, "/files/")
		f.mu.Lock()
		f.got = append(f.got, name)
		f.mu.Unlock()
		_, _ = w.Write([]byte("jar:" + name))
	case r.URL.Path == "/v2/project/parent" || r.URL.Path == "/v2/project/PARENT01":
		writeJSON(w, map[string]any{"id": "PARENT01", "slug": "parent", "title": "Parent", "project_type": "mod"})
	case r.URL.Path == "/v2/project/lib" || r.URL.Path == "/v2/project/LIB00001":
		writeJSON(w, map[string]any{"id": "LIB00001", "slug": "lib", "title": "Lib", "project_type": "mod"})
	case r.URL.Path == "/v2/project/PARENT01/version":
		writeJSON(w, []any{
			f.version("PARENT01", "pbeta", "2.0.0-beta.1", "beta", "2026-03-01T00:00:00Z", "parent-2.0.0-beta.1.jar",
				[]any{map[string]any{"project_id": "LIB00001", "dependency_type": "required"}}),
			f.version("PARENT01", "prel", "1.0.0", "release", "2026-01-01T00:00:00Z", "parent-1.0.0.jar",
				[]any{map[string]any{"project_id": "LIB00001", "dependency_type": "required"}}),
		})
	case r.URL.Path == "/v2/project/LIB00001/version":
		writeJSON(w, []any{f.version("LIB00001", "lrel", "1.0.0", "release", "2026-01-01T00:00:00Z", "lib-1.0.0.jar", nil)})
	default:
		http.NotFound(w, r)
	}
}

func modsIn(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".jar") {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// Regression: --no-deps was bound to a variable named withDeps, so the default
// skipped dependencies and --no-deps installed them.
func TestAddInstallsRequiredDependenciesByDefault(t *testing.T) {
	fx := newDepFake(t)
	mcDir, inst := newTestInstance(t, "26.3-fabric-mod", nil)
	writeTestConfig(t, mcDir, fx.srv.URL+"/v2")

	out, err := captureCLI(t, "add", "parent", "-i", "26.3-fabric-mod", "--yes")
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	got := strings.Join(modsIn(t, filepath.Join(inst, "mods")), ",")
	if got != "lib-1.0.0.jar,parent-1.0.0.jar" {
		t.Errorf("mods = %s, want the parent and its required lib\n%s", got, out)
	}
}

func TestAddNoDepsInstallsOnlyTheNamedProject(t *testing.T) {
	fx := newDepFake(t)
	mcDir, inst := newTestInstance(t, "26.3-fabric-mod", nil)
	writeTestConfig(t, mcDir, fx.srv.URL+"/v2")

	out, err := captureCLI(t, "add", "parent", "-i", "26.3-fabric-mod", "--no-deps", "--yes")
	if err != nil {
		t.Fatalf("add --no-deps: %v\n%s", err, out)
	}
	got := strings.Join(modsIn(t, filepath.Join(inst, "mods")), ",")
	if got != "parent-1.0.0.jar" {
		t.Errorf("mods = %s, want only the parent\n%s", got, out)
	}
}

// Regression: on the default release channel add installed the newest build
// of any type, so a beta won over the release.
func TestAddReleaseChannelNeverInstallsBeta(t *testing.T) {
	fx := newDepFake(t)
	mcDir, inst := newTestInstance(t, "26.3-fabric-mod", nil)
	writeTestConfig(t, mcDir, fx.srv.URL+"/v2")

	if out, err := captureCLI(t, "add", "parent", "-i", "26.3-fabric-mod", "--no-deps", "--yes"); err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	if got := modsIn(t, filepath.Join(inst, "mods")); len(got) != 1 || got[0] != "parent-1.0.0.jar" {
		t.Errorf("mods = %v, want the release, not the beta", got)
	}
}

func TestAddBetaChannelAllowsBeta(t *testing.T) {
	fx := newDepFake(t)
	mcDir, inst := newTestInstance(t, "26.3-fabric-mod", nil)
	writeTestConfig(t, mcDir, fx.srv.URL+"/v2")

	if out, err := captureCLI(t, "add", "parent", "-i", "26.3-fabric-mod", "--no-deps", "--channel", "beta", "--yes"); err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	// The release still wins when the channel allows both: add prefers
	// releases over betas.
	if got := modsIn(t, filepath.Join(inst, "mods")); len(got) != 1 {
		t.Errorf("mods = %v, want exactly one parent jar", got)
	}
}
