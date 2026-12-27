package backup

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCreateBackupReplacesOutputAtomically guards against a failed or
// interrupted backup destroying a good backup that already lives at the
// output path -- a common setup for cron jobs that always write to the same
// file name. os.WriteFile opens the destination with O_TRUNC before writing a
// single byte, so the old archive is gone the moment the write starts, and a
// disk-full / killed process leaves a truncated, unreadable file behind.
// Writing through a uniquely named temp file in the same directory and
// renaming it into place publishes the new archive in one step and leaves the
// original file untouched on failure.
//
// A hard link to the original file makes the two strategies distinguishable
// on every platform: truncate-in-place rewrites the shared inode (the link
// sees the new bytes), while a rename swaps in a fresh inode (the link keeps
// the old bytes).
func TestCreateBackupReplacesOutputAtomically(t *testing.T) {
	tmpDir := t.TempDir()
	configDir := filepath.Join(tmpDir, "ctty_config")
	if err := os.MkdirAll(configDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.json"), []byte(`{"lang":"en"}`), 0600); err != nil {
		t.Fatal(err)
	}

	outPath := filepath.Join(tmpDir, "backup.tar.gz")
	oldContent := []byte("a previous, complete backup archive")
	if err := os.WriteFile(outPath, oldContent, 0600); err != nil {
		t.Fatal(err)
	}
	// Link a second name to the same inode. If CreateBackup writes in place,
	// this alias observes the new bytes; if it replaces atomically, the alias
	// still holds the original archive.
	alias := filepath.Join(tmpDir, "previous-backup")
	if err := os.Link(outPath, alias); err != nil {
		t.Skipf("hard links unavailable here: %v", err)
	}

	res, err := CreateBackup(BackupOptions{OutputFile: outPath, ConfigDir: configDir})
	if err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}
	if res.FilePath != outPath || res.SizeBytes <= 0 {
		t.Fatalf("unexpected result: %+v", res)
	}

	aliasBytes, err := os.ReadFile(alias)
	if err != nil {
		t.Fatal(err)
	}
	if string(aliasBytes) != string(oldContent) {
		t.Fatal("backup was written in place over the existing file; a failed or interrupted write would have destroyed the previous backup")
	}

	got, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) == string(oldContent) {
		t.Fatal("output file still holds the previous backup's content")
	}

	// The newly published archive must be a complete, restorable backup.
	restoreDir := filepath.Join(tmpDir, "restored")
	if _, err := RestoreBackup(RestoreOptions{BackupFile: outPath, TargetDir: restoreDir, Overwrite: true}); err != nil {
		t.Fatalf("restore rewritten backup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(restoreDir, "config.json")); err != nil {
		t.Fatalf("restored config missing: %v", err)
	}

	// The staging file must not be left behind after a successful publish.
	leftovers, _ := filepath.Glob(filepath.Join(tmpDir, "backup.tar.gz.tmp*"))
	if len(leftovers) != 0 {
		t.Fatalf("staging files left behind: %v", leftovers)
	}
}
