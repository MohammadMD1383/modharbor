package side

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/MohammadMD1383/modharbor/internal/modmeta"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
	"github.com/MohammadMD1383/modharbor/internal/store"
)

func TestOf(t *testing.T) {
	cases := []struct {
		client, server, jar string
		want                Side
	}{
		// Modrinth alone.
		{"required", "unsupported", "", Client},
		{"optional", "unsupported", "", Client},
		{"unsupported", "required", "", Server},
		{"unsupported", "optional", "", Server},
		{"required", "required", "", Both},
		{"required", "optional", "", Both},
		{"optional", "optional", "", Both},
		{"unsupported", "unknown", "", Server},
		{"unknown", "unsupported", "", Client},
		{"unknown", "unknown", "", Unknown},
		{"required", "unknown", "", Unknown},
		{"", "", "", Unknown},
		{"unsupported", "unsupported", "", Unknown},
		{"REQUIRED", "Unsupported", "", Client},

		// Jar fallback when Modrinth has no answer.
		{"", "", modmeta.EnvClient, Client},
		{"", "", modmeta.EnvServer, Server},
		{"", "", modmeta.EnvBoth, Both},
		{"unknown", "unknown", modmeta.EnvClient, Client},
		{"required", "unknown", modmeta.EnvServer, Server},
		{"unsupported", "unsupported", modmeta.EnvServer, Server},

		// Modrinth wins over the jar when it knows.
		{"required", "unsupported", modmeta.EnvBoth, Client},
		{"required", "required", modmeta.EnvClient, Both},
		{"unsupported", "required", modmeta.EnvClient, Server},
	}
	for _, tc := range cases {
		if got := Of(tc.client, tc.server, tc.jar); got != tc.want {
			t.Errorf("Of(%q, %q, %q) = %q, want %q", tc.client, tc.server, tc.jar, got, tc.want)
		}
	}
}

func TestRunsOn(t *testing.T) {
	cases := []struct {
		s, target Side
		want      bool
	}{
		{Client, Server, false},
		{Client, Client, true},
		{Client, Both, true},
		{Server, Client, false},
		{Server, Server, true},
		{Both, Server, true},
		{Both, Client, true},
		{Unknown, Server, true},
		{Unknown, Client, true},
	}
	for _, tc := range cases {
		if got := tc.s.RunsOn(tc.target); got != tc.want {
			t.Errorf("%s.RunsOn(%s) = %v, want %v", tc.s, tc.target, got, tc.want)
		}
		if reason := tc.s.SkipReason(tc.target); (reason == "") != tc.want {
			t.Errorf("%s.SkipReason(%s) = %q, inconsistent with RunsOn", tc.s, tc.target, reason)
		}
	}
}

func TestParse(t *testing.T) {
	for in, want := range map[string]Side{"": Both, "both": Both, "Server": Server, "client": Client} {
		got, err := Parse(in)
		if err != nil || got != want {
			t.Errorf("Parse(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := Parse("dedicated"); err == nil {
		t.Error("Parse(dedicated) accepted an invalid side")
	}
}

func TestLabel(t *testing.T) {
	for s, want := range map[Side]string{Client: "client", Server: "server", Both: "both", Unknown: "?", "": "?"} {
		if got := s.Label(); got != want {
			t.Errorf("%q.Label() = %q, want %q", s, got, want)
		}
	}
}

func TestEnv(t *testing.T) {
	cases := []struct {
		client, server, jar string
		wantC, wantS        string
		wantOK              bool
	}{
		// Valid Modrinth values pass through untouched, optional included.
		{"optional", "required", "", "optional", "required", true},
		{"required", "unsupported", modmeta.EnvBoth, "required", "unsupported", true},
		// "unknown" is not a valid env value; derive from what is known.
		{"unsupported", "unknown", "", "unsupported", "required", true},
		{"unknown", "unknown", modmeta.EnvClient, "required", "unsupported", true},
		{"", "", modmeta.EnvServer, "unsupported", "required", true},
		{"", "", modmeta.EnvBoth, "required", "required", true},
		{"unsupported", "unsupported", "", "", "", false},
		{"", "", "", "", "", false},
	}
	valid := map[string]bool{Required: true, Optional: true, Unsupported: true}
	for _, tc := range cases {
		c, s, ok := Env(tc.client, tc.server, tc.jar)
		if c != tc.wantC || s != tc.wantS || ok != tc.wantOK {
			t.Errorf("Env(%q, %q, %q) = %q, %q, %v; want %q, %q, %v",
				tc.client, tc.server, tc.jar, c, s, ok, tc.wantC, tc.wantS, tc.wantOK)
		}
		if ok && (!valid[c] || !valid[s]) {
			t.Errorf("Env(%q, %q, %q) produced a value the mrpack spec rejects: %q/%q",
				tc.client, tc.server, tc.jar, c, s)
		}
	}
}

func TestLookupBatchesAndCaches(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/projects" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode([]modrinth.Project{
			{ID: "a", ClientSide: "required", ServerSide: "unsupported"},
			{ID: "b", ClientSide: "optional", ServerSide: "required"},
		})
	}))
	t.Cleanup(srv.Close)
	mr := modrinth.New(modrinth.Options{BaseURL: srv.URL, HTTP: srv.Client()})
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}

	got := Lookup(context.Background(), mr, st, []string{"a", "b", "a", ""})
	if calls.Load() != 1 {
		t.Fatalf("requests = %d, want one batched request", calls.Load())
	}
	if got["a"].Side("") != Client || got["b"].Side("") != Both {
		t.Fatalf("got %+v", got)
	}

	// Second lookup, offline: answered from the state store.
	again := Lookup(context.Background(), nil, st, []string{"a", "b"})
	if again["a"] != got["a"] || again["b"] != got["b"] {
		t.Fatalf("cached lookup = %+v, want %+v", again, got)
	}
	if calls.Load() != 1 {
		t.Fatalf("requests = %d after cached lookup, want 1", calls.Load())
	}
}
