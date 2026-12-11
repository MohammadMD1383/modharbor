package mrpack

import (
	"fmt"
	"net"
	"net/url"
	"path"
	"strings"
)

// safeRelPath validates an archive or manifest path before anything is written
// for it.
//
// A pack is untrusted input: a path such as "overrides/../../.bashrc", an
// absolute path, a Windows drive ("C:/…") or a backslash-separated escape
// ("mods\..\..\x.jar") would otherwise be joined onto the instance directory
// and written outside it (zip-slip). The returned path is slash-separated,
// cleaned and guaranteed to stay below the directory it is joined to.
func safeRelPath(p string) (string, error) {
	if p == "" {
		return "", fmt.Errorf("empty path")
	}
	if strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("path %q contains a NUL byte", p)
	}
	n := strings.ReplaceAll(p, "\\", "/")
	if strings.HasPrefix(n, "/") {
		return "", fmt.Errorf("path %q is absolute", p)
	}
	if len(n) >= 2 && n[1] == ':' {
		return "", fmt.Errorf("path %q names a drive", p)
	}
	for _, seg := range strings.Split(n, "/") {
		if seg == ".." {
			return "", fmt.Errorf("path %q escapes the instance directory", p)
		}
	}
	clean := path.Clean(n)
	if clean == "." || strings.HasPrefix(clean, "../") || clean == ".." {
		return "", fmt.Errorf("path %q escapes the instance directory", p)
	}
	return clean, nil
}

// allowedDownloadHosts is the download-host allow-list from the .mrpack format
// specification. Launchers refuse other hosts so that a pack cannot make the
// user fetch from an arbitrary server.
var allowedDownloadHosts = map[string]bool{
	"cdn.modrinth.com":          true,
	"github.com":                true,
	"raw.githubusercontent.com": true,
	"gitlab.com":                true,
}

// checkDownloadURL reports whether a manifest download URL may be fetched.
//
// Spec hosts must be reached over https. Loopback hosts are accepted as well:
// they cannot reach anything beyond the user's own machine, and they are what
// local mirrors and the test suite use.
func checkDownloadURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid download URL %q: %w", raw, err)
	}
	host := strings.ToLower(u.Hostname())
	if isLoopback(host) && (u.Scheme == "http" || u.Scheme == "https") {
		return nil
	}
	if u.Scheme != "https" {
		return fmt.Errorf("download URL %q is not https", raw)
	}
	if !allowedDownloadHosts[host] {
		return fmt.Errorf("download host %q is not on the .mrpack allow-list (cdn.modrinth.com, github.com, raw.githubusercontent.com, gitlab.com)", host)
	}
	return nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
