package version

import (
	"runtime/debug"
	"strings"
	"testing"
)

// The version banner is the first thing `modharbor version` prints, so the
// formatting rules are pinned here: an unknown commit is omitted rather than
// printed literally, a full hash is shortened, and the build date line only
// appears when the linker actually set it.
func TestStringOmitsUnknownCommit(t *testing.T) {
	origVersion, origCommit := Version, Commit
	t.Cleanup(func() { Version, Commit = origVersion, origCommit })

	Version, Commit = "0.1.0", "unknown"
	if got := String(); got != "0.1.0" {
		t.Errorf("String() = %q, want %q", got, "0.1.0")
	}
}

func TestStringShortensFullCommit(t *testing.T) {
	origVersion, origCommit := Version, Commit
	t.Cleanup(func() { Version, Commit = origVersion, origCommit })

	Version, Commit = "0.1.0", "abcdef1234567890"
	if got, want := String(), "0.1.0 (abcdef1)"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

func TestStringKeepsShortCommitWhole(t *testing.T) {
	origVersion, origCommit := Version, Commit
	t.Cleanup(func() { Version, Commit = origVersion, origCommit })

	Version, Commit = "0.1.0", "abc"
	if got, want := String(), "0.1.0 (abc)"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

func TestBannerOmitsBuiltLineWithoutDate(t *testing.T) {
	origVersion, origCommit, origDate := Version, Commit, Date
	t.Cleanup(func() { Version, Commit, Date = origVersion, origCommit, origDate })

	Version, Commit, Date = "0.1.0", "unknown", "unknown"
	got := Banner()
	if !strings.HasPrefix(got, "modharbor 0.1.0\n") {
		t.Errorf("Banner() = %q, want prefix %q", got, "modharbor 0.1.0\n")
	}
	if strings.Contains(got, "built:") {
		t.Errorf("Banner() = %q, want no built line when Date is unknown", got)
	}
	if !strings.Contains(got, "runtime:") {
		t.Errorf("Banner() = %q, want a runtime line always", got)
	}
}

func TestBannerIncludesDateWhenSet(t *testing.T) {
	origVersion, origCommit, origDate := Version, Commit, Date
	t.Cleanup(func() { Version, Commit, Date = origVersion, origCommit, origDate })

	Version, Commit, Date = "1.2.3", "abcdef1234567890", "2026-10-03T00:00:00Z"
	got := Banner()
	if !strings.Contains(got, "modharbor 1.2.3 (abcdef1)") {
		t.Errorf("Banner() = %q, want version with short commit", got)
	}
	if !strings.Contains(got, "built:    2026-10-03T00:00:00Z") {
		t.Errorf("Banner() = %q, want the build date line", got)
	}
}

func TestGoVersionLooksLikeAToolchain(t *testing.T) {
	if got := GoVersion(); !strings.HasPrefix(got, "go") {
		t.Errorf("GoVersion() = %q, want a string starting with %q", got, "go")
	}
}

func TestFromBuildInfoUsesModuleVersion(t *testing.T) {
	oldV, oldC := Version, Commit
	t.Cleanup(func() { Version, Commit = oldV, oldC })
	Version, Commit = "dev", "unknown"
	fromBuildInfo(func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{
			Main:     debug.Module{Version: "v0.2.0"},
			Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "abcdef1234"}},
		}, true
	})
	if Version != "0.2.0" || Commit != "abcdef1234" {
		t.Errorf("got %q %q", Version, Commit)
	}
	if ua := UserAgent(); !strings.Contains(ua, "modharbor/0.2.0") || !strings.Contains(ua, "github.com/MohammadMD1383/modharbor") {
		t.Errorf("UserAgent() = %q", ua)
	}
}

func TestFromBuildInfoKeepsLdflagsVersion(t *testing.T) {
	oldV := Version
	t.Cleanup(func() { Version = oldV })
	Version = "1.2.3"
	fromBuildInfo(func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, true
	})
	if Version != "1.2.3" {
		t.Errorf("Version = %q, want ldflags value kept", Version)
	}
}
