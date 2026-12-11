package mrpack

import (
	"os"
	"runtime"
)

// syncDir fsyncs the directory so a rename into it is durable: without this
// a crash right after os.Rename can leave the entry missing even though the
// file contents were synced. Errors opening or syncing the directory are
// returned; a missing directory is not an error the caller can usefully
// distinguish here, so it propagates like any other failure.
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
