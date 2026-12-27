package history

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestCorruptHistoryBackupDoesNotClobberEarlierCopy verifies that loading a
// corrupt history file keeps any existing .corrupt-* recovery copy intact,
// writes its own recovery copy completely, and leaves no staging temp files.
func TestCorruptHistoryBackupDoesNotClobberEarlierCopy(t *testing.T) {
	earlier := []byte("earlier corrupt history copy that must survive")
	later := []byte("later corrupt history file")

	for attempt := 0; attempt < 5; attempt++ {
		startSec := time.Now().Unix()
		dir := t.TempDir()
		historyPath := filepath.Join(dir, "ctty_history.json")
		earlierPath := fmt.Sprintf("%s.corrupt-%d", historyPath, startSec)

		if err := os.WriteFile(earlierPath, earlier, 0600); err != nil {
			t.Fatalf("seed earlier recovery copy: %v", err)
		}
		if err := os.WriteFile(historyPath, later, 0600); err != nil {
			t.Fatalf("seed corrupt history: %v", err)
		}

		hm := newHistoryManagerAt(historyPath)
		if time.Now().Unix() != startSec {
			// Crossed a second boundary between seeding and loading: the old
			// second-granularity name would not collide here, so retry.
			continue
		}
		if got := len(hm.GetAllConnectionsInfo()); got != 0 {
			t.Fatalf("expected empty history after corruption, got %d", got)
		}

		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read temp dir: %v", err)
		}
		var backups []string
		for _, e := range entries {
			name := e.Name()
			if strings.Contains(name, ".tmp") {
				t.Fatalf("leftover staging file: %s", name)
			}
			if strings.Contains(name, ".corrupt-") {
				backups = append(backups, name)
			}
		}
		if len(backups) != 2 {
			t.Fatalf("expected 2 recovery copies (earlier + new), got %d: %v", len(backups), backups)
		}

		gotEarlier, err := os.ReadFile(earlierPath)
		if err != nil {
			t.Fatalf("read earlier recovery copy: %v", err)
		}
		if string(gotEarlier) != string(earlier) {
			t.Fatalf("earlier recovery copy was overwritten: got %q, want %q", gotEarlier, earlier)
		}

		var newPath string
		for _, name := range backups {
			if name != filepath.Base(earlierPath) {
				newPath = filepath.Join(dir, name)
			}
		}
		gotNew, err := os.ReadFile(newPath)
		if err != nil {
			t.Fatalf("read new recovery copy: %v", err)
		}
		if string(gotNew) != string(later) {
			t.Fatalf("new recovery copy = %q, want %q", gotNew, later)
		}
		if runtime.GOOS != "windows" {
			info, err := os.Stat(newPath)
			if err != nil {
				t.Fatalf("stat new recovery copy: %v", err)
			}
			if perm := info.Mode().Perm(); perm != 0600 {
				t.Fatalf("new recovery copy mode = %o, want 0600", perm)
			}
		}
		return
	}
	t.Fatal("could not complete the same-second check after 5 attempts")
}
