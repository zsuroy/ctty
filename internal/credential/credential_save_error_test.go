package credential

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
)

// isolateSaveErrorConfig points the vault at a temp config dir and resets the
// singleton so these tests never touch a real credential file.
func isolateSaveErrorConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	ResetStoreForTest()
	t.Cleanup(ResetStoreForTest)
	cfgDir, err := config.GetcttyConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfgDir, 0700); err != nil {
		t.Fatal(err)
	}
	return cfgDir
}

// breakVault replaces the config dir with a regular file so the next
// AtomicWriteFile fails deterministically on every platform.
func breakVault(t *testing.T, cfgDir string) {
	t.Helper()
	vaultPath := filepath.Join(cfgDir, "credentials.json")
	if err := os.Remove(vaultPath); err != nil && !os.IsNotExist(err) {
		t.Fatalf("remove vault: %v", err)
	}
	if err := os.RemoveAll(cfgDir); err != nil {
		t.Fatalf("remove cfg dir: %v", err)
	}
	if err := os.WriteFile(cfgDir, []byte("not a directory"), 0600); err != nil {
		t.Fatalf("replace cfg dir with file: %v", err)
	}
}

// A failed vault write must not change in-memory state: otherwise the store
// reports a password as saved for the rest of the process even though it was
// never persisted to disk — a silent loss on the next restart.
func TestSetPasswordFailedSaveKeepsMemoryInSync(t *testing.T) {
	cfgDir := isolateSaveErrorConfig(t)

	if err := SetPassword("host1", "secret1"); err != nil {
		t.Fatalf("setup SetPassword: %v", err)
	}
	if pw, ok := GetPassword("host1"); !ok || pw != "secret1" {
		t.Fatalf("setup: host1 = %q, %v", pw, ok)
	}

	breakVault(t, cfgDir)

	if err := SetPassword("host2", "secret2"); err == nil {
		t.Fatal("expected SetPassword to fail with an unwritable vault")
	}
	if pw, ok := GetPassword("host2"); ok {
		t.Fatalf("in-memory store reports unsaved password as present: host2 = %q", pw)
	}
	if pw, ok := GetPassword("host1"); !ok || pw != "secret1" {
		t.Fatalf("previously saved credential lost from memory after failed write: host1 = %q, %v", pw, ok)
	}
}

// A failed delete must not drop the in-memory credential either, or the host
// appears passwordless in-session while the vault on disk still holds it.
func TestDeletePasswordFailedSaveKeepsMemoryInSync(t *testing.T) {
	cfgDir := isolateSaveErrorConfig(t)

	if err := SetPassword("host1", "secret1"); err != nil {
		t.Fatalf("setup SetPassword: %v", err)
	}

	breakVault(t, cfgDir)

	if err := DeletePassword("host1"); err == nil {
		t.Fatal("expected DeletePassword to fail with an unwritable vault")
	}
	if pw, ok := GetPassword("host1"); !ok || pw != "secret1" {
		t.Fatalf("in-memory credential lost after failed delete: pw = %q, ok = %v", pw, ok)
	}
}

// A failed rename must leave BOTH the source and target entries untouched in
// memory — the CLI already surfaces the error, but must not half-apply it.
func TestRenameHostFailedSaveKeepsMemoryInSync(t *testing.T) {
	cfgDir := isolateSaveErrorConfig(t)

	if err := SetPassword("old", "secret"); err != nil {
		t.Fatalf("setup SetPassword: %v", err)
	}

	breakVault(t, cfgDir)

	if err := RenameHost("old", "new"); err == nil {
		t.Fatal("expected RenameHost to fail with an unwritable vault")
	}
	if pw, ok := GetPassword("old"); !ok || pw != "secret" {
		t.Fatalf("source credential changed after failed rename: pw = %q, ok = %v", pw, ok)
	}
	if pw, ok := GetPassword("new"); ok {
		t.Fatalf("target credential appeared after failed rename: pw = %q", pw)
	}
}

// A failed restore import must not install any of the staged passwords in
// memory, or the user sees credentials that will vanish on restart.
func TestImportAllFailedSaveKeepsMemoryInSync(t *testing.T) {
	cfgDir := isolateSaveErrorConfig(t)

	if err := SetPassword("existing", "keep"); err != nil {
		t.Fatalf("setup SetPassword: %v", err)
	}

	breakVault(t, cfgDir)

	creds := map[string]string{"existing": "replaced", "fresh": "newsecret"}
	if err := ImportAll(creds, true); err == nil {
		t.Fatal("expected ImportAll to fail with an unwritable vault")
	}
	if pw, ok := GetPassword("existing"); !ok || pw != "keep" {
		t.Fatalf("existing credential changed after failed import: pw = %q, ok = %v", pw, ok)
	}
	if pw, ok := GetPassword("fresh"); ok {
		t.Fatalf("new credential appeared after failed import: pw = %q", pw)
	}
}
