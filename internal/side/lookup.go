package side

import (
	"context"
	"time"

	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
	"github.com/MohammadMD1383/modharbor/internal/store"
)

// Declared is a project's client_side / server_side pair as published.
type Declared struct {
	Client string `json:"client"`
	Server string `json:"server"`
}

// Side combines the declaration with a jar environment; see Of.
func (d Declared) Side(jarEnv string) Side { return Of(d.Client, d.Server, jarEnv) }

// cacheTTL bounds how long a declaration is trusted from the state file.
// Authors rarely change these, and a stale value only affects filtering.
const cacheTTL = 7 * 24 * time.Hour

func cacheKey(projectID string) string { return store.Key("side", projectID) }

// Lookup returns the declarations for a set of Modrinth project ids.
//
// The state store is consulted first, so a warm cache costs no requests and
// works offline; the rest are fetched in one batched request and remembered.
// Either mr or st may be nil. Ids that cannot be looked up are absent from
// the map, which callers treat as unknown.
func Lookup(ctx context.Context, mr *modrinth.Client, st *store.Store, ids []string) map[string]Declared {
	out := map[string]Declared{}
	var missing []string
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, done := out[id]; done {
			continue
		}
		var d Declared
		if st != nil && st.GetJSON(cacheKey(id), &d) {
			out[id] = d
			continue
		}
		missing = append(missing, id)
	}
	if len(missing) == 0 || mr == nil {
		return out
	}
	projects, _ := mr.ProjectsBatch(ctx, missing)
	for _, p := range projects {
		d := Declared{Client: p.ClientSide, Server: p.ServerSide}
		out[p.ID] = d
		if st != nil {
			st.PutJSON(cacheKey(p.ID), d, cacheTTL)
		}
	}
	return out
}
