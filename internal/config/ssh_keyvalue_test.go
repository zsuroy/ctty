package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ctty's own writers emit ProxyCommand (and several update-path options) in
// OpenSSH's valid "Keyword=value" form. The parser used to split only on
// whitespace, so "proxycommand=ssh" was an unknown key and the value landed in
// Options; the typed field came back empty on every read. These tests pin both
// spellings so a saved jump command survives add/edit/read round-trips.

func TestParseSSHConfigKeyValueProxyCommand(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	content := `Host jumpbox
    HostName 10.0.0.9
    User root
    ProxyCommand=ssh -W %h:%p bastion
`
	if err := os.WriteFile(cfg, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	host, err := GetSSHHostFromFile("jumpbox", cfg)
	if err != nil {
		t.Fatalf("GetSSHHostFromFile: %v", err)
	}
	const want = "ssh -W %h:%p bastion"
	if host.ProxyCommand != want {
		t.Fatalf("ProxyCommand = %q, want %q (Options=%q)", host.ProxyCommand, want, host.Options)
	}
	if strings.Contains(host.Options, "ProxyCommand") {
		t.Fatalf("ProxyCommand leaked into Options: %q", host.Options)
	}
}

func TestParseSSHConfigSpaceProxyCommand(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	content := `Host jumpbox
    HostName 10.0.0.9
    ProxyCommand ssh -W %h:%p bastion
`
	if err := os.WriteFile(cfg, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	host, err := GetSSHHostFromFile("jumpbox", cfg)
	if err != nil {
		t.Fatalf("GetSSHHostFromFile: %v", err)
	}
	if host.ProxyCommand != "ssh -W %h:%p bastion" {
		t.Fatalf("space form regressed: ProxyCommand = %q", host.ProxyCommand)
	}
}

// A value that itself contains '=' must be preserved: only the first '=' of
// the first token is a keyword/value separator.
func TestParseSSHConfigKeyValuePreservesEqualsInValue(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	content := `Host target
    HostName 10.0.0.10
    ProxyCommand=ssh -o StrictHostKeyChecking=yes -W %h:%p 'bastion=1'
`
	if err := os.WriteFile(cfg, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	host, err := GetSSHHostFromFile("target", cfg)
	if err != nil {
		t.Fatalf("GetSSHHostFromFile: %v", err)
	}
	const want = "ssh -o StrictHostKeyChecking=yes -W %h:%p 'bastion=1'"
	if host.ProxyCommand != want {
		t.Fatalf("ProxyCommand = %q, want %q", host.ProxyCommand, want)
	}
}

// AddSSHHostToFile writes ProxyCommand with '='; reading it back used to lose
// the field entirely, so the CLI add path silently produced a host that could
// never use its jump command.
func TestAddSSHHostProxyCommandRoundTrip(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	host := SSHHost{
		Name:         "jumpbox",
		Hostname:     "10.0.0.9",
		User:         "root",
		Port:         "22",
		ProxyCommand: "ssh -W %h:%p bastion",
	}
	if err := AddSSHHostToFile(host, cfg); err != nil {
		t.Fatalf("AddSSHHostToFile: %v", err)
	}
	got, err := GetSSHHostFromFile("jumpbox", cfg)
	if err != nil {
		t.Fatalf("GetSSHHostFromFile: %v", err)
	}
	if got.ProxyCommand != host.ProxyCommand {
		t.Fatalf("ProxyCommand lost on round-trip: got %q, want %q (Options=%q)", got.ProxyCommand, host.ProxyCommand, got.Options)
	}
}

// The update paths rewrite ProxyCommand with '=' too, so editing a host must
// keep the field intact after the file is rewritten.
func TestUpdateSSHHostProxyCommandRoundTrip(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	if err := os.WriteFile(cfg, []byte("Host jumpbox\n    HostName 10.0.0.9\n    User root\n"), 0600); err != nil {
		t.Fatal(err)
	}
	newHost := SSHHost{
		Name:         "jumpbox",
		Hostname:     "10.0.0.9",
		User:         "root",
		ProxyCommand: "ssh -W %h:%p newbastion",
	}
	if err := UpdateSSHHostInFile("jumpbox", newHost, cfg); err != nil {
		t.Fatalf("UpdateSSHHostInFile: %v", err)
	}
	got, err := GetSSHHostFromFile("jumpbox", cfg)
	if err != nil {
		t.Fatalf("GetSSHHostFromFile: %v", err)
	}
	if got.ProxyCommand != newHost.ProxyCommand {
		t.Fatalf("ProxyCommand lost after update: got %q, want %q (Options=%q)", got.ProxyCommand, newHost.ProxyCommand, got.Options)
	}
}

// Unknown options (including ones spelled with '=') must still round-trip as
// opaque text in Options — the parser change must not rewrite them.
func TestParseSSHConfigKeyValueUnknownOptionPreserved(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	content := `Host target
    HostName 10.0.0.10
    SetEnv=FOO=bar
    Compression yes
`
	if err := os.WriteFile(cfg, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	host, err := GetSSHHostFromFile("target", cfg)
	if err != nil {
		t.Fatalf("GetSSHHostFromFile: %v", err)
	}
	for _, want := range []string{"SetEnv=FOO=bar", "Compression yes"} {
		if !strings.Contains(host.Options, want) {
			t.Fatalf("unknown option %q not preserved in Options=%q", want, host.Options)
		}
	}
}
