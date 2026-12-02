//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package ui

import (
	"os"

	"golang.org/x/sys/unix"
)

// flushProbeInput discards pending tty input, including a late DSR
// cursor-position report that arrived after a query timed out, so it
// cannot leak into the TUI as typed garbage.
func flushProbeInput(in *os.File) {
	if in == nil {
		return
	}
	// TIOCFLUSH takes a pointer to an int: TCIFLUSH flushes the input
	// queue only (same idea as Linux tcflush(fd, TCIFLUSH)).
	_ = unix.IoctlSetPointerInt(int(in.Fd()), unix.TIOCFLUSH, unix.TCIFLUSH)
}
