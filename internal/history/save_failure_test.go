package history

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
)

// blockHistoryWrites points hm at a history path whose parent is a regular
// file, so AtomicWriteFile's MkdirAll fails deterministically on every OS.
// The returned function restores the original path.
func blockHistoryWrites(t *testing.T, hm *HistoryManager) func() {
	t.Helper()
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, []byte("not a directory"), 0600); err != nil {
		t.Fatalf("create blocking file: %v", err)
	}
	orig := hm.historyPath
	hm.historyPath = filepath.Join(blocked, "ctty_history.json")
	return func() { hm.historyPath = orig }
}

func TestRecordConnectionFailedWriteDoesNotMutateHistory(t *testing.T) {
	historyPath := filepath.Join(t.TempDir(), "ctty_history.json")
	hm := newHistoryManagerAt(historyPath)

	if err := hm.RecordConnection("web0"); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	unblock := blockHistoryWrites(t, hm)
	if err := hm.RecordConnection("web1"); err == nil {
		t.Fatal("expected an error when the history file cannot be written")
	}

	// The failed write must not show up in memory either.
	if got := hm.GetConnectionCount("web1"); got != 0 {
		t.Errorf("failed record left web1 in memory: count = %d, want 0", got)
	}
	if _, ok := hm.GetLastConnectionTime("web1"); ok {
		t.Error("failed record left a last-connect time for web1")
	}
	if got := hm.GetConnectionCount("web0"); got != 1 {
		t.Errorf("failed record incremented existing web0 count: got %d, want 1", got)
	}
	if infos := hm.GetAllConnectionsInfo(); len(infos) != 1 || infos[0].HostName != "web0" {
		t.Errorf("failed record changed GetAllConnectionsInfo: %+v", infos)
	}

	// A later successful write must not silently commit the phantom record.
	unblock()
	if err := hm.RecordConnection("web2"); err != nil {
		t.Fatalf("record after repair: %v", err)
	}
	reloaded := newHistoryManagerAt(historyPath)
	if got := reloaded.GetConnectionCount("web1"); got != 0 {
		t.Errorf("failed record was persisted by a later write: web1 count = %d, want 0", got)
	}
	if got := reloaded.GetConnectionCount("web0"); got != 1 {
		t.Errorf("web0 count = %d, want 1", got)
	}
	if got := reloaded.GetConnectionCount("web2"); got != 1 {
		t.Errorf("web2 count = %d, want 1", got)
	}
}

func TestRecordPortForwardingFailedWriteDoesNotMutateHistory(t *testing.T) {
	historyPath := filepath.Join(t.TempDir(), "ctty_history.json")
	hm := newHistoryManagerAt(historyPath)

	if err := hm.RecordConnection("web"); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	unblock := blockHistoryWrites(t, hm)
	if err := hm.RecordPortForwarding("web", "local", "8080", "localhost", "80", "127.0.0.1"); err == nil {
		t.Fatal("expected an error when the history file cannot be written")
	}
	if got := hm.GetPortForwardingConfig("web"); got != nil {
		t.Errorf("failed port-forwarding record left config in memory: %+v", got)
	}
	if got := hm.GetConnectionCount("web"); got != 1 {
		t.Errorf("failed port-forwarding record changed connection count: got %d, want 1", got)
	}

	unblock()
	if err := hm.RecordConnection("other"); err != nil {
		t.Fatalf("record after repair: %v", err)
	}
	reloaded := newHistoryManagerAt(historyPath)
	if got := reloaded.GetPortForwardingConfig("web"); got != nil {
		t.Errorf("failed port-forwarding record was persisted by a later write: %+v", got)
	}
}

func TestCleanupOldEntriesFailedWriteDoesNotMutateHistory(t *testing.T) {
	historyPath := filepath.Join(t.TempDir(), "ctty_history.json")
	hm := newHistoryManagerAt(historyPath)

	if err := hm.RecordConnection("gone"); err != nil {
		t.Fatalf("seed gone: %v", err)
	}
	if err := hm.RecordConnection("keep"); err != nil {
		t.Fatalf("seed keep: %v", err)
	}
	unblock := blockHistoryWrites(t, hm)
	if err := hm.CleanupOldEntries([]config.SSHHost{{Name: "keep"}}); err == nil {
		t.Fatal("expected an error when the history file cannot be written")
	}
	if got := hm.GetConnectionCount("gone"); got != 1 {
		t.Errorf("failed cleanup removed gone from memory: count = %d, want 1", got)
	}

	unblock()
	if err := hm.RecordConnection("other"); err != nil {
		t.Fatalf("record after repair: %v", err)
	}
	reloaded := newHistoryManagerAt(historyPath)
	if got := reloaded.GetConnectionCount("gone"); got != 1 {
		t.Errorf("failed cleanup was persisted by a later write: gone count = %d, want 1", got)
	}
}

func TestHistoryMutationsPersistOnSuccess(t *testing.T) {
	historyPath := filepath.Join(t.TempDir(), "ctty_history.json")
	hm := newHistoryManagerAt(historyPath)

	if err := hm.RecordConnection("keep"); err != nil {
		t.Fatalf("record connection: %v", err)
	}
	if err := hm.RecordPortForwarding("keep", "local", "8080", "localhost", "80", "127.0.0.1"); err != nil {
		t.Fatalf("record port forwarding: %v", err)
	}
	if err := hm.RecordConnection("gone"); err != nil {
		t.Fatalf("record gone: %v", err)
	}
	if err := hm.CleanupOldEntries([]config.SSHHost{{Name: "keep"}}); err != nil {
		t.Fatalf("cleanup old entries: %v", err)
	}

	reloaded := newHistoryManagerAt(historyPath)
	if got := reloaded.GetConnectionCount("gone"); got != 0 {
		t.Errorf("cleanup did not persist: gone count = %d, want 0", got)
	}
	if got := reloaded.GetConnectionCount("keep"); got != 2 {
		t.Errorf("keep count = %d, want 2", got)
	}
	pf := reloaded.GetPortForwardingConfig("keep")
	if pf == nil || pf.LocalPort != "8080" {
		t.Errorf("port-forwarding config not persisted: %+v", pf)
	}
}
