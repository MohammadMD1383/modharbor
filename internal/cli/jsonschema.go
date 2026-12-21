package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"
)

// Every --json payload is described by a JSON Schema generated from the Go
// type that produces it, so the published schemas cannot drift from the code:
//
//	go generate ./internal/cli   writes docs/json.md and docs/schemas/*.json
//
// TestJSONDocsAreUpToDate fails when a payload type changes without the
// schemas being regenerated, and TestJSONOutputsMatchSchemas runs commands
// against fixtures and validates what they print, strictly, against the
// schema for that command.

// jsonPayload documents one command's --json output.
type jsonPayload struct {
	// Name is the schema file's base name and the docs anchor.
	Name string
	// Commands lists the invocations that print this payload.
	Commands []string
	// Summary is one sentence for the docs.
	Summary string
	// Type is the Go type encoded (before schemaVersion is added).
	Type reflect.Type
	// Stream marks payloads printed once per line (NDJSON) rather than once.
	Stream bool
}

func typeOf[T any]() reflect.Type { return reflect.TypeOf((*T)(nil)).Elem() }

// jsonPayloads is the registry of every --json payload. A command that prints
// JSON must be listed here; TestJSONOutputsMatchSchemas runs each one.
func jsonPayloads() []jsonPayload {
	return []jsonPayload{
		{Name: "instances", Commands: []string{"instances"}, Summary: "Every instance modharbor found.", Type: typeOf[instancesJSON]()},
		{Name: "scan", Commands: []string{"scan", "list"}, Summary: "Every jar in an instance's mods folder and how it was identified.", Type: typeOf[scanJSON]()},
		{Name: "outdated", Commands: []string{"outdated", "update"}, Summary: "Available updates for an instance.", Type: typeOf[outdatedJSON]()},
		{Name: "watch", Commands: []string{"watch"}, Summary: "One line per check cycle (newline-delimited JSON).", Type: typeOf[watchCycleJSON](), Stream: true},
		{Name: "migrate", Commands: []string{"migrate"}, Summary: "The plan or result of a migration between two instances.", Type: typeOf[migrationJSON]()},
		{Name: "upgrade", Commands: []string{"upgrade"}, Summary: "Readiness, and the result of an upgrade to another Minecraft version.", Type: typeOf[upgradeJSON]()},
		{Name: "doctor", Commands: []string{"doctor"}, Summary: "Problems found in an instance. The exit status is 1 when errors > 0.", Type: typeOf[doctorReport]()},
		{Name: "deps", Commands: []string{"deps"}, Summary: "Every declared dependency and whether it is satisfied.", Type: typeOf[depsJSON]()},
		{Name: "search", Commands: []string{"search"}, Summary: "A page of Modrinth search results, as Modrinth returns them.", Type: typeOf[searchJSON]()},
		{Name: "add", Commands: []string{"add"}, Summary: "What add installed or would install.", Type: typeOf[addJSON]()},
		{Name: "remove", Commands: []string{"remove"}, Summary: "How many jars remove matched.", Type: typeOf[removeJSON]()},
		{Name: "link", Commands: []string{"link"}, Summary: "The identity a jar was pinned to.", Type: typeOf[linkJSON]()},
		{Name: "rollback", Commands: []string{"rollback"}, Summary: "The snapshot restored, or that would be.", Type: typeOf[rollbackJSON]()},
		{Name: "rollback-list", Commands: []string{"rollback --list"}, Summary: "The snapshots available to roll back to.", Type: typeOf[rollbackListJSON]()},
		{Name: "export", Commands: []string{"export"}, Summary: "The .mrpack written and what it contains.", Type: typeOf[exportJSON]()},
		{Name: "import", Commands: []string{"import"}, Summary: "What importing a .mrpack installed.", Type: typeOf[importJSON]()},
		{Name: "lock", Commands: []string{"lock"}, Summary: "The lockfile written.", Type: typeOf[lockJSON]()},
		{Name: "sync", Commands: []string{"sync"}, Summary: "What sync changed, or would change, to match the lock.", Type: typeOf[syncJSON]()},
		{Name: "cache-info", Commands: []string{"cache info"}, Summary: "State file and jar cache statistics.", Type: typeOf[cacheInfoJSON]()},
		{Name: "cache-clear", Commands: []string{"cache clear"}, Summary: "Confirms the state file was removed.", Type: typeOf[cacheClearJSON]()},
		{Name: "cache-prune", Commands: []string{"cache prune"}, Summary: "Expired entries and unused jars removed.", Type: typeOf[cachePruneJSON]()},
		{Name: "config-list", Commands: []string{"config list"}, Summary: "Every setting. Secrets are reported as set or not, never shown.", Type: typeOf[configListJSON]()},
		{Name: "config-set", Commands: []string{"config set"}, Summary: "The setting that was changed.", Type: typeOf[configSetJSON]()},
		{Name: "schedule", Commands: []string{"schedule install", "schedule remove"}, Summary: "The files and commands a schedule change writes or runs.", Type: typeOf[schedulePlanJSON]()},
		{Name: "schedule-status", Commands: []string{"schedule status"}, Summary: "Registered scheduled checks.", Type: typeOf[scheduleStatusJSON]()},
		{Name: "self-update", Commands: []string{"self-update"}, Summary: "The release found and whether it was installed.", Type: typeOf[selfUpdateJSON]()},
		{Name: "version", Commands: []string{"version"}, Summary: "Build information.", Type: typeOf[versionInfoJSON]()},
	}
}

