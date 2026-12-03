package sftpconfig

import (
	"context"
	"errors"
	"net"
	"os"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestParseSSHGOutputProxyCommand(t *testing.T) {
	out := "hostname 10.0.0.5\nproxycommand nc -X connect -x proxy:1080 %h %p\n"
	r := parseSSHGOutput(out)
	if !r.proxyCommandSet || r.proxyCommand != "nc -X connect -x proxy:1080 %h %p" {
		t.Fatalf("proxycommand = %q (set=%v)", r.proxyCommand, r.proxyCommandSet)
	}

	// ssh -G prints "proxycommand none" when no external proxy is configured.
	r = parseSSHGOutput("hostname 10.0.0.5\nproxycommand none\n")
	if !r.proxyCommandSet {
		t.Fatal("proxycommand line should mark the field as present")
	}
	if normalizeProxyCommand(r.proxyCommand) != "" {
		t.Fatalf("proxycommand none should mean no proxy, got %q", r.proxyCommand)
	}
}

func TestExpandProxyCommand(t *testing.T) {
	eff := effectiveHost{hostname: "10.9.9.9", port: "2222", user: "alice"}
	got := expandProxyCommand("ssh -W %h:%p %r@%n %% %C", eff, "private")
	want := "ssh -W 10.9.9.9:2222 alice@private % 10.9.9.9:2222:alice"
	if got != want {
		t.Fatalf("expandProxyCommand = %q, want %q", got, want)
	}

	// A doubled percent stays literal even when followed by a token letter.
	if got := expandProxyCommand("%%h", eff, "private"); got != "%h" {
		t.Fatalf("%%%%h = %q, want %%h", got)
	}
}

// stubProxyCommandInstall records ProxyCommand launches and hands back a
// pipe-backed conn; the SSH handshake itself is stubbed by stubJumpDial.
func stubProxyCommandInstall(t *testing.T, commands *[]string) *proxyCommandConn {
	t.Helper()
	client, _ := net.Pipe()
	pc := &proxyCommandConn{stdin: client, stdout: client, stderr: &lockedBuffer{}}

	orig := startProxyCommand
	t.Cleanup(func() { startProxyCommand = orig })
	startProxyCommand = func(command string, _ effectiveHost, _ string) (*proxyCommandConn, error) {
		if command == "" {
			return nil, errors.New("empty ProxyCommand")
		}
		*commands = append(*commands, command)
		return pc, nil
	}
	return pc
}

func TestConnectWithAuthUsesProxyCommand(t *testing.T) {
	stubSSHG(t, map[string]string{
		"private": "hostname 10.9.9.9\nuser alice\nport 2222\nidentityagent none\nproxyjump none\nproxycommand ssh -W %h:%p bastion\n",
	})
	direct, through := stubJumpDial(t)

	commands := []string{}
	pc := stubProxyCommandInstall(t, &commands)

	client, err := ConnectWithAuth(context.Background(), "private", "", "", "")
	if err != nil {
		t.Fatalf("ConnectWithAuth error = %v", err)
	}
	if !reflect.DeepEqual(commands, []string{"ssh -W %h:%p bastion"}) {
		t.Fatalf("ProxyCommand launches = %v", commands)
	}
	if !reflect.DeepEqual(*direct, []string{}) {
		t.Fatalf("unexpected direct dials: %v", *direct)
	}
	if !reflect.DeepEqual(*through, []string{}) {
		t.Fatalf("unexpected jump-host dials: %v", *through)
	}
	// The child must be retained so Close() can reap it after the session.
	if client.proxyCmd != pc {
		t.Fatal("ProxyCommand child was not retained on the client")
	}
}

func TestConnectWithAuthProxyJumpWinsOverProxyCommand(t *testing.T) {
	stubSSHG(t, map[string]string{
		"private":         "hostname 10.9.9.9\nuser alice\nport 22\nidentityagent none\nproxyjump bastion.example\nproxycommand ssh -W %h:%p other\n",
		"bastion.example": "hostname 203.0.113.5\nuser jumpuser\nport 2222\nidentityagent none\n",
	})
	direct, through := stubJumpDial(t)

	commands := []string{}
	stubProxyCommandInstall(t, &commands)

	client, err := ConnectWithAuth(context.Background(), "private", "", "", "")
	if err != nil {
		t.Fatalf("ConnectWithAuth error = %v", err)
	}
	if !reflect.DeepEqual(*direct, []string{"203.0.113.5:2222"}) {
		t.Fatalf("direct dials = %v, want only the bastion", *direct)
	}
	if !reflect.DeepEqual(*through, []string{"10.9.9.9:22"}) {
		t.Fatalf("dials through bastion = %v, want the private target", *through)
	}
	if len(commands) != 0 {
		t.Fatalf("ProxyCommand must not run when ProxyJump is set: %v", commands)
	}
	if client.proxyCmd != nil {
		t.Fatal("ProxyCommand child should be nil on a ProxyJump connection")
	}
}

func TestConnectWithAuthProxyCommandFromCTTYParser(t *testing.T) {
	// When ssh -G is unavailable, ctty's own parser supplies ProxyCommand.
	orig := runSSHG
	t.Cleanup(func() { runSSHG = orig })
	runSSHG = func(string, string) ([]byte, error) { return nil, errors.New("ssh not installed") }

	dir := t.TempDir()
	configFile := dir + "/config"
	content := "Host private\n    HostName 10.9.9.9\n    User alice\n    Port 2222\n    ProxyCommand nc %h %p\n"
	if err := os.WriteFile(configFile, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	direct, through := stubJumpDial(t)
	commands := []string{}
	stubProxyCommandInstall(t, &commands)

	if _, err := ConnectWithAuth(context.Background(), "private", configFile, "", ""); err != nil {
		t.Fatalf("ConnectWithAuth error = %v", err)
	}
	if !reflect.DeepEqual(commands, []string{"nc %h %p"}) {
		t.Fatalf("ProxyCommand launches = %v", commands)
	}
	if len(*direct) != 0 || len(*through) != 0 {
		t.Fatalf("unexpected direct/jump dials: %v / %v", *direct, *through)
	}
}

func TestProxyCommandConnCloseIsIdempotent(t *testing.T) {
	client, server := net.Pipe()
	pc := &proxyCommandConn{stdin: client, stdout: client, stderr: &lockedBuffer{}}
	if err := pc.Close(); err != nil {
		t.Fatalf("first Close error = %v", err)
	}
	if err := pc.Close(); err != nil {
		t.Fatalf("second Close error = %v", err)
	}
	_ = server.Close()
}

func TestDialViaProxyCommandReportsChildOutput(t *testing.T) {
	orig := startProxyCommand
	t.Cleanup(func() { startProxyCommand = orig })
	startProxyCommand = func(string, effectiveHost, string) (*proxyCommandConn, error) {
		c, _ := net.Pipe()
		pc := &proxyCommandConn{stdin: c, stdout: c, stderr: &lockedBuffer{}}
		pc.stderr.Write([]byte("nc: command not found\n"))
		return pc, nil
	}

	origNewConn := newSSHClientConn
	t.Cleanup(func() { newSSHClientConn = origNewConn })
	newSSHClientConn = func(net.Conn, string, *ssh.ClientConfig) (ssh.Conn, <-chan ssh.NewChannel, <-chan *ssh.Request, error) {
		return nil, nil, nil, errors.New("handshake failed: EOF")
	}

	eff := effectiveHost{hostname: "10.9.9.9", port: "22", proxyCommand: "nc %h %p"}
	_, _, err := dialViaProxyCommand(context.Background(), eff, "private", &ssh.ClientConfig{})
	if err == nil || !strings.Contains(err.Error(), "nc: command not found") {
		t.Fatalf("expected child output in error, got %v", err)
	}
}

func TestJumpConnectErrorMarksProxySetupAndShortensAuth(t *testing.T) {
	inner := errors.New("ssh: handshake failed: ssh: unable to authenticate, attempted methods [none password], no supported methods remain")
	err := jumpConnectError("bastion", "bastion:22", inner)
	if !IsProxySetupError(err) {
		t.Fatal("jumpConnectError should be identifiable as a proxy setup error")
	}
	if strings.Contains(err.Error(), "unable to authenticate") {
		t.Fatalf("raw auth chain leaked into user-facing error: %v", err)
	}
	if !strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("expected a short auth hint, got %v", err)
	}
}
