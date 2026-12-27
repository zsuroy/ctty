package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/credential"
)

// buildCredentialArchive builds a backup archive the way CreateBackup does
// when IncludeCredentials is on: it carries BOTH a portable plaintext vault
// (vault.json) and the raw, machine-bound credentials file (credentials.json)
// copied in verbatim from standardConfigFiles.
func buildCredentialArchive(t *testing.T, rawVault, portableVault string) string {
	t.Helper()
	return buildArchiveWithEntries(t, map[string]string{
		"config.json":      `{"lang":"en"}`,
		"credentials.json": rawVault,
		"vault.json":       portableVault,
		"manifest.json":    `{"version":"1.0"}`,
	})
}

// TestRestorePortableVaultWinsOverRawCredentials guards a silent data-loss
// bug: a backup made with IncludeCredentials contains both a portable
// vault.json (plaintext passwords that ImportAll re-encrypts for THIS
// machine) and the raw credentials.json copied verbatim from the source
// machine (ciphertext bound to that machine's derived key).
//
// RestoreBackup wrote both representations, in randomized map-iteration
// order, to the same path. Whichever landed last won. When the raw
// credentials.json landed after the import, every restored password became
// undecryptable on the new machine — the vault looked populated but no
// password could be read. The restore must be deterministic: when a portable
// vault is present it is authoritative, and the machine-bound raw file must
// never overwrite it.
func TestRestorePortableVaultWinsOverRawCredentials(t *testing.T) {
	// Isolate the active config dir (and the credential singleton that reads
	// it) so the import and the raw-file write target this temp tree.
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("APPDATA", root)
	credential.ResetStoreForTest()
	t.Cleanup(credential.ResetStoreForTest)

	configDir := filepath.Join(root, "ctty")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// Raw ciphertext from a *different* machine. Under the local key it cannot
	// be decrypted, so if it wins we lose the password entirely.
	rawVault := `[
  {
    "host_name": "restored-host",
    "password": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
    "updated_at": "2026-01-01T00:00:00Z"
  }
]`
	portableVault := `{"restored-host":"correct-horse-battery"}`
	archive := buildCredentialArchive(t, rawVault, portableVault)

	// Map iteration order is randomized each time the archive contents are
	// restored, so repeat enough times that a single lucky pass cannot hide
	// the bug. A fixed build restores the portable vault on every run.
	const runs = 20
	for i := 0; i < runs; i++ {
		credential.ResetStoreForTest()
		res, err := RestoreBackup(RestoreOptions{
			BackupFile: archive,
			TargetDir:  configDir,
			Overwrite:  true,
		})
		if err != nil {
			t.Fatalf("run %d: RestoreBackup: %v", i, err)
		}

		// Force a fresh read of whatever is actually on disk: the singleton
		// otherwise keeps the imported password in memory and masks a clobber.
		credential.ResetStoreForTest()
		pw, ok := credential.GetPassword("restored-host")
		if !ok || pw != "correct-horse-battery" {
			t.Fatalf("run %d: restored password = %q (found=%v); raw machine-bound credentials.json clobbered the imported portable vault", i, pw, ok)
		}

		// Non-credential config files must still be restored normally.
		data, err := os.ReadFile(filepath.Join(configDir, "config.json"))
		if err != nil || !strings.Contains(string(data), "en") {
			t.Fatalf("run %d: config.json not restored: %v (%s)", i, err, data)
		}
		if len(res.RestoredFiles) == 0 {
			t.Fatalf("run %d: no files reported restored", i)
		}
	}
}
