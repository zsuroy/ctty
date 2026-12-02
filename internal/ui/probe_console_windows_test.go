//go:build windows

package ui

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestProbeOutputModeEnablesVT(t *testing.T) {
	// A bare console output mode (no VT) must gain both processed-output
	// and virtual-terminal bits, otherwise alt-screen / DSR escapes are
	// painted literally — the Windows equivalent of the VS Code flash.
	got := probeOutputMode(0)
	if got&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING == 0 {
		t.Fatal("probe output mode must enable ENABLE_VIRTUAL_TERMINAL_PROCESSING")
	}
	if got&windows.ENABLE_PROCESSED_OUTPUT == 0 {
		t.Fatal("probe output mode must enable ENABLE_PROCESSED_OUTPUT")
	}
	// Already-enabled bits must be preserved (e.g. DISABLE_NEWLINE_AUTO_RETURN).
	in := uint32(windows.ENABLE_WRAP_AT_EOL_OUTPUT | windows.DISABLE_NEWLINE_AUTO_RETURN)
	got = probeOutputMode(in)
	if got&in != in {
		t.Fatalf("probeOutputMode dropped existing bits: got %#x want at least %#x", got, in)
	}
}
