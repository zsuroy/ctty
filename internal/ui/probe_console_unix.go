//go:build unix

package ui

import "os"

// enableProbeOutputVT is a no-op off Windows: the terminal emulator
// already interprets CSI sequences on /dev/tty.
func enableProbeOutputVT(*os.File) func() { return func() {} }
