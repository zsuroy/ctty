package ui

import (
	"errors"
	"testing"

	"github.com/zsuroy/ctty/internal/sftpconfig"
)

// A ProxyJump host's auth failure must go straight to the error page. If it
// is mistaken for a target-password request the user gets a password prompt,
// retries against the bastion, fails again, and sees two errors.
func TestConnectErrorMsgProxyJumpAuthGoesToErrorPage(t *testing.T) {
	m := &sftpFormModel{hostName: "private"}
	err := errors.New(`ProxyJump host bastion (bastion:22): authentication failed (check the jump host's saved credentials or identity file)`)

	// Sanity: the raw text still contains the phrase the old logic matched.
	wrapped := &sftpconfig.ProxySetupError{Host: "bastion", Err: err}
	if !sftpconfig.IsProxySetupError(wrapped) {
		t.Fatal("expected a proxy setup error")
	}

	msg := m.connectErrorMsg(wrapped)
	if _, ok := msg.(sftpErrorMsg); !ok {
		t.Fatalf("connectErrorMsg = %T, want sftpErrorMsg (error page), not a password prompt", msg)
	}
}

// A bare jump-connect error built by sftpconfig must be recognized too.
func TestConnectErrorMsgWrappedJumpError(t *testing.T) {
	m := &sftpFormModel{hostName: "private"}
	inner := errors.New("ssh: handshake failed: ssh: unable to authenticate, attempted methods [none password], no supported methods remain")
	err := &sftpconfig.ProxySetupError{Host: "bastion", Err: inner}

	msg := m.connectErrorMsg(err)
	if _, ok := msg.(sftpErrorMsg); !ok {
		t.Fatalf("connectErrorMsg = %T, want sftpErrorMsg", msg)
	}
}

// The target host's own auth failure must still prompt for a password.
func TestConnectErrorMsgTargetAuthStillPromptsPassword(t *testing.T) {
	m := &sftpFormModel{hostName: "private"}
	err := errors.New("failed to connect to 10.9.9.9:22: ssh: handshake failed: ssh: unable to authenticate, attempted methods [none password], no supported methods remain")

	msg := m.connectErrorMsg(err)
	if _, ok := msg.(sftpPasswordPromptMsg); !ok {
		t.Fatalf("connectErrorMsg = %T, want sftpPasswordPromptMsg for the target host", msg)
	}
}

// An encrypted identity file must still prompt for its passphrase, even when
// it comes from a jump host (the error unwraps through ProxySetupError).
func TestConnectErrorMsgJumpPassphraseStillPrompts(t *testing.T) {
	m := &sftpFormModel{hostName: "private"}
	inner := &sftpconfig.PassphraseRequiredError{Path: "/keys/bastion"}
	err := &sftpconfig.ProxySetupError{Host: "bastion", Err: inner}

	msg := m.connectErrorMsg(err)
	if _, ok := msg.(sftpPassphrasePromptMsg); !ok {
		t.Fatalf("connectErrorMsg = %T, want sftpPassphrasePromptMsg", msg)
	}
}
