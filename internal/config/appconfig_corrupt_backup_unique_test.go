package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLoadAppConfigCorruptBackupDoesNotClobberEarlierCopy verifies that a
// second damaged config.json loaded in the same second keeps the earlier
// .corrupt-* recovery copy intact instead of overwriting it with the new
// damaged bytes. It also checks that the new recovery copy is complete and
// that no staging temp files are left behind.
func TestLoadAppConfigCorruptBackupDoesNotClobberEarlierCopy(t *testing.T) {
	earlier := []byte(`{"language":"first-corrupt-config"`)
	later := []byte(`{"language":"second-corrupt-config"`)

	for attempt := 0; attempt < 5; attempt++ {
		isolateAppConfig(t)
		startSec := time.Now().Unix()
		path, err := GetAppConfigPath()
		if err != nil {
			t.Fatalf("config path: %v", err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatalf("config dir: %v", err)
		}

		// Seed a recovery copy using the old second-granularity naming scheme.
		earlierPath := fmt.Sprintf("%s.corrupt-%d", path, startSec)
		if err := os.WriteFile(earlierPath, earlier, 0600); err != nil {
			t.Fatalf("seed earlier recovery copy: %v", err)
		}
		if err := os.WriteFile(path, later, 0600); err != nil {
			t.Fatalf("seed damaged config: %v", err)
		}

		cfg, err := LoadAppConfig()
		if time.Now().Unix() != startSec {
			// Crossed a second boundary between seeding and loading: both the
			// old and new naming schemes would avoid a collision here, so retry.
			continue
		}
		if err != nil {
			t.Fatalf("load damaged config: %v", err)
		}
		if cfg.CorruptBackup == "" {
			t.Fatal("expected a backup path to report to the user")
		}
		if cfg.CorruptBackup == earlierPath {
			t.Fatalf("new backup reused the earlier recovery copy path %s", earlierPath)
		}

		gotEarlier, err := os.ReadFile(earlierPath)
		if err != nil {
			t.Fatalf("read earlier recovery copy: %v", err)
		}
		if !bytes.Equal(gotEarlier, earlier) {
			t.Fatalf("earlier recovery copy was overwritten:\n got  %q\n want %q", gotEarlier, earlier)
		}

		gotNew, err := os.ReadFile(cfg.CorruptBackup)
		if err != nil {
			t.Fatalf("read new recovery copy: %v", err)
		}
		if !bytes.Equal(gotNew, later) {
			t.Fatalf("new recovery copy = %q, want %q", gotNew, later)
		}

		entries, err := os.ReadDir(filepath.Dir(path))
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
		return
	}
	t.Fatal("could not run the same-second check within a single second")
}

// TestLoadAppConfigCorruptBackupUsesCollisionSuffix verifies that an occupied
// timestamped backup path is bypassed with a -1 suffix instead of failing the
// recovery, while the earlier recovery copy stays untouched.
func TestLoadAppConfigCorruptBackupUsesCollisionSuffix(t *testing.T) {
	isolateAppConfig(t)
	origStamp := corruptBackupStamp
	corruptBackupStamp = func() int64 { return 1798084973 }
	t.Cleanup(func() { corruptBackupStamp = origStamp })

	path, err := GetAppConfigPath()
	if err != nil {
		t.Fatalf("config path: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("config dir: %v", err)
	}

	earlier := []byte(`{"language":"first-corrupt-config"`)
	base := fmt.Sprintf("%s.corrupt-1798084973", path)
	if err := os.WriteFile(base, earlier, 0600); err != nil {
		t.Fatalf("seed earlier recovery copy: %v", err)
	}
	later := []byte(`{"language":"second-corrupt-config"`)
	if err := os.WriteFile(path, later, 0600); err != nil {
		t.Fatalf("seed damaged config: %v", err)
	}

	cfg, err := LoadAppConfig()
	if err != nil {
		t.Fatalf("load damaged config: %v", err)
	}
	want := base + "-1"
	if cfg.CorruptBackup != want {
		t.Fatalf("backup path = %q, want %q", cfg.CorruptBackup, want)
	}
	gotEarlier, err := os.ReadFile(base)
	if err != nil || !bytes.Equal(gotEarlier, earlier) {
		t.Fatalf("earlier recovery copy changed: %q, %v", gotEarlier, err)
	}
	gotNew, err := os.ReadFile(want)
	if err != nil || !bytes.Equal(gotNew, later) {
		t.Fatalf("new recovery copy = %q, %v; want %q", gotNew, err, later)
	}
}
