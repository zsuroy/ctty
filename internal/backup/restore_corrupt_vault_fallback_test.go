package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/credential"
)

// TestRestoreCorruptVaultFallsBackToRawCredentials guards a credential-loss
// bug affecting legacy backups (created before credentials.json was dropped
// from new archives). Such backups carry BOTH a portable plaintext vault.json
// and the raw machine-bound credentials.json.
//
// When vault.json is damaged (truncated download, interrupted write), the
// restore must still warn about the corrupt vault — but it must NOT also skip
// the raw credentials.json, which remains decryptable on the machine that
// produced the backup. The portable vault is authoritative only when it can
// actually be parsed; otherwise it must fall back to the legacy raw file.
func TestRestoreCorruptVaultFallsBackToRawCredentials(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("APPDATA", root)
	t.Setenv("HOME", root)
	credential.ResetStoreForTest()
	t.Cleanup(credential.ResetStoreForTest)

	configDir := filepath.Join(root, "ctty")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// Seed a valid raw vault encrypted with THIS machine's derived key, just
	// like legacy ctty backups did.
	if err := credential.SetPassword("legacy-host", "legacy-pass"); err != nil {
		t.Fatalf("seed raw credentials: %v", err)
	}
	rawVault, err := os.ReadFile(filepath.Join(configDir, "credentials.json"))
	if err != nil {
		t.Fatalf("read seeded credentials.json: %v", err)
	}
	// Remove the live vault so only the archive can restore it.
	if err := os.Remove(filepath.Join(configDir, "credentials.json")); err != nil {
		t.Fatal(err)
	}
	credential.ResetStoreForTest()

	archive := buildArchiveWithEntries(t, map[string]string{
		"config.json":      `{"lang":"en"}`,
		"credentials.json": string(rawVault),
		"vault.json":       `{"legacy-host":"correct-horse`, // truncated JSON
		"manifest.json":    `{"version":"1.0","has_credentials":true}`,
	})

	var res *RestoreResult
	// Map iteration order decides which of the two credential entries is
	// handled first; repeat so a lucky pass cannot hide an order-dependent
	// regression.
	for i := 0; i < 10; i++ {
		credential.ResetStoreForTest()
		res, err = RestoreBackup(RestoreOptions{
			BackupFile: archive,
			TargetDir:  configDir,
			Overwrite:  true,
		})
		if err != nil {
			t.Fatalf("run %d: RestoreBackup: %v", i, err)
		}
		credential.ResetStoreForTest()
		pw, ok := credential.GetPassword("legacy-host")
		if !ok || pw != "legacy-pass" {
			t.Fatalf("run %d: restored password = %q (found=%v); corrupt portable vault blocked the legacy raw credentials.json fallback", i, pw, ok)
		}
		// Remove the restored file so the next run starts clean.
		if err := os.Remove(filepath.Join(configDir, "credentials.json")); err != nil {
			t.Fatal(err)
		}
	}

	// The corrupt vault must still be reported, not silently ignored.
	joined := strings.ToLower(strings.Join(res.Warnings, " "))
	if !strings.Contains(joined, "vault") || !strings.Contains(joined, "credential") {
		t.Fatalf("expected a warning about the corrupt credentials vault, got: %v", res.Warnings)
	}
}
