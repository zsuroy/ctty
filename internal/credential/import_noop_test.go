package credential

import (
	"os"
	"path/filepath"
	"testing"
)

// A restore with --overwrite=false imports only the credentials that are not
// already in the vault. When every entry is skipped, ImportAll must not rewrite
// credentials.json at all: a pointless write can fail on a read-only/unwritable
// vault (breaking an otherwise successful config restore) and churn the file
// mtime and ciphertext for no benefit.
func TestImportAllNoOpSkipsVaultWrite(t *testing.T) {
	cfgDir := isolateSaveErrorConfig(t)
	if err := SetPassword("host1", "secret1"); err != nil {
		t.Fatalf("setup SetPassword: %v", err)
	}

	breakVault(t, cfgDir)

	err := ImportAll(map[string]string{
		"host1": "secret1", // already saved, overwrite=false -> skipped
		"":      "ignored", // empty host name -> skipped
		"host2": "",        // empty password -> skipped
	}, false)
	if err != nil {
		t.Fatalf("no-op ImportAll should not write the vault: %v", err)
	}
	if pw, ok := GetPassword("host1"); !ok || pw != "secret1" {
		t.Fatalf("existing credential changed: pw = %q, ok = %v", pw, ok)
	}
}

// An import with no usable entries must not create an empty credentials.json.
func TestImportAllEmptyDoesNotCreateVault(t *testing.T) {
	cfgDir := isolateSaveErrorConfig(t)
	vaultPath := filepath.Join(cfgDir, "credentials.json")

	if err := ImportAll(map[string]string{"": "ignored", "host": ""}, true); err != nil {
		t.Fatalf("empty ImportAll: %v", err)
	}
	if _, err := os.Stat(vaultPath); !os.IsNotExist(err) {
		t.Fatalf("empty ImportAll created a vault file (err = %v)", err)
	}
}

// Skipping no-op writes must not skip real imports or overwrites.
func TestImportAllAppliesRealChanges(t *testing.T) {
	cfgDir := isolateSaveErrorConfig(t)
	vaultPath := filepath.Join(cfgDir, "credentials.json")

	if err := ImportAll(map[string]string{"host1": "secret1"}, false); err != nil {
		t.Fatalf("ImportAll add: %v", err)
	}
	if pw, ok := GetPassword("host1"); !ok || pw != "secret1" {
		t.Fatalf("after add: host1 = %q, %v", pw, ok)
	}
	if _, err := os.Stat(vaultPath); err != nil {
		t.Fatalf("vault was not written for a real import: %v", err)
	}

	if err := ImportAll(map[string]string{"host1": "newsecret"}, true); err != nil {
		t.Fatalf("ImportAll overwrite: %v", err)
	}
	if pw, ok := GetPassword("host1"); !ok || pw != "newsecret" {
		t.Fatalf("after overwrite: host1 = %q, %v", pw, ok)
	}
}
