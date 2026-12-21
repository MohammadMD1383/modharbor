//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows)

package ui

import (
	"errors"
	"os"
)

// makeRaw is unsupported here; the numbered prompt is used instead.
func makeRaw(_, _ *os.File) (func(), error) {
	return nil, errors.New("raw terminal mode is not supported on this platform")
}
