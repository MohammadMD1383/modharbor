package cli

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohammadMD1383/modharbor/internal/hashutil"
)

// loaderFake serves one project whose builds declare Fabric Loader ranges.
func loaderFake(t *testing.T, builds map[string]string, order []string) *httptest.Server {
	t.Helper()
	jars := map[string][]byte{}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/files/"):
			_, _ = w.Write(jars[strings.TrimPrefix(r.URL.Path, "/files/")])
		case r.URL.Path == "/v2/project/kotlin" || r.URL.Path == "/v2/project/KOTLIN01":
			writeJSON(w, map[string]any{"id": "KOTLIN01", "slug": "kotlin", "title": "Kotlin", "project_type": "mod"})
		case r.URL.Path == "/v2/project/KOTLIN01/version":
			var out []any
			for i, number := range order {
				name := "kotlin-" + number + ".jar"
				body := jars[name]
				out = append(out, map[string]any{
					"id": "v" + number, "project_id": "KOTLIN01", "name": number, "version_number": number,
					"version_type": "release", "game_versions": []string{"26.3"}, "loaders": []string{"fabric"},
					"date_published": []string{"2026-03-01T00:00:00Z", "2026-02-01T00:00:00Z", "2026-01-01T00:00:00Z"}[i],
					"files": []any{map[string]any{
						"hashes": map[string]string{"sha1": hashutil.SHA1Bytes(body), "sha512": hashutil.SHA512Bytes(body)},
						"url":    srv.URL + "/files/" + name, "filename": name, "primary": true, "size": len(body),
					}},
				})
			}
			writeJSON(w, out)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	for number, needs := range builds {
		jars["kotlin-"+number+".jar"] = fabricJar(t, "fabric-language-kotlin", "Kotlin", number, `{"fabricloader":"`+needs+`"}`)
	}
	return srv
}

// Regression: add installed the newest build even when it needed a newer
// Fabric Loader than the instance has (real case: Fabric Language Kotlin
// 1.14 on loader 0.16), leaving a game that refuses to start.
func TestAddPicksTheNewestBuildTheLoaderCanRun(t *testing.T) {
	srv := loaderFake(t, map[string]string{"2.0": ">=0.19.5", "1.0": ">=0.15.0"}, []string{"2.0", "1.0"})
	mcDir, inst := newTestInstance(t, "26.3-fabric-mod", nil)
	writeTestConfig(t, mcDir, srv.URL+"/v2")

	out, err := captureCLI(t, "add", "kotlin", "26.3-fabric-mod", "--yes")
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	if got := strings.Join(modsIn(t, filepath.Join(inst, "mods")), ","); got != "kotlin-1.0.jar" {
		t.Errorf("mods = %s, want kotlin-1.0.jar\n%s", got, out)
	}
	mustContain(t, out, "held back: Kotlin 2.0 needs fabricloader >=0.19.5 (installed: 0.16.0)")
}

func TestAddRefusesWhenNoBuildFitsTheLoader(t *testing.T) {
	srv := loaderFake(t, map[string]string{"2.0": ">=0.19.5"}, []string{"2.0"})
	mcDir, inst := newTestInstance(t, "26.3-fabric-mod", nil)
	writeTestConfig(t, mcDir, srv.URL+"/v2")

	out, err := captureCLI(t, "add", "kotlin", "26.3-fabric-mod", "--yes")
	if err == nil {
		t.Fatalf("add succeeded; want a refusal\n%s", out)
	}
	if !strings.Contains(err.Error(), "install a newer loader") {
		t.Errorf("error = %v", err)
	}
	if got := modsIn(t, filepath.Join(inst, "mods")); len(got) != 0 {
		t.Errorf("mods = %v, want none", got)
	}
}
