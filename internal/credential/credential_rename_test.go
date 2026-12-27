package credential

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// newIsolatedRenameStore points the singleton at a fresh temp vault so the
// rename tests never touch the user's real credentials.
func newIsolatedRenameStore(t *testing.T) *CredentialStore {
	t.Helper()
	resetDefaultStore(t)

	tmpDir, err := os.MkdirTemp("", "ctty-cred-rename-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmpDir) })

	store := &CredentialStore{
		credentials: make(map[string]Credential),
		filePath:    filepath.Join(tmpDir, "credentials.json"),
		masterKey:   deriveMachineKey(),
	}
	storeMu.Lock()
	defaultStore = store
	storeMu.Unlock()
	return store
}

// TestRenameHostRefusesToOverwriteExistingTarget is a regression test: renaming
// a host onto a name that already has a saved credential must not silently
// destroy the target's password. It used to overwrite store.credentials[newName]
// with the source credential, losing the target's secret for good.
func TestRenameHostRefusesToOverwriteExistingTarget(t *testing.T) {
	store := newIsolatedRenameStore(t)

	if err := SetPassword("source", "source-secret"); err != nil {
		t.Fatal(err)
	}
	if err := SetPassword("target", "target-secret"); err != nil {
		t.Fatal(err)
	}

	if err := RenameHost("source", "target"); err == nil {
		t.Fatal("RenameHost should refuse to overwrite an existing target credential")
	}

	// The source credential must be left intact under its original name.
	if got, ok := GetPassword("source"); !ok || got != "source-secret" {
		t.Fatalf("source credential = %q, %v; want source-secret (preserved)", got, ok)
	}
	// The target credential must not have been replaced by the source's.
	if got, ok := GetPassword("target"); !ok || got != "target-secret" {
		t.Fatalf("target credential = %q, %v; want target-secret (preserved)", got, ok)
	}

	// The on-disk vault must still hold exactly the two original entries.
	data, err := os.ReadFile(store.filePath)
	if err != nil {
		t.Fatal(err)
	}
	var saved []Credential
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatalf("saved vault is invalid JSON: %v", err)
	}
	if len(saved) != 2 {
		t.Fatalf("saved vault has %d entries, want 2: %#v", len(saved), saved)
	}
	names := map[string]bool{}
	for _, c := range saved {
		names[c.HostName] = true
	}
	if !names["source"] || !names["target"] {
		t.Fatalf("saved vault hostnames = %v, want source and target", names)
	}
}

// TestRenameHostMissingSourceKeepsExistingTarget guards the no-op path: when
// there is no source credential, an existing target credential is untouched.
func TestRenameHostMissingSourceKeepsExistingTarget(t *testing.T) {
	newIsolatedRenameStore(t)

	if err := SetPassword("target", "target-secret"); err != nil {
		t.Fatal(err)
	}
	if err := RenameHost("missing", "target"); err != nil {
		t.Fatalf("RenameHost with no source should be a no-op: %v", err)
	}
	if got, ok := GetPassword("target"); !ok || got != "target-secret" {
		t.Fatalf("target credential = %q, %v; want target-secret (preserved)", got, ok)
	}
}

// TestRenameHostSucceedsOnceTargetIsFree confirms the fix only blocks genuine
// collisions: after the target credential is removed, the rename proceeds.
func TestRenameHostSucceedsOnceTargetIsFree(t *testing.T) {
	newIsolatedRenameStore(t)

	if err := SetPassword("source", "source-secret"); err != nil {
		t.Fatal(err)
	}
	if err := SetPassword("target", "target-secret"); err != nil {
		t.Fatal(err)
	}
	if err := DeletePassword("target"); err != nil {
		t.Fatal(err)
	}

	if err := RenameHost("source", "target"); err != nil {
		t.Fatalf("RenameHost should succeed once the target is free: %v", err)
	}
	if got, ok := GetPassword("source"); ok {
		t.Fatalf("source still has password %q after rename", got)
	}
	if got, ok := GetPassword("target"); !ok || got != "source-secret" {
		t.Fatalf("renamed credential = %q, %v; want source-secret", got, ok)
	}
}
