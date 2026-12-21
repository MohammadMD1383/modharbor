package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/MohammadMD1383/modharbor/internal/app"
	"github.com/MohammadMD1383/modharbor/internal/compat"
	"github.com/MohammadMD1383/modharbor/internal/config"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/modmeta"
	"github.com/MohammadMD1383/modharbor/internal/ui"
	"github.com/spf13/cobra"
)

// ─── add ────────────────────────────────────────────────────────────────────

func newAddCmd() *cobra.Command {
	var (
		channel string
		dryRun  bool
		noDeps  bool
		yes     bool
	)

	cmd := &cobra.Command{
		Use:   "add [project...] [instance]",
		Short: "Install mods from Modrinth",
		Long: strings.TrimSpace(`
Install one or more Modrinth projects into an instance.

Each project may be a slug ("sodium"), a project id ("AANobbMI") or a full
URL. Required dependencies (Fabric API for most Fabric mods, for example) are
installed too; pass --no-deps to install only the projects you named.

Only builds matching the instance's Minecraft version and loader are
considered, and only release builds unless --channel beta or alpha is given.

In a terminal, add is interactive where it has to guess:

  - with no project, it asks for a search, lists the results compatible with
    the instance, and installs the ones you pick;
  - a name that is not a project slug or id, and matches several projects,
    lists them so you can pick (the best match is preselected).

With --yes, --json or without a terminal it never asks: the best search match
is installed, and at least one project is required.
`),
		Example: examples(`
  modharbor add sodium
  modharbor add sodium zoomify --yes
  modharbor add sodium --instance 26.3-fabric-mod
  modharbor add https://modrinth.com/mod/lithium
  modharbor add sodium --channel beta --dry-run
  modharbor add                      # search and pick interactively
`),
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := bootstrap()
			if err != nil {
				return fail("%v", err)
			}
			if channel != "" {
				a.Config.Update.Channel = config.NormalizeChannel(channel)
			}
			instRef, projects := splitArgs(args, instanceIDs(a))
			pick := interactive() && !yes && !flagJSON
			if len(projects) == 0 && !pick {
				return fail("no project given; name one (or run `modharbor add` with no arguments in a terminal to search)")
			}
			inst, err := resolveInstance(a, []string{instRef})
			if err != nil {
				return err
			}
			if err := requireMCVersion(inst); err != nil {
				return err
			}
			if pick {
				var ok bool
				if len(projects) == 0 {
					projects, ok, err = searchAndPick(cmd.Context(), a, inst)
				} else {
					projects, ok, err = disambiguateProjects(cmd.Context(), a, projects)
				}
				if err != nil {
					return fail("%v", err)
				}
				if !ok || len(projects) == 0 {
					ui.Blank()
					ui.Info("nothing selected; nothing was installed")
					ui.Blank()
					return nil
				}
			}

			verbosef("instance %s  mods=%s  loader=%s  channel=%s",
				inst.ID, inst.ModsDirOrDefault(), loaderName(inst.Type), a.Channel())

			ctx := cmd.Context()
			// A mod that cannot run next to something already installed (or
			// planned) is installed only when the user says so; without a
			// terminal to ask on, it is installed with a warning.
			var ask func(string, []compat.Issue) bool
			if !yes && !dryRun && !flagJSON && interactive() {
				ask = func(title string, issues []compat.Issue) bool {
					ui.Warn("%s conflicts with what is installed or planned:", title)
					for _, is := range issues {
						ui.Hint(is.Detail)
					}
					if newPrompter(false).Confirm(fmt.Sprintf("  Install %s anyway?", title), false) {
						return true
					}
					ui.Note("%s left out", title)
					return false
				}
			}
			installed, skipped, err := installProjects(ctx, a, inst, projects, !noDeps, dryRun, a.Channel(), ask)
			if err != nil {
				return fail("%v", err)
			}
			if !dryRun && len(installed) > 0 {
				refreshLock(ctx, a, inst)
			}

			if flagJSON {
				if skipped == nil {
					skipped = []string{}
				}
				return printJSON(addJSON{
					Instance: inst.ID, Installed: len(installed),
					Mods: installedModsJSON(installed), Skipped: skipped, DryRun: dryRun,
				})
			}

			ui.Heading("Install", inst.Label())
			ui.Blank()
			w := 0
			for _, f := range installed {
				w = max(w, ui.VisibleWidth(f.version))
			}
			for _, f := range installed {
				state := "add"
				if dryRun {
					state = "busy"
				}
				ui.Task(state, truncateName(f.name, 30), ui.OK(ui.Pad(f.version, w))+ui.Faint("  "+f.filename))
				if f.note != "" {
					ui.Hint(f.note)
				}
				for _, is := range f.conflicts {
					if is.Hard() {
						ui.Hint(ui.Warnc("conflict: " + is.Detail))
					} else {
						ui.Hint("conflict (the loader only warns): " + is.Detail)
					}
				}
			}
			for _, s := range skipped {
				ui.Task("skip", truncateName(s, 30), ui.Warnc("already installed"))
			}
			ui.Blank()
			if len(installed) == 0 && len(skipped) == 0 {
				ui.Warn("nothing to do")
			} else if dryRun {
				// The wording has to match what happened: nothing was written,
				// so claiming "installed" would be a lie the user acts on.
				ui.Success("would install %d mod(s)", len(installed))
			} else {
				ui.Success("installed %d mod(s)", len(installed))
			}
			if dryRun {
				ui.Note("dry run: nothing was downloaded and mods/ is unchanged")
				ui.Hint("re-run without --dry-run to install for real")
			}
			ui.Blank()
			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&channel, "channel", "", "release channel: release, beta, alpha")
	f.BoolVar(&dryRun, "dry-run", false, "resolve and report without downloading")
	f.BoolVar(&noDeps, "no-deps", false, "do not install required dependencies")
	f.BoolVarP(&yes, "yes", "y", false, "skip confirmation")
	return cmd
}

