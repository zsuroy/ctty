//go:build linux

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
	_ = unix.IoctlSetInt(int(in.Fd()), unix.TCFLSH, unix.TCIFLUSH)
}
