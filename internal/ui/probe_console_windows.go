//go:build windows

package ui

import (
	"os"

	"golang.org/x/sys/windows"
)

// probeOutputMode turns on processed output and virtual-terminal
// processing so CSI sequences written to CONOUT$ are interpreted, not
// painted as literal glyphs.
func probeOutputMode(mode uint32) uint32 {
	return mode | windows.ENABLE_PROCESSED_OUTPUT | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING
}

// enableProbeOutputVT turns on VT processing on the probe's CONOUT$
// handle. The glyph-width probe runs before Bubble Tea, which is what
// normally ORs ENABLE_VIRTUAL_TERMINAL_PROCESSING into the output mode.
// Without it, Git Bash, Windows VS Code, and JetBrains (all of which
// take the CONIN$/CONOUT$ path when /dev/tty is unavailable) can paint
// the alt-screen and DSR escapes as garbage. Returns a restore function.
// No-op when the handle is not a console (GetConsoleMode fails), in
// which case the other side of the pipe already interprets escapes.
func enableProbeOutputVT(out *os.File) func() {
	if out == nil {
		return func() {}
	}
	handle := windows.Handle(out.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(handle, &mode); err != nil {
		return func() {}
	}
	want := probeOutputMode(mode)
	if want == mode {
		return func() {}
	}
	if err := windows.SetConsoleMode(handle, want); err != nil {
		return func() {}
	}
	return func() { _ = windows.SetConsoleMode(handle, mode) }
}

// flushProbeInput discards pending console input, including a late DSR
// cursor-position report that arrived after a query timed out, so it
// cannot leak into the TUI as typed garbage.
func flushProbeInput(in *os.File) {
	if in == nil {
		return
	}
	_ = windows.FlushConsoleInputBuffer(windows.Handle(in.Fd()))
}
