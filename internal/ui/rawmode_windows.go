//go:build windows

package ui

import (
	"os"
	"syscall"
)

var (
	kernel32           = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleMode = kernel32.NewProc("SetConsoleMode")
)

// Console mode flags (wincon.h).
const (
	enableProcessedInput            = 0x0001
	enableLineInput                 = 0x0002
	enableEchoInput                 = 0x0004
	enableVirtualTerminalInput      = 0x0200
	enableProcessedOutput           = 0x0001
	enableVirtualTerminalProcessing = 0x0004
)

func setConsoleMode(h syscall.Handle, mode uint32) error {
	if r, _, err := procSetConsoleMode.Call(uintptr(h), uintptr(mode)); r == 0 {
		return err
	}
	return nil
}

// makeRaw switches the console to character input with VT key sequences
// (arrows arrive as ESC [ A, as on Unix) and VT output processing for the
// cursor movement the picker redraws with. Consoles older than Windows 10
// reject ENABLE_VIRTUAL_TERMINAL_INPUT, which makes the caller fall back to
// the numbered prompt.
func makeRaw(in, out *os.File) (func(), error) {
	hin, hout := syscall.Handle(in.Fd()), syscall.Handle(out.Fd())
	var inMode, outMode uint32
	if err := syscall.GetConsoleMode(hin, &inMode); err != nil {
		return nil, err
	}
	if err := syscall.GetConsoleMode(hout, &outMode); err != nil {
		return nil, err
	}
	raw := inMode&^(enableProcessedInput|enableLineInput|enableEchoInput) | enableVirtualTerminalInput
	if err := setConsoleMode(hin, raw); err != nil {
		return nil, err
	}
	if err := setConsoleMode(hout, outMode|enableProcessedOutput|enableVirtualTerminalProcessing); err != nil {
		_ = setConsoleMode(hin, inMode)
		return nil, err
	}
	return func() {
		_ = setConsoleMode(hin, inMode)
		_ = setConsoleMode(hout, outMode)
	}, nil
}
