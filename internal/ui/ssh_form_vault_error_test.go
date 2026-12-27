package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/credential"
)

// writeTestSSHConfig creates the explicit SSH config file used by the form
// tests. Keeping the path explicit avoids touching the machine's real config.
func writeTestSSHConfig(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, "ssh_config")
	content := "Host " + name + "\n  HostName 10.0.0.9\n  User root\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("write SSH config: %v", err)
	}
	return path
}

// TestAddFormReportsVaultFailure is a regression test: the add form used to
// discard credential.SetPassword's error, so a failed vault write left the
// host saved but passwordless while the form reported success.
func TestAddFormReportsVaultFailure(t *testing.T) {
	dir := isolateSiteFormVault(t)
	cfgPath := writeTestSSHConfig(t, dir, "existing")
	blockVault(t, dir)
	credential.ResetStoreForTest() // re-open the vault against the blocked path

	form := NewAddForm("vaultfail", NewStyles(80), 80, 24, cfgPath)
	form.nameVal = "vaultfail"
	form.hostnameVal = "10.0.0.7"
	form.portVal = "22"
	form.identityVal = "" // the default id_rsa path does not exist in the isolated HOME
	form.passwordVal = "pw"

	result := form.submitForm()()
	msg, ok := result.(addFormSubmitMsg)
	if !ok {
		t.Fatalf("expected addFormSubmitMsg, got %T", result)
	}
	if msg.err == nil || !strings.Contains(msg.err.Error(), "failed to store password") {
		t.Fatalf("expected a vault-write error, got %v", msg.err)
	}

	// The host itself is still written; the error must tell the user that
	// only the password failed, not that the whole add was rolled back.
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read SSH config: %v", err)
	}
	if !strings.Contains(string(data), "Host vaultfail") {
		t.Errorf("host should still be saved after a vault failure; config:\n%s", data)
	}
}

func TestAddFormStoresPasswordWhenVaultWorks(t *testing.T) {
	dir := isolateSiteFormVault(t)
	cfgPath := writeTestSSHConfig(t, dir, "existing")

	form := NewAddForm("vaultok", NewStyles(80), 80, 24, cfgPath)
	form.nameVal = "vaultok"
	form.hostnameVal = "10.0.0.8"
	form.portVal = "22"
	form.identityVal = ""
	form.passwordVal = "pw"

	result := form.submitForm()()
	msg, ok := result.(addFormSubmitMsg)
	if !ok {
		t.Fatalf("expected addFormSubmitMsg, got %T", result)
	}
	if msg.err != nil {
		t.Fatalf("unexpected error: %v", msg.err)
	}
	if got, ok := credential.GetPassword("vaultok"); !ok || got != "pw" {
		t.Errorf("expected saved password, got %q (found=%v)", got, ok)
	}
}

// TestEditFormReportsRenameVaultFailure is a regression test: a rename whose
// credential migration failed was reported as a successful edit, leaving the
// saved password stranded under the old alias.
func TestEditFormReportsRenameVaultFailure(t *testing.T) {
	dir := isolateSiteFormVault(t)
	cfgPath := writeTestSSHConfig(t, dir, "old")
	if err := credential.SetPassword("old", "pw"); err != nil {
		t.Fatalf("seed password: %v", err)
	}
	blockVault(t, dir)
	credential.ResetStoreForTest()

	form, err := NewEditForm("old", NewStyles(80), 80, 24, cfgPath)
	if err != nil {
		t.Fatalf("new edit form: %v", err)
	}
	form.hostNamesVal = "new"

	result := form.submitEditForm()()
	msg, ok := result.(editFormSubmitMsg)
	if !ok {
		t.Fatalf("expected editFormSubmitMsg, got %T", result)
	}
	if msg.err == nil || !strings.Contains(msg.err.Error(), "failed to update stored passwords") {
		t.Fatalf("expected a credential-migration error, got %v", msg.err)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read SSH config: %v", err)
	}
	if !strings.Contains(string(data), "Host new") {
		t.Errorf("host rename should still be saved; config:\n%s", data)
	}
}

// TestEditFormReportsPasswordSaveFailure covers the other silent path: editing
// a host without a rename while entering a new password against a broken vault.
func TestEditFormReportsPasswordSaveFailure(t *testing.T) {
	dir := isolateSiteFormVault(t)
	cfgPath := writeTestSSHConfig(t, dir, "same")
	blockVault(t, dir)
	credential.ResetStoreForTest()

	form, err := NewEditForm("same", NewStyles(80), 80, 24, cfgPath)
	if err != nil {
		t.Fatalf("new edit form: %v", err)
	}
	form.passwordVal = "newpw"

	result := form.submitEditForm()()
	msg, ok := result.(editFormSubmitMsg)
	if !ok {
		t.Fatalf("expected editFormSubmitMsg, got %T", result)
	}
	if msg.err == nil || !strings.Contains(msg.err.Error(), "failed to update stored passwords") {
		t.Fatalf("expected a vault-write error, got %v", msg.err)
	}
}

func TestEditFormMigratesPasswordWhenVaultWorks(t *testing.T) {
	dir := isolateSiteFormVault(t)
	cfgPath := writeTestSSHConfig(t, dir, "old")
	if err := credential.SetPassword("old", "pw"); err != nil {
		t.Fatalf("seed password: %v", err)
	}

	form, err := NewEditForm("old", NewStyles(80), 80, 24, cfgPath)
	if err != nil {
		t.Fatalf("new edit form: %v", err)
	}
	form.hostNamesVal = "new"

	result := form.submitEditForm()()
	msg, ok := result.(editFormSubmitMsg)
	if !ok {
		t.Fatalf("expected editFormSubmitMsg, got %T", result)
	}
	if msg.err != nil {
		t.Fatalf("unexpected error: %v", msg.err)
	}
	if got, ok := credential.GetPassword("new"); !ok || got != "pw" {
		t.Errorf("password should follow the renamed host, got %q (found=%v)", got, ok)
	}
	if got, ok := credential.GetPassword("old"); ok {
		t.Errorf("stale password should be gone from the old alias, got %q", got)
	}
}
