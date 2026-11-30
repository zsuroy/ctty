package history

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// createTestHistoryManager creates a history manager with a temporary file for testing
func createTestHistoryManager(t *testing.T) *HistoryManager {
	// Create temporary directory
	tempDir := t.TempDir()
	historyPath := filepath.Join(tempDir, "test_ctty_history.json")

	hm := &HistoryManager{
		historyPath: historyPath,
		history:     &ConnectionHistory{Connections: make(map[string]ConnectionInfo)},
	}

	return hm
}

func TestNewHistoryManager(t *testing.T) {
	hm, err := NewHistoryManager()
	if err != nil {
		t.Fatalf("NewHistoryManager() error = %v", err)
	}
	if hm == nil {
		t.Fatal("NewHistoryManager() returned nil")
	}
	if hm.historyPath == "" {
		t.Error("Expected historyPath to be set")
	}
}

func TestHistoryManager_RecordConnection(t *testing.T) {
	hm := createTestHistoryManager(t)

	// Add a connection
	err := hm.RecordConnection("testhost")
	if err != nil {
		t.Errorf("RecordConnection() error = %v", err)
	}

	// Check that the connection was added
	lastUsed, exists := hm.GetLastConnectionTime("testhost")
	if !exists || lastUsed.IsZero() {
		t.Error("Expected connection to be recorded")
	}
}

func TestHistoryManager_GetLastConnectionTime(t *testing.T) {
	hm := createTestHistoryManager(t)

	// Test with no connections
	lastUsed, exists := hm.GetLastConnectionTime("nonexistent-testhost")
	if exists || !lastUsed.IsZero() {
		t.Error("Expected no connection for non-existent host")
	}

	// Add a connection
	err := hm.RecordConnection("testhost")
	if err != nil {
		t.Errorf("RecordConnection() error = %v", err)
	}

	// Test with existing connection
	lastUsed, exists = hm.GetLastConnectionTime("testhost")
	if !exists || lastUsed.IsZero() {
		t.Error("Expected non-zero time for existing host")
	}

	// Check that the time is recent (within last minute)
	if time.Since(lastUsed) > time.Minute {
		t.Error("Last used time seems too old")
	}
}

func TestHistoryManager_GetConnectionCount(t *testing.T) {
	hm := createTestHistoryManager(t)

	// Add same host multiple times
	for i := 0; i < 3; i++ {
		err := hm.RecordConnection("testhost-count")
		if err != nil {
			t.Errorf("RecordConnection() error = %v", err)
		}
		time.Sleep(1 * time.Millisecond)
	}

	// Should have correct count
	count := hm.GetConnectionCount("testhost-count")
	if count != 3 {
		t.Errorf("Expected connection count 3, got %d", count)
	}
}

func TestMigrateOldHistoryFile(t *testing.T) {
	// This test verifies that migration doesn't fail when called
	// The actual migration logic will be tested in integration tests

	tempDir := t.TempDir()
	newHistoryPath := filepath.Join(tempDir, "ctty_history.json")

	// Test that migration works when no old file exists (common case)
	if err := migrateOldHistoryFile(newHistoryPath); err != nil {
		t.Errorf("migrateOldHistoryFile() with no old file error = %v", err)
	}

	// Test that migration skips when new file already exists
	if err := os.WriteFile(newHistoryPath, []byte(`{"connections":{}}`), 0644); err != nil {
		t.Fatalf("Failed to write new history file: %v", err)
	}

	if err := migrateOldHistoryFile(newHistoryPath); err != nil {
		t.Errorf("migrateOldHistoryFile() with existing new file error = %v", err)
	}

	// File should be unchanged
	data, err := os.ReadFile(newHistoryPath)
	if err != nil {
		t.Errorf("Failed to read new file: %v", err)
	}
	if string(data) != `{"connections":{}}` {
		t.Error("New file was modified when it shouldn't have been")
	}
}

