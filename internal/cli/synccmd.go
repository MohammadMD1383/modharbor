package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MohammadMD1383/modharbor/internal/app"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/jarcache"
	"github.com/MohammadMD1383/modharbor/internal/lockfile"
	"github.com/MohammadMD1383/modharbor/internal/ui"
	"github.com/spf13/cobra"
)

// Where sync gets a jar from.
const (
	sourceCache    = "cache"    // linked from the jar cache
	sourceMods     = "mods"     // the same bytes already in mods/ under another name
	sourceDownload = "download" // fetched from the pinned URL
)

// syncItem is one jar sync installs.
type syncItem struct {
	Mod    lockfile.Mod `json:"-"`
	File   string       `json:"file"`
	Title  string       `json:"title,omitempty"`
	Source string       `json:"source"`
	// Replaces is true when a file of this name exists with other bytes.
	Replaces bool `json:"replaces,omitempty"`
}

// syncJSON is the machine-readable result of `modharbor sync`.
type syncJSON struct {
	Instance  string     `json:"instance"`
	Lockfile  string     `json:"lockfile"`
	DryRun    bool       `json:"dryRun"`
	InSync    bool       `json:"inSync"`
	Unchanged int        `json:"unchanged"`
	Install   []syncItem `json:"install"`
	BackedUp  []string   `json:"backedUp"`
	Snapshot  string     `json:"snapshot,omitempty"`
}

