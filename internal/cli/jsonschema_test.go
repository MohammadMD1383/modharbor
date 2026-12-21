package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestJSONDocsAreUpToDate(t *testing.T) {
	for rel, want := range JSONDocs() {
		got, err := os.ReadFile(filepath.Join("..", "..", "docs", filepath.FromSlash(rel)))
		if err != nil || string(got) != want {
			t.Errorf("docs/%s is out of date; run: go generate ./internal/cli", rel)
		}
	}
	stale, _ := filepath.Glob(filepath.Join("..", "..", "docs", "schemas", "*.schema.json"))
	files := JSONDocs()
	for _, p := range stale {
		if _, ok := files["schemas/"+filepath.Base(p)]; !ok {
			t.Errorf("docs/schemas/%s has no payload; run: go generate ./internal/cli", filepath.Base(p))
		}
	}
}

func TestMkdocsNavListsJSONPage(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "mkdocs.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "json.md") {
		t.Error("mkdocs.yml nav does not list json.md")
	}
}

// schemaByName returns the generated schema for a payload, round-tripped
// through JSON so the validator sees exactly what is published.
func schemaByName(t *testing.T, name string) map[string]any {
	t.Helper()
	for _, p := range jsonPayloads() {
		if p.Name == name {
			b, _ := json.Marshal(schemaFor(p))
			var s map[string]any
			if err := json.Unmarshal(b, &s); err != nil {
				t.Fatal(err)
			}
			return s
		}
	}
	t.Fatalf("no payload %q", name)
	return nil
}

// validate checks v against s strictly: besides types and required fields,
// every field present must be declared, so a payload that grows a field
// without its schema being regenerated fails here.
func validate(s map[string]any, v any, path string) []string {
	var errs []string
	if c, ok := s["const"]; ok {
		if fmt.Sprint(c) != fmt.Sprint(v) {
			errs = append(errs, fmt.Sprintf("%s: %v, want const %v", path, v, c))
		}
		return errs
	}
	if !typeMatches(s["type"], v) {
		return []string{fmt.Sprintf("%s: %T does not match type %v", path, v, s["type"])}
	}
	switch x := v.(type) {
	case map[string]any:
		props, _ := s["properties"].(map[string]any)
		if req, ok := s["required"].([]any); ok {
			for _, r := range req {
				if _, ok := x[r.(string)]; !ok {
					errs = append(errs, fmt.Sprintf("%s: missing required %q", path, r))
				}
			}
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if ps, ok := props[k].(map[string]any); ok {
				errs = append(errs, validate(ps, x[k], path+"."+k)...)
			} else if ap, ok := s["additionalProperties"].(map[string]any); ok {
				errs = append(errs, validate(ap, x[k], path+"."+k)...)
			} else if props != nil || s["additionalProperties"] == nil && s["type"] != nil {
				errs = append(errs, fmt.Sprintf("%s: undeclared field %q", path, k))
			}
		}
	case []any:
		if items, ok := s["items"].(map[string]any); ok {
			for i, e := range x {
				errs = append(errs, validate(items, e, fmt.Sprintf("%s[%d]", path, i))...)
			}
		}
	}
	return errs
}

func typeMatches(t any, v any) bool {
	var types []string
	switch x := t.(type) {
	case nil:
		return true
	case string:
		types = []string{x}
	case []any:
		for _, e := range x {
			types = append(types, e.(string))
		}
	}
	for _, ty := range types {
		switch ty {
		case "null":
			if v == nil {
				return true
			}
		case "object":
			if _, ok := v.(map[string]any); ok {
				return true
			}
		case "array":
			if _, ok := v.([]any); ok {
				return true
			}
		case "string":
			if _, ok := v.(string); ok {
				return true
			}
		case "boolean":
			if _, ok := v.(bool); ok {
				return true
			}
		case "number":
			if _, ok := v.(float64); ok {
				return true
			}
		case "integer":
			if f, ok := v.(float64); ok && f == float64(int64(f)) {
				return true
			}
		}
	}
	return false
}

