package ftpconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAddDoesNotOverwriteUnreadableConfig guards against a data-loss bug: Add
// used to swallow a Load() error (corrupt JSON, permission/I/O failure) and
// save a brand-new one-site list, silently destroying every previously saved
// site. Update/Delete already surface the error; Add must do the same and leave
// the file untouched so the user's data can be recovered.
func TestAddDoesNotOverwriteUnreadableConfig(t *testing.T) {
	dir := isolateConfig(t)

	// Plant a corrupt config with recognizable content: a load error must not
	// overwrite it with a fresh single-site file.
	cfgDir := filepath.Join(dir, "ctty")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}
	path := filepath.Join(cfgDir, "ftp.json")
	corrupt := []byte("{ this is not valid json ") // deliberately unparseable
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatalf("write corrupt config: %v", err)
	}

	site := FTPSite{Name: "new-site", Host: "ftp.example.com"}
	if err := Add(site); err == nil {
		t.Fatalf("Add with unreadable config: expected an error, got nil")
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config after Add: %v", err)
	}
	if string(got) != string(corrupt) {
		t.Fatalf("Add overwrote unreadable config; want %q, got %q", corrupt, got)
	}
	if strings.Contains(string(got), site.Name) {
		t.Fatalf("Add wrote the new site into the unreadable config: %q", got)
	}
}
