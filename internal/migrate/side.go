package migrate

import (
	"context"

	"github.com/MohammadMD1383/modharbor/internal/resolver"
	"github.com/MohammadMD1383/modharbor/internal/side"
)

// applySide drops the mods that do not run on opts.Side and returns them as
// skip results, so the report says why each one was left behind.
//
// Both (or unset) filters nothing and costs nothing. Otherwise the Modrinth
// declarations for every identified mod are fetched in one batched request;
// a mod whose side is unknown is kept, because leaving out something a
// server needs is worse than carrying something it ignores.
func (e *Engine) applySide(ctx context.Context, results []resolver.Result, opts Options) (kept []resolver.Result, skipped []Result) {
	if opts.Side != side.Client && opts.Side != side.Server {
		return results, nil
	}

	var ids []string
	for _, rr := range results {
		if isModrinth(rr) {
			ids = append(ids, rr.Resolution.ProjectID)
		}
	}
	declared := side.Lookup(ctx, e.mr, e.cache, ids)

	kept = results[:0:0]
	for _, rr := range results {
		jarEnv := ""
		if rr.Candidate.Meta != nil {
			jarEnv = rr.Candidate.Meta.Environment
		}
		var s side.Side
		if isModrinth(rr) {
			s = declared[rr.Resolution.ProjectID].Side(jarEnv)
		} else {
			s = side.FromJar(jarEnv)
		}
		if s.RunsOn(opts.Side) {
			kept = append(kept, rr)
			continue
		}
		skipped = append(skipped, Result{
			Action:        ActionSkip,
			Title:         resultTitle(rr),
			ProjectID:     rr.Resolution.ProjectID,
			SourceFile:    rr.Candidate.FileName,
			SourceVersion: firstNonEmpty(rr.Resolution.VersionNumber, versionOf(rr.Candidate.Meta)),
			Confidence:    rr.Resolution.Confidence,
			MatchMethod:   rr.Resolution.Method,
			Reason:        s.SkipReason(opts.Side),
			DryRun:        opts.DryRun,
			OtherSide:     true,
		})
	}
	return kept, skipped
}

// isModrinth reports whether a result names a Modrinth project.
func isModrinth(rr resolver.Result) bool {
	r := rr.Resolution
	return r.ProjectID != "" && r.Method != resolver.MethodUnmatched &&
		(r.Provider == "" || r.Provider == "modrinth")
}
