package backup

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zsuroy/ctty/internal/credential"
)

type testVaultEntry struct {
	HostName  string    `json:"host_name"`
	Password  string    `json:"password"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TestBackupReportsUndecryptableCredentials guards a silent credential-loss
// bug: ExportAll dropped every entry whose ciphertext could not be decrypted
// with the local key (for example a vault copied from a machine whose user or
// hostname changed). CreateBackup wrote the remaining entries into vault.json
// and reported success, so the only credential representation a backup carries
// silently lost those hosts — usually discovered only after the original
// vault was gone.
func TestBackupReportsUndecryptableCredentials(t *testing.T) {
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
	if err := credential.SetPassword("good-host", "correct-horse-battery"); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}

	// Append an entry whose ciphertext cannot be opened with the local key:
	// valid base64, but not a valid AES-GCM payload.
	vaultPath := filepath.Join(configDir, "credentials.json")
	raw, err := os.ReadFile(vaultPath)
	if err != nil {
		t.Fatal(err)
	}
	var list []testVaultEntry
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatalf("decode vault: %v", err)
	}
	list = append(list, testVaultEntry{
		HostName:  "stale-host",
		Password:  base64.StdEncoding.EncodeToString([]byte("not-a-valid-gcm-ciphertext")),
		UpdatedAt: time.Now(),
	})
	raw, err = json.MarshalIndent(list, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vaultPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	// Reload the singleton so it sees the planted entry.
	credential.ResetStoreForTest()

	archive := filepath.Join(root, "backup.tar.gz")
	res, err := CreateBackup(BackupOptions{
		OutputFile:         archive,
		ConfigDir:          configDir,
		IncludeCredentials: true,
	})
	if err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}

	warned := false
	for _, w := range res.Warnings {
		if strings.Contains(w, "stale-host") {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("CreateBackup silently dropped an undecryptable credential; warnings=%v", res.Warnings)
	}

	// The warning must not hide the healthy entries: they still go into the
	// portable vault, and the undecryptable one must not.
	entries := readArchiveEntries(t, archive)
	var vault map[string]string
	if err := json.Unmarshal([]byte(entries["vault.json"]), &vault); err != nil {
		t.Fatalf("decode vault.json: %v", err)
	}
	if got := vault["good-host"]; got != "correct-horse-battery" {
		t.Fatalf("good credential missing from backup: %v", vault)
	}
	if _, ok := vault["stale-host"]; ok {
		t.Fatal("undecryptable credential was written to the portable vault")
	}
}

// TestBackupHealthyCredentialsProduceNoWarning keeps the new warning scoped to
// genuinely undecryptable entries.
func TestBackupHealthyCredentialsProduceNoWarning(t *testing.T) {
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
	if err := credential.SetPassword("good-host", "correct-horse-battery"); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}

	res, err := CreateBackup(BackupOptions{
		OutputFile:         filepath.Join(root, "backup.tar.gz"),
		ConfigDir:          configDir,
		IncludeCredentials: true,
	})
	if err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("unexpected warnings for a healthy vault: %v", res.Warnings)
	}
}
