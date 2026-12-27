package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/zsuroy/ctty/internal/credential"
)

// readArchiveEntries reads a plain (unencrypted) backup archive and returns its
// flat entry name -> content map. It is the read-side counterpart of
// buildArchiveWithEntries and lets a test assert exactly what CreateBackup put
// into the bundle.
func readArchiveEntries(t *testing.T, path string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	entries := make(map[string]string)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		entries[hdr.Name] = string(body)
	}
	return entries
}

// TestBackupWithoutCredentialsExcludesRawVault guards a privacy/consistency
// bug: credentials.json was one of standardConfigFiles and got packed into
// EVERY backup, even when --include-credentials=false. The raw file holds the
// machine-bound ciphertext, so a backup that explicitly excluded saved
// credentials still leaked them (and restoring it onto another machine wrote
// an undecryptable vault while the manifest claimed no credentials were
// included).
func TestBackupWithoutCredentialsExcludesRawVault(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rawVault := `[{"host_name":"secret-host","password":"MACHINE-BOUND-CIPHERTEXT","updated_at":"2026-01-01T00:00:00Z"}]`
	if err := os.WriteFile(filepath.Join(configDir, "credentials.json"), []byte(rawVault), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.json"), []byte(`{"lang":"en"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	archive := filepath.Join(root, "no-creds.tar.gz")
	res, err := CreateBackup(BackupOptions{
		OutputFile:         archive,
		ConfigDir:          configDir,
		IncludeCredentials: false,
	})
	if err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}

	entries := readArchiveEntries(t, archive)
	if _, ok := entries["credentials.json"]; ok {
		t.Fatal("--include-credentials=false still packed credentials.json (machine-bound ciphertext leaked into the backup)")
	}
	if _, ok := entries["vault.json"]; ok {
		t.Fatal("--include-credentials=false packed vault.json")
	}
	for _, name := range res.FilesBacked {
		if name == "credentials.json" || name == "vault.json" {
			t.Fatalf("--include-credentials=false reported credential file %q as backed up", name)
		}
	}
	if _, ok := entries["config.json"]; !ok {
		t.Fatal("config.json was not backed up")
	}

	// The manifest must also agree: no credentials in the bundle.
	var manifest BackupManifest
	if err := json.Unmarshal([]byte(entries["manifest.json"]), &manifest); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	if manifest.HasCredentials {
		t.Fatal("manifest.HasCredentials = true for a backup without credentials")
	}
}

// TestBackupWithCredentialsUsesOnlyPortableVault guards the other half: when
// credentials ARE requested, the bundle must carry the portable vault.json
// only, never the raw machine-bound credentials.json. Keeping both made a
// restore depend on map iteration order (a previously fixed data-loss bug) and
// duplicated secrets in the archive.
func TestBackupWithCredentialsUsesOnlyPortableVault(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("APPDATA", root)
	credential.ResetStoreForTest()
	t.Cleanup(credential.ResetStoreForTest)

	configDir := filepath.Join(root, "ctty")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// SetPassword creates credentials.json in the isolated config dir; this is
	// exactly the on-disk file CreateBackup would otherwise copy verbatim.
	if err := credential.SetPassword("secret-host", "correct-horse-battery"); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	if _, err := os.Stat(filepath.Join(configDir, "credentials.json")); err != nil {
		t.Fatalf("expected raw credentials.json on disk: %v", err)
	}

	archive := filepath.Join(root, "with-creds.tar.gz")
	res, err := CreateBackup(BackupOptions{
		OutputFile:         archive,
		ConfigDir:          configDir,
		IncludeCredentials: true,
	})
	if err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}

	entries := readArchiveEntries(t, archive)
	if _, ok := entries["vault.json"]; !ok {
		t.Fatal("vault.json missing from a backup with credentials")
	}
	if raw, ok := entries["credentials.json"]; ok {
		t.Fatalf("raw machine-bound credentials.json was packed alongside the portable vault: %s", raw)
	}
	for _, name := range res.FilesBacked {
		if name == "credentials.json" {
			t.Fatal("raw credentials.json reported as backed up alongside vault.json")
		}
	}

	var manifest BackupManifest
	if err := json.Unmarshal([]byte(entries["manifest.json"]), &manifest); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	if !manifest.HasCredentials {
		t.Fatal("manifest.HasCredentials = false for a backup with credentials")
	}
}
