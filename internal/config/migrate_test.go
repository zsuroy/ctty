package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMigrateLegacyConfigDir(t *testing.T) {
	// Explicit XDG_CONFIG_HOME disables migration (also keeps tests isolated).
	t.Setenv("XDG_CONFIG_HOME", "")

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	legacyDir := filepath.Join(home, ".config", "ctty")
	if err := os.MkdirAll(legacyDir, 0700); err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"sites":[]}`)
	if err := os.WriteFile(filepath.Join(legacyDir, "ftp.json"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	// A newer file in the destination must never be overwritten.
	var activeDir string
	if runtime.GOOS == "windows" {
		appData := t.TempDir()
		t.Setenv("APPDATA", appData)
		activeDir = filepath.Join(appData, "ctty")
	} else {
		t.Skip("active directory equals legacy directory on non-Windows without XDG")
	}
	if err := os.MkdirAll(activeDir, 0700); err != nil {
		t.Fatal(err)
	}
	newer := []byte(`{"sites":[{"name":"newer"}]}`)
	if err := os.WriteFile(filepath.Join(activeDir, "ftp.json"), newer, 0600); err != nil {
		t.Fatal(err)
	}
	// A file only in legacy should be moved.
	if err := os.WriteFile(filepath.Join(legacyDir, "webdav.json"), payload, 0600); err != nil {
		t.Fatal(err)
	}

	if errs := MigrateLegacyConfigDir(); len(errs) != 0 {
		t.Fatalf("unexpected migration errors: %v", errs)
	}

	got, err := os.ReadFile(filepath.Join(activeDir, "ftp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(newer) {
		t.Fatalf("destination file was overwritten: %s", got)
	}
	got, err = os.ReadFile(filepath.Join(activeDir, "webdav.json"))
	if err != nil {
		t.Fatalf("legacy file was not migrated: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("migrated content mismatch: %s", got)
	}
	if _, err := os.Stat(filepath.Join(legacyDir, "webdav.json")); !os.IsNotExist(err) {
		t.Fatal("source file should be removed after migration")
	}
}

func TestMigrateLegacyConfigDirSkippedWithXDG(t *testing.T) {
	// Explicit XDG_CONFIG_HOME means the user chose the directory; nothing
	// should be pulled in from the legacy location.
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	dst := filepath.Join(xdg, "ctty")
	if err := os.MkdirAll(dst, 0700); err != nil {
		t.Fatal(err)
	}
	if errs := MigrateLegacyConfigDir(); len(errs) != 0 {
		t.Fatalf("unexpected migration errors: %v", errs)
	}
	if _, err := os.Stat(filepath.Join(dst, "ftp.json")); !os.IsNotExist(err) {
		t.Fatal("migration should be skipped when XDG_CONFIG_HOME is set")
	}
}

// TestMigrateDirsMovesKnownFiles exercises the move rules directly instead of
// going through the platform-dependent directory resolution. The %APPDATA%
// branch only occurs on Windows, so routing the assertions through
// MigrateLegacyConfigDir would skip them on every other platform.
func TestMigrateDirsMovesKnownFiles(t *testing.T) {
	oldDir := t.TempDir()
	newDir := filepath.Join(t.TempDir(), "active")

	payload := []byte(`{"sites":[]}`)
	if err := os.WriteFile(filepath.Join(oldDir, "ftp.json"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	// An unrelated file in the legacy directory must be left alone.
	unrelated := filepath.Join(oldDir, "notes.txt")
	if err := os.WriteFile(unrelated, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}

	if errs := migrateDirs(oldDir, newDir); len(errs) != 0 {
		t.Fatalf("unexpected migration errors: %v", errs)
	}

	got, err := os.ReadFile(filepath.Join(newDir, "ftp.json"))
	if err != nil {
		t.Fatalf("known file was not migrated: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("migrated content mismatch: %s", got)
	}
	if _, err := os.Stat(filepath.Join(oldDir, "ftp.json")); !os.IsNotExist(err) {
		t.Fatal("source file should be removed after migration")
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("unrelated file must not be touched: %v", err)
	}
	if _, err := os.Stat(filepath.Join(newDir, "notes.txt")); !os.IsNotExist(err) {
		t.Fatal("unrelated file must not be copied into the active dir")
	}
}

// TestMigrateDirsNeverOverwritesDestination pins the rule that newer config
// in the active directory wins, on every platform.
func TestMigrateDirsNeverOverwritesDestination(t *testing.T) {
	oldDir := t.TempDir()
	newDir := t.TempDir()

	if err := os.WriteFile(filepath.Join(oldDir, "ftp.json"), []byte(`{"old":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	newer := []byte(`{"old":false}`)
	if err := os.WriteFile(filepath.Join(newDir, "ftp.json"), newer, 0600); err != nil {
		t.Fatal(err)
	}

	if errs := migrateDirs(oldDir, newDir); len(errs) != 0 {
		t.Fatalf("unexpected migration errors: %v", errs)
	}

	got, err := os.ReadFile(filepath.Join(newDir, "ftp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(newer) {
		t.Fatalf("destination was overwritten: %s", got)
	}
	if _, err := os.Stat(filepath.Join(oldDir, "ftp.json")); err != nil {
		t.Fatal("source should be left in place when the destination wins")
	}
}

// TestMoveOrCopyFileCopyFallback forces the cross-device path. Renaming across
// filesystems cannot be produced inside a single temp dir, so the rename is
// stubbed to fail with the same error the syscall would return.
func TestMoveOrCopyFileCopyFallback(t *testing.T) {
	failingRename := func(string, string) error {
		return &os.LinkError{Op: "rename", Err: errors.New("invalid cross-device link")}
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "src.json")
	dst := filepath.Join(dir, "dst.json")
	payload := []byte(`{"moved":true}`)
	if err := os.WriteFile(src, payload, 0640); err != nil {
		t.Fatal(err)
	}

	if err := moveOrCopyFile(failingRename, src, dst); err != nil {
		t.Fatalf("moveOrCopyFile: %v", err)
	}

	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("destination missing after copy fallback: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("content mismatch: %s", got)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0640 {
		t.Fatalf("permissions not preserved: got %o want 0640", perm)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatal("source should be removed after a successful copy")
	}
}

// TestMoveOrCopyFileCopyFallbackRefusesExistingDestination checks the O_EXCL
// guard: the fallback must not clobber a file that appeared after the caller's
// stat, and must leave the source intact so no data is lost either way.
func TestMoveOrCopyFileCopyFallbackRefusesExistingDestination(t *testing.T) {
	failingRename := func(string, string) error {
		return &os.LinkError{Op: "rename", Err: errors.New("invalid cross-device link")}
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "src.json")
	dst := filepath.Join(dir, "dst.json")
	if err := os.WriteFile(src, []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := moveOrCopyFile(failingRename, src, dst); err == nil {
		t.Fatal("expected the copy fallback to refuse an existing destination")
	}

	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "existing" {
		t.Fatalf("existing destination was clobbered: %s", got)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("source must survive a failed move: %v", err)
	}
}
