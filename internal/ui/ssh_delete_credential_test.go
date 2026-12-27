package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/credential"
	"github.com/zsuroy/ctty/internal/i18n"
)

// isolateSSHDeleteConfig points every config-path source at a temp dir and
// resets the shared credential vault so these tests never touch a real one.
func isolateSSHDeleteConfig(t *testing.T) string {
	t.Helper()
	i18n.SetLang("en")
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	credential.ResetStoreForTest()
	t.Cleanup(credential.ResetStoreForTest)
	cfgDir, err := config.GetcttyConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	return cfgDir
}

// A failed SSH host delete must not wipe the saved password: the host is
// still in the SSH config, so the user would see it again with no way to
// reconnect (and no hint that its credential was removed). The FTP/WebDAV/
// Telnet site managers already guard this; the SSH path did not.
func TestSSHHostDeleteKeepsPasswordWhenConfigDeleteFails(t *testing.T) {
	cfgDir := isolateSSHDeleteConfig(t)
	if err := credential.SetPassword("lab", "secret"); err != nil {
		t.Fatal(err)
	}
	if pw, ok := credential.GetPassword("lab"); !ok || pw != "secret" {
		t.Fatalf("setup: saved password = %q, ok = %v", pw, ok)
	}

	// Point the host at a non-existent source file: DeleteSSHHostWithLine
	// fails while creating the pre-delete backup, before any config change.
	missing := filepath.Join(cfgDir, "does-not-exist", "ssh_config")
	m := NewModel(nil, missing, false, "", true)
	m.deleteHost = &config.SSHHost{Name: "lab", SourceFile: missing, LineNumber: 1}
	m.confirmDeleteHost()

	if pw, ok := credential.GetPassword("lab"); !ok || pw != "secret" {
		t.Fatalf("saved SSH password wiped even though the host delete failed: pw = %q, ok = %v", pw, ok)
	}
}

// Guard against over-correcting: a successful delete must still remove the
// saved password so the vault does not accumulate stale entries.
func TestSSHHostDeleteRemovesPasswordOnSuccess(t *testing.T) {
	cfgDir := isolateSSHDeleteConfig(t)
	if err := os.MkdirAll(cfgDir, 0755); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(cfgDir, "ssh_config")
	contents := "# managed by ctty\nHost lab\n  HostName 10.0.0.1\n  User admin\n\n"
	if err := os.WriteFile(configPath, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	if err := credential.SetPassword("lab", "secret"); err != nil {
		t.Fatal(err)
	}

	m := NewModel(nil, configPath, false, "", true)
	m.deleteHost = &config.SSHHost{Name: "lab", SourceFile: configPath, LineNumber: 2}
	m.confirmDeleteHost()

	if pw, ok := credential.GetPassword("lab"); ok || pw != "" {
		t.Fatalf("saved password should be removed after successful delete: pw = %q, ok = %v", pw, ok)
	}
	got, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "Host lab") {
		t.Fatalf("host block should be gone from config after successful delete:\n%s", got)
	}
}
