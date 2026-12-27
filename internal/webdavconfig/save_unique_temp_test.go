package webdavconfig

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestSaveDoesNotClobberFixedTempFile guards the fixed-temp-name data-loss bug:
// Save must use the shared atomic writer (unique temp + sync + rename) so a
// leftover or concurrent file at "<config>.tmp" is never clobbered and renamed
// over the real config.
func TestSaveDoesNotClobberFixedTempFile(t *testing.T) {
	dir := setupTestDir(t)
	cfgDir := filepath.Join(dir, "ctty")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}
	tmpPath := filepath.Join(cfgDir, "webdav.json.tmp")

	sentinel := []byte("do not clobber: leftover or concurrent temp file")
	if err := os.WriteFile(tmpPath, sentinel, 0o600); err != nil {
		t.Fatalf("write sentinel temp: %v", err)
	}

	if err := Save([]WebDAVSite{{Name: "dav-prod", URL: "https://dav.example.com"}}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := os.ReadFile(tmpPath)
	if err != nil {
		t.Fatalf("Save removed/renamed the pre-existing temp file at %s: %v", tmpPath, err)
	}
	if !bytes.Equal(got, sentinel) {
		t.Fatalf("Save clobbered the pre-existing temp file: got %q, want %q", got, sentinel)
	}

	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load after Save: %v", err)
	}
	if len(loaded) != 1 || loaded[0].Name != "dav-prod" {
		t.Fatalf("Save did not persist the site: %+v", loaded)
	}
}
