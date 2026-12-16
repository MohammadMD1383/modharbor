package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/MohammadMD1383/modharbor/internal/selfupdate"
	"github.com/MohammadMD1383/modharbor/internal/ui"
	"github.com/MohammadMD1383/modharbor/internal/version"
	"github.com/spf13/cobra"
)

// selfUpdateAPI lets tests point self-update at a fake GitHub.
var selfUpdateAPI = selfupdate.DefaultAPI

// executablePath is the binary self-update replaces; tests override it.
var executablePath = func() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}

type selfUpdateResult struct {
	Current         string `json:"current"`
	Latest          string `json:"latest"`
	UpdateAvailable bool   `json:"updateAvailable"`
	Updated         bool   `json:"updated"`
	Path            string `json:"path,omitempty"`
	ManagedBy       string `json:"managedBy,omitempty"`
	UpgradeCommand  string `json:"upgradeCommand,omitempty"`
	Message         string `json:"message,omitempty"`
}

func newSelfUpdateCmd() *cobra.Command {
	var (
		check bool
		want  string
		yes   bool
		force bool
	)
	cmd := &cobra.Command{
		Use:   "self-update",
		Short: "Update modharbor itself to the latest GitHub release",
		Long: strings.TrimSpace(`
Download a modharbor release from GitHub, verify its SHA-256 checksum against
the release's checksums.txt, and replace the running executable atomically.

With --check nothing is downloaded or changed: the command exits 0 when this
build is up to date and 1 when a newer release is available.

Binaries installed by Homebrew, Scoop, pacman/AUR or "go install" are not
overwritten; the package manager's upgrade command is printed instead.
Pass --force to replace such a binary anyway.
`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSelfUpdate(cmd, check, want, yes, force)
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "only report whether a new version exists (exit 0 = up to date, exit 1 = update available)")
	cmd.Flags().StringVar(&want, "version", "", "install a specific release instead of the latest (e.g. v0.4.0)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	cmd.Flags().BoolVar(&force, "force", false, "replace the binary even if it looks package-managed")
	return cmd
}

var pseudoRe = regexp.MustCompile(`[0-9]{14}-[0-9a-f]{12}`)

// isDevelopmentVersion reports builds that are not a tagged release: `dev`,
// pseudo-versions produced by `go build`, and dirty trees.
func isDevelopmentVersion(v string) bool {
	v = strings.TrimSpace(v)
	return v == "" || v == "dev" || strings.Contains(v, "(devel)") || strings.HasSuffix(v, "+dirty") || pseudoRe.MatchString(v)
}

var semverRe = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)(?:[-+].*)?$`)

func parseSemver(v string) ([3]int, bool) {
	var out [3]int
	m := semverRe.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return out, false
	}
	for i := 0; i < 3; i++ {
		out[i], _ = strconv.Atoi(m[i+1])
	}
	return out, true
}

func compareSemver(a, b [3]int) int {
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

type barProgress struct{ bar *liveBar }

func (p barProgress) Start(name string, size int64) {
	if p.bar != nil {
		p.bar.FileStart(1, 1, name, size)
	}
}
func (p barProgress) Add(n int) {
	if p.bar != nil {
		p.bar.FileBytes(int64(n))
	}
}

func runSelfUpdate(cmd *cobra.Command, check bool, want string, yes, force bool) error {
	exe, err := executablePath()
	if err != nil {
		return fmt.Errorf("cannot locate the running executable: %w", err)
	}
	selfupdate.CleanupOld(exe)

	current := version.Version
	curV, versioned := parseSemver(current)
	if isDevelopmentVersion(current) {
		// `go build` from a checkout records a pseudo-version such as
		// 0.3.1-0.20261216193700-3c22ad7bdec0, which is not a release.
		versioned = false
	}
	if !versioned && want == "" && !check {
		return fail("this is a development build (version %q); pass --version vX.Y.Z to install a specific release", current)
	}

	client := selfupdate.NewClient(selfUpdateAPI, version.UserAgent())
	ctx := cmd.Context()
	var rel *selfupdate.Release
	if want != "" {
		if _, ok := parseSemver(want); !ok {
			return fail("invalid --version %q: expected a release such as v0.4.0", want)
		}
		rel, err = client.ByTag(ctx, selfupdate.NormalizeTag(want))
	} else {
		rel, err = client.Latest(ctx)
	}
	if err != nil {
		return err
	}
	target := selfupdate.NormalizeTag(rel.TagName)
	tgtV, ok := parseSemver(target)
	if !ok {
		return fail("release tag %q is not a version", rel.TagName)
	}

	res := selfUpdateResult{Current: current, Latest: target, Path: exe}
	switch {
	case !versioned:
		res.UpdateAvailable = true
	case want != "":
		res.UpdateAvailable = compareSemver(curV, tgtV) != 0
	default:
		res.UpdateAvailable = compareSemver(tgtV, curV) > 0
	}

	if check {
		if res.UpdateAvailable {
			res.Message = fmt.Sprintf("modharbor %s is available (current %s)", target, current)
		} else {
			res.Message = fmt.Sprintf("modharbor %s is up to date", current)
		}
		if flagJSON {
			if err := printJSON(res); err != nil {
				return err
			}
		} else {
			ui.Line("  " + res.Message)
		}
		if res.UpdateAvailable {
			return &silentError{Code: 1}
		}
		return nil
	}

	if !res.UpdateAvailable {
		res.Message = fmt.Sprintf("modharbor %s is already installed", current)
		if want != "" && compareSemver(curV, tgtV) == 0 {
			res.Message = fmt.Sprintf("modharbor %s is already installed", target)
		}
		return reportSelfUpdate(res)
	}
	if !versioned && want == "" {
		return fail("this is a development build (version %q); pass --version vX.Y.Z to install a specific release", current)
	}

	if pm := selfupdate.DetectPackageManager(exe, runtime.GOOS, os.Getenv, nil); pm != nil && !force {
		res.ManagedBy = pm.Name
		res.UpgradeCommand = pm.Command
		res.Message = fmt.Sprintf("this modharbor was installed with %s (%s); update it with: %s (or pass --force to replace it anyway)", pm.Name, exe, pm.Command)
		if flagJSON {
			_ = printJSON(res)
		} else {
			ui.Warn("%s", res.Message)
		}
		return &silentError{Code: 1}
	}

	if !yes {
		if flagJSON || !ui.IsInteractive() {
			return fail("refusing to update from %s to %s without confirmation; pass --yes", current, target)
		}
		if !ui.NewPrompter(false).Confirm(fmt.Sprintf("Update modharbor from %s to %s?", current, target), true) {
			res.Message = "update cancelled"
			ui.Line("  " + res.Message)
			return nil
		}
	}

	archive, sums, err := selfupdate.SelectAsset(rel, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	sumsData, err := client.Download(ctx, sums, nil)
	if err != nil {
		return err
	}
	bar := newLiveBar("downloading")
	data, err := client.Download(ctx, archive, barProgress{bar})
	if bar != nil {
		bar.Stop()
	}
	if err != nil {
		return err
	}
	if err := selfupdate.VerifyChecksum(sumsData, archive.Name, data); err != nil {
		return err
	}
	bin, err := selfupdate.ExtractBinary(archive.Name, data, runtime.GOOS)
	if err != nil {
		return err
	}
	if err := selfupdate.Replace(exe, bin, runtime.GOOS); err != nil {
		var pe *selfupdate.PermissionError
		if errors.As(err, &pe) {
			return pe
		}
		return fmt.Errorf("replacing %s: %w", exe, err)
	}
	res.Updated = true
	res.Message = fmt.Sprintf("updated modharbor from %s to %s", current, strings.TrimPrefix(target, "v"))
	return reportSelfUpdate(res)
}

func reportSelfUpdate(res selfUpdateResult) error {
	if flagJSON {
		return printJSON(res)
	}
	ui.Success("%s", res.Message)
	return nil
}