func TestValidatorRejectsDrift(t *testing.T) {
	s := map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "integer"}}, "required": []any{"a"}}
	if errs := validate(s, map[string]any{"a": 1.0}, "$"); len(errs) != 0 {
		t.Fatal(errs)
	}
	for _, bad := range []map[string]any{{}, {"a": "x"}, {"a": 1.5}, {"a": 1.0, "b": true}} {
		if errs := validate(s, bad, "$"); len(errs) == 0 {
			t.Errorf("%v passed", bad)
		}
	}
}

func checkAgainst(t *testing.T, schema, out string) {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("%s: not JSON: %v\n%s", schema, err, out)
	}
	if errs := validate(schemaByName(t, schema), v, "$"); len(errs) > 0 {
		t.Errorf("%s output does not match its schema:\n  %s\n%s", schema, strings.Join(errs, "\n  "), out)
	}
}

// TestJSONOutputsMatchSchemas runs commands against the fixture instance and
// validates their --json output against the published schemas.
func TestJSONOutputsMatchSchemas(t *testing.T) {
	const instID = "26.3-fabric-mod"
	fx := newFakeModrinth(t)
	fx.searchHits = []map[string]any{{"project_id": sodiumProjectID, "slug": sodiumSlug, "title": sodiumTitle, "downloads": 10}}
	mcDir, _ := newTestInstance(t, instID, map[string][]byte{
		sodiumOldFile:   []byte(sodiumOldJar),
		lithiumFile:     []byte(lithiumJar),
		"my-tweaks.jar": fabricJar(t, "mytweaks", "My Tweaks", "1.0.0", "sodium"),
	})
	writeTestConfig(t, mcDir, fx.API())
	fakeFabricMeta(t)
	target := filepath.Join(mcDir, "versions", "26.3-target")
	if err := os.MkdirAll(filepath.Join(target, "mods"), 0o755); err != nil {
		t.Fatal(err)
	}
	vj := `{"id":"26.3-target","inheritsFrom":"26.3","mainClass":"net.fabricmc.loader.impl.launch.knot.KnotClient","libraries":[{"name":"net.fabricmc:fabric-loader:0.16.0"}]}`
	if err := os.WriteFile(filepath.Join(target, "26.3-target.json"), []byte(vj), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		schema string
		args   []string
	}{
		{"instances", []string{"instances"}},
		{"scan", []string{"scan", instID}},
		{"scan", []string{"list", instID}},
		{"outdated", []string{"outdated", instID}},
		{"outdated", []string{"update", instID, "--dry-run"}},
		{"doctor", []string{"doctor", instID}},
		{"deps", []string{"deps", instID}},
		{"search", []string{"search", "sodium"}},
		{"add", []string{"add", sodiumSlug, "-i", instID, "--dry-run", "--yes"}},
		{"remove", []string{"remove", "mytweaks", "-i", instID, "--dry-run", "--yes"}},
		{"rollback-list", []string{"rollback", instID, "--list"}},
		{"rollback", []string{"rollback", instID, "--dry-run"}},
		{"export", []string{"export", filepath.Join(t.TempDir(), "p.mrpack"), instID}},
		{"lock", []string{"lock", instID}},
		{"sync", []string{"sync", instID, "--dry-run"}},
		{"cache-info", []string{"cache", "info"}},
		{"cache-prune", []string{"cache", "prune", "--dry-run"}},
		{"config-list", []string{"config", "list"}},
		{"config-set", []string{"config", "set", "concurrency", "4"}},
		{"upgrade", []string{"upgrade", instID, "--to", "26.4", "--check"}},
		{"migrate", []string{"migrate", instID, "26.3-target", "--dry-run"}},
		{"version", []string{"version"}},
		{"schedule-status", []string{"schedule", "status"}},
		{"watch", []string{"watch", instID, "--once"}},
		{"cache-clear", []string{"cache", "clear"}},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			_, stdout, stderr := executeCLI(t, append(c.args, "--json")...)
			if strings.TrimSpace(stdout) == "" {
				t.Fatalf("no JSON printed (stderr: %s)", strings.TrimSpace(stderr))
			}
			checkAgainst(t, c.schema, stdout)
		})
	}
}
