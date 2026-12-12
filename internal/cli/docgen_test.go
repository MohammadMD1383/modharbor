package cli

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const referenceDir = "../../docs/reference/commands"

// The command reference is generated from the cobra tree. A help text, flag
// or command that changes without "go generate ./internal/cli" fails here,
// so the published docs always describe the released binary.
func TestReferenceIsUpToDate(t *testing.T) {
	pages := ReferencePages()
	for name, want := range pages {
		got, err := os.ReadFile(filepath.Join(referenceDir, name))
		if err != nil {
			t.Errorf("%s is missing; run: go generate ./internal/cli", name)
			continue
		}
		if strings.ReplaceAll(string(got), "\r\n", "\n") != want {
			t.Errorf("%s is out of date; run: go generate ./internal/cli", name)
		}
	}
	files, _ := filepath.Glob(filepath.Join(referenceDir, "*.md"))
	for _, f := range files {
		if _, ok := pages[filepath.Base(f)]; !ok {
			t.Errorf("%s belongs to no command; run: go generate ./internal/cli", filepath.Base(f))
		}
	}
}

// Every generated page has to be reachable from the site navigation.
func TestMkdocsNavListsEveryCommandPage(t *testing.T) {
	raw, err := os.ReadFile("../../mkdocs.yml")
	if err != nil {
		t.Fatal(err)
	}
	nav := string(raw)
	var names []string
	for name := range ReferencePages() {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !strings.Contains(nav, "reference/commands/"+name) {
			t.Errorf("mkdocs.yml nav does not list reference/commands/%s", name)
		}
	}
}
