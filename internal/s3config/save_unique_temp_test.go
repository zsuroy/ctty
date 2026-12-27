package s3config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestSaveDoesNotClobberFixedTempFile guards a data-loss bug: Save used a
// fixed "<config>.tmp" path (os.WriteFile + os.Rename) instead of the shared
// atomic writer. Any file already at that predictable path — a leftover from
// a crashed earlier save, or a concurrent writer's staging file — was
// truncated and renamed over the real config, and the plain write had no
// fsync before the rename. The shared atomic writer uses a unique temp name,
// chmod, sync, and rename, so an unrelated file at the old fixed path is left
// untouched.
func TestSaveDoesNotClobberFixedTempFile(t *testing.T) {
	dir := setupTestDir(t)
	cfgDir := filepath.Join(dir, "ctty")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}
	path := filepath.Join(cfgDir, "s3.json")
	tmpPath := path + ".tmp"

	sentinel := []byte("do not clobber: leftover or concurrent temp file")
	if err := os.WriteFile(tmpPath, sentinel, 0o600); err != nil {
		t.Fatalf("write sentinel temp: %v", err)
	}

	if err := Save([]S3Site{{Name: "aws-prod", Endpoint: "s3.amazonaws.com"}}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := os.ReadFile(tmpPath)
	if err != nil {
		t.Fatalf("Save removed/renamed the pre-existing temp file at %s: %v", tmpPath, err)
	}
	if !bytes.Equal(got, sentinel) {
		t.Fatalf("Save clobbered the pre-existing temp file: got %q, want %q", got, sentinel)
	}

	// The real config must still be written correctly.
	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load after Save: %v", err)
	}
	if len(loaded) != 1 || loaded[0].Name != "aws-prod" {
		t.Fatalf("Save did not persist the site: %+v", loaded)
	}
}
