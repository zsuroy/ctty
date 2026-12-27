package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/credential"
)

// TestRestoreCorruptVaultIsReported guards a silent credential-loss bug.
//
// A backup's vault.json can be truncated or corrupted (partial download,
// interrupted write, hand-edited archive). RestoreBackup used to swallow the
// json.Unmarshal error entirely: no error, no warning and no "credentials
// (vault)" entry, while the manifest still claimed HasCredentials. The user
// was told the restore succeeded even though every saved password was lost.
// A corrupt vault must be surfaced as a warning so a partial restore is not
// mistaken for a complete one.
func TestRestoreCorruptVaultIsReported(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("APPDATA", root)
	credential.ResetStoreForTest()
	t.Cleanup(credential.ResetStoreForTest)

	configDir := filepath.Join(root, "ctty")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// The portable vault is valid JSON syntactically broken — exactly what a
	// torn/corrupt entry looks like. The manifest still advertises credentials.
	archive := buildArchiveWithEntries(t, map[string]string{
		"config.json":   `{"lang":"en"}`,
		"vault.json":    `{"web1":"correct-horse`, // truncated JSON
		"manifest.json": `{"version":"1.0","has_credentials":true}`,
	})

	res, err := RestoreBackup(RestoreOptions{
		BackupFile: archive,
		TargetDir:  configDir,
		Overwrite:  true,
	})
	if err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}

	// Other config files must still restore.
	if _, err := os.Stat(filepath.Join(configDir, "config.json")); err != nil {
		t.Fatalf("config.json was not restored: %v", err)
	}

	// The corrupt vault must NOT be reported as successfully restored.
	for _, f := range res.RestoredFiles {
		if strings.Contains(strings.ToLower(f), "credential") {
			t.Fatalf("corrupt vault reported as restored: %v", res.RestoredFiles)
		}
	}

	// And the user must be warned that credentials could not be restored.
	joined := strings.ToLower(strings.Join(res.Warnings, " "))
	if !strings.Contains(joined, "vault") || !strings.Contains(joined, "credential") {
		t.Fatalf("expected a warning about the corrupt credentials vault, got: %v", res.Warnings)
	}
}

// TestRestoreDryRunValidatesVault makes sure --dry-run does not promise to
// restore credentials from a vault it cannot parse. The preview must apply the
// same validation as the real restore so it stays honest.
func TestRestoreDryRunValidatesVault(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("APPDATA", root)
	configDir := filepath.Join(root, "ctty")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}

	archive := buildArchiveWithEntries(t, map[string]string{
		"vault.json":    `not json at all`,
		"manifest.json": `{"version":"1.0","has_credentials":true}`,
	})

	res, err := RestoreBackup(RestoreOptions{
		BackupFile: archive,
		TargetDir:  configDir,
		DryRun:     true,
	})
	if err != nil {
		t.Fatalf("RestoreBackup dry-run: %v", err)
	}
	for _, f := range res.RestoredFiles {
		if strings.Contains(strings.ToLower(f), "credential") {
			t.Fatalf("dry-run promised to restore credentials from a corrupt vault: %v", res.RestoredFiles)
		}
	}
	joined := strings.ToLower(strings.Join(res.Warnings, " "))
	if !strings.Contains(joined, "vault") {
		t.Fatalf("expected a warning about the corrupt vault in dry-run, got: %v", res.Warnings)
	}
}
