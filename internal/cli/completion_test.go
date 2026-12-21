package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

// completeCLI runs `modharbor __complete args...` the way a shell's
// completion script does and returns the candidate values (descriptions
// dropped) and the directive. It fails the test if anything besides the
// candidates reached stdout: shells would read it as candidates.
func completeCLI(t *testing.T, args ...string) ([]string, string) {
	t.Helper()
	var buf bytes.Buffer
	var runErr error
	stdout, _ := captureStreams(t, func() {
		root := newRootCmd()
		root.SetOut(&buf)
		root.SetErr(io.Discard)
		root.SetArgs(append([]string{"__complete"}, args...))
		runErr = root.Execute()
	})
	if runErr != nil {
		t.Fatalf("__complete %v: %v", args, runErr)
	}
	if stdout != "" {
		t.Fatalf("__complete %v wrote to stdout outside the candidates:\n%s", args, stdout)
	}
	var out []string
	directive := ""
	for _, line := range strings.Split(strings.TrimRight(buf.String(), "\n"), "\n") {
		if strings.HasPrefix(line, ":") {
			directive = line
			continue
		}
		if line == "" {
			continue
		}
		v, _, _ := strings.Cut(line, "\t")
		out = append(out, v)
	}
	sort.Strings(out)
	return out, directive
}

// addTestInstance adds another Fabric instance under an existing mc dir.
func addTestInstance(t *testing.T, mcDir, id string) {
	t.Helper()
	dir := filepath.Join(mcDir, "versions", id)
	if err := os.MkdirAll(filepath.Join(dir, "mods"), 0o755); err != nil {
		t.Fatal(err)
	}
	doc := fmt.Sprintf(`{"id":%q,"mainClass":"net.fabricmc.loader.impl.launch.knot.KnotClient",`+
		`"libraries":[{"name":"net.fabricmc:fabric-loader:0.16.0"}]}`, id)
	if err := os.WriteFile(filepath.Join(dir, id+".json"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCompleteInstanceIDs(t *testing.T) {
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, "26.3-fabric-mod", nil)
	addTestInstance(t, mcDir, "26.2-fabric-mod")
	addTestInstance(t, mcDir, "1.21.1-fabric")
	writeTestConfig(t, mcDir, fx.API())

	both := []string{"26.2-fabric-mod", "26.3-fabric-mod"}
	for _, args := range [][]string{
		{"update", "26"},
		{"list", "26"},
		{"doctor", "26"},
		{"rollback", "26"},
		{"outdated", "26"},
		{"migrate", "26"},
		{"migrate", "26.2-fabric-mod", "26"},
		{"export", "out", "26"},
		{"import", "pack.mrpack", "26"},
		{"unlink", "foo.jar", "26"},
		{"link", "foo.jar", "sodium", "26"},
		{"list", "--instance", "26"},
		{"scan", "-i", "26"},
	} {
		got, dir := completeCLI(t, args...)
		if !reflect.DeepEqual(got, both) {
			t.Errorf("%v: got %v, want %v", args, got, both)
		}
		if dir != ":4" { // ShellCompDirectiveNoFileComp
			t.Errorf("%v: directive %s, want :4", args, dir)
		}
	}
	if got, _ := completeCLI(t, "update", "1.2"); !reflect.DeepEqual(got, []string{"1.21.1-fabric"}) {
		t.Errorf("prefix 1.2: %v", got)
	}
	// Nothing past the last positional.
	if got, _ := completeCLI(t, "update", "26.3-fabric-mod", ""); len(got) != 0 {
		t.Errorf("second positional completed: %v", got)
	}
	// A path completes as directories, since [instance] takes one too.
	if _, dir := completeCLI(t, "update", "./"); dir != ":16" { // FilterDirs
		t.Errorf("path directive %s, want :16", dir)
	}
	if got, dir := completeCLI(t, "import", ""); len(got) != 1 || got[0] != "mrpack" || dir != ":8" {
		t.Errorf("import file: %v %s", got, dir)
	}
	if got, _ := completeCLI(t, "list", "--loader", "f"); !reflect.DeepEqual(got, []string{"fabric", "forge"}) {
		t.Errorf("--loader: %v", got)
	}
	if got, _ := completeCLI(t, "add", "sodium", "--channel", "b"); !reflect.DeepEqual(got, []string{"beta"}) {
		t.Errorf("add --channel: %v", got)
	}
}

// Completing installed mods for remove offers names that remove will accept:
// each candidate, fed back to remove, must match exactly one jar.
func TestCompleteRemoveOffersNamesRemoveAccepts(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, instID, map[string][]byte{
		"sodium-fabric-0.6.0.jar": fabricJar(t, "sodium", "Sodium", "0.6.0", ""),
		"sodium-extra-0.5.jar":    fabricJar(t, "sodium-extra", "Sodium Extra", "0.5", ""),
		// Two jars declaring one mod id: neither id is offered, the files are.
		"dupe-a.jar":  fabricJar(t, "dupe", "Dupe", "1", ""),
		"dupe-b.jar":  fabricJar(t, "dupe", "Dupe", "2", ""),
		"mystery.jar": []byte("not a zip"),
	})
	writeTestConfig(t, mcDir, fx.API())

	got, dir := completeCLI(t, "remove", "-i", instID, "")
	want := []string{"dupe-a.jar", "dupe-b.jar", "mystery.jar", "sodium", "sodium-extra"}
	if !reflect.DeepEqual(got, want) || dir != ":4" {
		t.Fatalf("got %v %s, want %v", got, dir, want)
	}
	if got, _ := completeCLI(t, "remove", "-i", instID, "sod"); !reflect.DeepEqual(got, []string{"sodium", "sodium-extra"}) {
		t.Errorf("prefix sod: %v", got)
	}
	// Already-named mods are not offered again; once one is named, instance
	// ids are candidates for the trailing [instance] too.
	got, _ = completeCLI(t, "remove", "-i", instID, "sodium", "")
	if containsString(got, "sodium") || !containsString(got, "sodium-extra") || !containsString(got, instID) {
		t.Errorf("after sodium: %v", got)
	}
	// Every candidate is a name remove accepts.
	for _, cand := range want {
		out, err := captureCLI(t, "remove", cand, instID, "--dry-run")
		if err != nil {
			t.Errorf("remove %s: %v\n%s", cand, err, out)
		}
	}
	// link and unlink match on file names, so that is what they complete.
	got, _ = completeCLI(t, "link", "-i", instID, "sod")
	if !reflect.DeepEqual(got, []string{"sodium-extra-0.5.jar", "sodium-fabric-0.6.0.jar"}) {
		t.Errorf("link: %v", got)
	}
	if got, _ := completeCLI(t, "unlink", "--instance", instID, "my"); !reflect.DeepEqual(got, []string{"mystery.jar"}) {
		t.Errorf("unlink: %v", got)
	}
	// The instance can also be named positionally before the cursor.
	got, _ = completeCLI(t, "remove", "sodium", instID, "my")
	if !reflect.DeepEqual(got, []string{"mystery.jar"}) {
		t.Errorf("positional instance: %v", got)
	}
	// Without any instance in scope there is nothing to offer, quietly.
	if got, _ := completeCLI(t, "remove", ""); len(got) != 0 {
		t.Errorf("no instance: %v", got)
	}
}

func (f *fakeModrinth) searches() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.requests {
		if p == "/v2/search" {
			n++
		}
	}
	return n
}

