package backup

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestRestoreReplacesExistingFilesAtomically guards against a failed or
// interrupted restore truncating a working config file in place. RestoreBackup
// still wrote restored configs and ssh_config with os.WriteFile (O_TRUNC) even
// though every other config writer in ctty uses config.AtomicWriteFile: a
// disk-full error or killed process mid-restore left the destination truncated
// and unreadable, with only the just-created .bak to recover from.
//
// A hard link to each pre-existing destination distinguishes the two write
// strategies on every platform: truncate-in-place rewrites the shared inode
// (the link sees the restored bytes), while atomic rename swaps in a fresh
// inode (the link keeps the original bytes).
func TestRestoreReplacesExistingFilesAtomically(t *testing.T) {
	tmp := t.TempDir()
	restoreDir := filepath.Join(tmp, "restore")
	if err := os.MkdirAll(restoreDir, 0700); err != nil {
		t.Fatal(err)
	}
	archive := buildArchiveWithEntries(t, map[string]string{
		"config.json": `{"restored":true}`,
		"ssh_config":  "Host restored\n  HostName 10.0.0.2\n",
	})

	oldConfig := []byte(`{"existing":true}`)
	configPath := filepath.Join(restoreDir, "config.json")
	if err := os.WriteFile(configPath, oldConfig, 0600); err != nil {
		t.Fatal(err)
	}
	configAlias := filepath.Join(tmp, "config-alias")
	if err := os.Link(configPath, configAlias); err != nil {
		t.Skipf("hard links unavailable here: %v", err)
	}

	oldSSH := []byte("Host existing\n  HostName 10.0.0.1\n")
	sshPath := filepath.Join(tmp, "ssh_config")
	if err := os.WriteFile(sshPath, oldSSH, 0600); err != nil {
		t.Fatal(err)
	}
	sshAlias := filepath.Join(tmp, "ssh-alias")
	if err := os.Link(sshPath, sshAlias); err != nil {
		t.Skipf("hard links unavailable here: %v", err)
	}

	if _, err := RestoreBackup(RestoreOptions{
		BackupFile: archive,
		TargetDir:  restoreDir,
		TargetSSH:  sshPath,
		RestoreSSH: true,
		Overwrite:  true,
	}); err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}

	// Both destinations must now hold the restored content.
	for _, tc := range []struct{ path, want string }{
		{configPath, `{"restored":true}`},
		{sshPath, "Host restored\n  HostName 10.0.0.2\n"},
	} {
		got, err := os.ReadFile(tc.path)
		if err != nil {
			t.Fatalf("read %s: %v", tc.path, err)
		}
		if string(got) != tc.want {
			t.Errorf("%s = %q, want restored content %q", tc.path, got, tc.want)
		}
	}

	// Neither pre-existing inode may have been modified in place.
	for _, tc := range []struct {
		alias string
		want  []byte
	}{
		{configAlias, oldConfig},
		{sshAlias, oldSSH},
	} {
		got, err := os.ReadFile(tc.alias)
		if err != nil {
			t.Fatalf("read %s: %v", tc.alias, err)
		}
		if !bytes.Equal(got, tc.want) {
			t.Errorf("%s inode was rewritten in place: got %q, want original %q", tc.alias, got, tc.want)
		}
	}

	// The .bak copies must preserve the previous content so rollback works.
	for _, tc := range []struct {
		bak  string
		want []byte
	}{
		{configPath + ".bak", oldConfig},
		{sshPath + ".bak", oldSSH},
	} {
		got, err := os.ReadFile(tc.bak)
		if err != nil {
			t.Fatalf("read %s: %v", tc.bak, err)
		}
		if !bytes.Equal(got, tc.want) {
			t.Errorf("%s = %q, want %q", tc.bak, got, tc.want)
		}
	}

	// No staging files may be left behind after a successful publish.
	for _, dir := range []string{restoreDir, filepath.Dir(sshPath)} {
		leftovers, _ := filepath.Glob(filepath.Join(dir, "*.tmp*"))
		if len(leftovers) != 0 {
			t.Errorf("staging files left behind in %s: %v", dir, leftovers)
		}
	}
}

// TestBackupBeforeOverwriteReplacesPreviousBakAtomically ensures a repeated
// restore cannot destroy the earlier .bak by truncating it in place.
func TestBackupBeforeOverwriteReplacesPreviousBakAtomically(t *testing.T) {
	tmp := t.TempDir()
	target := filepath.Join(tmp, "config.json")
	oldContent := []byte(`{"before":true}`)
	if err := os.WriteFile(target, oldContent, 0600); err != nil {
		t.Fatal(err)
	}

	bak := target + ".bak"
	previousBak := []byte(`{"older":true}`)
	if err := os.WriteFile(bak, previousBak, 0600); err != nil {
		t.Fatal(err)
	}
	bakAlias := filepath.Join(tmp, "previous-bak")
	if err := os.Link(bak, bakAlias); err != nil {
		t.Skipf("hard links unavailable here: %v", err)
	}

	if err := backupBeforeOverwrite(target); err != nil {
		t.Fatalf("backupBeforeOverwrite: %v", err)
	}

	got, err := os.ReadFile(bak)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, oldContent) {
		t.Errorf("%s = %q, want %q", bak, got, oldContent)
	}
	aliasBytes, err := os.ReadFile(bakAlias)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(aliasBytes, previousBak) {
		t.Errorf("previous .bak inode was rewritten in place: got %q, want %q", aliasBytes, previousBak)
	}
}
