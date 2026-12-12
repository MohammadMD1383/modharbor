package modmeta

import "testing"

// YetAnotherConfigLib quotes its dependency table headers. They used to be
// read as part of [[mods]], so the last dependency's modId ("minecraft")
// replaced the mod's own id and doctor reported Minecraft as provided by YACL.
func TestModsTomlQuotedDependencyHeaders(t *testing.T) {
	const toml = `modLoader = "javafml"
loaderVersion = ""
license = "LGPL-3.0-or-later"

[[mods]]
modId = "yet_another_config_lib_v3"
version = "3.7.1+1.21.4-fabric"
displayName = "YetAnotherConfigLib"

[["dependencies.yet_another_config_lib_v3"]]
modId = "forge"
mandatory = true

[["dependencies.yet_another_config_lib_v3"]]
modId = "minecraft"
mandatory = true
versionRange = "1.21.4"
`
	m, ok := parseModsToml(toml)
	if !ok {
		t.Fatal("not parsed")
	}
	if m.ModID != "yet_another_config_lib_v3" {
		t.Errorf("ModID = %q, want yet_another_config_lib_v3", m.ModID)
	}
	if m.Version != "3.7.1+1.21.4-fabric" {
		t.Errorf("Version = %q", m.Version)
	}
	if got := m.DependsOn["minecraft"]; got != "1.21.4" {
		t.Errorf("DependsOn[minecraft] = %q, want 1.21.4", got)
	}
}
