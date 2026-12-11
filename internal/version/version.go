// Package version holds build-time metadata for modharbor.
//
// Values are overridden at link time by the release workflow, e.g.:
//
//	go build -ldflags "-X github.com/MohammadMD1383/modharbor/internal/version.Version=1.2.3"
package version

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

var (
	// Version is the semantic version of the build.
	// "dev" is replaced from the module build info when the binary was
	// installed with `go install ...@vX.Y.Z`.
	Version = "dev"
	// Commit is the git revision the binary was built from.
	Commit = "unknown"
	// Date is the RFC3339 build timestamp.
	Date = "unknown"
)

func init() { fromBuildInfo(debug.ReadBuildInfo) }

// fromBuildInfo fills Version and Commit from the module build info when the
// linker did not set them (go install / go build without ldflags).
func fromBuildInfo(read func() (*debug.BuildInfo, bool)) {
	info, ok := read()
	if !ok || info == nil {
		return
	}
	if Version == "dev" {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			Version = strings.TrimPrefix(v, "v")
		}
	}
	if Commit == "unknown" {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" && s.Value != "" {
				Commit = s.Value
			}
		}
	}
}

// UserAgent is the User-Agent modharbor sends to every API and download host.
func UserAgent() string {
	return "modharbor/" + Version + " (+https://github.com/MohammadMD1383/modharbor)"
}

// GoVersion reports the Go runtime used for this build.
func GoVersion() string { return runtime.Version() }

// String renders the full build banner.
func String() string {
	s := Version
	if Commit != "" && Commit != "unknown" {
		s += fmt.Sprintf(" (%s)", shortCommit(Commit))
	}
	return s
}

// Banner renders the multi-line banner printed by `modharbor version`.
func Banner() string {
	out := fmt.Sprintf("modharbor %s\n", String())
	if Date != "unknown" {
		out += fmt.Sprintf("  built:    %s\n", Date)
	}
	out += fmt.Sprintf("  runtime:  %s %s/%s\n", GoVersion(), runtime.GOOS, runtime.GOARCH)
	return out
}

func shortCommit(c string) string {
	if len(c) > 7 {
		return c[:7]
	}
	return c
}
