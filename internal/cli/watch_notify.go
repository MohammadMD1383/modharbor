package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/MohammadMD1383/modharbor/internal/app"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/notify"
	"github.com/MohammadMD1383/modharbor/internal/store"
	"github.com/MohammadMD1383/modharbor/internal/ui"
)

// desktopNotifier is the slice of notify.Desktop that watch uses, so tests can
// count notifications without anything appearing on screen.
type desktopNotifier interface {
	Available() error
	Notify(ctx context.Context, msg notify.Message) error
}

// newDesktopNotifier is swapped out by tests.
var newDesktopNotifier = func() desktopNotifier { return notify.NewDesktop() }

// watchSinks are the places besides the terminal that hear about new updates.
type watchSinks struct {
	desktop desktopNotifier
	webhook *notify.Webhook
}

// newWatchSinks validates the notification flags. The webhook flag wins over
// the config key, and a bad URL is rejected before the first check rather than
// discovered when the first update finally appears.
func newWatchSinks(a *app.App, desktop bool, webhookURL, format string) (*watchSinks, error) {
	s := &watchSinks{}
	if desktop {
		// A missing tool is reported now, once, instead of at the first update
		// hours later; watching carries on without it.
		d := newDesktopNotifier()
		if err := d.Available(); err != nil {
			watchWarn("%v; continuing without desktop notifications", err)
		} else {
			s.desktop = d
		}
	}

	if webhookURL == "" {
		webhookURL = a.Config.Notify.Webhook
	} else if _, err := notify.ParseWebhookURL(webhookURL); err != nil {
		return nil, fail("--webhook: %v", err)
	}
	if format == "" {
		format = a.Config.Notify.WebhookFormat
	} else if webhookURL == "" {
		return nil, fail("--webhook-format needs --webhook, or a URL in `modharbor config set notify.webhook`")
	}
	if webhookURL != "" {
		if _, err := notify.ParseWebhookURL(webhookURL); err != nil {
			return nil, fail("notify.webhook in the config: %v", err)
		}
		f, err := notify.ParseFormat(format)
		if err != nil {
			return nil, fail("%v", err)
		}
		s.webhook = &notify.Webhook{URL: webhookURL, Format: f}
	}
	return s, nil
}

func (s *watchSinks) active() bool { return s.desktop != nil || s.webhook != nil }

// deliver sends r everywhere and reports whether every output that could be
// reached accepted it. A missing notification tool is warned about once and
// then dropped: it is a property of the machine, not a passing failure, and
// the watcher keeps running without it.
func (s *watchSinks) deliver(ctx context.Context, r notify.Report) bool {
	ok := true
	if s.desktop != nil {
		if err := s.desktop.Notify(ctx, r.Message()); err != nil {
			if errors.Is(err, notify.ErrUnavailable) {
				watchWarn("%v; continuing without desktop notifications", err)
				s.desktop = nil
			} else {
				watchWarn("desktop notification failed: %v", err)
				ok = false
			}
		}
	}
	if s.webhook != nil {
		if err := s.webhook.Send(ctx, r); err != nil {
			watchWarn("%v", err)
			ok = false
		}
	}
	return ok
}

// watchWarn reports a notification problem on stderr, keeping stdout clean
// for --json consumers.
func watchWarn(format string, a ...any) {
	ui.Eprintf("  %s %s\n", ui.Warnc(ui.SymWarn), fmt.Sprintf(format, a...))
}

// ─── remembered state ────────────────────────────────────────────────────────

// watchUpdateKey identifies one offered update: which mod, and which build is
// offered. A mod that gets a newer build gets a new key, which is what makes
// it "new" to the next check.
func watchUpdateKey(projectID, sourceFile, targetVersion, targetFile string) string {
	id := projectID
	if id == "" {
		id = "file:" + sourceFile
	}
	return id + "\t" + targetVersion + "\t" + targetFile
}