// installedMod records what was fetched.
type installedMod struct {
	name     string
	version  string
	filename string
	sha1     string
	url      string
	sha512   string
	size     int64
	// dryRun marks a mod that was planned but deliberately not downloaded,
	// so the summary can say "would install" instead of claiming it happened.
	dryRun bool
	// note explains a build chosen over a newer one.
	note string
	// conflicts are declared incompatibilities between this build and what
	// is installed or planned.
	conflicts []compat.Issue
}

// installedModJSON is the wire contract for one entry of `add --json`.
// installedMod itself keeps unexported fields, so encoding it directly would
// emit `{}` per mod and leave a script with the counts and nothing else.
type installedModJSON struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	File    string `json:"file"`
	SHA1    string `json:"sha1,omitempty"`
	SHA512  string `json:"sha512,omitempty"`
	URL     string `json:"url,omitempty"`
	Size    int64  `json:"size,omitempty"`
	DryRun  bool   `json:"dryRun,omitempty"`
	// Note explains a build chosen over a newer one.
	Note string `json:"note,omitempty"`
	// Conflicts lists declared incompatibilities with installed or planned
	// mods; never null.
	Conflicts []compat.Issue `json:"conflicts"`
}

// installedModsJSON converts a plan into its machine-readable form. The result
// is never nil so an empty plan encodes as `[]`, not `null`.
func installedModsJSON(mods []installedMod) []installedModJSON {
	out := make([]installedModJSON, 0, len(mods))
	for _, m := range mods {
		out = append(out, installedModJSON{
			Name:      m.name,
			Version:   m.version,
			File:      m.filename,
			SHA1:      m.sha1,
			SHA512:    m.sha512,
			URL:       m.url,
			Size:      m.size,
			DryRun:    m.dryRun,
			Note:      m.note,
			Conflicts: append([]compat.Issue{}, m.conflicts...),
		})
	}
	return out
}

