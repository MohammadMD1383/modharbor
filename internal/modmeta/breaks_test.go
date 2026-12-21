package modmeta

import (
	"path/filepath"
	"testing"
)

func readTestJar(t *testing.T, entries map[string]string) *Meta {
	t.Helper()
	jar := filepath.Join(t.TempDir(), "mod.jar")
	writeZip(t, jar, entries)
	m, err := Read(jar)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestFabricBreaksKeepTheirRange(t *testing.T) {
	m := readTestJar(t, map[string]string{"fabric.mod.json": `{
		"schemaVersion": 1, "id": "iris", "version": "1.8.0",
		"depends": {"sodium": "0.6.x"},
		"breaks": {"optifabric": "*", "sodium": ["<0.5", ">=0.7"]},
		"conflicts": {"oculus": ">=1.0"}
	}`})
	if got := m.Breaks["optifabric"]; got != "*" {
		t.Errorf("breaks optifabric = %q, want *", got)
	}
	if got := m.Breaks["sodium"]; got != "<0.5 || >=0.7" {
		t.Errorf("breaks sodium = %q, want the range array joined as alternatives", got)
	}
	if got := m.Conflicts["oculus"]; got != ">=1.0" {
		t.Errorf("conflicts oculus = %q, want >=1.0", got)
	}
	if _, ok := m.Conflicts["optifabric"]; ok {
		t.Error("a break must not also be recorded as a soft conflict")
	}
}

// A descriptor with an odd field type falls back to the minimal decode, which
// must still keep the breaks.
func TestFabricMinimalDecodeKeepsBreaks(t *testing.T) {
	m := readTestJar(t, map[string]string{"fabric.mod.json": `{
		"schemaVersion": 1, "id": "odd", "version": "1.0",
		"entrypoints": 42,
		"breaks": {"sodium": "<0.6"}
	}`})
	if m.ModID != "odd" || m.Breaks["sodium"] != "<0.6" {
		t.Errorf("got id %q breaks %v", m.ModID, m.Breaks)
	}
}

func TestNoBreaksLeavesTheMapNil(t *testing.T) {
	m := readTestJar(t, map[string]string{"fabric.mod.json": `{"schemaVersion":1,"id":"plain","version":"1"}`})
	if len(m.Breaks) != 0 {
		t.Errorf("Breaks = %v, want none", m.Breaks)
	}
}

// quilt.mod.json as Quilt publishes it: everything under "quilt_loader".
func TestQuiltLoaderSchema(t *testing.T) {
	m := readTestJar(t, map[string]string{"quilt.mod.json": `{
		"schema_version": 1,
		"quilt_loader": {
			"group": "org.example", "id": "example", "version": "2.1.0",
			"metadata": {"name": "Example", "contributors": {"Alice": "Owner"}, "license": ["MIT"]},
			"depends": [
				"quilt_loader",
				{"id": "org.quiltmc:qsl", "versions": ">=6.0"},
				{"id": "sodium", "versions": {"any": ["0.5.x", "0.6.x"]}},
				{"id": "modmenu", "optional": true},
				[{"id": "a"}, {"id": "b"}]
			],
			"breaks": [
				{"id": "optifabric"},
				{"id": "lithium", "versions": {"all": [">=0.10", "<0.12"]}},
				{"id": "phosphor", "unless": "starlight"}
			]
		}
	}`})
	if m.ModID != "example" || m.Name != "Example" || m.Version != "2.1.0" || m.Loader != LoaderQuilt {
		t.Fatalf("identity = %q %q %q %q", m.ModID, m.Name, m.Version, m.Loader)
	}
	want := map[string]string{"quilt_loader": "*", "qsl": ">=6.0", "sodium": "0.5.x || 0.6.x"}
	for id, spec := range want {
		if got := m.DependsOn[id]; got != spec {
			t.Errorf("depends %s = %q, want %q", id, got, spec)
		}
	}
	if len(m.DependsOn) != len(want) {
		t.Errorf("depends = %v, want only %v (alternatives have no single target)", m.DependsOn, want)
	}
	if _, ok := m.Recommends["modmenu"]; !ok {
		t.Error("an optional dependency belongs in Recommends")
	}
	if m.Breaks["optifabric"] != "*" || m.Breaks["lithium"] != ">=0.10 <0.12" {
		t.Errorf("breaks = %v", m.Breaks)
	}
	if _, ok := m.Breaks["phosphor"]; ok {
		t.Error("a break with \"unless\" is conditional and must not be reported")
	}
}

// The older flat shape is still read, with incompatible entries as breaks.
func TestQuiltFlatShapeIncompatible(t *testing.T) {
	m := readTestJar(t, map[string]string{"quilt.mod.json": `{"schema_version":1,"quilt_loader":"mymod","version":"1",
		"depends":[{"id":"sodium","versions":["<0.5"],"type":"incompatible"},{"id":"oculus","type":"conflicting"}]}`})
	if m.Breaks["sodium"] != "<0.5" || m.Conflicts["oculus"] != "*" {
		t.Errorf("breaks %v conflicts %v", m.Breaks, m.Conflicts)
	}
}

func TestNeoForgeDependencyTypes(t *testing.T) {
	toml := `
modLoader="javafml"
loaderVersion="[4,)"

[[mods]]
modId="embeddium"
version="1.0.0"
displayName="Embeddium"

[[dependencies.embeddium]]
modId="neoforge"
type="required"
versionRange="[21.0,)"
ordering="NONE"
side="BOTH"

[[dependencies.embeddium]]
modId="rubidium"
type="incompatible"
versionRange="[0,)"
reason="Embeddium replaces Rubidium"

[[dependencies.embeddium]]
modId="oculus"
type="discouraged"
versionRange="(,1.6)"

[[dependencies.embeddium]]
modId="jei"
type="optional"
ordering="AFTER"
`
	m := readTestJar(t, map[string]string{"META-INF/neoforge.mods.toml": toml})
	if m.ModID != "embeddium" || m.Loader != LoaderNeoForge {
		t.Fatalf("id %q loader %q, want embeddium on neoforge", m.ModID, m.Loader)
	}
	if m.DependsOn["neoforge"] != "[21.0,)" {
		t.Errorf("depends = %v", m.DependsOn)
	}
	if m.Breaks["rubidium"] != "[0,)" {
		t.Errorf("breaks = %v", m.Breaks)
	}
	if m.Conflicts["oculus"] != "(,1.6)" {
		t.Errorf("conflicts = %v", m.Conflicts)
	}
	if _, ok := m.Recommends["jei"]; !ok {
		t.Errorf("recommends = %v", m.Recommends)
	}
}

// Forge's mandatory flag decides the relationship; an ordering key after it
// used to overwrite it and turn every required dependency optional.
func TestForgeMandatorySurvivesOrdering(t *testing.T) {
	toml := `
[[mods]]
modId="create"
version="0.5.1"

[[dependencies.create]]
modId="flywheel"
mandatory=true
versionRange="[0.6.9,0.6.10)"
ordering="AFTER"
side="CLIENT"
`
	m := readTestJar(t, map[string]string{"META-INF/mods.toml": toml})
	if m.DependsOn["flywheel"] != "[0.6.9,0.6.10)" {
		t.Errorf("depends = %v, recommends = %v", m.DependsOn, m.Recommends)
	}
}
