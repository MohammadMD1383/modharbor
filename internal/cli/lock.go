package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/MohammadMD1383/modharbor/internal/app"
	"github.com/MohammadMD1383/modharbor/internal/hashutil"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/jarcache"
	"github.com/MohammadMD1383/modharbor/internal/lockfile"
	"github.com/MohammadMD1383/modharbor/internal/modmeta"
	"github.com/MohammadMD1383/modharbor/internal/resolver"
	"github.com/MohammadMD1383/modharbor/internal/store"
	"github.com/MohammadMD1383/modharbor/internal/ui"
	"github.com/spf13/cobra"
)

// lockJSON is the machine-readable result of `modharbor lock`.
type lockJSON struct {
	Instance string `json:"instance"`
	Lockfile string `json:"lockfile"`
	Mods     int    `json:"mods"`
	Pinned   int    `json:"pinned"`
	Local    int    `json:"local"`
	Changed  bool   `json:"changed"`
}

func newLockCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "lock [instance]",
		Short: "Record exactly which jars an instance holds in modharbor.lock",
		Long: strings.TrimSpace(`
Write modharbor.lock in the instance folder, next to mods/, pinning every jar
that is installed now: file name, project, version, SHA-1, SHA-512, size and
download URL.

Jars that Modrinth knows by hash are pinned to that exact upstream file. Jars
it does not know (private builds, or mods only matched by name) are recorded
by hash with "local": true; sync restores those from the jar cache but never
downloads them.

Once an instance has a lock, update, add, remove and migrate keep it current.
Run modharbor sync on another machine to make its mods/ match.
`),
		Example: examples(`
  modharbor lock 26.3-fabric-mod
  modharbor lock --json
`),
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := bootstrap()
			if err != nil {
				return fail("%v", err)
			}
			inst, err := resolveInstance(a, args)
			if err != nil {
				return err
			}
			path := lockfile.Path(inst.Path)
			var prev *lockfile.Lock
			if lockfile.Exists(inst.Path) {
				// A lock that cannot be read is replaced rather than
				// trusted: writing a lock is what fixes it.
				prev, _ = lockfile.Read(path)
			}
			l, err := buildLock(cmd.Context(), a, inst, prev)
			if err != nil {
				return fail("%v", err)
			}
			changed := !sameLock(prev, l)
			if err := lockfile.Write(path, l); err != nil {
				return fail("writing %s: %v", path, err)
			}

			local := 0
			for _, m := range l.Mods {
				if m.Local {
					local++
				}
			}
			if flagJSON {
				return printJSON(lockJSON{
					Instance: inst.ID, Lockfile: path, Mods: len(l.Mods),
					Pinned: len(l.Mods) - local, Local: local, Changed: changed,
				})
			}
			ui.Heading("Lock", inst.Label())
			ui.Blank()
			for _, m := range l.Mods {
				if m.Local {
					ui.Task("warn", truncateName(orDash(m.Title), 30), ui.Warnc("local")+ui.Faint("  "+m.File))
					continue
				}
				ui.Task("ok", truncateName(orDash(m.Title), 30), ui.OK(orDash(m.VersionNumber))+ui.Faint("  "+m.File))
			}
			ui.Blank()
			ui.Success("locked %d %s in %s", len(l.Mods), plural(len(l.Mods), "jar", "jars"), ui.Path(path))
			if local > 0 {
				ui.Note("%d local %s cannot be downloaded; sync restores them only from the jar cache",
					local, plural(local, "jar", "jars"))
			}
			ui.Blank()
			return nil
		},
	}
	return cmd
}

// sameLock reports whether two locks would serialise identically.
func sameLock(a, b *lockfile.Lock) bool {
	if a == nil || b == nil {
		return a == b
	}
	ab, err1 := a.Marshal()
	bb, err2 := b.Marshal()
	return err1 == nil && err2 == nil && string(ab) == string(bb)
}