func TestCompleteSlugs(t *testing.T) {
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, "26.3-fabric-mod", nil)
	writeTestConfig(t, mcDir, fx.API())
	fx.searchHits = []map[string]any{
		{"project_id": sodiumProjectID, "slug": "sodium", "title": "Sodium"},
		{"project_id": "x1", "slug": "sodium-extra", "title": "Sodium Extra"},
		{"project_id": lithiumProjectID, "slug": "lithium", "title": "Lithium"},
	}

	got, dir := completeCLI(t, "info", "sod")
	if !reflect.DeepEqual(got, []string{"sodium", "sodium-extra"}) || dir != ":4" {
		t.Fatalf("info sod: %v %s", got, dir)
	}
	if n := fx.searches(); n != 1 {
		t.Fatalf("%d searches, want 1", n)
	}
	// The same prefix again comes from the cache.
	if got, _ := completeCLI(t, "info", "sod"); len(got) != 2 {
		t.Errorf("cached: %v", got)
	}
	if n := fx.searches(); n != 1 {
		t.Errorf("cached completion searched again (%d searches)", n)
	}
	// --offline never asks the network; a one-letter prefix is not worth it.
	if got, _ := completeCLI(t, "info", "--offline", "lit"); len(got) != 0 {
		t.Errorf("offline: %v", got)
	}
	if got, _ := completeCLI(t, "info", "l"); len(got) != 0 {
		t.Errorf("one letter: %v", got)
	}
	if n := fx.searches(); n != 1 {
		t.Errorf("offline or short prefix searched (%d searches)", n)
	}
	// add completes slugs for the first project and after it, plus instance
	// ids once a project has been named; link's second argument is a slug.
	if got, _ := completeCLI(t, "add", "lit"); !reflect.DeepEqual(got, []string{"lithium"}) {
		t.Errorf("add lit: %v", got)
	}
	if got, _ := completeCLI(t, "add", "lithium", "26"); !reflect.DeepEqual(got, []string{"26.3-fabric-mod"}) {
		t.Errorf("add lithium 26: %v", got)
	}
	if got, _ := completeCLI(t, "link", "foo.jar", "lith"); !reflect.DeepEqual(got, []string{"lithium"}) {
		t.Errorf("link slug: %v", got)
	}
	if got, _ := completeCLI(t, "info", "sodium", ""); len(got) != 0 {
		t.Errorf("info takes one project: %v", got)
	}
}

// An unreachable Modrinth means no candidates, promptly and without error.
func TestCompleteSlugsFailsQuietly(t *testing.T) {
	fx := newFakeModrinth(t)
	mcDir, _ := newTestInstance(t, "26.3-fabric-mod", nil)
	writeTestConfig(t, mcDir, fx.API())
	fx.Close()

	start := time.Now()
	if got, _ := completeCLI(t, "info", "sod"); len(got) != 0 {
		t.Errorf("got %v", got)
	}
	if d := time.Since(start); d > slugLookupTimeout+time.Second {
		t.Errorf("completion took %v", d)
	}
}
