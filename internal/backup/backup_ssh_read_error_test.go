package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCreateBackupReportsSSHConfigReadError guards against a partial backup
// looking complete. CreateBackup reports an unreadable standard config file as
// a warning, but the SSH config branch used to discard the error with
// "if err == nil && len(sshContent) > 0": an explicit --include-ssh that could
// not read the file produced a successful backup with no ssh_config entry and
// no warning at all, and cmd/backup.go had nothing to show the user.
func TestCreateBackupReportsSSHConfigReadError(t *testing.T) {
	dir := isolateExportConfigDir(t)
	cfgDir := filepath.Join(dir, "ctty")
	if err := os.MkdirAll(cfgDir, 0700); err != nil {
		t.Fatalf("create config dir: %v", err)
	}

	// Reading a directory is a deterministic read failure on every platform
	// (unlike chmod-based permission tricks on Windows).
	sshPath := filepath.Join(dir, "ssh_config_is_a_directory")
	if err := os.Mkdir(sshPath, 0700); err != nil {
		t.Fatalf("create ssh config directory: %v", err)
	}

	out := filepath.Join(dir, "backup.tar.gz")
	res, err := CreateBackup(BackupOptions{
		ConfigDir:     cfgDir,
		OutputFile:    out,
		IncludeSSH:    true,
		SSHConfigFile: sshPath,
	})
	if err != nil {
		t.Fatalf("CreateBackup returned an error for a skipped SSH config: %v", err)
	}
	if len(res.Warnings) == 0 {
		t.Fatal("CreateBackup did not warn about an unreadable SSH config; the backup looks complete but has no ssh_config")
	}
	found := false
	for _, w := range res.Warnings {
		if strings.Contains(w, sshPath) {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings do not identify the failed SSH config %q: %v", sshPath, res.Warnings)
	}
	for _, name := range res.FilesBacked {
		if name == "ssh_config" {
			t.Fatal("backup claims ssh_config was backed up even though the read failed")
		}
	}
}

// TestCreateBackupSSHConfigSuccessHasNoWarning keeps the normal path clean:
// a readable SSH config is still packed and produces no warning.
func TestCreateBackupSSHConfigSuccessHasNoWarning(t *testing.T) {
	dir := isolateExportConfigDir(t)
	cfgDir := filepath.Join(dir, "ctty")
	if err := os.MkdirAll(cfgDir, 0700); err != nil {
		t.Fatalf("create config dir: %v", err)
	}

	sshPath := filepath.Join(dir, "ssh_config")
	if err := os.WriteFile(sshPath, []byte("Host web\n    HostName 10.0.0.1\n"), 0600); err != nil {
		t.Fatalf("write ssh config: %v", err)
	}

	res, err := CreateBackup(BackupOptions{
		ConfigDir:     cfgDir,
		OutputFile:    filepath.Join(dir, "backup.tar.gz"),
		IncludeSSH:    true,
		SSHConfigFile: sshPath,
	})
	if err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("unexpected warnings on a healthy backup: %v", res.Warnings)
	}
	found := false
	for _, name := range res.FilesBacked {
		if name == "ssh_config" {
			found = true
		}
	}
	if !found {
		t.Fatalf("readable SSH config was not included in the backup: %v", res.FilesBacked)
	}
}
