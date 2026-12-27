package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/zsuroy/ctty/internal/credential"
	"github.com/zsuroy/ctty/internal/ftpclient"
	"github.com/zsuroy/ctty/internal/ftpcred"
	"github.com/zsuroy/ctty/internal/webdavclient"
	"github.com/zsuroy/ctty/internal/webdavcred"
)

// TestFTPPromptedPasswordSavedOnlyAfterLogin is a regression test: entering a
// password at the prompt used to write it to the vault BEFORE the connection
// was attempted, so a typo (or a failed login for any reason) permanently
// replaced a good saved password with a bad one and broke auto-login on every
// later visit. A prompted password must be stored only after login succeeds.
func TestFTPPromptedPasswordSavedOnlyAfterLogin(t *testing.T) {
	isolateSiteFormVault(t)
	m := NewFTPForm(NewStyles(100), 100, 30, "trial")
	m.mode = ftpPasswordInput
	m.lineInput.SetValue("wrong-password")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter}) // queues the connect command

	if pw, ok := ftpcred.GetPassword("trial"); ok {
		t.Fatalf("prompted password persisted before login succeeded: %q", pw)
	}

	// A successful login stores the password that was actually accepted.
	m.Update(ftpConnectedMsg{client: &ftpclient.Client{}})
	if pw, ok := ftpcred.GetPassword("trial"); !ok || pw != "wrong-password" {
		t.Fatalf("password after successful login = %q,%v, want wrong-password,true", pw, ok)
	}
}

// TestFTPConnectedVaultWriteFailureReported checks that a failed vault write
// after a successful FTP login is surfaced instead of silently leaving the
// session connected with no password saved for next time.
func TestFTPConnectedVaultWriteFailureReported(t *testing.T) {
	dir := isolateSiteFormVault(t)
	m := NewFTPForm(NewStyles(100), 100, 30, "trial")
	m.password = "pw"
	blockVault(t, dir)
	credential.ResetStoreForTest()

	m.Update(ftpConnectedMsg{client: &ftpclient.Client{}})
	if !strings.Contains(m.statusMsg, "failed to save password") {
		t.Fatalf("FTP vault write failure not reported, status = %q", m.statusMsg)
	}
}

// TestWebDAVConnectedVaultWriteFailureReported is the WebDAV counterpart: the
// connected handler ignored the SetPassword error entirely, so a failed write
// looked like a normal connection and no password was kept for next time.
func TestWebDAVConnectedVaultWriteFailureReported(t *testing.T) {
	dir := isolateSiteFormVault(t)
	m := NewWebDAVForm(NewStyles(100), 100, 30, "trial")
	m.password = "pw"
	blockVault(t, dir)
	credential.ResetStoreForTest()

	m.Update(webdavConnectedMsg{client: &webdavclient.Client{}})
	if !strings.Contains(m.statusMsg, "failed to save password") {
		t.Fatalf("WebDAV vault write failure not reported, status = %q", m.statusMsg)
	}
}

// TestWebDAVConnectedStoresPasswordOnSuccess guards the normal path: the
// accepted password is still saved and the connected status still shown.
func TestWebDAVConnectedStoresPasswordOnSuccess(t *testing.T) {
	isolateSiteFormVault(t)
	m := NewWebDAVForm(NewStyles(100), 100, 30, "trial")
	m.password = "good-password"
	m.Update(webdavConnectedMsg{client: &webdavclient.Client{}})
	if pw, ok := webdavcred.GetPassword("trial"); !ok || pw != "good-password" {
		t.Fatalf("saved password = %q,%v, want good-password,true", pw, ok)
	}
	if strings.Contains(m.statusMsg, "failed to save password") {
		t.Fatalf("unexpected vault warning on success: %q", m.statusMsg)
	}
}
