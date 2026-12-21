package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/MohammadMD1383/modharbor/internal/app"
	"github.com/MohammadMD1383/modharbor/internal/compat"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/migrate"
	"github.com/MohammadMD1383/modharbor/internal/modmeta"
	"github.com/MohammadMD1383/modharbor/internal/resolver"
	"github.com/MohammadMD1383/modharbor/internal/ui"
	"github.com/spf13/cobra"
)

// Severity levels reported by `doctor`.
const (
	sevError = "error"
	sevWarn  = "warn"
	sevInfo  = "info"
	sevOK    = "ok"
)

type finding struct {
	severity string
	title    string
	detail   string
	fix      string
	// issues are the declared incompatibilities behind a conflict finding.
	issues []compat.Issue
}

// findingJSON is the wire shape of a finding. It is a separate type because
// encoding/json skips unexported fields silently: with the tags on finding
// itself, `doctor --json` emitted `{}` for every finding and left automation
// with nothing but the counts.
type findingJSON struct {
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Fix      string `json:"fix,omitempty"`
}

func (f finding) MarshalJSON() ([]byte, error) {
	return json.Marshal(findingJSON{
		Severity: f.severity,
		Title:    f.title,
		Detail:   f.detail,
		Fix:      f.fix,
	})
}

// doctorReport is the machine-readable form of a doctor run.
type doctorReport struct {
	Instance  string    `json:"instance"`
	MCVersion string    `json:"mcVersion"`
	Loader    string    `json:"loader"`
	Errors    int       `json:"errors"`
	Warnings  int       `json:"warnings"`
	Findings  []finding `json:"findings"`
	// Conflicts lists every declared incompatibility between installed
	// mods (breaks / incompatible / conflicts), one entry per declaring side.
	Conflicts []compat.Issue `json:"conflicts"`
}

