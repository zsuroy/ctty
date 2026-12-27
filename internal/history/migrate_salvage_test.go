package history

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
)

func activeHistoryPath(t *testing.T) string {
	t.Helper()
	dir, err := config.GetcttyConfigDir()
	if err != nil {
		t.Fatalf("GetcttyConfigDir: %v", err)
	}
	return filepath.Join(dir, "ctty_history.json")
}

// isolateLegacyHistory points HOME/USERPROFILE at a fresh temp dir so both
// ~/.ssh/ctty_history.json and the ctty config dir are inside t.TempDir().
func isolateLegacyHistory(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	return home
}

func TestMigrateOldHistorySalvagesTrailingGarbage(t *testing.T) {
	home := isolateLegacyHistory(t)
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatalf("mkdir .ssh: %v", err)
	}

	// A shorter concurrent write landing on top of a longer one leaves
	// trailing garbage after a complete top-level object.
	legacy := `{"connections":{"web1":{"host_name":"web1","connect_count":3},"db1":{"host_name":"db1","connect_count":1}}}` + `,"connections":{`
	oldPath := filepath.Join(sshDir, "ctty_history.json")
	if err := os.WriteFile(oldPath, []byte(legacy), 0600); err != nil {
		t.Fatalf("write legacy history: %v", err)
	}

	hm, err := NewHistoryManager()
	if err != nil {
		t.Fatalf("NewHistoryManager: %v", err)
	}
	if got := hm.GetConnectionCount("web1"); got != 3 {
		t.Errorf("web1 connect_count after migration = %d, want 3", got)
	}
	if got := hm.GetConnectionCount("db1"); got != 1 {
		t.Errorf("db1 connect_count after migration = %d, want 1", got)
	}

	newPath := activeHistoryPath(t)
	data, err := os.ReadFile(newPath)
	if err != nil {
		t.Fatalf("migrated history file missing: %v", err)
	}
	if !json.Valid(data) || strings.Contains(string(data), `,"connections":{`) {
		t.Errorf("migrated history still contains trailing garbage: %s", data)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Errorf("legacy history file was not removed after successful migration (stat err = %v)", err)
	}
	matches, _ := filepath.Glob(newPath + ".corrupt-*")
	if len(matches) != 0 {
		t.Errorf("unexpected corrupt-history backup for salvaged migration: %v", matches)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(newPath)
		if err != nil {
			t.Fatalf("stat migrated history: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0600 {
			t.Errorf("migrated history permissions = %o, want 0600", perm)
		}
	}
}

func TestMigrateOldHistorySkipsTrulyCorrupt(t *testing.T) {
	home := isolateLegacyHistory(t)
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatalf("mkdir .ssh: %v", err)
	}

	oldPath := filepath.Join(sshDir, "ctty_history.json")
	if err := os.WriteFile(oldPath, []byte(`{"connections":`+"\xff"+`}}`), 0600); err != nil {
		t.Fatalf("write legacy history: %v", err)
	}

	hm, err := NewHistoryManager()
	if err != nil {
		t.Fatalf("NewHistoryManager: %v", err)
	}
	if all := hm.GetAllConnectionsInfo(); len(all) != 0 {
		t.Errorf("expected empty history for corrupt legacy file, got %d entries", len(all))
	}
	if _, err := os.Stat(oldPath); err != nil {
		t.Errorf("corrupt legacy file should be left untouched, stat err = %v", err)
	}
	newPath := activeHistoryPath(t)
	if _, err := os.Stat(newPath); !os.IsNotExist(err) {
		t.Errorf("corrupt legacy file should not be migrated (stat err = %v)", err)
	}
}

func TestMigrateOldHistoryPreservesValidContent(t *testing.T) {
	home := isolateLegacyHistory(t)
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatalf("mkdir .ssh: %v", err)
	}

	valid := `{"connections":{"web1":{"host_name":"web1","last_connect":"2026-01-01T00:00:00Z","connect_count":7}}}`
	oldPath := filepath.Join(sshDir, "ctty_history.json")
	if err := os.WriteFile(oldPath, []byte(valid), 0600); err != nil {
		t.Fatalf("write legacy history: %v", err)
	}

	hm, err := NewHistoryManager()
	if err != nil {
		t.Fatalf("NewHistoryManager: %v", err)
	}
	if got := hm.GetConnectionCount("web1"); got != 7 {
		t.Errorf("web1 connect_count after migration = %d, want 7", got)
	}
	newPath := activeHistoryPath(t)
	data, err := os.ReadFile(newPath)
	if err != nil {
		t.Fatalf("migrated history file missing: %v", err)
	}
	if string(data) != valid {
		t.Errorf("valid legacy history was rewritten: got %s, want %s", data, valid)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(newPath)
		if err != nil {
			t.Fatalf("stat migrated history: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0600 {
			t.Errorf("migrated history permissions = %o, want 0600", perm)
		}
	}
}
