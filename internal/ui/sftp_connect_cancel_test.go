package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func silentSFTPConfig(t *testing.T, connectTimeout string) (configFile string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(io.Discard, c)
			}(c)
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())

	dir := t.TempDir()
	configFile = filepath.Join(dir, "config")
	body := fmt.Sprintf(`Host silent
  HostName 127.0.0.1
  Port %s
  User alice
  IdentityAgent none
  IdentityFile %s
  StrictHostKeyChecking no
  UserKnownHostsFile %s
  ConnectTimeout %s
`, port, filepath.Join(dir, "no-such-key"), filepath.Join(dir, "known_hosts"), connectTimeout)
	if err := os.WriteFile(configFile, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return configFile
}

func runCmdWithin(t *testing.T, cmd tea.Cmd, d time.Duration) tea.Msg {
	t.Helper()
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		return msg
	case <-time.After(d):
		t.Fatal("connect command did not return in time")
		return nil
	}
}

// Esc, q and Ctrl+C on the "Connecting SFTP..." screen must abort the dial
// and handshake at once and return to the host list, not wait for the
// ConnectTimeout.
func TestSFTPConnectingCancelKeys(t *testing.T) {
	keys := map[string]tea.KeyMsg{
		"esc":    {Type: tea.KeyEsc},
		"q":      {Type: tea.KeyRunes, Runes: []rune("q")},
		"ctrl+c": {Type: tea.KeyCtrlC},
	}
	for name, key := range keys {
		t.Run(name, func(t *testing.T) {
			cfg := silentSFTPConfig(t, "30")
			m := NewSFTPForm(NewStyles(80), 80, 24, "silent", cfg)
			connect := m.connectCmd()
			if !m.connecting() {
				t.Fatal("form should be on the connecting screen")
			}

			result := make(chan tea.Msg, 1)
			go func() { result <- connect() }()
			time.Sleep(200 * time.Millisecond) // let the dial reach the silent handshake

			start := time.Now()
			_, cmd := m.Update(key)
			if cmd == nil {
				t.Fatalf("%s while connecting returned no command", name)
			}
			if _, ok := cmd().(sftpDoneMsg); !ok {
				t.Fatalf("%s while connecting must return to the host list (sftpDoneMsg)", name)
			}

			select {
			case msg := <-result:
				switch msg.(type) {
				case sftpConnectCanceledMsg:
				default:
					t.Fatalf("connect result = %T, want sftpConnectCanceledMsg (no password prompt, no error page)", msg)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("connect kept running after the cancel key")
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Fatalf("cancel took %v, want well under the 30s ConnectTimeout", elapsed)
			}
		})
	}
}

// Without a cancel the same silent host times out at the configured
// ConnectTimeout and lands on the error page, not a password prompt.
func TestSFTPConnectUsesConfigConnectTimeout(t *testing.T) {
	cfg := silentSFTPConfig(t, "1")
	m := NewSFTPForm(NewStyles(80), 80, 24, "silent", cfg)

	start := time.Now()
	msg := runCmdWithin(t, m.connectCmd(), 5*time.Second)
	em, ok := msg.(sftpErrorMsg)
	if !ok {
		t.Fatalf("connect result = %T, want sftpErrorMsg", msg)
	}
	if elapsed := time.Since(start); elapsed < 800*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("timed out after %v, want about 1s (ConnectTimeout 1)", elapsed)
	}
	if em.err == nil {
		t.Fatal("expected a timeout error")
	}
}

func TestSFTPConnectTimeoutOverrideField(t *testing.T) {
	cfg := silentSFTPConfig(t, "30")
	m := NewSFTPForm(NewStyles(80), 80, 24, "silent", cfg)
	m.connectTimeout = 700 * time.Millisecond // --connect-timeout

	start := time.Now()
	msg := runCmdWithin(t, m.connectCmd(), 5*time.Second)
	if _, ok := msg.(sftpErrorMsg); !ok {
		t.Fatalf("connect result = %T, want sftpErrorMsg", msg)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("took %v; --connect-timeout must beat the 30s config value", elapsed)
	}
}

func TestConnectErrorMsgCanceledNeverPrompts(t *testing.T) {
	m := &sftpFormModel{hostName: "h"}
	err := fmt.Errorf("failed to connect: %w", context.Canceled)
	if _, ok := m.connectErrorMsg(err).(sftpConnectCanceledMsg); !ok {
		t.Fatalf("connectErrorMsg(canceled) = %T, want sftpConnectCanceledMsg", m.connectErrorMsg(err))
	}
	// A cancel that raced to a real auth error text still must not re-prompt.
	if _, ok := m.connectErrorMsg(errors.Join(context.Canceled, errors.New("unable to authenticate"))).(sftpConnectCanceledMsg); !ok {
		t.Fatal("canceled + auth text must still be a cancel")
	}
}

func TestSFTPCancelKeysOnlyWhileConnecting(t *testing.T) {
	m := NewSFTPForm(NewStyles(80), 80, 24, "silent", "")
	m.loading = false
	called := false
	m.connectCancel = func() { called = true }
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if called {
		t.Fatal("Ctrl+C outside the connecting screen must not cancel a connect")
	}
}