// splitArgs separates a trailing instance reference from project arguments.
//
// The instance may be positional — `add sodium 26.3-fabric-mod` — or supplied
// with -i/--instance, and the two must resolve the same way. When no argument
// names an instance we fall back to the flag rather than to nothing; leaving it
// empty is not the same thing, because ResolveInstance would then quietly use a
// different instance than the user asked for on the command line.
//
// isInstance reports whether a bare word is the id of a real instance. A
// trailing argument is taken as the instance only when it is a path or a known
// instance id. Guessing from the spelling ("-mod", "-fabric") misread slugs
// such as "xaeros-minimap-mod" or "cloth-config-fabric" as instances.
func splitArgs(args []string, isInstance func(string) bool) (instRef string, projects []string) {
	if ref, rest := positionalInstance(args, isInstance); ref != "" {
		return ref, rest
	}
	return flagInstance, args
}

func positionalInstance(args []string, isInstance func(string) bool) (instRef string, projects []string) {
	for i, arg := range args {
		if strings.ContainsAny(arg, "/\\") {
			return arg, append(append([]string(nil), args[:i]...), args[i+1:]...)
		}
	}
	if len(args) > 1 && isInstance != nil {
		last := args[len(args)-1]
		if isInstance(last) {
			return last, args[:len(args)-1]
		}
	}
	return "", args
}

// instanceIDs returns a matcher for the instance ids that exist under the
// configured Minecraft directory.
//
// It accepts the same short forms as every other command's [instance]
// argument (a unique prefix or fragment such as "1.21.1"); only exact ids
// used to count, so "add sodium 1.21.1" treated "1.21.1" as a project.
func instanceIDs(a *app.App) func(string) bool {
	src := a.InstanceSources()
	return func(s string) bool { return src.Matches(s) }
}

// ─── remove ─────────────────────────────────────────────────────────────────

func newRemoveCmd() *cobra.Command {
	var (
		dryRun    bool
		yes       bool
		keepFiles bool
		purge     bool
	)

	cmd := &cobra.Command{
		Use:     "remove [mod...] [instance]",
		Aliases: []string{"rm", "uninstall"},
		Short:   "Remove mods from an instance",
		Long: strings.TrimSpace(`
Remove mods by name, mod id, project id or file name.

Each name must match exactly one installed mod. Matching ignores case and
punctuation ("Mod Menu", "modmenu" and "mod-menu" are the same), but it never
guesses from a prefix: a name that matches nothing or more than one jar is an
error that lists the candidates.

With no mod named, remove lists the installed mods in a terminal so you can
pick the ones to remove (nothing is preselected). Without a terminal a name is
required.

Removed jars are moved to mods/.modharbor-backup/removed/ so they can be put
back; pass --purge to delete them instead. Without a terminal to confirm on,
--yes is required.
`),
		Example: examples(`
  modharbor remove sodium
  modharbor remove sodium zoomify --dry-run
  modharbor remove sodium-fabric-0.8.9+mc26.1.1.jar --yes
  modharbor remove --instance 26.3-fabric-mod   # pick from a list
`),
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := bootstrap()
			if err != nil {
				return fail("%v", err)
			}
			instRef, wanted := splitArgs(args, instanceIDs(a))
			// Picking needs a terminal to pick on, and --json output must not
			// be interleaved with a list.
			if len(wanted) == 0 && (!interactive() || flagJSON) {
				return fail("no mod given; name the mods to remove (run `modharbor list` to see them)")
			}
			inst, err := resolveInstance(a, []string{instRef})
			if err != nil {
				return err
			}

			files, err := instance.ModFiles(inst.ModsDirOrDefault())
			if err != nil {
				return fail("%v", err)
			}
			if len(files) == 0 {
				ui.Warn("no mods installed in %s", inst.ID)
				return nil
			}

			rows, err := scanInstance(cmd.Context(), a, inst, false)
			if err != nil {
				return fail("%v", err)
			}

			var matched []ScannedMod
			var problems []string
			if len(wanted) == 0 {
				var ok bool
				matched, ok = pickInstalledMods(rows)
				if !ok || len(matched) == 0 {
					ui.Blank()
					ui.Info("nothing selected; nothing was removed")
					ui.Blank()
					return nil
				}
			} else {
				matched, problems = matchMods(rows, wanted)
			}
			if len(problems) > 0 {
				for _, p := range problems {
					ui.Warn("%s", p)
				}
				ui.Hint("run `modharbor list` to see what is installed, or name the jar file exactly")
				return exitWithCode(1, nil)
			}

			if !dryRun && !yes && !interactive() {
				return fail("refusing to remove %d mod(s) without confirmation; pass --yes (or --dry-run to preview)", len(matched))
			}

			if !flagJSON {
				ui.Heading("Remove", inst.Label())
				ui.Blank()
				for _, m := range matched {
					ui.Task("del", ui.Pad(truncateName(orDash(m.Title), 30), 30), ui.Faint(m.FileName))
				}
				ui.Blank()
			}

			backupDir := filepath.Join(inst.ModsDirOrDefault(), backupDirName, removedBucket)
			if !dryRun {
				if !yes {
					p := newPrompter(false)
					if !p.Confirm(fmt.Sprintf("Remove %d mod(s)?", len(matched)), false) {
						ui.Blank()
						ui.Info("nothing was removed")
						return nil
					}
				}
				for _, m := range matched {
					from := filepath.Join(inst.ModsDirOrDefault(), m.FileName)
					if purge {
						if err := os.Remove(from); err != nil {
							return fail("could not remove %s: %v", m.FileName, err)
						}
						continue
					}
					if err := moveFile(from, filepath.Join(backupDir, m.FileName)); err != nil {
						return fail("could not move %s to the backup: %v", m.FileName, err)
					}
				}
				refreshLock(cmd.Context(), a, inst)
			}

			if flagJSON {
				return printJSON(removeJSON{Removed: len(matched), DryRun: dryRun, Purged: purge && !dryRun})
			}
			verb := "Removed"
			if dryRun {
				verb = "Would remove"
			}
			ui.Success("%s %d mod(s)", verb, len(matched))
			if !purge && !dryRun {
				ui.Hint("the jars are in " + ui.Path(backupDir) + "; move one back to restore it")
			}
			ui.Blank()
			return nil
		},
	}

	f := cmd.Flags()
	f.BoolVar(&dryRun, "dry-run", false, "show what would be removed")
	f.BoolVarP(&yes, "yes", "y", false, "skip confirmation")
	f.BoolVar(&purge, "purge", false, "delete the jars instead of moving them to the backup")
	f.BoolVar(&keepFiles, "keep-files", false, "move the jars to the backup (now the default)")
	_ = f.MarkHidden("keep-files")
	return cmd
}