func TestMigrateOldHistoryFile_NoOldFile(t *testing.T) {
	// Test migration when no old file exists
	tempDir := t.TempDir()
	newHistoryPath := filepath.Join(tempDir, "ctty_history.json")

	// Should not return error when old file doesn't exist
	if err := migrateOldHistoryFile(newHistoryPath); err != nil {
		t.Errorf("migrateOldHistoryFile() with no old file error = %v", err)
	}
}

func TestMigrateOldHistoryFile_NewFileExists(t *testing.T) {
	// Test migration when new file already exists (should skip migration)
	tempDir := t.TempDir()
	newHistoryPath := filepath.Join(tempDir, "ctty_history.json")

	// Create new file first
	if err := os.WriteFile(newHistoryPath, []byte(`{"connections":{}}`), 0644); err != nil {
		t.Fatalf("Failed to write new history file: %v", err)
	}

	// Migration should skip when new file exists
	if err := migrateOldHistoryFile(newHistoryPath); err != nil {
		t.Errorf("migrateOldHistoryFile() with existing new file error = %v", err)
	}

	// New file should be unchanged
	data, err := os.ReadFile(newHistoryPath)
	if err != nil {
		t.Errorf("Failed to read new file: %v", err)
	}
	if string(data) != `{"connections":{}}` {
		t.Error("New file was modified when it shouldn't have been")
	}
}

// writeWithoutTruncate overwrites the beginning of path without truncating it,
// which is exactly how a shorter concurrent write leaves stale bytes behind.
func writeWithoutTruncate(t *testing.T, path, content string) {
	t.Helper()

	f, err := os.OpenFile(path, os.O_WRONLY, 0600)
	if err != nil {
		t.Fatalf("Failed to open file for overwrite: %v", err)
	}
	defer f.Close()

	if _, err := f.WriteString(content); err != nil {
		t.Fatalf("Failed to overwrite file: %v", err)
	}
}

// TestLoadHistory_TornWriteIsSalvaged reproduces the reported startup warning
// "invalid character '}' after top-level value": a shorter write landed on top
// of a longer file, leaving a stale tail. The valid prefix must still load and
// the file must be rewritten clean.
func TestLoadHistory_TornWriteIsSalvaged(t *testing.T) {
	tempDir := t.TempDir()
	historyPath := filepath.Join(tempDir, "ctty_history.json")

	longContent := `{
  "connections": {
    "web1": {"host_name": "web1", "last_connect": "2026-01-01T10:00:00Z", "connect_count": 3},
    "web2": {"host_name": "web2", "last_connect": "2026-01-02T10:00:00Z", "connect_count": 1},
    "web3": {"host_name": "web3", "last_connect": "2026-01-03T10:00:00Z", "connect_count": 7}
  }
}`
	shortContent := `{
  "connections": {
    "web1": {"host_name": "web1", "last_connect": "2026-01-01T10:00:00Z", "connect_count": 4}
  }
}`

	if err := os.WriteFile(historyPath, []byte(longContent), 0600); err != nil {
		t.Fatalf("Failed to seed history file: %v", err)
	}
	writeWithoutTruncate(t, historyPath, shortContent)

	// Sanity check: the file really is corrupted the way the bug reported it.
	raw, err := os.ReadFile(historyPath)
	if err != nil {
		t.Fatalf("Failed to read seeded file: %v", err)
	}
	if json.Valid(raw) {
		t.Fatalf("Expected seeded file to be invalid JSON, got valid: %q", raw)
	}

	hm := newHistoryManagerAt(historyPath)

	count := hm.GetConnectionCount("web1")
	if count != 4 {
		t.Errorf("Expected salvaged connect_count 4, got %d", count)
	}

	// The salvaged file must be rewritten without the stale tail.
	raw, err = os.ReadFile(historyPath)
	if err != nil {
		t.Fatalf("Failed to read rewritten file: %v", err)
	}
	if !json.Valid(raw) {
		t.Errorf("Expected rewritten file to be valid JSON, got %q", raw)
	}
}

