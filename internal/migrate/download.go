package migrate

import (
	"github.com/MohammadMD1383/modharbor/internal/jarcache"
	"github.com/MohammadMD1383/modharbor/internal/version"

	"context"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// httpClient is used for all downloads. Modrinth's CDN is happy with a
// keep-alive connection pool, which matters when pulling dozens of jars.
var httpClient = &http.Client{
	Timeout: 10 * time.Minute,
	Transport: &http.Transport{
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     90 * time.Second,
		DisableCompression:  false,
	},
}

// downloadObserver watches one download: start is called once the response
// has arrived, with its Content-Length (0 or -1 when unknown), and add is
// called with the size of every chunk read.
type downloadObserver struct {
	start func(size int64)
	add   func(n int64)
}

type downloadObserverKey struct{}

// withDownloadObserver attaches obs to ctx for downloadTo.
func withDownloadObserver(ctx context.Context, obs *downloadObserver) context.Context {
	if obs == nil {
		return ctx
	}
	return context.WithValue(ctx, downloadObserverKey{}, obs)
}

// downloadTo fetches url into destPath, streaming to a temporary file and
// renaming only after the digest checks out. A partially written jar is never
// left behind where the loader could try to load it.
//
// A jar the content-addressed cache already holds is linked into place
// instead, and a fresh download is added to the cache afterwards.
func downloadTo(ctx context.Context, url, destPath, expectSHA512, _ string) error {
	_, err := jarcache.Fetch(ctx, expectSHA512, destPath, func() error {
		return downloadOnce(ctx, url, destPath, expectSHA512)
	})
	return err
}

// downloadOnce performs the network transfer for downloadTo.
func downloadOnce(ctx context.Context, url, destPath, expectSHA512 string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", version.UserAgent())

	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("downloading %s: %w", filepath.Base(destPath), err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return fmt.Errorf("downloading %s: %s", filepath.Base(destPath), resp.Status)
	}

	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(destPath), ".modharbor-dl-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	h512 := sha512.New()
	var dst io.Writer = tmp
	if obs, _ := ctx.Value(downloadObserverKey{}).(*downloadObserver); obs != nil {
		if obs.start != nil {
			size := resp.ContentLength
			if size < 0 {
				size = 0
			}
			obs.start(size)
		}
		if obs.add != nil {
			dst = &observingWriter{w: tmp, add: obs.add}
		}
	}
	multi := io.MultiWriter(dst, h512)
	if _, err := io.Copy(multi, resp.Body); err != nil {
		tmp.Close()
		return fmt.Errorf("downloading %s: %w", filepath.Base(destPath), err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	if expected := normalise(expectSHA512); expected != "" {
		got := hex.EncodeToString(h512.Sum(nil))
		if !strings.EqualFold(got, expected) {
			return fmt.Errorf("checksum mismatch for %s: expected sha512 %s, got %s",
				filepath.Base(destPath), expected, got)
		}
	}

	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		return err
	}
	return syncDir(filepath.Dir(destPath))
}

// copyFile copies src to dst atomically via a temp file.
func copyFile(src, dst string) error {
	if src == dst {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".modharbor-cp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	return syncDir(filepath.Dir(dst))
}

// backupDirName is the subdirectory replaced files are moved into.
const backupDirName = ".modharbor-backup"

// backupReplacements copies every jar about to be replaced or re-fetched into a
// timestamped snapshot under mods/.modharbor-backup/.
//
// The jars are copied, not moved: the originals stay in mods/ until their
// replacement has downloaded and verified, so a failed or interrupted download
// never leaves the mod missing. Same-name replacements and re-fetches are
// backed up too; before, those were overwritten with no copy kept.
func backupReplacements(modsDir string, results []Result) error {
	seen := map[string]bool{}
	var toBackup []string
	for _, r := range results {
		var name string
		switch r.Action {
		case ActionReplace:
			name = r.SourceFile
		case ActionReinstall:
			name = r.TargetFile
		default:
			continue
		}
		if name == "" || seen[name] {
			continue
		}
		if _, err := os.Stat(filepath.Join(modsDir, name)); err != nil {
			continue
		}
		seen[name] = true
		toBackup = append(toBackup, name)
	}
	if len(toBackup) == 0 {
		return nil
	}

	dir := filepath.Join(modsDir, backupDirName, time.Now().UTC().Format("20060102T150405Z"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, name := range toBackup {
		if err := copyFile(filepath.Join(modsDir, name), filepath.Join(dir, name)); err != nil {
			return fmt.Errorf("backing up %s: %w", name, err)
		}
	}
	return nil
}

func normalise(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.TrimPrefix(h, "sha512:")
	h = strings.TrimPrefix(h, "sha1:")
	return h
}

// observingWriter counts the bytes written through it.
type observingWriter struct {
	w   io.Writer
	add func(int64)
}

func (o *observingWriter) Write(b []byte) (int, error) {
	n, err := o.w.Write(b)
	if n > 0 {
		o.add(int64(n))
	}
	return n, err
}
