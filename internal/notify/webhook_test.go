package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func sampleReport() Report {
	u := Update{Mod: "Sodium", ProjectID: "AANobbMI", Current: "0.9.3", Available: "0.9.4"}
	return Report{
		Instance:  "26.3-fabric-mod",
		MCVersion: "26.3",
		Loader:    "fabric",
		CheckedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		Updates:   []Update{u},
		New:       []Update{u},
	}
}

type captured struct {
	header http.Header
	body   []byte
	path   string
}

func captureServer(t *testing.T, status int) (*httptest.Server, *captured, *atomic.Int32) {
	t.Helper()
	got := &captured{}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		got.header = r.Header.Clone()
		got.body, _ = io.ReadAll(r.Body)
		got.path = r.URL.Path
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, got, &hits
}

func TestDetectFormat(t *testing.T) {
	for raw, want := range map[string]Format{
		"https://discord.com/api/webhooks/1/abc":        FormatDiscord,
		"https://canary.discord.com/api/webhooks/1/abc": FormatDiscord,
		"https://discordapp.com/api/webhooks/1/abc":     FormatDiscord,
		"https://discord.com/channels/1":                FormatJSON,
		"https://evil.example/discord.com/api/webhooks": FormatJSON,
		"https://ntfy.sh/my-mods":                       FormatNtfy,
		"https://ntfy.example.org/my-mods":              FormatJSON,
		"https://hooks.example/x":                       FormatJSON,
	} {
		u, _ := url.Parse(raw)
		if got := DetectFormat(u, FormatAuto); got != want {
			t.Errorf("DetectFormat(%s) = %s, want %s", raw, got, want)
		}
	}
	u, _ := url.Parse("https://ntfy.example.org/my-mods")
	if got := DetectFormat(u, FormatNtfy); got != FormatNtfy {
		t.Errorf("explicit ntfy ignored: %s", got)
	}
}

func TestWebhookGenericJSON(t *testing.T) {
	srv, got, _ := captureServer(t, http.StatusOK)
	w := &Webhook{URL: srv.URL + "/hook"}
	if err := w.Send(context.Background(), sampleReport()); err != nil {
		t.Fatal(err)
	}
	if ct := got.header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	var p struct {
		Event    string   `json:"event"`
		Instance string   `json:"instance"`
		Text     string   `json:"text"`
		Updates  []Update `json:"updates"`
		New      []Update `json:"new"`
	}
	if err := json.Unmarshal(got.body, &p); err != nil {
		t.Fatalf("body is not JSON: %v\n%s", err, got.body)
	}
	if p.Event != "updates.changed" || p.Instance != "26.3-fabric-mod" || len(p.Updates) != 1 || len(p.New) != 1 {
		t.Errorf("payload = %+v", p)
	}
	if p.Updates[0].Available != "0.9.4" || !strings.Contains(p.Text, "Sodium 0.9.3 → 0.9.4") {
		t.Errorf("payload = %+v", p)
	}
}

func TestWebhookDiscordSendsContentWithoutMentions(t *testing.T) {
	srv, got, _ := captureServer(t, http.StatusNoContent)
	r := sampleReport()
	r.Updates[0].Mod = "@everyone " + strings.Repeat("x", 3000)
	// Format forced: the test server is not discord.com.
	w := &Webhook{URL: srv.URL + "/api/webhooks/1/tok", Format: FormatDiscord}
	if err := w.Send(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	var p struct {
		Content         string `json:"content"`
		AllowedMentions struct {
			Parse []string `json:"parse"`
		} `json:"allowed_mentions"`
	}
	if err := json.Unmarshal(got.body, &p); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p.Content, "1 mod update available for 26.3-fabric-mod") {
		t.Errorf("content = %.80q", p.Content)
	}
	if n := len([]rune(p.Content)); n > discordContentLimit {
		t.Errorf("content is %d runes, over Discord's %d limit", n, discordContentLimit)
	}
	if p.AllowedMentions.Parse == nil || len(p.AllowedMentions.Parse) != 0 {
		t.Errorf("allowed_mentions.parse must be an empty list, got %v", p.AllowedMentions.Parse)
	}
}

func TestWebhookNtfySendsPlainTextWithTitle(t *testing.T) {
	srv, got, _ := captureServer(t, http.StatusOK)
	r := sampleReport()
	r.Instance = "Modpack ü\nInjected: header"
	w := &Webhook{URL: srv.URL + "/mods", Format: FormatNtfy}
	if err := w.Send(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if ct := got.header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("Content-Type = %q", ct)
	}
	if got.header.Get("Injected") != "" {
		t.Error("a newline in the instance name injected a header")
	}
	title := got.header.Get("Title")
	if !strings.HasPrefix(title, "=?utf-8?q?") {
		t.Errorf("non-ASCII title should be RFC 2047 encoded, got %q", title)
	}
	if !strings.Contains(string(got.body), "Sodium 0.9.3 → 0.9.4") {
		t.Errorf("body = %q", got.body)
	}
	if strings.HasPrefix(string(got.body), "{") {
		t.Error("ntfy body must be plain text, not JSON")
	}
}

func TestWebhookErrorsDoNotLeakURLAndDoNotRetry(t *testing.T) {
	srv, _, hits := captureServer(t, http.StatusTooManyRequests)
	w := &Webhook{URL: srv.URL + "/api/webhooks/1/SECRET-TOKEN"}
	err := w.Send(context.Background(), sampleReport())
	if err == nil {
		t.Fatal("expected an error for HTTP 429")
	}
	if strings.Contains(err.Error(), "SECRET-TOKEN") {
		t.Errorf("error leaks the webhook secret: %v", err)
	}
	if !strings.Contains(err.Error(), "429") {
		t.Errorf("error should give the status: %v", err)
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("server hit %d times, want exactly 1 (no retries)", n)
	}

	// A transport error (nothing listening) is reported without the path either.
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()
	err = (&Webhook{URL: deadURL + "/SECRET-TOKEN", Client: &http.Client{Timeout: 2 * time.Second}}).Send(context.Background(), sampleReport())
	if err == nil || strings.Contains(err.Error(), "SECRET-TOKEN") {
		t.Errorf("transport error = %v", err)
	}
}

func TestWebhookRejectsBadURLsAndFormats(t *testing.T) {
	for _, raw := range []string{"", "ftp://x/y", "not a url", "/relative"} {
		if _, err := ParseWebhookURL(raw); err == nil {
			t.Errorf("ParseWebhookURL(%q) accepted", raw)
		}
	}
	if _, err := ParseFormat("slack"); err == nil {
		t.Error("ParseFormat accepted an unknown format")
	}
	if f, err := ParseFormat(""); err != nil || f != FormatAuto {
		t.Errorf("ParseFormat(\"\") = %v, %v", f, err)
	}
}
