package transferpath

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestUnsafeWindowsNameReservedDevices(t *testing.T) {
	bad := []string{
		"CON", "con", "Prn", "AUX", "nul",
		"COM1", "com9", "LPT1", "lpt3",
		"CON.txt", "nul.log", "com1.ini", "aux.tar.gz",
	}
	for _, name := range bad {
		if !UnsafeWindowsName(name) {
			t.Errorf("UnsafeWindowsName(%q) = false, want true (reserved device)", name)
		}
	}
}

func TestUnsafeWindowsNameRewritesAndStreams(t *testing.T) {
	bad := []string{
		"report.", "report ", "report . ", // trailing dots / spaces are trimmed by Win32
		"report.txt:stream", "C:evil", "a:b", // ':' introduces an alternate data stream / drive
		"a<b", "a>b", `a"b`, "a|b", "a?b", "a*b", // other Win32-forbidden characters
		"bad\nname", "bad\x00name", // control characters
	}
	for _, name := range bad {
		if !UnsafeWindowsName(name) {
			t.Errorf("UnsafeWindowsName(%q) = false, want true", name)
		}
	}
}

func TestUnsafeWindowsNameAllowsOrdinaryNames(t *testing.T) {
	good := []string{
		"report.txt", "sub dir", "a.b-c_d.data", "..hidden",
		"CONSOLE", "com10", "LPTX", "a[1]", "a+b", "café.txt", "中文.txt",
	}
	for _, name := range good {
		if UnsafeWindowsName(name) {
			t.Errorf("UnsafeWindowsName(%q) = true, want false", name)
		}
	}
}

// TestSafeJoinWindowsNames exercises the public API end to end. On Windows the
// unsafe names must be rejected with an error; the guard is a no-op elsewhere
// (these names are perfectly legal on Unix), so skip on non-Windows hosts.
func TestSafeJoinWindowsNames(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-only file-name rules")
	}
	base := filepath.Join(t.TempDir(), "download")
	bad := []string{
		"CON", "nul.txt", "COM1", "report.", "report ",
		"report.txt:stream", "a<b", "bad\nname",
	}
	for _, name := range bad {
		if _, err := SafeJoin(base, name); err == nil {
			t.Errorf("SafeJoin(%q) should have been rejected on Windows", name)
		}
	}

	// Ordinary names must still work on Windows.
	for _, name := range []string{"report.txt", "sub dir", "CONSOLE", "com10", "café.txt"} {
		got, err := SafeJoin(base, name)
		if err != nil {
			t.Errorf("SafeJoin(%q) unexpected error: %v", name, err)
			continue
		}
		if want := filepath.Join(base, name); got != want {
			t.Errorf("SafeJoin(%q) = %q, want %q", name, got, want)
		}
	}
}
