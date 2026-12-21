package modrinth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync/atomic"
	"testing"
	"time"
)

func TestProjectsBatchUsesOneRequestAndCaches(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/projects" {
			t.Errorf("unexpected path %q", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var ids []string
		if err := json.Unmarshal([]byte(r.URL.Query().Get("ids")), &ids); err != nil {
			t.Errorf("ids not a JSON array: %v", err)
		}
		var out []Project
		for _, id := range ids {
			if id == "gone" {
				continue // unknown ids are just absent
			}
			out = append(out, Project{ID: id, Slug: id + "-slug", ClientSide: "required", ServerSide: "unsupported"})
		}
		writeJSON(t, w, out)
	}))
	t.Cleanup(srv.Close)
	c := New(Options{BaseURL: srv.URL, HTTP: srv.Client(), CacheTTL: time.Minute})

	got, err := c.ProjectsBatch(context.Background(), []string{"a", "b", "a", "", "gone"})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("requests = %d, want 1", calls.Load())
	}
	ids := []string{}
	for _, p := range got {
		ids = append(ids, p.ID)
		if p.ClientSide != "required" || p.ServerSide != "unsupported" {
			t.Errorf("sides not decoded: %+v", p)
		}
	}
	sort.Strings(ids)
	if len(ids) != 2 || ids[0] != "a" || ids[1] != "b" {
		t.Fatalf("ids = %v, want [a b]", ids)
	}

	// Cached now: neither the batch nor a single lookup goes out again.
	if _, err := c.ProjectsBatch(context.Background(), []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Project(context.Background(), "a-slug"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("requests after cached lookups = %d, want 1", calls.Load())
	}
}

func TestProjectsBatchFallsBackToSingleLookups(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/project/a":
			writeJSON(t, w, Project{ID: "a", ClientSide: "optional", ServerSide: "required"})
		default:
			http.NotFound(w, r) // no /projects, and "b" is unknown
		}
	}))
	t.Cleanup(srv.Close)
	c := New(Options{BaseURL: srv.URL, HTTP: srv.Client()})

	got, err := c.ProjectsBatch(context.Background(), []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "a" || got[0].ServerSide != "required" {
		t.Fatalf("got %+v, want only project a", got)
	}
}
