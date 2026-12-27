package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/credential"
	"github.com/zsuroy/ctty/internal/ftpconfig"
	"github.com/zsuroy/ctty/internal/ftpcred"
	"github.com/zsuroy/ctty/internal/i18n"
)

// isolateFTPDeleteConfig points every config-path source at a temp dir and
// resets the shared credential vault so these tests never touch a real one.
func isolateFTPDeleteConfig(t *testing.T) string {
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

func plantCorruptFTPSites(t *testing.T, cfgDir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(cfgDir, "ftp.json"), []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
}

func plantFTPSites(t *testing.T, cfgDir string, sites []ftpconfig.FTPSite) {
	t.Helper()
	data, err := json.Marshal(ftpconfig.Config{Sites: sites})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfgDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "ftp.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func newFTPDeleteConfirmModel(sites []ftpconfig.FTPSite) *ftpSitesModel {
	m := NewFTPSitesForm(NewStyles(100), 100, 30)
	m.sites = sites
	m.filtered = sites
	m.deleteIdx = 0
	m.confirmDel = true
	return m
}

// A failed site delete must not wipe the saved password: the site is still
// in ftp.json, so the user would see it again with no way to reconnect.
// S3/WebDAV/Telnet already guard this; FTP did not.
func TestFTPSiteDeleteKeepsPasswordWhenConfigDeleteFails(t *testing.T) {
	cfgDir := isolateFTPDeleteConfig(t)
	site := ftpconfig.FTPSite{Name: "lab", Host: "10.0.0.1", Port: 21, User: "admin"}
	if err := ftpcred.SetPassword(site.Name, "secret"); err != nil {
		t.Fatal(err)
	}
	if pw, ok := ftpcred.GetPassword(site.Name); !ok || pw != "secret" {
		t.Fatalf("setup: saved password = %q, ok = %v", pw, ok)
	}

	// Corrupt ftp.json so ftpconfig.Delete fails at Load().
	plantCorruptFTPSites(t, cfgDir)

	m := newFTPDeleteConfirmModel([]ftpconfig.FTPSite{site})
	m.handleDeleteConfirm(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})

	if pw, ok := ftpcred.GetPassword(site.Name); !ok || pw != "secret" {
		t.Fatalf("saved FTP password wiped even though the site delete failed: pw = %q, ok = %v", pw, ok)
	}
}

// The batch path had the same bug: every selected site's password was
// deleted regardless of whether its config delete succeeded.
func TestFTPBatchDeleteKeepsPasswordsWhenConfigDeleteFails(t *testing.T) {
	cfgDir := isolateFTPDeleteConfig(t)
	sites := []ftpconfig.FTPSite{
		{Name: "alpha", Host: "10.0.0.1", Port: 21},
		{Name: "beta", Host: "10.0.0.2", Port: 21},
	}
	for _, s := range sites {
		if err := ftpcred.SetPassword(s.Name, "secret-"+s.Name); err != nil {
			t.Fatal(err)
		}
	}
	plantCorruptFTPSites(t, cfgDir)

	m := newFTPDeleteConfirmModel(sites)
	m.selectedSites = map[string]bool{"alpha": true, "beta": true}
	m.handleDeleteConfirm(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})

	for _, s := range sites {
		if pw, ok := ftpcred.GetPassword(s.Name); !ok || pw != "secret-"+s.Name {
			t.Errorf("saved password for %q wiped after failed batch delete: pw = %q, ok = %v", s.Name, pw, ok)
		}
	}
}

// Guard against over-correcting: a successful delete must still remove the
// saved password so the vault does not accumulate stale entries.
func TestFTPSiteDeleteRemovesPasswordOnSuccess(t *testing.T) {
	cfgDir := isolateFTPDeleteConfig(t)
	site := ftpconfig.FTPSite{Name: "lab", Host: "10.0.0.1", Port: 21, User: "admin"}
	plantFTPSites(t, cfgDir, []ftpconfig.FTPSite{site})
	if err := ftpcred.SetPassword(site.Name, "secret"); err != nil {
		t.Fatal(err)
	}

	m := newFTPDeleteConfirmModel([]ftpconfig.FTPSite{site})
	m.handleDeleteConfirm(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})

	if pw, ok := ftpcred.GetPassword(site.Name); ok || pw != "" {
		t.Fatalf("saved password should be removed after successful delete: pw = %q, ok = %v", pw, ok)
	}
}