// TestLoadHistory_CorruptedFileIsBackedUp ensures a truly unreadable file is
// moved aside instead of breaking startup.
func TestLoadHistory_CorruptedFileIsBackedUp(t *testing.T) {
	tempDir := t.TempDir()
	historyPath := filepath.Join(tempDir, "ctty_history.json")

	if err := os.WriteFile(historyPath, []byte("this is not json at all"), 0600); err != nil {
		t.Fatalf("Failed to seed history file: %v", err)
	}

	hm := newHistoryManagerAt(historyPath)

	if got := len(hm.GetAllConnectionsInfo()); got != 0 {
		t.Errorf("Expected empty history after corruption, got %d entries", got)
	}

	// A backup of the damaged content must exist for inspection.
	entries, err := os.ReadDir(tempDir)
	if err != nil {
		t.Fatalf("Failed to read temp dir: %v", err)
	}

	backedUp := false
	for _, e := range entries {
		if strings.Contains(e.Name(), ".corrupt-") {
			backedUp = true
			break
		}
	}
	if !backedUp {
		t.Error("Expected a .corrupt-* backup of the unreadable history file")
	}
}

// TestLoadHistory_EmptyAndNullFiles covers half-written and hand-edited files.
func TestLoadHistory_EmptyAndNullFiles(t *testing.T) {
	cases := map[string]string{
		"empty":      "",
		"whitespace": "  \n\t\n ",
		"empty map":  `{}`,
		"null map":   `{"connections":null}`,
	}

	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			tempDir := t.TempDir()
			historyPath := filepath.Join(tempDir, "ctty_history.json")

			if err := os.WriteFile(historyPath, []byte(content), 0600); err != nil {
				t.Fatalf("Failed to seed history file: %v", err)
			}

			hm := newHistoryManagerAt(historyPath)

			// Recording must work even when the file carried no usable map.
			if err := hm.RecordConnection("fresh-host"); err != nil {
				t.Fatalf("RecordConnection() error = %v", err)
			}
			if got := hm.GetConnectionCount("fresh-host"); got != 1 {
				t.Errorf("Expected connect_count 1, got %d", got)
			}
		})
	}
}

// TestSaveHistoryLeavesNoTempFiles guards the atomic write path.
func TestSaveHistoryLeavesNoTempFiles(t *testing.T) {
	tempDir := t.TempDir()
	historyPath := filepath.Join(tempDir, "ctty_history.json")

	hm := newHistoryManagerAt(historyPath)
	if err := hm.RecordConnection("atomic-host"); err != nil {
		t.Fatalf("RecordConnection() error = %v", err)
	}

	entries, err := os.ReadDir(tempDir)
	if err != nil {
		t.Fatalf("Failed to read temp dir: %v", err)
	}
	for _, e := range entries {
		if e.Name() != filepath.Base(historyPath) {
			t.Errorf("Unexpected leftover file after save: %s", e.Name())
		}
	}
}

// TestConcurrentRecordConnection is meaningful under -race: the port forward
// and plain connect paths can record history concurrently.
func TestConcurrentRecordConnection(t *testing.T) {
	tempDir := t.TempDir()
	historyPath := filepath.Join(tempDir, "ctty_history.json")

	hm := newHistoryManagerAt(historyPath)

	const workers = 16
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				if err := hm.RecordConnection("shared-host"); err != nil {
					t.Errorf("RecordConnection() error = %v", err)
				}
				hm.GetConnectionCount("shared-host")
				hm.GetAllConnectionsInfo()
			}
		}()
	}
	wg.Wait()

	if got := hm.GetConnectionCount("shared-host"); got != workers*5 {
		t.Errorf("Expected connect_count %d, got %d", workers*5, got)
	}

	// Whatever the interleaving, the file on disk must stay valid JSON.
	raw, err := os.ReadFile(historyPath)
	if err != nil {
		t.Fatalf("Failed to read history file: %v", err)
	}
	if !json.Valid(raw) {
		t.Errorf("History file is not valid JSON after concurrent writes: %q", raw)
	}
}
