package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// isolateAppConfig points every config-dir knob at a fresh temp dir so the
// tests never touch the machine's real config.json.
func isolateAppConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir) // Windows resolves the config dir from %APPDATA%.
	t.Setenv("HOME", dir)
	return dir
}

// TestLoadAppConfigCorruptBackupFailureKeepsOriginal proves that a corrupt
// config.json is NOT overwritten with defaults when the recovery backup cannot
// be written. On the unpatched code the backup error was discarded and the
// corrupt file was replaced anyway, destroying the user's only recovery copy.
func TestLoadAppConfigCorruptBackupFailureKeepsOriginal(t *testing.T) {
	isolateAppConfig(t)

	path, err := GetAppConfigPath()
	if err != nil {
		t.Fatalf("config path: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("config dir: %v", err)
	}

	damaged := []byte(`{"language":`)
	if err := os.WriteFile(path, damaged, 0600); err != nil {
		t.Fatalf("write damaged config: %v", err)
	}

	// Pin the backup timestamp and occupy the base path plus every collision
	// suffix with a directory so the backup write fails deterministically.
	origStamp := corruptBackupStamp
	corruptBackupStamp = func() int64 { return 1798084973 }
	t.Cleanup(func() { corruptBackupStamp = origStamp })
	for i := 0; i <= 100; i++ {
		collision := fmt.Sprintf("%s.corrupt-%d", path, 1798084973)
		if i > 0 {
			collision = fmt.Sprintf("%s-%d", collision, i)
		}
		if err := os.MkdirAll(collision, 0755); err != nil {
			t.Fatalf("create backup collision dir: %v", err)
		}
	}

	cfg, err := LoadAppConfig()
	if err == nil {
		t.Fatalf("expected an error when the corrupt backup cannot be written; got cfg=%+v", cfg)
	}
	if cfg != nil {
		t.Fatalf("expected nil config on backup failure, got %+v", cfg)
	}

	// The original corrupt file must be byte-for-byte intact for manual recovery.
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config after failed backup: %v", err)
	}
	if !bytes.Equal(got, damaged) {
		t.Fatalf("config.json was modified despite backup failure:\n got  %q\n want %q", got, damaged)
	}
}

// TestLoadAppConfigCorruptBackupSuccessStillReplaces guards the normal path:
// when the backup succeeds the corrupt file is replaced by clean defaults and
// the backup path is still reported to the user.
func TestLoadAppConfigCorruptBackupSuccessStillReplaces(t *testing.T) {
	isolateAppConfig(t)

	path, err := GetAppConfigPath()
	if err != nil {
		t.Fatalf("config path: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("config dir: %v", err)
	}

	damaged := []byte(`{"language":`)
	if err := os.WriteFile(path, damaged, 0600); err != nil {
		t.Fatalf("write damaged config: %v", err)
	}

	cfg, err := LoadAppConfig()
	if err != nil {
		t.Fatalf("corrupt config should fall back to defaults, got %v", err)
	}
	if cfg.CorruptBackup == "" {
		t.Fatal("expected a backup path to report to the user")
	}
	backup, err := os.ReadFile(cfg.CorruptBackup)
	if err != nil {
		t.Fatalf("backup missing: %v", err)
	}
	if !bytes.Equal(backup, damaged) {
		t.Fatalf("backup content = %q, want %q", backup, damaged)
	}

	// The replacement file must be clean so the next launch is quiet.
	again, err := LoadAppConfig()
	if err != nil || again.CorruptBackup != "" {
		t.Fatalf("second load = %+v, %v; want clean defaults", again, err)
	}
}
