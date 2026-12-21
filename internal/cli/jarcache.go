package cli

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/MohammadMD1383/modharbor/internal/app"
	"github.com/MohammadMD1383/modharbor/internal/config"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/jarcache"
	"github.com/MohammadMD1383/modharbor/internal/lockfile"
	"github.com/MohammadMD1383/modharbor/internal/ui"
	"github.com/spf13/cobra"
)

// jarContext attaches the jar cache (nil when disabled) and the --offline
// flag to ctx. Every download path — add, update, migrate, import and sync —
// reads them from the context, so the root command wires them once.
//
// A config that cannot be read means no cache rather than an error here; the
// command itself reports the config problem when it bootstraps.
func jarContext(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	var c *jarcache.Cache
	if cfg, paths, err := config.Load(flagConfig); err == nil && !cfg.DisableJarCache {
		c = jarcache.New(paths.JarCacheDir)
	}
	return jarcache.WithCache(ctx, c, flagOffline)
}

// jarCacheAt is the jar cache of a, whether or not it is enabled. Inspection
// and pruning work on a disabled cache too: turning the cache off should not
// strand what it already holds.
func jarCacheAt(a *app.App) *jarcache.Cache { return jarcache.New(a.Paths.JarCacheDir) }

// placeJar installs the verified jar staged at staged as dest: linked from the
// jar cache when it holds the digest, otherwise linked or copied from staged.
// Either way dest is replaced by a rename, never rewritten in place.
func placeJar(ctx context.Context, staged, sha512, dest string) error {
	if ok, err := jarcache.From(ctx).Link(sha512, dest); err == nil && ok {
		return nil
	}
	return jarcache.Place(staged, dest)
}

// newCachePruneCmd prunes both halves of the cache: expired API responses in
// the state file, and jars no known instance uses.
func newCachePruneCmd() *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "prune",
		Short: "Drop expired API responses and jars no instance uses",
		Long: strings.TrimSpace(`
Drop expired API responses from the state file, and remove every jar from the
jar cache that no known instance uses.

A cached jar is kept while any instance's mods/ folder holds a file with its
SHA-512, or any instance's modharbor.lock pins it. Instances are the ones
found under the Minecraft directory plus every instance modharbor has seen.
`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := bootstrap()
			if err != nil {
				return fail("%v", err)
			}
			st, err := openStore(a.Paths.StateFile)
			if err != nil {
				return err
			}
			expired := 0
			if !dryRun {
				expired = st.PruneExpired()
				if err := st.Save(); err != nil {
					return fail("%v", err)
				}
			}

			cache := jarCacheAt(a)
			keep := referencedJars(a)
			var removed int
			var freed int64
			if dryRun {
				entries, err := cache.Entries()
				if err != nil {
					return fail("%v", err)
				}
				for _, e := range entries {
					if !keep[e.SHA512] {
						removed++
						freed += e.Size
					}
				}
			} else {
				removed, freed, err = cache.Prune(keep)
				if err != nil {
					return fail("pruning %s: %v", cache.Dir(), err)
				}
			}

			if flagJSON {
				return printJSON(map[string]any{
					"pruned":        expired,
					"jarsRemoved":   removed,
					"jarBytesFreed": freed,
					"dryRun":        dryRun,
				})
			}
			if dryRun {
				ui.Info("would remove %d unused %s (%s)", removed, plural(removed, "jar", "jars"), ui.HumanBytes(freed))
				return nil
			}
			ui.Success("pruned %d expired %s", expired, plural(expired, "entry", "entries"))
			ui.Success("removed %d unused %s (%s)", removed, plural(removed, "jar", "jars"), ui.HumanBytes(freed))
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "report what would be removed without removing it")
	return cmd
}

// referencedJars collects the SHA-512 of every jar a known instance uses:
// each jar in its mods/ folder and each jar its lock pins.
func referencedJars(a *app.App) map[string]bool {
	dirs := map[string]bool{}
	if insts, err := a.Instances(); err == nil {
		for _, inst := range insts {
			dirs[inst.Path] = true
		}
	}
	if st, err := a.State(); err == nil && st != nil {
		for _, rec := range st.Instances() {
			if rec.Path != "" {
				dirs[rec.Path] = true
			}
		}
	}

	keep := map[string]bool{}
	for dir := range dirs {
		modsDir := filepath.Join(dir, "mods")
		if inst, err := instance.Load(dir); err == nil {
			modsDir = inst.ModsDirOrDefault()
		}
		files, _ := instance.ModFiles(modsDir)
		for _, f := range files {
			if sum, err := jarcache.FileSHA512(f); err == nil {
				keep[sum] = true
			}
		}
		if l, err := lockfile.Read(lockfile.Path(dir)); err == nil {
			for _, m := range l.Mods {
				keep[strings.ToLower(m.SHA512)] = true
			}
		}
	}
	return keep
}
