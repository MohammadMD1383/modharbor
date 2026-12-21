package loadermeta

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLatestStableAndProfile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/versions/loader/1.21.1":
			// Quilt's order is arbitrary and it marks no stability.
			_, _ = w.Write([]byte(`[{"loader":{"version":"0.20.0-beta.9"}},{"loader":{"version":"0.24.0"}},{"loader":{"version":"0.9.0"}},{"loader":{"version":"0.25.0-beta.1"}}]`))
		case "/versions/loader/1.21.1/0.24.0/profile/json":
			_, _ = w.Write([]byte(`{"id":"quilt-loader-0.24.0-1.21.1","inheritsFrom":"1.21.1"}`))
		case "/versions/loader/9.9":
			_, _ = w.Write([]byte(`[]`))
		default:
			http.Error(w, "nope", http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	c := New(srv.Client())
	c.Base = map[Loader]string{Quilt: srv.URL}

	v, err := c.LatestStable(context.Background(), Quilt, "1.21.1")
	if err != nil || v != "0.24.0" {
		t.Fatalf("LatestStable = %q, %v", v, err)
	}
	b, err := c.Profile(context.Background(), Quilt, "1.21.1", v, "my-id")
	if err != nil || !strings.Contains(string(b), `"id": "my-id"`) {
		t.Fatalf("Profile = %s, %v", b, err)
	}
	if _, err := c.LatestStable(context.Background(), Quilt, "9.9"); !errors.Is(err, ErrNoLoader) {
		t.Fatalf("empty list: %v", err)
	}
	if _, err := c.LatestStable(context.Background(), Quilt, "bogus"); !errors.Is(err, ErrNoLoader) {
		t.Fatalf("400: %v", err)
	}
	if _, err := c.LoaderVersions(context.Background(), "forge", "1.21.1"); err == nil {
		t.Fatal("forge has no meta service")
	}
}

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"0.16.10", "0.16.9", 1}, {"0.24.0", "0.24.0-beta.1", 1}, {"0.20.0-beta.9", "0.20.0-beta.10", -1}, {"1.0", "1.0.0", 0},
	} {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("compare(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
