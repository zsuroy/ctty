package sftpconfig

import (
	"context"
	"errors"
	"net"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestParseSSHGOutputProxyJump(t *testing.T) {
	out := "hostname 10.0.0.5\nuser alice\nport 2222\nidentityagent none\nproxyjump bastion.example\n"
	r := parseSSHGOutput(out)
	if r.proxyJump != "bastion.example" {
		t.Fatalf("proxyjump = %q, want bastion.example", r.proxyJump)
	}

	// OpenSSH always prints "proxyjump none" when no jump is configured.
	r = parseSSHGOutput("hostname 10.0.0.5\nproxyjump none\n")
	if normalizeProxyJump(r.proxyJump) != "" {
		t.Fatalf("proxyjump none should mean no jump, got %q", r.proxyJump)
	}
}

func TestParseJumpSpec(t *testing.T) {
	tests := []struct {
		spec                   string
		name, user, host, port string
		wantErr                bool
	}{
		{spec: "bastion", name: "bastion", host: "bastion"},
		{spec: "jump@example.com", name: "example.com", user: "jump", host: "example.com"},
		{spec: "jump@example.com:2222", name: "example.com", user: "jump", host: "example.com", port: "2222"},
		{spec: "[2001:db8::1]", name: "2001:db8::1", host: "2001:db8::1"},
		{spec: "jump@[2001:db8::1]:2222", name: "2001:db8::1", user: "jump", host: "2001:db8::1", port: "2222"},
		{spec: "", wantErr: true},
		{spec: "[2001:db8::1", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.spec, func(t *testing.T) {
			name, user, host, port, err := parseJumpSpec(tc.spec)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("parseJumpSpec(%q) error = %v", tc.spec, err)
			}
			if name != tc.name || user != tc.user || host != tc.host || port != tc.port {
				t.Fatalf("parseJumpSpec(%q) = (%q,%q,%q,%q), want (%q,%q,%q,%q)",
					tc.spec, name, user, host, port, tc.name, tc.user, tc.host, tc.port)
			}
		})
	}
}

// stubSSHG makes runSSHG return canned ssh -G output per queried host.
func stubSSHG(t *testing.T, outputs map[string]string) {
	t.Helper()
	orig := runSSHG
	t.Cleanup(func() { runSSHG = orig })
	runSSHG = func(hostName, _ string) ([]byte, error) {
		out, ok := outputs[hostName]
		if !ok {
			return nil, errors.New("host not found: " + hostName)
		}
		return []byte(out), nil
	}
}

func TestResolveJumpChainNestedAndMultiple(t *testing.T) {
	stubSSHG(t, map[string]string{
		"10.0.0.1": "hostname 10.0.0.1\nidentityagent none\nproxyjump 10.0.0.9:2222\n",
		"10.0.0.9": "hostname 10.0.0.9\nidentityagent none\n",
		"10.0.0.2": "hostname 10.0.0.2\nidentityagent none\n",
	})

	chain, err := resolveJumpChain("jump-user@10.0.0.1:2201,10.0.0.2", "", map[string]bool{"10.9.9.9:22": true})
	if err != nil {
		t.Fatalf("resolveJumpChain error = %v", err)
	}

	var got []string
	for _, hop := range chain {
		got = append(got, net.JoinHostPort(hop.eff.hostname, hop.eff.port)+"/"+hop.eff.user)
	}
	want := []string{"10.0.0.9:2222/", "10.0.0.1:2201/jump-user", "10.0.0.2:22/"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("chain = %v, want %v", got, want)
	}
}

func TestResolveJumpChainDetectsLoop(t *testing.T) {
	stubSSHG(t, map[string]string{
		"10.0.0.1": "hostname 10.0.0.1\nidentityagent none\nproxyjump 10.0.0.1:22\n",
	})

	_, err := resolveJumpChain("10.0.0.1", "", map[string]bool{"10.0.0.1:22": true})
	if err == nil || !strings.Contains(err.Error(), "loop") {
		t.Fatalf("expected ProxyJump loop error, got %v", err)
	}
}

func stubJumpDial(t *testing.T) (dialed *[]string, via *[]string) {
	t.Helper()

	direct := []string{}
	through := []string{}

	origDial := sshDial
	t.Cleanup(func() { sshDial = origDial })
	sshDial = func(_ context.Context, _, addr string, _ *ssh.ClientConfig) (*ssh.Client, error) {
		direct = append(direct, addr)
		return &ssh.Client{}, nil
	}

	origVia := dialViaClient
	t.Cleanup(func() { dialViaClient = origVia })
	dialViaClient = func(_ *ssh.Client, addr string) (net.Conn, error) {
		through = append(through, addr)
		client, _ := net.Pipe()
		return client, nil
	}

	origNewConn := newSSHClientConn
	t.Cleanup(func() { newSSHClientConn = origNewConn })
	newSSHClientConn = func(net.Conn, string, *ssh.ClientConfig) (ssh.Conn, <-chan ssh.NewChannel, <-chan *ssh.Request, error) {
		return nil, nil, nil, nil
	}

	origNewClient := newSSHClient
	t.Cleanup(func() { newSSHClient = origNewClient })
	newSSHClient = func(ssh.Conn, <-chan ssh.NewChannel, <-chan *ssh.Request) *ssh.Client {
		return &ssh.Client{}
	}

	return &direct, &through
}

func TestConnectWithAuthUsesProxyJump(t *testing.T) {
	stubSSHG(t, map[string]string{
		"private":         "hostname 10.9.9.9\nuser alice\nport 22\nidentityagent none\nproxyjump bastion.example\n",
		"bastion.example": "hostname 203.0.113.5\nuser jumpuser\nport 2222\nidentityagent none\n",
	})
	direct, through := stubJumpDial(t)

	client, err := ConnectWithAuth(context.Background(), "private", "", "", "")
	if err != nil {
		t.Fatalf("ConnectWithAuth error = %v", err)
	}
	if client == nil {
		t.Fatal("expected a client")
	}

	if !reflect.DeepEqual(*direct, []string{"203.0.113.5:2222"}) {
		t.Fatalf("direct dials = %v, want only the bastion", *direct)
	}
	if !reflect.DeepEqual(*through, []string{"10.9.9.9:22"}) {
		t.Fatalf("dials through bastion = %v, want the private target", *through)
	}
	if len(client.jumpClients) != 1 {
		t.Fatalf("jumpClients = %d, want 1 so the bastion stays alive", len(client.jumpClients))
	}
}

func TestConnectWithAuthWithoutProxyJumpStaysDirect(t *testing.T) {
	stubSSHG(t, map[string]string{
		"public": "hostname 203.0.113.9\nuser alice\nport 22\nidentityagent none\nproxyjump none\n",
	})
	direct, through := stubJumpDial(t)

	if _, err := ConnectWithAuth(context.Background(), "public", "", "", ""); err != nil {
		t.Fatalf("ConnectWithAuth error = %v", err)
	}

	if !reflect.DeepEqual(*direct, []string{"203.0.113.9:22"}) {
		t.Fatalf("direct dials = %v, want the target itself", *direct)
	}
	if len(*through) != 0 {
		t.Fatalf("unexpected dials through a jump host: %v", *through)
	}
}
