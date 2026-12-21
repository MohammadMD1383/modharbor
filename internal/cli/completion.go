package cli

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/MohammadMD1383/modharbor/internal/app"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/modmeta"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
	"github.com/MohammadMD1383/modharbor/internal/store"
	"github.com/spf13/cobra"
)

// Dynamic shell completion.
//
// Every shell's script calls back into `modharbor __complete ...`, which runs
// the functions below. They must stay quiet and quick: cobra prints whatever
// they return as candidates on stdout, so nothing else may be written there,
// they never prompt, and anything that fails yields no candidates rather than
// an error. Only the Modrinth slug lookup touches the network, with a short
// timeout, never under --offline, and through a small cache of its own.

const (
	slugLookupTimeout = 2 * time.Second
	slugCacheTTL      = 6 * time.Hour
	// metaBudget caps the time spent reading jar descriptors for mod-id
	// candidates; past it, the remaining jars are offered by file name.
	metaBudget = 400 * time.Millisecond
)

type completeFunc = func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective)

// registerCompletions attaches the dynamic completions to the command tree.
// It is kept in one place so the commands' own files stay about behaviour.
func registerCompletions(root *cobra.Command) {
	_ = root.RegisterFlagCompletionFunc("instance", func(cmd *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return completeInstances(toComplete)
	})
	_ = root.RegisterFlagCompletionFunc("loader", fixedCompletions("fabric", "forge", "neoforge", "quilt"))
	channels := fixedCompletions("release", "beta", "alpha")
	_ = root.RegisterFlagCompletionFunc("channel", channels)

	inst := func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return completeInstances(toComplete)
	}
	slugs := func(cmd *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return completeSlugs(cmd, toComplete, nil), cobra.ShellCompDirectiveNoFileComp
	}
	files := func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return completeModNames(args, toComplete, false), cobra.ShellCompDirectiveNoFileComp
	}
	dirs := func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return nil, cobra.ShellCompDirectiveFilterDirs
	}
	mrpacks := func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return []string{"mrpack"}, cobra.ShellCompDirectiveFilterFileExt
	}

	for _, c := range root.Commands() {
		switch c.Name() {
		case "outdated", "doctor", "list", "deps", "rollback", "update", "scan", "watch", "upgrade", "lock", "sync":
			c.ValidArgsFunction = positional(inst)
		case "schedule":
			for _, sub := range c.Commands() {
				if sub.Name() == "install" || sub.Name() == "remove" {
					sub.ValidArgsFunction = positional(inst)
				}
			}
		case "migrate":
			c.ValidArgsFunction = positional(inst, inst)
		case "export":
			c.ValidArgsFunction = positional(dirs, inst)
		case "import":
			c.ValidArgsFunction = positional(mrpacks, inst)
		case "info":
			c.ValidArgsFunction = positional(slugs)
		case "link":
			c.ValidArgsFunction = positional(files, slugs, inst)
		case "unlink":
			c.ValidArgsFunction = positional(files, inst)
		case "add":
			c.ValidArgsFunction = completeAdd
		case "remove":
			c.ValidArgsFunction = completeRemove
		}
		// Commands with their own --channel shadow the global one. c.Flags
		// holds only the command's own flags until cobra merges in the
		// inherited ones; LocalNonPersistentFlags would trigger that merge
		// and change every usage line.
		if c.Name() == "upgrade" {
			_ = c.RegisterFlagCompletionFunc("into", inst)
		}
		if c.Flags().Lookup("channel") != nil {
			_ = c.RegisterFlagCompletionFunc("channel", channels)
		}
	}
}

// positional completes the n-th argument with the n-th function, and offers
// nothing past the last.
func positional(fns ...completeFunc) completeFunc {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) >= len(fns) {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return fns[len(args)](cmd, args, toComplete)
	}
}

