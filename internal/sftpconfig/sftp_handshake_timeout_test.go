package sftpconfig

import (
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func startSilentListener(t *testing.T) string {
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
	return ln.Addr().String()
}

func testSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	return signer
}

func startTestSSHServer(t *testing.T, handle func(ssh.Conn, <-chan ssh.NewChannel, <-chan *ssh.Request)) string {
	t.Helper()
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(testSigner(t))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			nconn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(nconn net.Conn) {
				sconn, chans, reqs, err := ssh.NewServerConn(nconn, cfg)
				if err != nil {
					_ = nconn.Close()
					return
				}
				if handle != nil {
					handle(sconn, chans, reqs)
					return
				}
				defer sconn.Close()
				go ssh.DiscardRequests(reqs)
				for ch := range chans {
					_ = ch.Reject(ssh.Prohibited, "")
				}
			}(nconn)
		}
	}()
	return ln.Addr().String()
}

func forwardDirectTCPIP(dest string) func(ssh.Conn, <-chan ssh.NewChannel, <-chan *ssh.Request) {
	return func(conn ssh.Conn, chans <-chan ssh.NewChannel, reqs <-chan *ssh.Request) {
		defer conn.Close()
		go ssh.DiscardRequests(reqs)
		for newCh := range chans {
			if newCh.ChannelType() != "direct-tcpip" {
				_ = newCh.Reject(ssh.UnknownChannelType, "")
				continue
			}
			ch, chReqs, err := newCh.Accept()
			if err != nil {
				continue
			}
			go ssh.DiscardRequests(chReqs)
			go func(ch ssh.Channel) {
				defer ch.Close()
				c, err := net.Dial("tcp", dest)
				if err != nil {
					return
				}
				defer c.Close()
				go func() {
					_, _ = io.Copy(c, ch)
					_ = c.Close()
				}()
				_, _ = io.Copy(ch, c)
			}(ch)
		}
	}
}

type noDeadlineConn struct{ net.Conn }

func (c noDeadlineConn) SetDeadline(time.Time) error      { return nil }
func (c noDeadlineConn) SetReadDeadline(time.Time) error  { return nil }
func (c noDeadlineConn) SetWriteDeadline(time.Time) error { return nil }

func waitErr(t *testing.T, timeout time.Duration, fn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(timeout):
		t.Fatal("operation hung past the handshake timeout")
		return nil
	}
}

func TestDialSSH_SilentPeerTimesOut(t *testing.T) {
	addr := startSilentListener(t)
	timeout := 400 * time.Millisecond
	cfg := &ssh.ClientConfig{
		User:            "alice",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         timeout,
	}

	err := waitErr(t, timeout+2*time.Second, func() error {
		client, err := dialSSH("tcp", addr, cfg)
		if client != nil {
			_ = client.Close()
		}
		return err
	})
	if err == nil {
		t.Fatal("expected a handshake timeout, got nil")
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("error = %v, want a handshake timeout", err)
	}
}

func TestClientConnWithTimeout_SilentPeerWithoutDeadline(t *testing.T) {
	addr := startSilentListener(t)
	raw, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	conn := noDeadlineConn{raw}

	timeout := 400 * time.Millisecond
	cfg := &ssh.ClientConfig{
		User:            "alice",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         timeout,
	}
	err = waitErr(t, timeout+2*time.Second, func() error {
		cc, _, _, err := clientConnWithTimeout(conn, addr, cfg, timeout)
		if cc != nil {
			_ = cc.Close()
		}
		return err
	})
	if err == nil {
		t.Fatal("expected a handshake timeout, got nil")
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("error = %v, want a handshake timeout (watchdog should close a conn that ignores deadlines)", err)
	}
}

func TestDialSSH_ClearsDeadlineAfterHandshake(t *testing.T) {
	addr := startTestSSHServer(t, nil)
	timeout := 300 * time.Millisecond
	cfg := &ssh.ClientConfig{
		User:            "alice",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         timeout,
	}
	client, err := dialSSH("tcp", addr, cfg)
	if err != nil {
		t.Fatalf("dialSSH: %v", err)
	}
	defer client.Close()

	time.Sleep(timeout + 200*time.Millisecond)
	if _, _, err := client.SendRequest("keepalive@openssh.com", true, nil); err != nil {
		t.Fatalf("conn died after handshake timeout elapsed (deadline not cleared?): %v", err)
	}
}

func TestDialViaJumpHosts_SilentTargetTimesOutAndClosesHops(t *testing.T) {
	silent := startSilentListener(t)
	sessionDone := make(chan struct{})
	bastion := startTestSSHServer(t, func(conn ssh.Conn, chans <-chan ssh.NewChannel, reqs <-chan *ssh.Request) {
		defer close(sessionDone)
		forwardDirectTCPIP(silent)(conn, chans, reqs)
	})

	host, port, err := net.SplitHostPort(bastion)
	if err != nil {
		t.Fatalf("split bastion addr: %v", err)
	}
	hops := []jumpHost{{
		name: "bastion",
		eff: effectiveHost{
			hostname:              host,
			port:                  port,
			user:                  "jump",
			identityAgent:         "none",
			identityFiles:         []string{filepath.Join(t.TempDir(), "no-such-key")},
			strictHostKeyChecking: "no",
		},
	}}

	timeout := 400 * time.Millisecond
	cfg := &ssh.ClientConfig{
		User:            "alice",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         timeout,
	}

	err = waitErr(t, timeout+3*time.Second, func() error {
		client, jumps, err := dialViaJumpHosts(hops, silent, cfg, "", "")
		if client != nil {
			_ = client.Close()
		}
		for _, j := range jumps {
			_ = j.Close()
		}
		return err
	})
	if err == nil {
		t.Fatal("expected a handshake timeout through the bastion, got nil")
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("error = %v, want a handshake timeout", err)
	}

	select {
	case <-sessionDone:
	case <-time.After(2 * time.Second):
		t.Fatal("bastion session stayed open; jump client was not closed after the target handshake timed out")
	}
}
