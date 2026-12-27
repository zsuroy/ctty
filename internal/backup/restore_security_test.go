package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// buildArchiveWithEntries creates a gzip-compressed tar archive containing the
// given name -> content entries. It is used to simulate a malicious backup
// archive without going through CreateBackup (which only emits safe names).
func buildArchiveWithEntries(t *testing.T, entries map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range entries {
		if err := tw.WriteHeader(&tar.Header{
			Name:     name,
			Mode:     0600,
			Size:     int64(len(content)),
			Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "malicious.tar.gz")
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestRestoreRejectsPathTraversal guards against a tar-slip: a backup archive
// whose entry name contains "../" must never write a file outside the restore
// directory. Only safe, flat file names are expected in a ctty backup.
func TestRestoreRejectsPathTraversal(t *testing.T) {
	tmp := t.TempDir()
	restoreDir := filepath.Join(tmp, "restore")
	if err := os.MkdirAll(restoreDir, 0700); err != nil {
		t.Fatal(err)
	}

	// A relative traversal plus an absolute path are both unsafe.
	archive := buildArchiveWithEntries(t, map[string]string{
		"config.json": `{"ok":true}`,
		"../escaped":  "pwned",
	})

	res, err := RestoreBackup(RestoreOptions{
		BackupFile: archive,
		TargetDir:  restoreDir,
		Overwrite:  true,
	})
	if err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}

	// The traversal entry must not have been written one level above the
	// restore directory.
	escaped := filepath.Join(tmp, "escaped")
	if _, err := os.Stat(escaped); err == nil {
		t.Fatalf("unsafe archive entry escaped the restore directory: %s", escaped)
	}

	// The legitimate entry must still be restored, and the skipped entry
	// surfaced as a warning.
	if _, err := os.Stat(filepath.Join(restoreDir, "config.json")); err != nil {
		t.Fatalf("safe entry was not restored: %v", err)
	}
	if len(res.Warnings) == 0 {
		t.Fatal("expected a warning for the skipped unsafe entry")
	}
	joined := strings.Join(res.Warnings, " ")
	if !strings.Contains(joined, "escaped") {
		t.Fatalf("warning does not mention the unsafe entry: %s", joined)
	}
}

// TestSafeBackupEntryName enumerates the unsafe names a malicious archive may
// use. Backups only ever contain flat file names, so anything involving a path
// separator, a traversal segment, an absolute path or a volume is rejected.
func TestSafeBackupEntryName(t *testing.T) {
	unsafe := []string{
		"",
		".",
		"..",
		"../escaped",
		"sub/dir/file",
		`sub\dir\file`,
		"/etc/passwd",
		`C:\Windows\evil`,
		"C:evil",
	}
	for _, name := range unsafe {
		if safeBackupEntryName(name) {
			t.Errorf("safeBackupEntryName(%q) = true, want false", name)
		}
	}
	safe := []string{
		"config.json",
		"ctty_history.json",
		"credentials.json",
		"vault.json",
		"ssh_config",
		"manifest.json",
	}
	for _, name := range safe {
		if !safeBackupEntryName(name) {
			t.Errorf("safeBackupEntryName(%q) = false, want true", name)
		}
	}
}
