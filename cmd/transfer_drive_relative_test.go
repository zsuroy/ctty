package cmd

import (
	"runtime"
	"testing"
)

// TestParseTransferTargetWindowsDriveRelative proves that drive-relative
// Windows paths such as C:foo.txt are treated as local paths, not as an
// scp-style "host:path" token with a single-letter host "C".
func TestParseTransferTargetWindowsDriveRelative(t *testing.T) {
	localPaths := []string{
		"C:foo.txt",
		"c:dir/foo.txt",
		"D:backups",
		"C:.",
		"C:",
		"C:/windows/path",
		`C:\windows\path`,
	}
	for _, token := range localPaths {
		host, remote, ok := parseTransferTargetForOS(token, "windows")
		if ok {
			t.Errorf("parseTransferTargetForOS(%q, windows) treated a Windows drive path as remote host %q, path %q", token, host, remote)
		}
	}

	if runtime.GOOS == "windows" {
		for _, token := range localPaths {
			host, remote, ok := ParseTransferTarget(token)
			if ok {
				t.Errorf("ParseTransferTarget(%q) treated a Windows drive path as remote host %q, path %q", token, host, remote)
			}
		}
	}
}

// TestParseTransferTargetWindowsNonDriveTokens guards the normal scp-style
// forms on Windows: only single ASCII letters are drive designators.
func TestParseTransferTargetWindowsNonDriveTokens(t *testing.T) {
	tests := []struct {
		in         string
		wantHost   string
		wantRemote string
		wantOK     bool
	}{
		{"web1:/tmp/a", "web1", "/tmp/a", true},
		{"user@bastion:dir/file", "user@bastion", "dir/file", true},
		{"1:foo", "1", "foo", true},
		{"web1:", "web1", ".", true},
		{"./local", "", "", false},
		{":/nohost", "", "", false},
	}
	for _, tt := range tests {
		host, remote, ok := parseTransferTargetForOS(tt.in, "windows")
		if ok != tt.wantOK || host != tt.wantHost || remote != tt.wantRemote {
			t.Errorf("parseTransferTargetForOS(%q, windows) = (%q,%q,%v); want (%q,%q,%v)",
				tt.in, host, remote, ok, tt.wantHost, tt.wantRemote, tt.wantOK)
		}
	}
}

// TestParseTransferTargetUnixDriveAndHostPaths verifies that drive-qualified
// paths are local on Unix too (matching TestParseTransferTarget), while a
// drive-relative token without a separator ("c:foo") is only special-cased
// on Windows so non-letter hosts remain usable everywhere.
func TestParseTransferTargetUnixDriveAndHostPaths(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		for _, token := range []string{"C:/windows/path", `C:\windows\path`, "c:/remote", "C:"} {
			host, remote, ok := parseTransferTargetForOS(token, goos)
			if ok || host != "" || remote != "" {
				t.Errorf("parseTransferTargetForOS(%q, %s) = (%q,%q,%v); want local", token, goos, host, remote, ok)
			}
		}
		host, remote, ok := parseTransferTargetForOS("c:foo.txt", goos)
		if !ok || host != "c" || remote != "foo.txt" {
			t.Errorf("parseTransferTargetForOS(%q, %s) = (%q,%q,%v); want (\"c\",\"foo.txt\",true)", "c:foo.txt", goos, host, remote, ok)
		}
		if host, remote, ok := parseTransferTargetForOS("1:foo", goos); !ok || host != "1" || remote != "foo" {
			t.Errorf("parseTransferTargetForOS(%q, %s) = (%q,%q,%v); want (\"1\",\"foo\",true)", "1:foo", goos, host, remote, ok)
		}
	}
}
