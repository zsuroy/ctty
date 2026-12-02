//go:build unix && !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package ui

import (
	"os"

	"golang.org/x/sys/unix"
)

// flushProbeInput best-effort drains pending tty input on Unix
// platforms that lack TCFLSH / TIOCFLUSH.
func flushProbeInput(in *os.File) {
	if in == nil {
		return
	}
	fd := int(in.Fd())
	_ = unix.SetNonblock(fd, true)
	var buf [256]byte
	for {
		n, err := unix.Read(fd, buf[:])
		if n <= 0 || err != nil {
			break
		}
	}
	_ = unix.SetNonblock(fd, false)
}