// matchMods resolves user-supplied names against scanned mods.
//
// Every name must identify exactly one jar. A name that matches nothing, or
// matches several jars, is reported as a problem rather than guessed at: the
// old prefix match made `remove l` delete Lithium.
func matchMods(rows []ScannedMod, wanted []string) (out []ScannedMod, problems []string) {
	taken := map[string]bool{}
	for _, w := range wanted {
		w = strings.TrimSpace(w)
		if w == "" {
			continue
		}
		needle := modmeta.NormalizeName(w)
		var hits []ScannedMod
		for _, r := range rows {
			if strings.EqualFold(r.FileName, w) {
				hits = []ScannedMod{r}
				break
			}
			if needle == "" {
				continue
			}
			if (r.Title != "" && modmeta.NormalizeName(r.Title) == needle) ||
				(r.ModID != "" && modmeta.NormalizeName(r.ModID) == needle) ||
				(r.ProjectID != "" && modmeta.NormalizeName(r.ProjectID) == needle) ||
				modmeta.NormalizeName(strings.TrimSuffix(r.FileName, filepath.Ext(r.FileName))) == needle {
				hits = append(hits, r)
			}
		}
		switch len(hits) {
		case 0:
			problems = append(problems, fmt.Sprintf("nothing matched %q", w))
		case 1:
			if !taken[hits[0].FileName] {
				taken[hits[0].FileName] = true
				out = append(out, hits[0])
			}
		default:
			names := make([]string, len(hits))
			for i, h := range hits {
				names[i] = h.FileName
			}
			problems = append(problems, fmt.Sprintf("%q matches %d jars (%s); name the file to remove", w, len(hits), strings.Join(names, ", ")))
		}
	}
	return out, problems
}