// substitutes maps types with a custom MarshalJSON to the type they encode as.
var substitutes = map[reflect.Type]reflect.Type{
	typeOf[finding](): typeOf[findingJSON](),
}

var timeType = typeOf[time.Time]()

// schemaFor builds a JSON Schema (draft 2020-12) for a payload, including the
// schemaVersion field printJSON adds.
func schemaFor(p jsonPayload) map[string]any {
	s := typeSchema(p.Type, map[reflect.Type]bool{})
	if p.Type.Kind() != reflect.Struct && p.Type.Kind() != reflect.Map {
		s = map[string]any{"type": "object", "properties": map[string]any{"items": s}, "required": []string{"items"}}
	}
	props, _ := s["properties"].(map[string]any)
	props["schemaVersion"] = map[string]any{"const": JSONSchemaVersion, "description": "Version of this payload's shape; see docs/json.md."}
	req, _ := s["required"].([]string)
	s["required"] = append([]string{"schemaVersion"}, req...)
	out := map[string]any{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"$id":     "https://mohammadmd1383.github.io/modharbor/schemas/" + p.Name + ".schema.json",
		"title":   "modharbor " + strings.Join(p.Commands, ", ") + " --json",
	}
	if p.Summary != "" {
		out["description"] = p.Summary
	}
	for k, v := range s {
		out[k] = v
	}
	return out
}

func typeSchema(t reflect.Type, seen map[reflect.Type]bool) map[string]any {
	if sub, ok := substitutes[t]; ok {
		t = sub
	}
	if t == timeType {
		return map[string]any{"type": "string", "format": "date-time"}
	}
	switch t.Kind() {
	case reflect.Pointer:
		s := typeSchema(t.Elem(), seen)
		return nullable(s)
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return map[string]any{"type": "string"}
		}
		return map[string]any{"type": []string{"array", "null"}, "items": typeSchema(t.Elem(), seen)}
	case reflect.Map:
		return map[string]any{"type": []string{"object", "null"}, "additionalProperties": typeSchema(t.Elem(), seen)}
	case reflect.Interface:
		return map[string]any{}
	case reflect.Struct:
		if seen[t] {
			return map[string]any{"type": "object"}
		}
		seen[t] = true
		defer delete(seen, t)
		props := map[string]any{}
		var req []string
		addStructFields(t, props, &req, seen)
		sort.Strings(req)
		s := map[string]any{"type": "object", "properties": props}
		if len(req) > 0 {
			s["required"] = req
		}
		return s
	}
	return map[string]any{}
}

func addStructFields(t reflect.Type, props map[string]any, req *[]string, seen map[reflect.Type]bool) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			ft := f.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				addStructFields(ft, props, req, seen)
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		s := typeSchema(f.Type, seen)
		if d := f.Tag.Get("doc"); d != "" {
			s["description"] = d
		}
		props[name] = s
		if !strings.Contains(opts, "omitempty") {
			*req = append(*req, name)
		}
	}
}

func nullable(s map[string]any) map[string]any {
	switch t := s["type"].(type) {
	case string:
		s["type"] = []string{t, "null"}
	case []string:
		for _, x := range t {
			if x == "null" {
				return s
			}
		}
		s["type"] = append(t, "null")
	}
	return s
}

