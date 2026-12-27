package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zsuroy/ctty/internal/credential"
	"github.com/zsuroy/ctty/internal/ftpconfig"
	"github.com/zsuroy/ctty/internal/ftpcred"
	"github.com/zsuroy/ctty/internal/webdavconfig"
	"github.com/zsuroy/ctty/internal/webdavcred"
)

// isolateSiteFormVault points every config-dir lookup at dir and forces the
// shared credential vault to be unwritable by occupying its path with a
// directory. The vault is loaded lazily, so reset the singleton around the
// test to avoid leaking a store bound to another directory.
func isolateSiteFormVault(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir) // Windows resolves the config dir from %APPDATA%.
	t.Setenv("HOME", dir)
	credential.ResetStoreForTest()
	t.Cleanup(credential.ResetStoreForTest)
	return dir
}

// blockVault occupies <configdir>/credentials.json with a directory so that
// every vault read/write fails deterministically on all platforms. Any file
// left at that path (e.g. from a seeding submit) is removed first.
func blockVault(t *testing.T, dir string) string {
	t.Helper()
	vaultPath := filepath.Join(dir, "ctty", "credentials.json")
	if info, err := os.Stat(vaultPath); err == nil && !info.IsDir() {
		if err := os.Remove(vaultPath); err != nil {
			t.Fatalf("remove vault file to block: %v", err)
		}
	}
	if err := os.MkdirAll(vaultPath, 0700); err != nil {
		t.Fatalf("block vault: %v", err)
	}
	return vaultPath
}

// TestFTPAddFormVaultFailureKeepsPasswordOnRename is a regression test: on a
// rename the FTP form used to delete the old credential BEFORE writing the new
// one and ignored the SetPassword error. A failed vault write therefore left
// the site renamed in ftp.json but with no saved password at all, and the form
// still reported success. The new password must be written first (and its
// error surfaced), with the old key removed only after that succeeds.
func TestFTPAddFormVaultFailureKeepsPasswordOnRename(t *testing.T) {
	dir := isolateSiteFormVault(t)

	// Seed a site with a saved password via a form whose vault is writable.
	seed := newFTPAddForm(NewStyles(100), 100, 30, nil)
	seed.nameVal = "old"
	seed.hostVal = "10.0.0.5"
	seed.passwordVal = "s3cret"
	seed.submit()
	if !seed.done || seed.err != "" {
		t.Fatalf("seed submit: done=%v err=%q", seed.done, seed.err)
	}
	if pass, ok := ftpcred.GetPassword("old"); !ok || pass != "s3cret" {
		t.Fatalf("seed vault password = %q,%v want s3cret,true", pass, ok)
	}

	// Now make the vault unwritable and rename the site through the edit form.
	blockVault(t, dir)
	// Force the store to re-open against the blocked vault path.
	credential.ResetStoreForTest()

	old, ok := ftpconfig.Find("old")
	if !ok {
		t.Fatal("seeded site not found")
	}
	form := newFTPAddForm(NewStyles(100), 100, 30, &old)
	form.nameVal = "new"
	form.passwordVal = "s3cret" // prefilled from the vault when editing
	form.submit()

	if form.done {
		t.Fatal("a failed vault write must not complete the form")
	}
	if form.err == "" {
		t.Fatal("a failed vault write must be reported to the user")
	}
	// ftp.json must still hold the original site so a retry follows the
	// original path instead of hitting a duplicate-name error.
	sites, err := ftpconfig.Load()
	if err != nil {
		t.Fatalf("Load after failed rename: %v", err)
	}
	if len(sites) != 1 || sites[0].Name != "old" {
		t.Fatalf("ftp.json not rolled back after failed rename: %+v", sites)
	}
}

// TestWebDAVAddFormVaultFailureKeepsPasswordOnRename is the WebDAV counterpart
// of the FTP regression above.
func TestWebDAVAddFormVaultFailureKeepsPasswordOnRename(t *testing.T) {
	dir := isolateSiteFormVault(t)

	seed := newWebDAVAddForm(NewStyles(100), 100, 30, nil)
	seed.nameVal = "old"
	seed.urlVal = "https://dav.example.com/remote.php/dav/files/user/"
	seed.passwordVal = "s3cret"
	seed.submit()
	if !seed.done || seed.err != "" {
		t.Fatalf("seed submit: done=%v err=%q", seed.done, seed.err)
	}
	if pass, ok := webdavcred.GetPassword("old"); !ok || pass != "s3cret" {
		t.Fatalf("seed vault password = %q,%v want s3cret,true", pass, ok)
	}

	blockVault(t, dir)
	credential.ResetStoreForTest()

	old, ok := webdavconfig.Find("old")
	if !ok {
		t.Fatal("seeded site not found")
	}
	form := newWebDAVAddForm(NewStyles(100), 100, 30, &old)
	form.nameVal = "new"
	form.passwordVal = "s3cret"
	form.submit()

	if form.done {
		t.Fatal("a failed vault write must not complete the form")
	}
	if form.err == "" {
		t.Fatal("a failed vault write must be reported to the user")
	}
	sites, err := webdavconfig.Load()
	if err != nil {
		t.Fatalf("Load after failed rename: %v", err)
	}
	if len(sites) != 1 || sites[0].Name != "old" {
		t.Fatalf("webdav.json not rolled back after failed rename: %+v", sites)
	}
}