func newSyncCmd() *cobra.Command {
	var (
		dryRun bool
		yes    bool
	)
	cmd := &cobra.Command{
		Use:   "sync [instance]",
		Short: "Make mods/ match modharbor.lock exactly",
		Long: strings.TrimSpace(`
Make the instance's mods/ folder hold exactly the jars its modharbor.lock pins.

Missing jars are linked from the jar cache when it has them and downloaded
otherwise; every jar is checked against its SHA-512 before it goes in. Jars
the lock does not list, and jars whose bytes differ from the pin, are moved
into a snapshot under mods/.modharbor-backup/, so modharbor rollback undoes a
sync like any update.

Nothing in mods/ is touched until every needed jar has been fetched and
verified: a failed download leaves the folder exactly as it was.
`),
		Example: examples(`
  modharbor sync --dry-run
  modharbor sync 26.3-fabric-mod --yes
  modharbor sync --offline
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
			l, err := lockfile.Read(path)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return fail("%s has no %s; create one with `modharbor lock`", inst.ID, lockfile.FileName)
				}
				return fail("%v", err)
			}

			ctx := cmd.Context()
			modsDir := inst.ModsDirOrDefault()
			present, err := presentJars(modsDir)
			if err != nil {
				return fail("%v", err)
			}
			plan := lockfile.Diff(l, present)
			items := syncItems(ctx, plan, present)
			backedUp := append(mismatchNames(plan), plan.Extra...)

			out := syncJSON{
				Instance: inst.ID, Lockfile: path, DryRun: dryRun,
				InSync: plan.InSync(), Unchanged: len(plan.OK),
				Install: items, BackedUp: backedUp,
			}
			if out.Install == nil {
				out.Install = []syncItem{}
			}
			if out.BackedUp == nil {
				out.BackedUp = []string{}
			}

			if plan.InSync() {
				if flagJSON {
					return printJSON(out)
				}
				ui.Heading("Sync", inst.Label())
				ui.Blank()
				ui.Success("mods/ already matches %s (%d %s)", lockfile.FileName, len(plan.OK), plural(len(plan.OK), "jar", "jars"))
				ui.Blank()
				return nil
			}

			if !flagJSON {
				renderSyncPlan(inst, items, plan)
			}
			if dryRun {
				if flagJSON {
					return printJSON(out)
				}
				ui.Note("dry run: mods/ is unchanged")
				ui.Hint("re-run without --dry-run to apply")
				ui.Blank()
				return nil
			}
			if !yes && !flagJSON && interactive() && !flagQuiet {
				p := newPrompter(false)
				if !p.Confirm("\n  Apply these changes?", false) {
					ui.Blank()
					ui.Info("nothing was changed")
					ui.Blank()
					return nil
				}
			}

			snapshot, err := applySync(ctx, a, modsDir, items, backedUp)
			if err != nil {
				return fail("%v", err)
			}
			out.Snapshot = snapshot
			if flagJSON {
				return printJSON(out)
			}
			ui.Success("synced %s: %d installed, %d backed up", inst.ID, len(items), len(backedUp))
			if snapshot != "" {
				ui.Hint("undo with `modharbor rollback`")
			}
			ui.Blank()
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&dryRun, "dry-run", false, "show what would change without touching mods/")
	f.BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

// presentJars maps every jar in modsDir to its SHA-512.
func presentJars(modsDir string) (map[string]string, error) {
	files, err := instance.ModFiles(modsDir)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(files))
	for _, f := range files {
		sum, err := jarcache.FileSHA512(f)
		if err != nil {
			return nil, fmt.Errorf("hashing %s: %w", filepath.Base(f), err)
		}
		out[filepath.Base(f)] = sum
	}
	return out, nil
}

// syncItems lists the jars to install and predicts where each comes from.
func syncItems(ctx context.Context, plan lockfile.Plan, present map[string]string) []syncItem {
	bySHA := map[string]bool{}
	for _, sum := range present {
		bySHA[sum] = true
	}
	cache := jarcache.From(ctx)
	var items []syncItem
	add := func(m lockfile.Mod, replaces bool) {
		src := sourceDownload
		switch {
		case cache.Has(m.SHA512):
			src = sourceCache
		case bySHA[strings.ToLower(m.SHA512)]:
			src = sourceMods
		}
		items = append(items, syncItem{Mod: m, File: m.File, Title: m.Title, Source: src, Replaces: replaces})
	}
	for _, m := range plan.Missing {
		add(m, false)
	}
	for _, m := range plan.Mismatch {
		add(m, true)
	}
	return items
}

func mismatchNames(plan lockfile.Plan) []string {
	var out []string
	for _, m := range plan.Mismatch {
		out = append(out, m.File)
	}
	return out
}

func renderSyncPlan(inst *instance.Info, items []syncItem, plan lockfile.Plan) {
	ui.Heading("Sync", inst.Label())
	ui.Blank()
	for _, it := range items {
		state, verb := "add", "install"
		if it.Replaces {
			state, verb = "move", "replace (hash mismatch)"
		}
		ui.Task(state, truncateName(orDash(it.Title), 30), ui.Muted(verb+" from "+it.Source)+ui.Faint("  "+it.File))
	}
	for _, name := range plan.Extra {
		ui.Task("del", truncateName(name, 30), ui.Muted("not in the lock; back up"))
	}
	ui.Blank()
	if len(plan.OK) > 0 {
		ui.Info("%d %s already match", len(plan.OK), plural(len(plan.OK), "jar", "jars"))
	}
}

// applySync performs a sync plan and returns the snapshot it backed up into.
//
// Every jar is first staged and verified in a scratch directory inside mods/
// (so the final step is a same-filesystem rename). Only when all of them are
// ready are the extras and mismatched jars moved into a fresh snapshot under
// mods/.modharbor-backup/, and the staged jars renamed into place. A failure
// while staging leaves mods/ untouched; a failure after that leaves every
// displaced jar in the snapshot, where rollback finds it.
func applySync(ctx context.Context, a *app.App, modsDir string, items []syncItem, backup []string) (string, error) {
	if err := os.MkdirAll(modsDir, 0o755); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(modsDir, ".modharbor-sync-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)

	bySHA := map[string]string{}
	if present, err := presentJars(modsDir); err == nil {
		for name, sum := range present {
			bySHA[sum] = filepath.Join(modsDir, name)
		}
	}

	bar := newLiveBar("downloading")
	for i, it := range items {
		dest := filepath.Join(stage, it.File)
		if err := stageJar(ctx, a, it.Mod, dest, bySHA, syncTransfer(bar, i, len(items), it)); err != nil {
			bar.Stop()
			return "", fmt.Errorf("%s: %w (mods/ was not changed)", it.File, err)
		}
		sum, err := jarcache.FileSHA512(dest)
		if err != nil {
			bar.Stop()
			return "", err
		}
		if !strings.EqualFold(sum, it.Mod.SHA512) {
			bar.Stop()
			return "", fmt.Errorf("%s: checksum mismatch: expected sha512 %s, got %s (mods/ was not changed)", it.File, it.Mod.SHA512, sum)
		}
	}
	bar.Stop()

	snapshot := ""
	if len(backup) > 0 {
		snapshot = nextStamp(modsDir, time.Now())
		dir := filepath.Join(modsDir, backupDirName, snapshot)
		for _, name := range backup {
			if err := moveFile(filepath.Join(modsDir, name), filepath.Join(dir, name)); err != nil {
				return snapshot, fmt.Errorf("backing up %s: %w", name, err)
			}
		}
	}
	for _, it := range items {
		if err := os.Rename(filepath.Join(stage, it.File), filepath.Join(modsDir, it.File)); err != nil {
			return snapshot, fmt.Errorf("installing %s: %w", it.File, err)
		}
	}
	return snapshot, syncDir(modsDir)
}

// stageJar puts the pinned jar m at dest: from the jar cache, from identical
// bytes already in mods/, or by downloading the pinned URL.
func stageJar(ctx context.Context, a *app.App, m lockfile.Mod, dest string, bySHA map[string]string, tr *transfer) error {
	if ok, err := jarcache.From(ctx).Link(m.SHA512, dest); err == nil && ok {
		return nil
	}
	if src, ok := bySHA[strings.ToLower(m.SHA512)]; ok {
		return jarcache.Place(src, dest)
	}
	if m.Local {
		return fmt.Errorf("a local jar is not in the jar cache and cannot be downloaded; copy it into mods/ by hand")
	}
	url := m.URL
	if url == "" && !flagOffline && m.SHA1 != "" {
		// A lock written offline pins the version but carries no URL.
		if v, err := a.MR().VersionByHash(ctx, m.SHA1); err == nil && v != nil {
			for _, f := range v.Files {
				if strings.EqualFold(f.SHA1(), m.SHA1) {
					if u, err := a.MR().CDNURL(ctx, f); err == nil && u != "" {
						url = u
					} else {
						url = f.URL
					}
				}
			}
		}
	}
	if url == "" {
		if flagOffline {
			return jarcache.ErrOffline
		}
		return fmt.Errorf("the lock has no download URL for it")
	}
	if err := lockfile.CheckURL(url); err != nil {
		return err
	}
	return fetchFile(ctx, url, dest, m.SHA512, tr)
}

// syncTransfer draws one sync download on the shared live line.
func syncTransfer(bar *liveBar, done, total int, it syncItem) *transfer {
	if !progressEnabled() || bar == nil {
		return nil
	}
	label := orDash(it.Title)
	bar.Step("downloading", done, total, label)
	return &transfer{Label: label, Total: it.Mod.Size, live: bar, done: done, total: total}
}
