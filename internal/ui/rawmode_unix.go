//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package ui

import (
	"os"
	"syscall"
	"unsafe"
)

// makeRaw puts the terminal on in into raw mode for the picker: no echo, no
// line buffering, and ctrl-c delivered as a byte instead of a signal, so the
// picker can always restore the terminal itself. Output post-processing is
// left on. The returned function restores the previous state.
//
// tcgets and tcsets come from secret_linux.go / secret_bsd.go.
func makeRaw(in, _ *os.File) (func(), error) {
	fd := in.Fd()
	var old syscall.Termios
	if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, fd, tcgets,
		uintptr(unsafe.Pointer(&old)), 0, 0, 0); errno != 0 {
		return nil, errno
	}
	raw := old
	raw.Lflag &^= syscall.ECHO | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	raw.Iflag &^= syscall.IXON | syscall.ICRNL | syscall.INLCR | syscall.IGNCR
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0
	if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, fd, tcsets,
		uintptr(unsafe.Pointer(&raw)), 0, 0, 0); errno != 0 {
		return nil, errno
	}
	return func() {
		_, _, _ = syscall.Syscall6(syscall.SYS_IOCTL, fd, tcsets,
			uintptr(unsafe.Pointer(&old)), 0, 0, 0)
	}, nil
}
