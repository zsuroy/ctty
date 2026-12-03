package sftpconfig

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"path/filepath"
	"runtime"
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
		client, err := dialSSH(context.Background(), "tcp", addr, cfg)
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
		cc, _, _, err := clientConnWithTimeout(context.Background(), conn, addr, cfg, timeout)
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
	client, err := dialSSH(context.Background(), "tcp", addr, cfg)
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
		client, jumps, err := dialViaJumpHosts(context.Background(), hops, silent, cfg, "", "")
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

func TestDialSSH_CancelDuringSilentHandshake(t *testing.T) {
	addr := startSilentListener(t)
	// A long timeout proves the return came from the cancel, not the watchdog.
	timeout := 10 * time.Second
	cfg := &ssh.ClientConfig{
		User:            "alice",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         timeout,
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(150*time.Millisecond, cancel)
	defer cancel()

	start := time.Now()
	err := waitErr(t, 3*time.Second, func() error {
		client, err := dialSSH(ctx, "tcp", addr, cfg)
		if client != nil {
			_ = client.Close()
		}
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if strings.Contains(err.Error(), "timed out") {
		t.Fatalf("a cancel must not read as a timeout: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("cancel took %v, want well under the %v timeout", elapsed, timeout)
	}
}

func TestClientConnWithTimeout_CancelWithoutDeadlineSupport(t *testing.T) {
	addr := startSilentListener(t)
	raw, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	conn := noDeadlineConn{raw}
	cfg := &ssh.ClientConfig{User: "alice", HostKeyCallback: ssh.InsecureIgnoreHostKey()}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(150*time.Millisecond, cancel)
	defer cancel()

	err = waitErr(t, 3*time.Second, func() error {
		cc, _, _, err := clientConnWithTimeout(ctx, conn, addr, cfg, 10*time.Second)
		if cc != nil {
			_ = cc.Close()
		}
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

func TestDialSSH_AlreadyCanceledContext(t *testing.T) {
	addr := startSilentListener(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := waitErr(t, 2*time.Second, func() error {
		_, err := dialSSH(ctx, "tcp", addr, &ssh.ClientConfig{Timeout: time.Second})
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

func jumpHostFor(t *testing.T, bastion string) []jumpHost {
	t.Helper()
	host, port, err := net.SplitHostPort(bastion)
	if err != nil {
		t.Fatalf("split bastion addr: %v", err)
	}
	return []jumpHost{{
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
}

func TestDialViaJumpHosts_CancelDuringTargetHandshake(t *testing.T) {
	silent := startSilentListener(t)
	sessionDone := make(chan struct{})
	bastion := startTestSSHServer(t, func(conn ssh.Conn, chans <-chan ssh.NewChannel, reqs <-chan *ssh.Request) {
		defer close(sessionDone)
		forwardDirectTCPIP(silent)(conn, chans, reqs)
	})
	cfg := &ssh.ClientConfig{User: "alice", HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 10 * time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(400*time.Millisecond, cancel)
	defer cancel()

	start := time.Now()
	err := waitErr(t, 4*time.Second, func() error {
		client, jumps, err := dialViaJumpHosts(ctx, jumpHostFor(t, bastion), silent, cfg, "", "")
		if client != nil {
			_ = client.Close()
		}
		for _, j := range jumps {
			_ = j.Close()
		}
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("cancel took %v", elapsed)
	}
	select {
	case <-sessionDone:
	case <-time.After(2 * time.Second):
		t.Fatal("bastion session stayed open after cancel; jump client leaked")
	}
}

func TestDialThroughClient_CancelAndTimeoutOnSilentChannelOpen(t *testing.T) {
	orig := dialViaClient
	t.Cleanup(func() { dialViaClient = orig })
	release := make(chan struct{})
	dialViaClient = func(*ssh.Client, string) (net.Conn, error) {
		<-release // a bastion that never answers the channel open
		c, _ := net.Pipe()
		return c, nil
	}
	defer close(release)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	err := waitErr(t, 2*time.Second, func() error {
		_, err := dialThroughClient(ctx, nil, "10.9.9.9:22", 10*time.Second)
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: error = %v, want context.Canceled", err)
	}

	err = waitErr(t, 3*time.Second, func() error {
		_, err := dialThroughClient(context.Background(), nil, "10.9.9.9:22", 300*time.Millisecond)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("timeout: error = %v, want a timed out error", err)
	}
}

func TestParseConnectTimeout(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
	}{
		{"", 0},
		{"none", 0},
		{"NONE", 0},
		{"0", 0},
		{"-5", 0},
		{"abc", 0},
		{"10x", 0},
		{"1.5", 0},
		{"7", 7 * time.Second},
		{" 7 ", 7 * time.Second},
		{"30s", 30 * time.Second},
		{"1m", time.Minute},
		{"1m30s", 90 * time.Second},
		{"2h", 2 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := ParseConnectTimeout(tt.in); got != tt.want {
				t.Fatalf("ParseConnectTimeout(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestConnectTimeoutResolution(t *testing.T) {
	// Default when unset, zero or invalid.
	if got := (effectiveHost{}).timeoutOrDefault(); got != 15*time.Second {
		t.Fatalf("unset timeout = %v, want 15s", got)
	}
	if got := (effectiveHost{connectTimeout: -1}).timeoutOrDefault(); got != 15*time.Second {
		t.Fatalf("negative timeout = %v, want 15s", got)
	}

	// ssh -G output: seconds, and "none" (printed when unset).
	if g := parseSSHGOutput("hostname h\nconnecttimeout 7\n"); !g.connectTimeoutSet || g.connectTimeout != 7*time.Second {
		t.Fatalf("ssh -G connecttimeout 7 = %v set=%v", g.connectTimeout, g.connectTimeoutSet)
	}
	if g := parseSSHGOutput("hostname h\nconnecttimeout none\n"); !g.connectTimeoutSet || g.connectTimeout != 0 {
		t.Fatalf("ssh -G connecttimeout none = %v set=%v", g.connectTimeout, g.connectTimeoutSet)
	}

	// ctty's own parser (Options lines) when ssh -G is unavailable.
	var eff effectiveHost
	applyOptionsHostKeySettings(&eff, "Compression yes\nConnectTimeout 9")
	if eff.connectTimeout != 9*time.Second {
		t.Fatalf("Options ConnectTimeout = %v, want 9s", eff.connectTimeout)
	}

	// ssh -G is authoritative: "none" clears a stale parser value.
	eff = effectiveHost{connectTimeout: 9 * time.Second}
	applyHostKeySettings(&eff, parseSSHGOutput("connecttimeout none\n"))
	if eff.connectTimeout != 0 {
		t.Fatalf("ssh -G none must clear the parser value, got %v", eff.connectTimeout)
	}

	// Precedence: CLI/ctx override beats ConnectTimeout, which beats default.
	eff = effectiveHost{connectTimeout: 9 * time.Second}
	if got := applyConnectTimeoutOverride(context.Background(), eff).timeoutOrDefault(); got != 9*time.Second {
		t.Fatalf("no override = %v, want the host's 9s", got)
	}
	ctx := WithConnectTimeout(context.Background(), 3*time.Second)
	if got := applyConnectTimeoutOverride(ctx, eff).timeoutOrDefault(); got != 3*time.Second {
		t.Fatalf("override = %v, want 3s", got)
	}
	if got := applyConnectTimeoutOverride(WithConnectTimeout(context.Background(), 0), effectiveHost{}).timeoutOrDefault(); got != 15*time.Second {
		t.Fatalf("zero override = %v, want default 15s", got)
	}

	// buildSSHConfig carries it into ssh.ClientConfig.Timeout.
	eff = effectiveHost{hostname: "h", port: "22", connectTimeout: 4 * time.Second, strictHostKeyChecking: "no"}
	cfg, err := buildSSHConfig("h", eff, nil)
	if err != nil {
		t.Fatalf("buildSSHConfig: %v", err)
	}
	if cfg.Timeout != 4*time.Second {
		t.Fatalf("ClientConfig.Timeout = %v, want 4s", cfg.Timeout)
	}
	cfg, err = buildSSHConfig("h", effectiveHost{hostname: "h", port: "22", strictHostKeyChecking: "no"}, nil)
	if err != nil {
		t.Fatalf("buildSSHConfig: %v", err)
	}
	if cfg.Timeout != 15*time.Second {
		t.Fatalf("default ClientConfig.Timeout = %v, want 15s", cfg.Timeout)
	}
}

func silentHostSSHG(addr, extra string) string {
	host, port, _ := net.SplitHostPort(addr)
	return "hostname " + host + "\nuser alice\nport " + port + "\nidentityagent none\nstricthostkeychecking no\nproxyjump none\nproxycommand none\n" + extra
}

func TestConnectWithAuth_HonorsConfigConnectTimeout(t *testing.T) {
	addr := startSilentListener(t)
	stubSSHG(t, map[string]string{"silent": silentHostSSHG(addr, "connecttimeout 1\n")})

	start := time.Now()
	err := waitErr(t, 5*time.Second, func() error {
		_, err := ConnectWithAuth(context.Background(), "silent", "", "", "")
		return err
	})
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "timed out after 1s") {
		t.Fatalf("error = %v, want a handshake timeout after 1s", err)
	}
	if elapsed < 800*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("timed out after %v, want about 1s", elapsed)
	}
}

func TestConnectWithAuth_OverrideBeatsConfigConnectTimeout(t *testing.T) {
	addr := startSilentListener(t)
	stubSSHG(t, map[string]string{"silent": silentHostSSHG(addr, "connecttimeout 30\n")})

	ctx := WithConnectTimeout(context.Background(), 700*time.Millisecond)
	start := time.Now()
	err := waitErr(t, 5*time.Second, func() error {
		_, err := ConnectWithAuth(ctx, "silent", "", "", "")
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("error = %v, want a handshake timeout", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("took %v; the 30s config value must not apply", elapsed)
	}
}

func TestConnectWithAuth_CancelIsCanceledNotTimeout(t *testing.T) {
	addr := startSilentListener(t)
	stubSSHG(t, map[string]string{"silent": silentHostSSHG(addr, "connecttimeout 30\n")})

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	defer cancel()

	start := time.Now()
	err := waitErr(t, 5*time.Second, func() error {
		_, err := ConnectWithAuth(ctx, "silent", "", "", "")
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if strings.Contains(err.Error(), "timed out") || strings.Contains(err.Error(), "unable to authenticate") {
		t.Fatalf("cancel must not read as a timeout or auth failure: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("cancel took %v, want well under the 30s timeout", elapsed)
	}
}

func TestConnectWithAuth_CancelKillsProxyCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell ProxyCommand")
	}
	stubSSHG(t, map[string]string{"viaproxy": "hostname 10.9.9.9\nuser alice\nport 22\nidentityagent none\nstricthostkeychecking no\nproxyjump none\nproxycommand exec sleep 60\nconnecttimeout 30\n"})

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	defer cancel()

	start := time.Now()
	err := waitErr(t, 5*time.Second, func() error {
		_, err := ConnectWithAuth(ctx, "viaproxy", "", "", "")
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("cancel took %v; the ProxyCommand child should be killed at once", elapsed)
	}
}

func TestConnectWithAuth_AlreadyCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := ConnectWithAuth(ctx, "anything", "", "", "")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}