// TestFTPAddFormVaultFailureOnAddIsReported checks the non-rename path: a
// failed vault write must not be silently swallowed and reported as success.
func TestFTPAddFormVaultFailureOnAddIsReported(t *testing.T) {
	dir := isolateSiteFormVault(t)
	blockVault(t, dir)

	form := newFTPAddForm(NewStyles(100), 100, 30, nil)
	form.nameVal = "newsite"
	form.hostVal = "10.0.0.9"
	form.passwordVal = "s3cret"
	form.submit()

	if form.done {
		t.Fatal("a failed vault write must not complete the form")
	}
	if form.err == "" {
		t.Fatal("a failed vault write must be reported to the user")
	}
	sites, err := ftpconfig.Load()
	if err != nil {
		t.Fatalf("Load after failed add: %v", err)
	}
	if len(sites) != 0 {
		t.Fatalf("ftp.json not rolled back after failed add: %+v", sites)
	}
}

// TestWebDAVAddFormVaultFailureOnAddIsReported is the WebDAV counterpart.
func TestWebDAVAddFormVaultFailureOnAddIsReported(t *testing.T) {
	dir := isolateSiteFormVault(t)
	blockVault(t, dir)

	form := newWebDAVAddForm(NewStyles(100), 100, 30, nil)
	form.nameVal = "newsite"
	form.urlVal = "https://dav.example.com/remote.php/dav/files/user/"
	form.passwordVal = "s3cret"
	form.submit()

	if form.done {
		t.Fatal("a failed vault write must not complete the form")
	}
	if form.err == "" {
		t.Fatal("a failed vault write must be reported to the user")
	}
	sites, err := webdavconfig.Load()
	if err != nil {
		t.Fatalf("Load after failed add: %v", err)
	}
	if len(sites) != 0 {
		t.Fatalf("webdav.json not rolled back after failed add: %+v", sites)
	}
}

// TestFTPAddFormRenameMigratesPasswordOnSuccess guards the success path: a
// healthy rename must move the saved password to the new name and drop the
// old key, exactly as it did before the vault-failure hardening.
func TestFTPAddFormRenameMigratesPasswordOnSuccess(t *testing.T) {
	isolateSiteFormVault(t)

	seed := newFTPAddForm(NewStyles(100), 100, 30, nil)
	seed.nameVal = "old"
	seed.hostVal = "10.0.0.5"
	seed.passwordVal = "s3cret"
	seed.submit()
	if !seed.done || seed.err != "" {
		t.Fatalf("seed submit: done=%v err=%q", seed.done, seed.err)
	}

	old, _ := ftpconfig.Find("old")
	form := newFTPAddForm(NewStyles(100), 100, 30, &old)
	if form.passwordVal != "s3cret" {
		t.Fatalf("password prefill = %q want s3cret", form.passwordVal)
	}
	form.nameVal = "new"
	form.submit()
	if !form.done || form.err != "" {
		t.Fatalf("rename submit: done=%v err=%q", form.done, form.err)
	}
	if pass, ok := ftpcred.GetPassword("new"); !ok || pass != "s3cret" {
		t.Fatalf("renamed password = %q,%v want s3cret,true", pass, ok)
	}
	if _, ok := ftpcred.GetPassword("old"); ok {
		t.Fatal("old vault key should be gone after a successful rename")
	}
	if _, ok := ftpconfig.Find("old"); ok {
		t.Fatal("old site should be gone after a successful rename")
	}
	if _, ok := ftpconfig.Find("new"); !ok {
		t.Fatal("new site should be present after a successful rename")
	}
}

// TestFTPAddFormClearPasswordOnEdit guards that clearing the password field
// while editing still removes auto-login (regression guard for the conditional
// vault write).
func TestFTPAddFormClearPasswordOnEdit(t *testing.T) {
	isolateSiteFormVault(t)

	seed := newFTPAddForm(NewStyles(100), 100, 30, nil)
	seed.nameVal = "keep"
	seed.hostVal = "10.0.0.6"
	seed.passwordVal = "s3cret"
	seed.submit()
	if !seed.done || seed.err != "" {
		t.Fatalf("seed submit: done=%v err=%q", seed.done, seed.err)
	}

	site, _ := ftpconfig.Find("keep")
	form := newFTPAddForm(NewStyles(100), 100, 30, &site)
	form.passwordVal = "" // user cleared auto-login
	form.submit()
	if !form.done || form.err != "" {
		t.Fatalf("clear submit: done=%v err=%q", form.done, form.err)
	}
	if _, ok := ftpcred.GetPassword("keep"); ok {
		t.Fatal("clearing the password should remove the vault entry")
	}
	if _, ok := ftpconfig.Find("keep"); !ok {
		t.Fatal("site should still exist after clearing the password")
	}
}