// watchCompare relates a finished cycle to the remembered previous one. It
// reports whether the set of updates changed at all, and builds the report
// whose New list holds only the updates the previous check had not seen.
func watchCompare(inst *instance.Info, res *watchCycleResult, prev store.WatchRecord, hadPrev bool, now time.Time) (notify.Report, bool) {
	seen := map[string]bool{}
	for _, k := range prev.Updates {
		seen[k] = true
	}

	r := notify.Report{
		Instance:  inst.ID,
		MCVersion: inst.MCVersion,
		Loader:    loaderLabel(inst.Type),
		CheckedAt: now.UTC(),
		Updates:   []notify.Update{},
		New:       []notify.Update{},
	}
	for _, u := range res.plan.updates {
		nu := notify.Update{Mod: u.Title, ProjectID: u.ProjectID, Current: u.SourceVersion, Available: u.TargetVersion}
		r.Updates = append(r.Updates, nu)
		if !seen[watchUpdateKey(u.ProjectID, u.SourceFile, u.TargetVersion, u.TargetFile)] {
			r.New = append(r.New, nu)
		}
	}
	changed := !hadPrev || prev.Signature != res.sig
	return r, changed
}

// loadWatchRecord reads the remembered check for inst. A store that cannot be
// opened behaves like a first run, which at worst repeats one notification.
func loadWatchRecord(a *app.App, inst *instance.Info) (store.WatchRecord, bool) {
	st, err := a.State()
	if err != nil || st == nil {
		return store.WatchRecord{}, false
	}
	return st.Watch(inst.Path)
}

// saveWatchRecord remembers res as the latest check for inst.
func saveWatchRecord(a *app.App, inst *instance.Info, res *watchCycleResult, prev store.WatchRecord, changed bool, now time.Time) error {
	st, err := a.State()
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(res.plan.updates))
	for _, u := range res.plan.updates {
		keys = append(keys, watchUpdateKey(u.ProjectID, u.SourceFile, u.TargetVersion, u.TargetFile))
	}
	rec := store.WatchRecord{
		InstanceID: inst.ID,
		Signature:  res.sig,
		Updates:    keys,
		CheckedAt:  now.UTC(),
		ChangedAt:  prev.ChangedAt,
	}
	if changed {
		rec.ChangedAt = now.UTC()
	}
	st.PutWatch(inst.Path, rec)
	return st.Save()
}

// watchNotify is the notification step of one loop cycle: compare with the
// remembered check, deliver if something new appeared, then remember this
// cycle. When delivery fails the record is left alone, so the next cycle tries
// again — once per interval, never in a tight loop.
func watchNotify(ctx context.Context, a *app.App, inst *instance.Info, res *watchCycleResult, sinks *watchSinks) {
	now := time.Now()
	prev, had := loadWatchRecord(a, inst)
	report, changed := watchCompare(inst, res, prev, had, now)
	if changed && len(report.New) > 0 && !sinks.deliver(ctx, report) {
		return
	}
	if err := saveWatchRecord(a, inst, res, prev, changed, now); err != nil {
		watchWarn("could not remember this check: %v", err)
	}
}

// watchOnce runs a single check for a scheduler: report what changed since the
// last remembered check, notify about new updates, remember this one, exit.
func watchOnce(ctx context.Context, a *app.App, inst *instance.Info, sinks *watchSinks) error {
	res, err := watchCycle(ctx, a, inst)
	if err != nil {
		// Nothing is remembered: a check that never finished must not become
		// the baseline the next run compares against.
		return fail("check failed: %v", err)
	}

	now := time.Now()
	prev, had := loadWatchRecord(a, inst)
	report, changed := watchCompare(inst, res, prev, had, now)

	if flagJSON {
		if err := printWatchJSON(inst, res, 1, changed); err != nil {
			return fail("%v", err)
		}
	} else {
		renderWatchOnce(inst, res, changed, had)
	}

	if changed && len(report.New) > 0 && !sinks.deliver(ctx, report) {
		// Leaving the record untouched makes the next scheduled run retry.
		return nil
	}
	if err := saveWatchRecord(a, inst, res, prev, changed, now); err != nil {
		return fail("could not remember this check: %v", err)
	}
	return nil
}

// renderWatchOnce prints a one-shot result: the full table when something
// changed, one line when nothing did.
func renderWatchOnce(inst *instance.Info, res *watchCycleResult, changed, hadPrev bool) {
	n := len(res.plan.updates)
	if !changed {
		ui.Blank()
		ui.Info("no change since the last check: %d update(s) available for %s", n, inst.ID)
		ui.Blank()
		return
	}

	title := fmt.Sprintf("%d update(s) available, changed since the last check", n)
	if !hadPrev {
		title = fmt.Sprintf("%d update(s) available, first check", n)
	}
	ui.Blank()
	ui.Line("  " + ui.Brand(ui.SymBullet) + " " + ui.Bold(title) +
		ui.Faint("  "+time.Now().Format("15:04:05")))
	ui.Blank()
	renderOutdated(inst, res.plan)
}
