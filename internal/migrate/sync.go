package migrate

import (
	"os"
	"runtime"
)

// syncDir fsyncs the directory so a rename into it is durable: without this
// a crash right after os.Rename can leave the entry missing even though the
// file contents were synced. It mirrors internal/mrpack/sync.go, which covers
// the mrpack install path; this one covers the migrate jar-install path.
func syncDir(dir string) error {
	// Windows cannot fsync a directory handle (FlushFileBuffers on it returns
	// "Access is denied"), and NTFS makes the rename durable without it. Before
	// this guard every download and every state save failed on Windows.
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
