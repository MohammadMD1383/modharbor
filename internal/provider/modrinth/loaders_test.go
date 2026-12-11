package modrinth

import (
	"context"
	"net/http"
	"reflect"
	"testing"
)

func TestWithFallbackLoaders(t *testing.T) {
	cases := map[string]struct{ in, want []string }{
		"quilt also takes fabric": {[]string{"quilt"}, []string{"quilt", "fabric"}},
		"fabric stays fabric":     {[]string{"fabric"}, []string{"fabric"}},
		"no duplicates":           {[]string{"quilt", "fabric"}, []string{"quilt", "fabric"}},
		"forge untouched":         {[]string{"forge"}, []string{"forge"}},
		"empty":                   {nil, nil},
	}
	for name, tc := range cases {
		if got := WithFallbackLoaders(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v want %v", name, got, tc.want)
		}
	}
}

// A Quilt instance must find Fabric-only projects: Quilt loads Fabric mods.
func TestVersionsForQuiltAlsoRequestsFabric(t *testing.T) {
	var loaders string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		loaders = r.URL.Query().Get("loaders")
		writeJSON(t, w, []Version{})
	})
	if _, err := c.Versions(context.Background(), "sodium", VersionListOptions{Loaders: []string{"quilt"}}); err != nil {
		t.Fatal(err)
	}
	if loaders != `["quilt","fabric"]` {
		t.Errorf("loaders = %s", loaders)
	}
	v := Version{Loaders: []string{"fabric"}, GameVersions: []string{"26.3"}}
	if !v.Supports("26.3", "quilt") {
		t.Error("a Fabric build should be usable on Quilt")
	}
	if v.Supports("26.3", "forge") {
		t.Error("a Fabric build is not usable on Forge")
	}
}
