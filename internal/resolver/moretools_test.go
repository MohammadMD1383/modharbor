package resolver

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohammadMD1383/modharbor/internal/modmeta"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
	"github.com/MohammadMD1383/modharbor/internal/store"
)

// Regression for the private moretools-1.3.0+26.4.jar (mod id "more-tools",
// 2,791,852 bytes). Its hash is unknown to Modrinth, but the slug "more-tools"
// belongs to the unrelated "More Tools (Polymer)" project, which publishes a
// 1.3.0+1.20.6 build of a different size. The jar was matched to Polymer when
// it was resolved without its size, and doctor then warned
// "More Tools (Polymer) has no build for MC 26.4".
func TestPrivateMoreTools130IsNotMatchedToPolymer(t *testing.T) {
	for _, size := range []int64{2_791_852, 0} {
		srv := newPolymerServer(t)
		st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		// A stale slug match cached by an older modharbor must not be trusted.
		st.Put(store.Resolution{
			SHA1: "ca5d80ce77855a9c95c5d741a482e771b892f590", Provider: "modrinth",
			ProjectID: "S6P4vaGq", Slug: "more-tools", Title: "More Tools (Polymer)",
			Method: MethodSlug, Confidence: 0.9,
		})
		r := New(Options{Modrinth: modrinth.New(modrinth.Options{BaseURL: srv.URL, HTTP: srv.Client()}), Cache: st}).
			ForInstance("26.4", "fabric")

		res := r.Resolve(context.Background(), Candidate{
			FileName: "moretools-1.3.0+26.4.jar",
			SHA1:     "ca5d80ce77855a9c95c5d741a482e771b892f590",
			Size:     size,
			Meta: &modmeta.Meta{
				ModID: "more-tools", Name: "More Tools", Version: "1.3.0", Loader: modmeta.LoaderFabric,
			},
		})
		if res.Resolution.ProjectID != "" || res.Resolution.Method != MethodUnmatched {
			t.Errorf("size %d: private More Tools matched project %q (%q) via %q",
				size, res.Resolution.ProjectID, res.Resolution.Title, res.Resolution.Method)
		}
		if prev, ok := st.Lookup("ca5d80ce77855a9c95c5d741a482e771b892f590"); ok && prev.ProjectID != "" {
			t.Errorf("size %d: stale Polymer match still cached: %+v", size, prev)
		}
	}
}

// The published jar fallback still accepts a renamed mirror copy of the real
// project when the mod id inside agrees.
func TestPublishedJarModIDConfirmsRenamedMirror(t *testing.T) {
	srv := newPolymerServer(t)
	r := New(Options{Modrinth: modrinth.New(modrinth.Options{BaseURL: srv.URL, HTTP: srv.Client()})})
	res := r.Resolve(context.Background(), Candidate{
		FileName: "More Tools (mirror copy).jar",
		SHA1:     "feedface",
		Size:     123_456,
		Meta:     &modmeta.Meta{ModID: "moretools", Name: "More Tools", Version: "9.9.9", Loader: modmeta.LoaderFabric},
	})
	if res.Resolution.ProjectID != "S6P4vaGq" {
		t.Fatalf("expected the Polymer project via mod id agreement, got %+v (err %v)", res.Resolution, res.Err)
	}
}

func polymerJar() []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("fabric.mod.json")
	_, _ = w.Write([]byte(`{"schemaVersion":1,"id":"moretools","version":"1.3.0+1.20.6","name":"More Tools"}`))
	_ = zw.Close()
	return buf.Bytes()
}

func newPolymerServer(t *testing.T) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	jar := polymerJar()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case p == "/files/moretools-1.3.0+1.20.6.jar":
			_, _ = w.Write(jar)
		case strings.HasPrefix(p, "/version_file/"):
			w.WriteHeader(http.StatusNotFound)
		case p == "/project/more-tools" || p == "/project/S6P4vaGq":
			writeJSON(w, modrinth.Project{ID: "S6P4vaGq", Slug: "more-tools", Title: "More Tools (Polymer)", Loaders: []string{"fabric"}})
		case p == "/project/S6P4vaGq/version" || p == "/project/more-tools/version":
			writeJSON(w, []modrinth.Version{
				{ID: "poly-130", ProjectID: "S6P4vaGq", VersionNumber: "1.3.0+1.20.6", VersionType: "release",
					Loaders: []string{"fabric"}, GameVersions: []string{"1.20.6"},
					Files: []modrinth.File{{Filename: "moretools-1.3.0+1.20.6.jar", Primary: true, Size: 791_229, URL: srv.URL + "/files/moretools-1.3.0+1.20.6.jar"}}},
				{ID: "poly-100", ProjectID: "S6P4vaGq", VersionNumber: "1.0.0", VersionType: "release",
					Loaders: []string{"fabric"}, GameVersions: []string{"1.20.1"},
					Files: []modrinth.File{{Filename: "moretools-1.0.0.jar", Primary: true, Size: 8_876_666, URL: srv.URL + "/files/moretools-1.3.0+1.20.6.jar"}}},
			})
		case p == "/search":
			writeJSON(w, modrinth.SearchResponse{Hits: []modrinth.Hit{{ProjectID: "S6P4vaGq", Slug: "more-tools", Title: "More Tools (Polymer)", Downloads: 1000}}, TotalHits: 1})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}
