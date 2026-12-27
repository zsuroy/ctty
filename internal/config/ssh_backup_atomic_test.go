package config

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// backupConfig is called before every SSH config edit, so it is the last
// recovery copy when an edit fails. It used to copy through os.Create, which
// truncated the previous .backup before the first byte was read: a disk-full
// error or a read/write failure mid-copy destroyed the only known-good backup.
// These tests pin the atomic-write guarantee with a hard link (truncate-in-place
// rewrites the shared inode, atomic rename leaves the link holding old bytes).

func setupBackupConfigFixture(t *testing.T) (dir, backupDir, backupPath, link string, sentinel []byte) {
	t.Helper()
	dir = isolateInjectionConfig(t)
	var err error
	backupDir, err = GetcttyBackupDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	backupPath = filepath.Join(backupDir, "config.backup")
	sentinel = []byte("# Tags: prod\nHost last-known-good\n    HostName 10.0.0.1\n")
	if err := os.WriteFile(backupPath, sentinel, 0600); err != nil {
		t.Fatal(err)
	}
	link = filepath.Join(dir, "previous-backup.snapshot")
	if err := os.Link(backupPath, link); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	return dir, backupDir, backupPath, link, sentinel
}

func assertNoBackupStaging(t *testing.T, backupDir string) {
	t.Helper()
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "config.backup.tmp") {
			t.Fatalf("staging temp file left behind: %s", e.Name())
		}
	}
}

func TestBackupConfigPreservesPreviousBackupOnReadError(t *testing.T) {
	_, backupDir, backupPath, link, sentinel := setupBackupConfigFixture(t)

	// A missing source must fail without touching the existing backup.
	badSource := filepath.Join(backupDir, "does-not-exist")
	if err := backupConfig(badSource); err == nil {
		t.Fatal("backupConfig should fail on a missing source")
	}
	got, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatalf("read previous backup: %v", err)
	}
	if !bytes.Equal(got, sentinel) {
		t.Fatalf("previous backup was destroyed on failed copy\nwant:\n%s\ngot:\n%s", sentinel, got)
	}
	linked, err := os.ReadFile(link)
	if err != nil {
		t.Fatalf("read hard-link snapshot: %v", err)
	}
	if !bytes.Equal(linked, sentinel) {
		t.Fatalf("previous backup was truncated in place: hard-link snapshot changed\nwant:\n%s\ngot:\n%s", sentinel, linked)
	}
	assertNoBackupStaging(t, backupDir)
}

func TestBackupConfigWritesAtomicallyOnSuccess(t *testing.T) {
	dir, backupDir, backupPath, link, sentinel := setupBackupConfigFixture(t)
	cfg := filepath.Join(dir, "config")
	updated := []byte("# Tags: prod\nHost alpha\n    HostName 10.0.0.2\n")
	if err := os.WriteFile(cfg, updated, 0600); err != nil {
		t.Fatal(err)
	}

	if err := backupConfig(cfg); err != nil {
		t.Fatalf("backupConfig: %v", err)
	}
	got, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if !bytes.Equal(got, updated) {
		t.Fatalf("backup content mismatch\nwant:\n%s\ngot:\n%s", updated, got)
	}
	linked, err := os.ReadFile(link)
	if err != nil {
		t.Fatalf("read hard-link snapshot: %v", err)
	}
	if !bytes.Equal(linked, sentinel) {
		t.Fatalf("backup was truncated in place: hard-link snapshot changed\nwant:\n%s\ngot:\n%s", sentinel, linked)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(backupPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("backup permissions = %v, want 0600", info.Mode().Perm())
		}
	}
	assertNoBackupStaging(t, backupDir)
}
