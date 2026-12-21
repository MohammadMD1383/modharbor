package mrpack

import (
	"archive/zip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/MohammadMD1383/modharbor/internal/hashutil"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
	"github.com/MohammadMD1383/modharbor/internal/side"
)

// sidePack is an instance whose mods cover each way a side can be known:
//
//	hud.jar     Modrinth: client required, server unsupported
//	lib.jar     Modrinth: client optional, server required
//	ledger.jar  Modrinth: unknown/unknown; jar declares "server"
//	plain.jar   Modrinth: unknown/unknown; jar declares nothing
//	private.jar not on Modrinth; jar declares "client"
type sidePack struct {
	srv      *httptest.Server
	instPath string

	mu       sync.Mutex
	requests []string
}

func newSidePack(t *testing.T) *sidePack {
	t.Helper()
	p := &sidePack{instPath: writeInstance(t, t.TempDir(), "side-test")}
	mods := filepath.Join(p.instPath, "mods")

	type mod struct {
		file, id, env, client, server string
		published                     bool
	}
	all := []mod{
		{"hud.jar", "hud", "", "required", "unsupported", true},
		{"lib.jar", "lib", "", "optional", "required", true},
		{"ledger.jar", "ledger", "server", "unknown", "unknown", true},
		{"plain.jar", "plain", "", "unknown", "unknown", true},
		{"private.jar", "private", "client", "", "", false},
	}
	versions := map[string]modrinth.Version{}
	projects := map[string]modrinth.Project{}
	for _, m := range all {
		body := `{"schemaVersion":1,"id":"` + m.id + `","version":"1"`
		if m.env != "" {
			body += `,"environment":"` + m.env + `"`
		}
		body += `}`
		path := filepath.Join(mods, m.file)
		writeZip(t, path, map[string]string{"fabric.mod.json": body})
		if !m.published {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sha1 := hashutil.SHA1Bytes(raw)
		versions[sha1] = modrinth.Version{
			ID: "v-" + m.id, ProjectID: "p-" + m.id, VersionNumber: "1",
			Files: []modrinth.File{{
				Filename: m.file, Primary: true, Size: int64(len(raw)),
				URL:    "https://cdn.modrinth.com/data/p-" + m.id + "/" + m.file,
				Hashes: map[string]string{"sha1": sha1, "sha512": hashutil.SHA512Bytes(raw)},
			}},
		}
		projects["p-"+m.id] = modrinth.Project{
			ID: "p-" + m.id, Title: strings.ToUpper(m.id), ClientSide: m.client, ServerSide: m.server,
		}
	}

	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.requests = append(p.requests, r.URL.Path)
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/v2/version_file/"):
			v, ok := versions[strings.TrimPrefix(r.URL.Path, "/v2/version_file/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(v)
		case r.URL.Path == "/v2/projects":
			var ids []string
			_ = json.Unmarshal([]byte(r.URL.Query().Get("ids")), &ids)
			out := []modrinth.Project{}
			for _, id := range ids {
				if pr, ok := projects[id]; ok {
					out = append(out, pr)
				}
			}
			_ = json.NewEncoder(w).Encode(out)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *sidePack) client() *modrinth.Client {
	return modrinth.New(modrinth.Options{BaseURL: p.srv.URL + "/v2", HTTP: p.srv.Client()})
}

// manifestEnv reads each files[] entry's env map straight from the archive,
// so the test sees exactly what a launcher would.
func manifestEnv(t *testing.T, path string) map[string]map[string]string {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	rc, err := findIndex(t, &zr.Reader)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	var raw struct {
		Files []struct {
			Path string            `json:"path"`
			Env  map[string]string `json:"env"`
		} `json:"files"`
	}
	if err := json.NewDecoder(rc).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]string{}
	for _, f := range raw.Files {
		out[f.Path] = f.Env
	}
	return out
}

func TestExportWritesAccurateEnv(t *testing.T) {
	p := newSidePack(t)
	res, err := Export(context.Background(), p.client(), t.TempDir(), p.instPath, "26.3", "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Resolved != 4 || res.Overrides != 1 || len(res.Skipped) != 0 {
		t.Fatalf("unexpected tally: %+v", res)
	}

	env := manifestEnv(t, res.Path)
	want := map[string]map[string]string{
		"mods/hud.jar":    {"client": "required", "server": "unsupported"},
		"mods/lib.jar":    {"client": "optional", "server": "required"},
		"mods/ledger.jar": {"client": "unsupported", "server": "required"},
		"mods/plain.jar":  nil, // nothing known: no env, i.e. required on both
	}
	for path, w := range want {
		got, listed := env[path]
		if !listed {
			t.Errorf("%s missing from files[]", path)
			continue
		}
		if len(got) != len(w) || got["client"] != w["client"] || got["server"] != w["server"] {
			t.Errorf("%s env = %v, want %v", path, got, w)
		}
	}
	for path, e := range env {
		for k, v := range e {
			if v != EnvRequired && v != EnvOptional && v != EnvUnsupported {
				t.Errorf("%s env[%s] = %q is not a valid mrpack value", path, k, v)
			}
		}
	}

	// The pack must still load under our own validation.
	if _, err := Load(res.Path); err != nil {
		t.Fatalf("Load: %v", err)
	}

	// Every project came from one batched request, not one per mod.
	batches := 0
	for _, r := range p.requests {
		if r == "/v2/projects" {
			batches++
		}
		if strings.HasPrefix(r, "/v2/project/") {
			t.Errorf("per-project request %s; projects should be batched", r)
		}
	}
	if batches != 1 {
		t.Errorf("/projects requests = %d, want 1", batches)
	}
}

func TestExportForServerLeavesOutClientMods(t *testing.T) {
	p := newSidePack(t)
	res, err := ExportFor(context.Background(), p.client(), t.TempDir(), p.instPath, "26.3", "", side.Server)
	if err != nil {
		t.Fatal(err)
	}
	skipped := map[string]string{}
	for _, s := range res.Skipped {
		skipped[s.FileName] = s.Reason
	}
	for _, f := range []string{"hud.jar", "private.jar"} {
		if !strings.Contains(skipped[f], "client-only") {
			t.Errorf("%s: skip reason %q, want client-only", f, skipped[f])
		}
	}
	if len(skipped) != 2 || res.Resolved != 3 || res.Overrides != 0 {
		t.Fatalf("unexpected tally: %+v", res)
	}
	env := manifestEnv(t, res.Path)
	if _, ok := env["mods/hud.jar"]; ok {
		t.Error("client-only hud.jar was exported for a server")
	}
}

func TestExportForClientLeavesOutServerMods(t *testing.T) {
	p := newSidePack(t)
	res, err := ExportFor(context.Background(), p.client(), t.TempDir(), p.instPath, "26.3", "", side.Client)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].FileName != "ledger.jar" ||
		!strings.Contains(res.Skipped[0].Reason, "server-only") {
		t.Fatalf("Skipped = %+v, want only ledger.jar as server-only", res.Skipped)
	}
	if res.Resolved != 3 || res.Overrides != 1 {
		t.Fatalf("unexpected tally: %+v", res)
	}
}