func newDoctorCmd() *cobra.Command {
	var fix bool

	cmd := &cobra.Command{
		Use:   "doctor [instance]",
		Short: "Diagnose problems with an instance",
		Long: strings.TrimSpace(`
Check an instance for the problems that actually cause Minecraft to fail to
start with mods:

  · a mod that does not support this Minecraft version
  · a required dependency that is missing
  · two jars that are the same mod, where one shadows the other
  · a mod left over from a different Minecraft version
  · a dependency requiring a newer loader than the instance has
  · two mods that declare they cannot run together (fabric.mod.json or
    quilt.mod.json "breaks", NeoForge type="incompatible", Modrinth
    "incompatible"), with the declared range and a suggested fix

With --fix, modharbor removes duplicate jars (keeping the newest) into a backup
directory rather than deleting them outright.
`),
		Example: examples(`
  modharbor doctor
  modharbor doctor 26.3-fabric-mod
  modharbor doctor --fix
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

			rows, err := scanInstance(cmd.Context(), a, inst, false)
			if err != nil {
				return fail("%v", err)
			}

			findings, err := diagnose(cmd.Context(), a, inst, rows)
			if err != nil {
				return fail("%v", err)
			}

			rep := doctorReport{
				Instance:  inst.ID,
				MCVersion: inst.MCVersion,
				Loader:    loaderLabel(inst.Type),
				Conflicts: []compat.Issue{},
			}
			for _, f := range findings {
				rep.Findings = append(rep.Findings, f)
				rep.Conflicts = append(rep.Conflicts, f.issues...)
				switch f.severity {
				case sevError:
					rep.Errors++
				case sevWarn:
					rep.Warnings++
				}
			}

			if fix {
				applied, err := applyFixes(cmd.Context(), a, inst)
				if err != nil {
					ui.Warn("fix: %v", err)
				}
				if applied > 0 && !flagJSON {
					ui.Success("moved %d duplicate jar(s) to the backup directory", applied)
				}
			}

			// The exit status is derived from the findings, not from the
			// formatting flag: a script that asks for JSON and gets status 0
			// on an instance with error findings is reading a different
			// verdict from the same run. Encoding first keeps the payload whole
			// before a non-zero exit truncates the process.
			if flagJSON {
				if err := printJSON(rep); err != nil {
					return fail("%v", err)
				}
			} else {
				renderDoctor(inst, findings)
			}
			if rep.Errors > 0 {
				return exitWithCode(1, nil)
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&fix, "fix", false, "apply safe fixes (moves duplicates to the backup dir)")
	return cmd
}

// diagnose inspects an instance and returns a list of findings.
//
// The checks are ordered from most to least severe so `--fix` acts on the
// dangerous problems first.
func diagnose(ctx context.Context, a *app.App, inst *instance.Info, rows []ScannedMod) ([]finding, error) {
	var out []finding

	// Group by loader mod id so duplicates can be detected.
	byModID := map[string][]ScannedMod{}
	for _, r := range rows {
		if r.ModID == "" {
			continue
		}
		byModID[r.ModID] = append(byModID[r.ModID], r)
	}

	// ── duplicate jars ──────────────────────────────────────────────────
	for _, group := range duplicateGroups(rows) {
		modID := group[0].ModID
		names := make([]string, len(group))
		for i, g := range group {
			names[i] = g.FileName
		}
		// Keep the most recently modified file; move the rest.
		modsDir := inst.ModsDirOrDefault()
		keep := group[0]
		keepTime := modTime(filepath.Join(modsDir, keep.FileName))
		for _, g := range group[1:] {
			if t := modTime(filepath.Join(modsDir, g.FileName)); t.After(keepTime) {
				keep, keepTime = g, t
			}
		}
		var drop []string
		for _, g := range group {
			if g.FileName != keep.FileName {
				drop = append(drop, g.FileName)
			}
		}
		out = append(out, finding{
			severity: sevError,
			title:    fmt.Sprintf("%d jars provide the mod %q", len(group), modID),
			detail:   "only one will load; the rest silently shadow it",
			fix: fmt.Sprintf("keep %s, remove %s",
				ui.Pad(keep.FileName, 34), strings.Join(drop, ", ")),
		})
	}

	// ── corrupt jars ────────────────────────────────────────────────────
	for _, r := range rows {
		if !r.Corrupt {
			continue
		}
		out = append(out, finding{
			severity: sevError,
			title:    fmt.Sprintf("%s is not a readable jar", r.FileName),
			detail:   "the file is corrupt, truncated or not a zip archive; the loader will fail on it",
			fix:      "re-download the mod, or remove the file",
		})
	}

	// ── missing required dependencies ───────────────────────────────────
	// Count the ids of libraries nested inside other mods' jars: Sodium and
	// Mod Menu bundle several Fabric API modules, and those count as present.
	installed := presentIDs(inst, rows)
	versions := presentVersions(inst, rows)
	for _, r := range rows {
		dir := filepath.Join(inst.ModsDirOrDefault(), r.FileName)
		meta, err := modmeta.Read(dir)
		if err != nil || meta == nil || len(meta.DependsOn) == 0 {
			continue
		}
		var missing, wrong, wrongIDs []string
		for dep, spec := range meta.DependsOn {
			ok, have := depSatisfied(dep, spec, installed, versions)
			switch {
			case ok:
			case !installed[strings.ToLower(dep)]:
				missing = append(missing, dep+rangeSuffix(spec))
			default:
				wrong = append(wrong, fmt.Sprintf("%s%s (installed: %s)", dep, rangeSuffix(spec), have))
				wrongIDs = append(wrongIDs, dep)
			}
		}
		if len(missing) > 0 {
			sort.Strings(missing)
			out = append(out, finding{
				severity: sevError,
				title:    fmt.Sprintf("%s is missing %s", r.Title, plural(len(missing), "dependency", "dependencies")),
				detail:   strings.Join(missing, ", "),
				fix:      "install with `modharbor add <mod>`",
			})
		}
		if len(wrong) > 0 {
			sort.Strings(wrong)
			sort.Strings(wrongIDs)
			fix := "run `modharbor update`, or install the version it asks for"
			if loaderDepIDs[strings.ToLower(wrongIDs[0])] {
				// No mod update can fix an old loader; the loader installer can,
				// and update can pick a build that accepts the current one.
				fix = "install a newer loader (re-run the Fabric/Quilt/Forge/NeoForge installer), " +
					"or run `modharbor update` to pick a build that works with this one"
			}
			out = append(out, finding{
				severity: sevError,
				title:    fmt.Sprintf("%s needs a different version of %s", r.Title, strings.Join(wrongIDs, ", ")),
				detail:   strings.Join(wrong, ", "),
				fix:      fix,
			})
		}
	}

	// ── version compatibility ───────────────────────────────────────────
	var plan *updatePlan
	if inst.MCVersion != "" && !flagOffline {
		if p, err := planUpdates(ctx, a, inst, rows, outcmdOptions{}); err == nil {
			plan = p
			out = append(out, plan.skipReasons...)
		}
	}

	// ── declared conflicts ──────────────────────────────────────────────
	// Pairs of installed mods where one says it cannot run with the other.
	// Duplicate jars of one mod are reported above, not as a conflict.
	var updates []migrate.Result
	if plan != nil {
		updates = plan.updates
	}
	out = append(out, conflictFindings(compat.FindConflicts(installedSet(ctx, a, inst, rows), nil), updates)...)

	// ── leftovers from another Minecraft version ────────────────────────
	// Uses the version the mod declares for itself, not the file name.
	if inst.MCVersion != "" {
		for _, r := range rows {
			dir := filepath.Join(inst.ModsDirOrDefault(), r.FileName)
			meta, err := modmeta.Read(dir)
			if err != nil || meta == nil {
				continue
			}
			declared := declaredMCVersion(meta)
			if declared == "" || sameMCRelease(declared, inst.MCVersion) {
				continue
			}
			out = append(out, finding{
				severity: sevWarn,
				title:    fmt.Sprintf("%s declares support for MC %s", r.Title, declared),
				detail:   "this instance runs MC " + inst.MCVersion,
				fix:      "run `modharbor update` to fetch a matching build",
			})
		}
	}

	// ── instance-level sanity ───────────────────────────────────────────
	if inst.MCVersion == "" {
		out = append(out, finding{
			severity: sevWarn,
			title:    "could not determine this instance's Minecraft version",
			detail:   "update checks and migration need it to pick compatible builds",
			fix:      "set it explicitly: `modharbor config set defaultInstance <id>`",
		})
	}
	if inst.Type == instance.TypeVanilla && len(rows) > 0 {
		out = append(out, finding{
			severity: sevWarn,
			title:    "no mod loader detected but mods are installed",
			detail:   "Minecraft will ignore every jar in mods/",
			fix:      "check that the version JSON for this instance includes the loader",
		})
	}
	if inst.ModCount == 0 {
		out = append(out, finding{
			severity: sevInfo,
			title:    "no mods installed",
			detail:   "mods/" + " is empty or missing",
		})
	}
	if !flagOffline && len(byModID) == 0 && len(rows) > 0 {
		out = append(out, finding{
			severity: sevWarn,
			title:    "no mod metadata could be read",
			detail:   "without fabric.mod.json or mods.toml, modharbor cannot check compatibility",
		})
	}

	return out, nil
}

// applyFixes moves duplicate jars into the backup directory. Nothing is
// deleted, so a bad heuristic can always be undone by moving files back.
func applyFixes(ctx context.Context, a *app.App, inst *instance.Info) (int, error) {
	// Re-derive duplicates rather than parsing the human-readable fix text.
	rows, err := scanInstance(ctx, a, inst, false)
	if err != nil {
		return 0, err
	}
	modsDir := inst.ModsDirOrDefault()

	byModID := map[string][]ScannedMod{}
	for _, r := range rows {
		if r.ModID != "" {
			byModID[r.ModID] = append(byModID[r.ModID], r)
		}
	}

	moved := 0
	backupDir := filepath.Join(modsDir, ".modharbor-backup", "duplicates")
	for _, group := range byModID {
		if len(group) < 2 {
			continue
		}
		keep := group[0]
		keepTime := modTime(filepath.Join(modsDir, keep.FileName))
		for _, g := range group[1:] {
			if t := modTime(filepath.Join(modsDir, g.FileName)); t.After(keepTime) {
				keep, keepTime = g, t
			}
		}
		if err := os.MkdirAll(backupDir, 0o755); err != nil {
			return moved, err
		}
		for _, g := range group {
			if g.FileName == keep.FileName {
				continue
			}
			from := filepath.Join(modsDir, g.FileName)
			to := filepath.Join(backupDir, g.FileName)
			if err := os.Rename(from, to); err != nil {
				return moved, err
			}
			moved++
		}
	}
	return moved, nil
}

// loaderDepIDs are the ids mods use to depend on a loader.
var loaderDepIDs = map[string]bool{"fabricloader": true, "quilt_loader": true, "forge": true, "neoforge": true}

// declaredMCVersion extracts the Minecraft version a mod declares in its own
// metadata ("depends": {"minecraft": "~26.2"}).
//
// This is authoritative, unlike scraping the file name, which produces noise:
// "armored-elytra-1.15.0.jar" is the mod's own version, not a game version.
// Returns "" when the mod declares nothing usable.
func declaredMCVersion(meta *modmeta.Meta) string {
	if meta == nil {
		return ""
	}
	spec := meta.DependsOn["minecraft"]
	if spec == "" {
		spec = meta.DependsOn["minecraft-core"]
	}
	if spec == "" {
		return ""
	}
	return mcVersionFromRange(spec)
}

// mcVersionFromRange extracts the Minecraft version a mod actually targets
// from a Fabric/Forge style dependency range.
//
// Only ranges that name a specific release are meaningful here:
//
//	"~26.2"      targets the 26.2 line
//	"26.2"       targets exactly 26.2
//	"[26.2,26.3)"  an interval: not a single target, so ignored
//
// Open-ended ranges such as ">=26.1-" are minimums, not targets. Reporting
// them would flag every well-behaved mod that supports "this version or
// newer" as incompatible with the very version it was installed for.
func mcVersionFromRange(spec string) string {
	spec = strings.TrimSpace(spec)
	if spec == "" || spec == "*" {
		return ""
	}

	// An interval or a Forge-style bracket carries no single target.
	if strings.ContainsAny(spec, ",[]()") {
		return ""
	}
	// Leading >= or > is a lower bound only.
	if strings.HasPrefix(spec, ">") {
		return ""
	}

	spec = strings.TrimLeft(spec, "<=!~ \t")
	// Fabric appends a bare "-" to the upper end of a range ("26.1-"), which
	// leaves a trailing hyphen to drop.
	spec = strings.TrimSuffix(spec, "-")

	// Build metadata such as "+26.2" or a snapshot suffix is not the target.
	if i := strings.IndexAny(spec, "+ "); i > 0 {
		spec = spec[:i]
	}

	for _, r := range spec {
		if r != '.' && (r < '0' || r > '9') {
			return ""
		}
	}
	return spec
}

// sameMCRelease compares two Minecraft versions by their leading dotted pair,
// ignoring any patch component.
func sameMCRelease(a, b string) bool {
	return mcRelease(a) == mcRelease(b)
}

func mcRelease(v string) string {
	parts := strings.Split(v, ".")
	if len(parts) >= 2 {
		return parts[0] + "." + parts[1]
	}
	return v
}

// rangeSuffix renders a version range compactly for display.
func rangeSuffix(spec string) string {
	spec = strings.TrimSpace(spec)
	if spec == "" || spec == "*" {
		return ""
	}
	return " " + spec
}

func plural(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

func modTime(path string) (t time.Time) {
	fi, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

func renderDoctor(inst *instance.Info, findings []finding) {
	ui.Heading("modharbor doctor", inst.Label())

	if len(findings) == 0 {
		ui.Blank()
		ui.Success("no problems found")
		ui.Blank()
		return
	}

	sort.SliceStable(findings, func(i, j int) bool {
		return sevRank(findings[i].severity) < sevRank(findings[j].severity)
	})

	errors, warns := 0, 0
	for _, f := range findings {
		var icon string
		switch f.severity {
		case sevError:
			icon = ui.Paint(ui.Palette.Err, ui.SymFail)
			errors++
		case sevWarn:
			icon = ui.Paint(ui.Palette.Warn, ui.SymWarn)
			warns++
		default:
			icon = ui.Paint(ui.Palette.Info, ui.SymInfo)
		}
		ui.Blank()
		ui.Printf("  %s  %s\n", icon, ui.Bold(f.title))
		if f.detail != "" {
			ui.Printf("      %s\n", ui.Muted(f.detail))
		}
		if f.fix != "" {
			ui.Printf("      %s %s\n", ui.InfoC("fix:"), ui.Muted(f.fix))
		}
	}
	ui.Blank()

	switch {
	case errors > 0:
		ui.Failure("%d error(s), %d warning(s)", errors, warns)
	case warns > 0:
		ui.Warn("%d warning(s), no errors", warns)
	default:
		ui.Success("no problems found")
	}
	ui.Blank()
}

func sevRank(s string) int {
	switch s {
	case sevError:
		return 0
	case sevWarn:
		return 1
	default:
		return 2
	}
}

var (
	_ = os.Remove
	_ = filepath.Join
	_ = modmeta.NormalizeName
	_ = resolver.MethodHash
	_ = fmt.Sprint
	_ = strings.Join
)