// JSONDocs renders docs/json.md and every schema file, keyed by path
// relative to the docs directory.
func JSONDocs() map[string]string {
	files := map[string]string{}
	var b strings.Builder
	b.WriteString("# JSON output\n\n")
	b.WriteString("<!-- Generated by `go generate ./internal/cli` from the payload types. Do not edit. -->\n\n")
	b.WriteString(strings.TrimSpace(`
Every command that supports ` + "`--json`" + ` prints one JSON object to stdout
(` + "`watch`" + ` prints one object per line). Human-readable messages, progress and
warnings go to stderr, so stdout is always valid JSON.

## Versioning

Every payload starts with ` + "`\"schemaVersion\": 1`" + `. The version changes only
when a field is **removed, renamed, or changes type or meaning**; those changes
are listed under a "Breaking" heading in the
[changelog](changelog.md). New fields can appear in any release, so ignore
fields you do not know rather than rejecting them.

Fields not marked *required* are left out when empty. Arrays marked as
` + "`array | null`" + ` may be ` + "`null`" + ` instead of ` + "`[]`" + `.

Each payload has a [JSON Schema](https://json-schema.org/) (draft 2020-12),
generated from the code that prints it and published with these docs. The
test suite validates real command output against them.

## Payloads
`))
	b.WriteString("\n\n| Command | Schema | Contents |\n| --- | --- | --- |\n")
	for _, p := range jsonPayloads() {
		cmds := make([]string, len(p.Commands))
		for i, c := range p.Commands {
			cmds[i] = code(c)
		}
		fmt.Fprintf(&b, "| %s | [%s](schemas/%s.schema.json) | %s |\n", strings.Join(cmds, ", "), p.Name, p.Name, p.Summary)
	}
	for _, p := range jsonPayloads() {
		s := schemaFor(p)
		raw, _ := json.MarshalIndent(s, "", "  ")
		files["schemas/"+p.Name+".schema.json"] = string(raw) + "\n"

		fmt.Fprintf(&b, "\n### %s\n\n%s", p.Name, p.Summary)
		if p.Stream {
			b.WriteString(" Each line is one object.")
		}
		fmt.Fprintf(&b, "\n\nPrinted by %s. Schema: [`%s.schema.json`](schemas/%s.schema.json).\n\n", joinCodes(p.Commands), p.Name, p.Name)
		b.WriteString("| Field | Type | Required |\n| --- | --- | --- |\n")
		writeFieldRows(&b, "", s)
	}
	files["json.md"] = b.String()
	return files
}

func joinCodes(cs []string) string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = code("modharbor " + c + " --json")
	}
	return strings.Join(out, ", ")
}

// writeFieldRows lists an object's fields, recursing into nested objects
// and arrays of objects with dotted paths (changes[].title).
func writeFieldRows(b *strings.Builder, prefix string, s map[string]any) {
	props, _ := s["properties"].(map[string]any)
	req := map[string]bool{}
	if r, ok := s["required"].([]string); ok {
		for _, k := range r {
			req[k] = true
		}
	}
	names := make([]string, 0, len(props))
	for k := range props {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool {
		if names[i] == "schemaVersion" || names[j] == "schemaVersion" {
			return names[i] == "schemaVersion"
		}
		return names[i] < names[j]
	})
	for _, k := range names {
		ps, _ := props[k].(map[string]any)
		path := prefix + k
		yes := ""
		if req[k] {
			yes = "yes"
		}
		fmt.Fprintf(b, "| `%s` | %s | %s |\n", path, typeLabel(ps), yes)
		if _, ok := ps["properties"]; ok {
			writeFieldRows(b, path+".", ps)
		}
		if items, ok := ps["items"].(map[string]any); ok {
			if _, ok := items["properties"]; ok {
				writeFieldRows(b, path+"[].", items)
			}
		}
	}
}

func typeLabel(s map[string]any) string {
	if c, ok := s["const"]; ok {
		return fmt.Sprintf("`%v`", c)
	}
	var types []string
	switch t := s["type"].(type) {
	case string:
		types = []string{t}
	case []string:
		types = t
	default:
		return "any"
	}
	for i, t := range types {
		if t == "array" {
			if items, ok := s["items"].(map[string]any); ok {
				types[i] = "array of " + strings.ReplaceAll(typeLabel(items), " | ", "/")
			}
		}
		if t == "string" && s["format"] == "date-time" {
			types[i] = "string (date-time)"
		}
	}
	return strings.Join(types, " \\| ")
}

// WriteJSONDocs writes JSONDocs into docsDir, removing stale schema files.
func WriteJSONDocs(docsDir string) error {
	files := JSONDocs()
	schemaDir := filepath.Join(docsDir, "schemas")
	if err := os.MkdirAll(schemaDir, 0o755); err != nil {
		return err
	}
	old, _ := filepath.Glob(filepath.Join(schemaDir, "*.schema.json"))
	for _, p := range old {
		if _, keep := files["schemas/"+filepath.Base(p)]; !keep {
			if err := os.Remove(p); err != nil {
				return err
			}
		}
	}
	for rel, content := range files {
		path := filepath.Join(docsDir, filepath.FromSlash(rel))
		if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, []byte(content)) {
			continue
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}
