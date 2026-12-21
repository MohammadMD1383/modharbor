// Package loadermeta talks to the Fabric and Quilt metadata services, which
// publish launcher profiles (version JSONs) for every loader and Minecraft
// version pair. `upgrade` uses them to create the target instance itself
// instead of asking the user to install a loader by hand.
//
// Forge and NeoForge ship installers that must run Java to patch the game, so
// they have no equivalent here; callers print launcher steps for them.
package loadermeta

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/MohammadMD1383/modharbor/internal/version"
)

// Loader is a loader family with a metadata service.
type Loader string

const (
	Fabric Loader = "fabric"
	Quilt  Loader = "quilt"
)

// Default service roots. Tests point a Client at an httptest server instead.
const (
	FabricMetaURL = "https://meta.fabricmc.net/v2"
	QuiltMetaURL  = "https://meta.quiltmc.org/v3"
)

// ErrNoLoader means the service knows no loader build for that Minecraft
// version, which usually means the version itself is unknown or too new.
var ErrNoLoader = errors.New("no loader build for this Minecraft version")

// Client fetches loader metadata.
type Client struct {
	HTTP *http.Client
	// Base overrides the service root per loader (tests).
	Base map[Loader]string
}

// New returns a client using hc, or a default client with a timeout.
func New(hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{HTTP: hc}
}

// Supports reports whether l has a metadata service.
func Supports(l string) bool {
	return l == string(Fabric) || l == string(Quilt)
}

func (c *Client) base(l Loader) (string, error) {
	if b, ok := c.Base[l]; ok {
		return strings.TrimRight(b, "/"), nil
	}
	switch l {
	case Fabric:
		return FabricMetaURL, nil
	case Quilt:
		return QuiltMetaURL, nil
	}
	return "", fmt.Errorf("%s has no loader metadata service", l)
}

// LoaderVersion is one loader build available for a Minecraft version.
type LoaderVersion struct {
	Version string
	Stable  bool
}

// LoaderVersions lists loader builds for mc, newest first.
func (c *Client) LoaderVersions(ctx context.Context, l Loader, mc string) ([]LoaderVersion, error) {
	base, err := c.base(l)
	if err != nil {
		return nil, err
	}
	var raw []struct {
		Loader struct {
			Version string `json:"version"`
			Stable  *bool  `json:"stable"`
		} `json:"loader"`
	}
	if err := c.get(ctx, base+"/versions/loader/"+url.PathEscape(mc), &raw); err != nil {
		return nil, err
	}
	out := make([]LoaderVersion, 0, len(raw))
	for _, r := range raw {
		if r.Loader.Version == "" {
			continue
		}
		// Quilt does not mark stability; its betas carry "-beta" in the
		// version string instead.
		stable := !strings.Contains(r.Loader.Version, "-")
		if r.Loader.Stable != nil {
			stable = *r.Loader.Stable
		}
		out = append(out, LoaderVersion{Version: r.Loader.Version, Stable: stable})
	}
	if len(out) == 0 {
		return nil, ErrNoLoader
	}
	// Fabric lists newest first; Quilt's order is arbitrary.
	sort.SliceStable(out, func(i, j int) bool { return compareVersions(out[i].Version, out[j].Version) > 0 })
	return out, nil
}

// compareVersions orders loader versions such as 0.16.10, 0.24.0 and
// 0.20.0-beta.9: numeric dotted parts first, and a release above any
// pre-release of the same numbers.
func compareVersions(a, b string) int {
	an, apre, _ := strings.Cut(a, "-")
	bn, bpre, _ := strings.Cut(b, "-")
	if c := compareDotted(an, bn); c != 0 {
		return c
	}
	switch {
	case apre == "" && bpre == "":
		return 0
	case apre == "":
		return 1
	case bpre == "":
		return -1
	}
	return compareDotted(apre, bpre)
}

func compareDotted(a, b string) int {
	ap, bp := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(ap) || i < len(bp); i++ {
		var x, y string
		if i < len(ap) {
			x = ap[i]
		}
		if i < len(bp) {
			y = bp[i]
		}
		if x == "" {
			x = "0"
		}
		if y == "" {
			y = "0"
		}
		xi, xerr := strconv.Atoi(x)
		yi, yerr := strconv.Atoi(y)
		switch {
		case xerr == nil && yerr == nil:
			if xi != yi {
				if xi < yi {
					return -1
				}
				return 1
			}
		case x != y:
			return strings.Compare(x, y)
		}
	}
	return 0
}

// LatestStable picks the newest stable loader build for mc, or the newest
// build at all when none is marked stable.
func (c *Client) LatestStable(ctx context.Context, l Loader, mc string) (string, error) {
	vs, err := c.LoaderVersions(ctx, l, mc)
	if err != nil {
		return "", err
	}
	for _, v := range vs {
		if v.Stable {
			return v.Version, nil
		}
	}
	return vs[0].Version, nil
}

// Profile downloads the launcher profile (a version JSON that inherits from
// the vanilla release) for mc and loaderVersion. The returned document has
// its "id" set to id when id is not empty, so it can live in versions/<id>/.
func (c *Client) Profile(ctx context.Context, l Loader, mc, loaderVersion, id string) ([]byte, error) {
	base, err := c.base(l)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	u := base + "/versions/loader/" + url.PathEscape(mc) + "/" + url.PathEscape(loaderVersion) + "/profile/json"
	if err := c.get(ctx, u, &doc); err != nil {
		return nil, err
	}
	if _, ok := doc["inheritsFrom"]; !ok {
		return nil, fmt.Errorf("%s profile for %s has no inheritsFrom", l, mc)
	}
	if id != "" {
		doc["id"] = id
	}
	return json.MarshalIndent(doc, "", "  ")
}

func (c *Client) get(ctx context.Context, u string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", version.UserAgent())
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusBadRequest {
		return ErrNoLoader
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", u, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, into); err != nil {
		return fmt.Errorf("%s: %w", u, err)
	}
	return nil
}