// buildLock pins every jar in inst's mods folder.
//
// Entries of prev whose file name and SHA-512 still match are reused as they
// are, so refreshing a lock after a one-mod update costs one lookup, not one
// per mod. New jars are identified through the resolver; those it matches by
// hash are pinned to the exact upstream file, everything else is local. Each
// locked jar is also put in the jar cache, so a later sync can restore it
// without the network — the only way a local jar can be restored at all.
func buildLock(ctx context.Context, a *app.App, inst *instance.Info, prev *lockfile.Lock) (*lockfile.Lock, error) {
	files, err := instance.ModFiles(inst.ModsDirOrDefault())
	if err != nil {
		return nil, err
	}
	l := &lockfile.Lock{
		LockfileVersion: lockfile.Version,
		Minecraft:       inst.MCVersion,
		Loader:          loaderName(inst.Type),
	}
	cache := jarcache.From(ctx)

	var cands []resolver.Candidate
	hashes := map[string]hashutil.Hashes{}
	for _, f := range files {
		name := filepathBase(f)
		h, err := hashutil.File(f)
		if err != nil {
			return nil, fmt.Errorf("hashing %s: %w", name, err)
		}
		hashes[name] = h
		if cache != nil {
			_, _ = cache.Put(f, h.SHA512)
		}
		if prev != nil {
			if m, ok := prev.Find(name); ok && m.File == name && strings.EqualFold(m.SHA512, h.SHA512) {
				l.Mods = append(l.Mods, m)
				continue
			}
		}
		c := resolver.Candidate{Path: f, FileName: name, SHA1: h.SHA1, Size: h.Size}
		if m, err := modmeta.Read(f); err == nil {
			c.Meta = m
		}
		cands = append(cands, c)
	}
	if len(cands) == 0 {
		return l, nil
	}

	st, err := a.State()
	if err != nil {
		return nil, err
	}
	var results []resolver.Result
	if flagOffline {
		// Offline: only what the state file already knows. Hash matches keep
		// their project and version but carry no URL; sync looks one up, or
		// serves the jar from the cache.
		for _, c := range cands {
			r := resolver.Result{Candidate: c, Resolution: resolverUnmatched(c)}
			if prev, ok := st.Lookup(c.SHA1); ok && prev.ProjectID != "" {
				r.Resolution = prev
			}
			results = append(results, r)
		}
	} else {
		bar := newLiveBar("identifying")
		scoped := resolver.New(resolver.Options{Modrinth: a.MR(), Cache: st}).
			ForInstance(inst.MCVersion, loaderName(inst.Type))
		scoped.SetProgressItem(func(done, total int, name string) {
			bar.Step("identifying", done, total, name)
		})
		results = scoped.ResolveAll(ctx, cands)
		bar.Stop()
		if err := st.Save(); err != nil {
			verbosef("could not save state: %v", err)
		}
	}

	for _, r := range results {
		c := r.Candidate
		h := hashes[c.FileName]
		m := lockfile.Mod{
			File: c.FileName, SHA1: h.SHA1, SHA512: h.SHA512, Size: h.Size,
			Title: r.Resolution.Title,
		}
		if m.Title == "" && c.Meta != nil {
			m.Title = c.Meta.Name
		}
		res := r.Resolution
		if res.Method == resolver.MethodHash && res.ProjectID != "" {
			m.Provider = orString(res.Provider, "modrinth")
			m.ProjectID = res.ProjectID
			m.VersionID = res.VersionID
			m.VersionNumber = res.VersionNumber
			if !flagOffline {
				pinUpstream(ctx, a, &m)
			}
		} else {
			m.Local = true
			m.ProjectID = res.ProjectID
		}
		l.Mods = append(l.Mods, m)
	}
	l.Normalise()
	return l, nil
}

// pinUpstream fills the version and download URL of m from Modrinth's exact
// hash lookup. A lookup that fails leaves the URL empty; sync retries it.
func pinUpstream(ctx context.Context, a *app.App, m *lockfile.Mod) {
	v, err := a.MR().VersionByHash(ctx, m.SHA1)
	if err != nil || v == nil {
		return
	}
	m.VersionID = v.ID
	m.VersionNumber = orString(v.VersionNumber, m.VersionNumber)
	if m.ProjectID == "" {
		m.ProjectID = v.ProjectID
	}
	for _, f := range v.Files {
		if !strings.EqualFold(f.SHA1(), m.SHA1) {
			continue
		}
		if s := f.SHA512(); s != "" && !strings.EqualFold(s, m.SHA512) {
			// Modrinth's file is not these bytes after all.
			return
		}
		u, err := a.MR().CDNURL(ctx, f)
		if err != nil || u == "" {
			u = f.URL
		}
		if lockfile.CheckURL(u) == nil {
			m.URL = u
		}
		return
	}
}

func resolverUnmatched(c resolver.Candidate) (res store.Resolution) {
	res.SHA1 = c.SHA1
	res.Method = resolver.MethodUnmatched
	return res
}

func orString(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// refreshLock rewrites inst's lock after a successful change, but only when
// the instance already has one: a lock is opt-in. A failure is reported as a
// warning because the change itself has already succeeded.
func refreshLock(ctx context.Context, a *app.App, inst *instance.Info) {
	if inst == nil || !lockfile.Exists(inst.Path) {
		return
	}
	path := lockfile.Path(inst.Path)
	prev, _ := lockfile.Read(path)
	l, err := buildLock(ctx, a, inst, prev)
	if err == nil {
		err = lockfile.Write(path, l)
	}
	if err != nil {
		if flagJSON {
			// stdout carries the command's JSON document.
			fmt.Fprintf(os.Stderr, "warning: could not refresh %s: %v\n", lockfile.FileName, err)
		} else {
			ui.Warn("could not refresh %s: %v", lockfile.FileName, err)
		}
		return
	}
	verbosef("refreshed %s", path)
}
