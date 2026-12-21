package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Format selects a webhook payload shape.
type Format string

// Webhook payload formats.
const (
	// FormatAuto picks Discord or ntfy from the URL and generic JSON otherwise.
	FormatAuto    Format = "auto"
	FormatDiscord Format = "discord"
	FormatNtfy    Format = "ntfy"
	FormatJSON    Format = "json"
)

// Formats lists the accepted --webhook-format values.
var Formats = []Format{FormatAuto, FormatDiscord, FormatNtfy, FormatJSON}

// ParseFormat validates a format name; empty means auto.
func ParseFormat(s string) (Format, error) {
	f := Format(strings.ToLower(strings.TrimSpace(s)))
	if f == "" {
		return FormatAuto, nil
	}
	for _, ok := range Formats {
		if f == ok {
			return f, nil
		}
	}
	return "", fmt.Errorf("unknown webhook format %q: use auto, discord, ntfy or json", s)
}

// discordContentLimit is Discord's cap on a message's content field.
const discordContentLimit = 2000

// webhookTimeout bounds one delivery. There are no retries: a check runs again
// on the next interval anyway, and a retry loop against a rate-limited
// endpoint only makes the rate limit worse.
const webhookTimeout = 15 * time.Second

// ParseWebhookURL checks that raw is an absolute http(s) URL.
func ParseWebhookURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		// The URL is not echoed back: Discord and similar webhook URLs embed
		// the secret that authorises posting.
		return nil, errors.New("webhook must be an absolute http:// or https:// URL")
	}
	return u, nil
}

// DetectFormat resolves FormatAuto against the URL.
func DetectFormat(u *url.URL, f Format) Format {
	if f != "" && f != FormatAuto {
		return f
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case (host == "discord.com" || host == "discordapp.com" ||
		strings.HasSuffix(host, ".discord.com") || strings.HasSuffix(host, ".discordapp.com")) &&
		strings.HasPrefix(u.Path, "/api/webhooks/"):
		return FormatDiscord
	case host == "ntfy.sh":
		return FormatNtfy
	}
	return FormatJSON
}

// jsonPayload is the generic webhook body.
type jsonPayload struct {
	Event string `json:"event"`
	Text  string `json:"text"`
	Report
}

// BuildWebhookRequest constructs the POST for r. It is separate from delivery
// so the payload of every format can be checked without a network.
func BuildWebhookRequest(ctx context.Context, raw string, f Format, r Report) (*http.Request, error) {
	u, err := ParseWebhookURL(raw)
	if err != nil {
		return nil, err
	}

	var (
		body        []byte
		contentType string
		headers     = map[string]string{}
	)
	switch DetectFormat(u, f) {
	case FormatDiscord:
		text := r.Text()
		if rs := []rune(text); len(rs) > discordContentLimit {
			text = string(rs[:discordContentLimit-1]) + "…"
		}
		// allowed_mentions stops a mod called "@everyone" from pinging a
		// whole server.
		body, err = json.Marshal(map[string]any{
			"content":          text,
			"username":         AppName,
			"allowed_mentions": map[string]any{"parse": []string{}},
		})
		contentType = "application/json"

	case FormatNtfy:
		body = []byte(strings.Join(append(r.Lines(), "Run `"+r.Hint()+"` to install."), "\n"))
		contentType = "text/plain; charset=utf-8"
		// Header values must be one line; non-ASCII is RFC 2047-encoded,
		// which ntfy decodes.
		headers["Title"] = mime.QEncoding.Encode("utf-8", oneLine(r.Title()))
		headers["Tags"] = "package"

	default:
		body, err = json.Marshal(jsonPayload{Event: "updates.changed", Text: r.Text(), Report: r})
		contentType = "application/json"
	}
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("building webhook request failed")
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("User-Agent", AppName)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return req, nil
}

// Webhook posts reports to one URL.
type Webhook struct {
	URL    string
	Format Format
	// Client defaults to one with webhookTimeout.
	Client *http.Client
}

// Send delivers r once. Errors never include the URL, which may be a secret.
func (w *Webhook) Send(ctx context.Context, r Report) error {
	req, err := BuildWebhookRequest(ctx, w.URL, w.Format, r)
	if err != nil {
		return err
	}
	client := w.Client
	if client == nil {
		client = &http.Client{Timeout: webhookTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("webhook to %s failed: %w", req.URL.Host, err)
	}
	defer resp.Body.Close()
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg := oneLine(string(snippet))
		if msg != "" {
			return fmt.Errorf("webhook to %s returned %s: %s", req.URL.Host, resp.Status, msg)
		}
		return fmt.Errorf("webhook to %s returned %s", req.URL.Host, resp.Status)
	}
	return nil
}

func oneLine(s string) string {
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}