func fixedCompletions(values ...string) completeFunc {
	return func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		var out []string
		for _, v := range values {
			if strings.HasPrefix(v, strings.ToLower(toComplete)) {
				out = append(out, v)
			}
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}

// completeAdd offers Modrinth slugs and, once a project is named, instance
// ids for the trailing [instance].
func completeAdd(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	var out []string
	if len(args) > 0 {
		out, _ = completeInstances(toComplete)
	}
	out = append(out, completeSlugs(cmd, toComplete, args)...)
	return out, cobra.ShellCompDirectiveNoFileComp
}

// completeRemove offers installed mods not already named and, once one is,
// instance ids for the trailing [instance].
func completeRemove(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	var out []string
	if len(args) > 0 {
		out, _ = completeInstances(toComplete)
	}
	out = append(out, completeModNames(args, toComplete, true)...)
	return out, cobra.ShellCompDirectiveNoFileComp
}

// completionApp is bootstrap without side effects worth reporting.
func completionApp() *app.App {
	a, err := bootstrap()
	if err != nil {
		return nil
	}
	return a
}

// completeInstances lists instance ids under the Minecraft directory. A value
// that looks like a path completes as a directory instead, since [instance]
// also takes one.
func completeInstances(toComplete string) ([]string, cobra.ShellCompDirective) {
	if strings.ContainsAny(toComplete, `/\`) || strings.HasPrefix(toComplete, ".") || strings.HasPrefix(toComplete, "~") {
		return nil, cobra.ShellCompDirectiveFilterDirs
	}
	a := completionApp()
	if a == nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	insts, err := instance.Discover(a.MinecraftDir())
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	prefix := strings.ToLower(toComplete)
	var out []string
	for _, i := range insts {
		if !strings.HasPrefix(strings.ToLower(i.ID), prefix) {
			continue
		}
		desc := loaderLabel(i.Type)
		if i.MCVersion != "" {
			desc = "MC " + i.MCVersion + " · " + desc
		}
		out = append(out, i.ID+"\t"+desc)
	}
	sort.Strings(out)
	return out, cobra.ShellCompDirectiveNoFileComp
}

// completionInstance finds the instance a completion is about: one named
// among the arguments already typed, else --instance, else the configured
// default. Only exact ids and paths count among the arguments, because a mod
// name can look like a fragment of an instance id.
func completionInstance(a *app.App, args []string) *instance.Info {
	root := a.MinecraftDir()
	ref := ""
	for _, arg := range args {
		if strings.ContainsAny(arg, `/\`) {
			if fi, err := os.Stat(arg); err == nil && fi.IsDir() {
				ref = arg
			}
			continue
		}
		if fi, err := os.Stat(filepath.Join(root, "versions", arg)); err == nil && fi.IsDir() {
			ref = arg
		}
	}
	if ref == "" {
		ref = flagInstance
	}
	if ref == "" {
		ref = a.Config.DefaultInstance
	}
	if ref == "" {
		return nil
	}
	inst, err := instance.Resolve(root, ref)
	if err != nil {
		return nil
	}
	return inst
}

// completeModNames lists the jars installed in the instance in scope.
//
// For remove (byModID) a jar is offered by its mod id when that id alone
// identifies it, which is the name people type; otherwise, and for link and
// unlink, which match on file names, by its file name. Mods already named in
// args are left out.
func completeModNames(args []string, toComplete string, byModID bool) []string {
	a := completionApp()
	if a == nil {
		return nil
	}
	inst := completionInstance(a, args)
	if inst == nil {
		return nil
	}
	paths, err := instance.ModFiles(inst.ModsDirOrDefault())
	if err != nil {
		return nil
	}

	rows := make([]ScannedMod, 0, len(paths))
	deadline := time.Now().Add(metaBudget)
	for _, p := range paths {
		r := ScannedMod{FileName: filepath.Base(p)}
		if time.Now().Before(deadline) {
			if m, err := modmeta.Read(p); err == nil {
				r.ModID, r.Title, r.Version = m.ModID, m.Name, m.Version
			}
		}
		rows = append(rows, r)
	}

	// The names remove matches on, mirroring matchMods: how many jars each
	// normalised name points at.
	owners := map[string]map[string]bool{}
	note := func(name, file string) {
		if k := modmeta.NormalizeName(name); k != "" {
			if owners[k] == nil {
				owners[k] = map[string]bool{}
			}
			owners[k][file] = true
		}
	}
	for _, r := range rows {
		note(r.Title, r.FileName)
		note(r.ModID, r.FileName)
		note(strings.TrimSuffix(r.FileName, filepath.Ext(r.FileName)), r.FileName)
	}

	taken := map[string]bool{}
	if byModID {
		if m, _ := matchMods(rows, args); len(m) > 0 {
			for _, r := range m {
				taken[r.FileName] = true
			}
		}
	} else {
		for _, arg := range args {
			taken[strings.ToLower(arg)] = true
		}
	}

	prefix := strings.ToLower(toComplete)
	var out []string
	for _, r := range rows {
		if taken[r.FileName] || taken[strings.ToLower(r.FileName)] {
			continue
		}
		desc := strings.TrimSpace(r.Title + " " + r.Version)
		if byModID && r.ModID != "" && strings.HasPrefix(strings.ToLower(r.ModID), prefix) &&
			len(owners[modmeta.NormalizeName(r.ModID)]) == 1 && !strings.ContainsAny(r.ModID, " \t") {
			out = append(out, withDesc(r.ModID, desc))
			continue
		}
		if strings.HasPrefix(strings.ToLower(r.FileName), prefix) {
			out = append(out, withDesc(r.FileName, desc))
		}
	}
	sort.Strings(out)
	return out
}

func withDesc(v, desc string) string {
	if desc == "" {
		return v
	}
	return v + "\t" + desc
}

// slugHit is what the slug cache keeps per search.
type slugHit struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
}

// completeSlugs asks Modrinth for project slugs starting with toComplete.
//
// For add the search is narrowed to builds for the instance in scope, so what
// completes is installable. Results are cached for a few hours in their own
// file in the cache directory, never in the state file a running command may
// be saving at the same moment. Too short a prefix, --offline, a timeout or
// any error all simply mean no candidates.
func completeSlugs(cmd *cobra.Command, toComplete string, addArgs []string) []string {
	prefix := strings.ToLower(strings.TrimSpace(toComplete))
	if len(prefix) < 2 || strings.ContainsAny(prefix, `/\: `) {
		return nil
	}
	a := completionApp()
	if a == nil {
		return nil
	}
	opts := modrinth.SearchOptions{Limit: 25}
	if cmd != nil && cmd.Name() == "add" {
		if inst := completionInstance(a, addArgs); inst != nil {
			opts.GameVersion = inst.MCVersion
			opts.Loader = loaderName(inst.Type)
		}
		if flagLoader != "" {
			opts.Loader = flagLoader
		}
		if v := strings.TrimSpace(flagMCVersion); v != "" {
			opts.GameVersion = v
		}
	}

	var cache *store.Store
	if a.Paths.CacheDir != "" {
		cache, _ = store.Open(filepath.Join(a.Paths.CacheDir, "completion.json"))
	}
	key := store.Key("slugs", opts.Loader, opts.GameVersion, prefix)
	var hits []slugHit
	if cache == nil || !cache.GetJSON(key, &hits) {
		if flagOffline {
			return nil
		}
		ctx := context.Background()
		if cmd != nil && cmd.Context() != nil {
			ctx = cmd.Context()
		}
		ctx, cancel := context.WithTimeout(ctx, slugLookupTimeout)
		defer cancel()
		res, err := a.MR().Search(ctx, prefix, opts)
		if err != nil || res == nil {
			return nil
		}
		hits = make([]slugHit, 0, len(res.Hits))
		for _, h := range res.Hits {
			hits = append(hits, slugHit{Slug: h.Slug, Title: h.Title})
		}
		if cache != nil {
			cache.PruneExpired()
			cache.PutJSON(key, hits, slugCacheTTL)
			_ = cache.Save()
		}
	}

	var out []string
	for _, h := range hits {
		if h.Slug != "" && strings.HasPrefix(strings.ToLower(h.Slug), prefix) {
			out = append(out, withDesc(h.Slug, h.Title))
		}
	}
	return out
}