// ─── info ───────────────────────────────────────────────────────────────────

func newInfoCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "info <project>",
		Short: "Show a project's details",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := bootstrap()
			if err != nil {
				return fail("%v", err)
			}
			p, err := a.MR().Project(cmd.Context(), projectKey(args[0]))
			if err != nil {
				return fail("%v", err)
			}
			if flagJSON {
				return printJSON(p)
			}

			ui.Heading(p.Title, p.Description)
			ui.Blank()

			l := ui.NewList()
			l.Add("Project", ui.Brand(p.Slug))
			l.Add("Modrinth id", ui.Muted(p.ID))
			if len(p.Categories) > 0 {
				l.Add("Categories", ui.Muted(strings.Join(p.Categories, ", ")))
			}
			if len(p.Loaders) > 0 {
				l.Add("Loaders", ui.Muted(strings.Join(p.Loaders, ", ")))
			}
			l.Add("Downloads", ui.Bold(ui.HumanCount(int(p.DownloadCount))))
			l.Add("License", ui.Muted(orDash(p.License.ID)))
			l.Add("Updated", ui.Muted(p.Updated.Format("2 Jan 2006")))
			l.Add("URL", ui.InfoC("https://modrinth.com/mod/"+p.Slug))
			l.Render()
			ui.Blank()

			gv := recentGameVersions(p.GameVersions)
			if len(gv) > 0 {
				more := ""
				if n := countReleases(p.GameVersions) - len(gv); n > 0 {
					more = fmt.Sprintf(" (and %d older)", n)
				}
				ui.Note("supports Minecraft %s%s", ui.Muted(strings.Join(gv, ", ")), more)
			}
			// With an instance in scope, answer the question the user is
			// usually asking: does it run on mine?
			if inst, err := resolveInstance(a, nil); err == nil && inst.MCVersion != "" {
				if containsString(p.GameVersions, inst.MCVersion) {
					ui.Note("%s: builds exist for MC %s", inst.ID, inst.MCVersion)
				} else {
					ui.Warn("%s: no build for MC %s", inst.ID, inst.MCVersion)
				}
			}
			ui.Blank()
			ui.Hint("install with `modharbor add %s`", p.Slug)
			ui.Blank()
			return nil
		},
	}
}

// recentGameVersions returns the newest few Minecraft versions from the tail
// of Modrinth's chronological list.
//
// Only releases are listed: snapshots and release candidates crowded out the
// versions people actually play ("26.2-rc-2, 26.3-rc-1, ...").
func recentGameVersions(all []string) []string {
	var rel []string
	for _, v := range all {
		if releaseRe.MatchString(v) {
			rel = append(rel, v)
		}
	}
	n := 8
	if len(rel) < n {
		n = len(rel)
	}
	return append([]string(nil), rel[len(rel)-n:]...)
}

var releaseRe = regexp.MustCompile(`^\d+\.\d+(?:\.\d+)?$`)

func countReleases(all []string) int {
	n := 0
	for _, v := range all {
		if releaseRe.MatchString(v) {
			n++
		}
	}
	return n
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// projectKey extracts a project id or slug from a user-supplied argument,
// accepting full Modrinth URLs.
func projectKey(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "https://modrinth.com/mod/")
	s = strings.TrimPrefix(s, "http://modrinth.com/mod/")
	s = strings.TrimPrefix(s, "https://modrinth.com/project/")
	// The fourth of the four forms modrinth.com serves over both schemes was
	// missing, so an http project link was looked up as a whole URL and
	// reported as a project that does not exist.
	s = strings.TrimPrefix(s, "http://modrinth.com/project/")
	// The query string goes before the trailing slash, never after: a query
	// ends the string, so trimming the slash first leaves it glued to the
	// query and "…/lithium/?tab=versions" resolves to the non-existent project
	// "lithium/". A URL pasted out of a browser has both.
	if i := strings.Index(s, "?"); i > 0 {
		s = s[:i]
	}
	return strings.TrimSuffix(s, "/")
}
