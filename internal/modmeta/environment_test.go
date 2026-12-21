package modmeta

import (
	"path/filepath"
	"testing"
)

func TestReadEnvironment(t *testing.T) {
	cases := []struct {
		name    string
		entries map[string]string
		want    string
	}{
		{
			name:    "fabric client",
			entries: map[string]string{"fabric.mod.json": `{"schemaVersion":1,"id":"minimap","version":"1","environment":"client"}`},
			want:    EnvClient,
		},
		{
			name:    "fabric server",
			entries: map[string]string{"fabric.mod.json": `{"schemaVersion":1,"id":"ledger","version":"1","environment":"server"}`},
			want:    EnvServer,
		},
		{
			name:    "fabric both",
			entries: map[string]string{"fabric.mod.json": `{"schemaVersion":1,"id":"lithium","version":"1","environment":"*"}`},
			want:    EnvBoth,
		},
		{
			// The spec defaults to "*", but an undeclared side is reported
			// as unknown so a real declaration elsewhere can win.
			name:    "fabric undeclared",
			entries: map[string]string{"fabric.mod.json": `{"schemaVersion":1,"id":"x","version":"1"}`},
			want:    "",
		},
		{
			name:    "fabric nonsense",
			entries: map[string]string{"fabric.mod.json": `{"schemaVersion":1,"id":"x","version":"1","environment":"moon"}`},
			want:    "",
		},
		{
			// An unexpected field type sends parsing down the minimal path,
			// which must still read the environment.
			name:    "fabric minimal path",
			entries: map[string]string{"fabric.mod.json": `{"schemaVersion":1,"id":"x","version":"1","environment":"client","depends":"oops"}`},
			want:    EnvClient,
		},
		{
			name:    "quilt dedicated server",
			entries: map[string]string{"quilt.mod.json": `{"schema_version":1,"quilt_loader":"q","version":"1","minecraft":{"environment":"dedicated_server"}}`},
			want:    EnvServer,
		},
		{
			name:    "quilt client",
			entries: map[string]string{"quilt.mod.json": `{"schema_version":1,"quilt_loader":"q","version":"1","minecraft":{"environment":"client"}}`},
			want:    EnvClient,
		},
		{
			name: "forge display test client",
			entries: map[string]string{"META-INF/mods.toml": `modLoader="javafml"
[[mods]]
modId="jei_overlay"
version="1"
displayTest="IGNORE_ALL_VERSION"
`},
			want: EnvClient,
		},
		{
			name: "forge display test server",
			entries: map[string]string{"META-INF/mods.toml": `modLoader="javafml"
[[mods]]
modId="serverutil"
version="1"
displayTest="IGNORE_SERVER_VERSION"
`},
			want: EnvServer,
		},
		{
			name: "forge client side only",
			entries: map[string]string{"META-INF/mods.toml": `modLoader="javafml"
clientSideOnly=true
[[mods]]
modId="hud"
version="1"
`},
			want: EnvClient,
		},
		{
			name: "forge default display test",
			entries: map[string]string{"META-INF/mods.toml": `modLoader="javafml"
[[mods]]
modId="plain"
version="1"
displayTest="MATCH_VERSION"
[[dependencies.plain]]
modId="forge"
mandatory=true
side="CLIENT"
`},
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			jar := filepath.Join(t.TempDir(), "m.jar")
			writeZip(t, jar, tc.entries)
			m, err := Read(jar)
			if err != nil {
				t.Fatal(err)
			}
			if m.IsEmpty() {
				t.Fatalf("descriptor not parsed: %+v", m)
			}
			if m.Environment != tc.want {
				t.Errorf("Environment = %q, want %q", m.Environment, tc.want)
			}
		})
	}
}
