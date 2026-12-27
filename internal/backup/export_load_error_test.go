package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestExportDataReportsSSHConfigError guards against ExportData silently
// swallowing an unreadable SSH config. A scanner-level error (an over-long
// line) makes ParseSSHConfigFile fail; an export backed by such a config used
// to "succeed" with zero hosts, producing a backup that looked complete but
// had dropped every host. Callers (cmd/export.go) rely on the returned error
// to abort instead of writing a misleading empty bundle.
func TestExportDataReportsSSHConfigError(t *testing.T) {
	dir := isolateExportConfigDir(t)

	// bufio.Scanner rejects tokens longer than 64 KiB via ErrTooLong, which
	// ParseSSHConfigFile surfaces as scanner.Err(). This is deterministic on
	// every platform, unlike Unix chmod-based permission tricks.
	sshCfg := filepath.Join(dir, "ssh_config_oversized")
	overlong := "Host " + strings.Repeat("a", 128*1024) + "\n"
	if err := os.WriteFile(sshCfg, []byte(overlong), 0600); err != nil {
		t.Fatalf("write oversized ssh config: %v", err)
	}

	_, err := ExportData(ExportOptions{Format: "json", SSHConfigFile: sshCfg})
	if err == nil {
		t.Fatal("ExportData with an unreadable SSH config returned no error; it silently produced an empty backup")
	}
}

// TestExportDataReportsSiteConfigError guards the same contract for the
// per-protocol stores. Each Load() treats a missing file as empty, so any
// error it returns is a genuine parse/read failure (a corrupt config). The
// JSON export used to discard those errors with `_`, silently omitting every
// site of that protocol from the backup.
func TestExportDataReportsSiteConfigError(t *testing.T) {
	dir := isolateExportConfigDir(t)

	sshCfg := filepath.Join(dir, "ssh_config")
	if err := os.WriteFile(sshCfg, []byte(""), 0600); err != nil {
		t.Fatalf("write empty ssh config: %v", err)
	}

	// Plant a corrupt ftp.json in the isolated config dir (<dir>/ctty/).
	cfgDir := filepath.Join(dir, "ctty")
	if err := os.MkdirAll(cfgDir, 0700); err != nil {
		t.Fatalf("create config dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "ftp.json"), []byte("{not valid json"), 0600); err != nil {
		t.Fatalf("write corrupt ftp config: %v", err)
	}

	_, err := ExportData(ExportOptions{Format: "json", SSHConfigFile: sshCfg})
	if err == nil {
		t.Fatal("ExportData with a corrupt site config returned no error; it silently produced a backup missing those sites")
	}
}
