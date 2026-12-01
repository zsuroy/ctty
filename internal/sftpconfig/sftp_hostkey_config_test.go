package sftpconfig

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestParseSSHGOutputHostKeySettings(t *testing.T) {
	out := "hostname 10.0.0.5\n" +
		"stricthostkeychecking yes\n" +
		"userknownhostsfile /etc/ssh/known_hosts\n" +
		"userknownhostsfile ~/.ssh/known_hosts2\n"
	g := parseSSHGOutput(out)
	if g.strictHostKeyChecking != "yes" {
		t.Errorf("strictHostKeyChecking = %q, want yes", g.strictHostKeyChecking)
	}
	want := []string{"/etc/ssh/known_hosts", "~/.ssh/known_hosts2"}
	if len(g.userKnownHostsFiles) != len(want) {
		t.Fatalf("userKnownHostsFiles = %v, want %v", g.userKnownHostsFiles, want)
	}
	for i := range want {
		if g.userKnownHostsFiles[i] != want[i] {
			t.Errorf("file[%d] = %q, want %q", i, g.userKnownHostsFiles[i], want[i])
		}
	}
}

func TestParseSSHGOutputCommaSeparatedKnownHosts(t *testing.T) {
	g := parseSSHGOutput("userknownhostsfile /a,/b , /c\n")
	want := []string{"/a", "/b", "/c"}
	if len(g.userKnownHostsFiles) != len(want) {
		t.Fatalf("got %v, want %v", g.userKnownHostsFiles, want)
	}
	for i := range want {
		if g.userKnownHostsFiles[i] != want[i] {
			t.Errorf("file[%d] = %q, want %q", i, g.userKnownHostsFiles[i], want[i])
		}
	}
}

func TestApplyOptionsHostKeySettings(t *testing.T) {
	eff := effectiveHost{}
	applyOptionsHostKeySettings(&eff, "Compression yes\nStrictHostKeyChecking no\nUserKnownHostsFile /dev/null\n")
	if eff.strictHostKeyChecking != "no" {
		t.Errorf("strict = %q, want no", eff.strictHostKeyChecking)
	}
	if len(eff.userKnownHostsFiles) != 1 || eff.userKnownHostsFiles[0] != "/dev/null" {
		t.Errorf("files = %v, want [/dev/null]", eff.userKnownHostsFiles)
	}
}

func TestBuildSSHConfigStrictYesRejectsUnknownKey(t *testing.T) {
	dir := t.TempDir()
	known := filepath.Join(dir, "known_hosts")
	eff := effectiveHost{
		hostname:              "private.example",
		port:                  "22",
		strictHostKeyChecking: "yes",
		userKnownHostsFiles:   []string{known},
	}
	cfg, err := buildSSHConfig("private", eff, nil)
	if err != nil {
		t.Fatal(err)
	}
	remote := &net.TCPAddr{IP: net.ParseIP("192.0.2.1"), Port: 22}
	key := testPublicKey(t)
	if err := cfg.HostKeyCallback("private.example:22", remote, key); err == nil {
		t.Fatal("strict=yes must reject an unknown key")
	}
	if _, err := os.Stat(known); !os.IsNotExist(err) {
		t.Fatalf("strict=yes must not write known_hosts; stat err = %v", err)
	}
}

func TestBuildSSHConfigStrictYesAcceptsKnownKey(t *testing.T) {
	dir := t.TempDir()
	known := filepath.Join(dir, "known_hosts")
	hostname := "known.example:22"
	key := testPublicKey(t)
	if err := os.WriteFile(known, []byte(knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key)), 0o600); err != nil {
		t.Fatal(err)
	}

	eff := effectiveHost{
		hostname:              "known.example",
		port:                  "22",
		strictHostKeyChecking: "yes",
		userKnownHostsFiles:   []string{known},
	}
	cfg, err := buildSSHConfig("known", eff, nil)
	if err != nil {
		t.Fatal(err)
	}
	remote := &net.TCPAddr{IP: net.ParseIP("192.0.2.2"), Port: 22}
	if err := cfg.HostKeyCallback(hostname, remote, key); err != nil {
		t.Fatalf("strict=yes must accept the recorded key: %v", err)
	}
}

func TestBuildSSHConfigStrictNoSkipsVerification(t *testing.T) {
	eff := effectiveHost{
		hostname:              "any.example",
		port:                  "22",
		strictHostKeyChecking: "no",
		userKnownHostsFiles:   []string{os.DevNull},
	}
	cfg, err := buildSSHConfig("any", eff, nil)
	if err != nil {
		t.Fatal(err)
	}
	remote := &net.TCPAddr{IP: net.ParseIP("192.0.2.3"), Port: 22}
	key := testPublicKey(t)
	if err := cfg.HostKeyCallback("any.example:22", remote, key); err != nil {
		t.Fatalf("strict=no must accept any key: %v", err)
	}
}

func TestBuildSSHConfigAcceptNewChecksAllFiles(t *testing.T) {
	dir := t.TempDir()
	primary := filepath.Join(dir, "primary")
	secondary := filepath.Join(dir, "secondary")
	hostname := "two.example:22"
	key := testPublicKey(t)
	// Record a different key for the host in the second file.
	other := testPublicKey(t)
	if err := os.WriteFile(secondary, []byte(knownhosts.Line([]string{knownhosts.Normalize(hostname)}, other)), 0o600); err != nil {
		t.Fatal(err)
	}

	eff := effectiveHost{
		hostname:            "two.example",
		port:                "22",
		userKnownHostsFiles: []string{primary, secondary},
	}
	cfg, err := buildSSHConfig("two", eff, nil)
	if err != nil {
		t.Fatal(err)
	}
	remote := &net.TCPAddr{IP: net.ParseIP("192.0.2.4"), Port: 22}
	if err := cfg.HostKeyCallback(hostname, remote, key); err == nil {
		t.Fatal("a changed key in any configured file must be rejected")
	}
}

// ssh -G reports "ask" by default. ctty is non-interactive, so ask must keep
// the historical accept-new behavior instead of rejecting every new host.
func TestBuildSSHConfigAskKeepsAcceptNew(t *testing.T) {
	dir := t.TempDir()
	known := filepath.Join(dir, "known_hosts")
	eff := effectiveHost{
		hostname:              "ask.example",
		port:                  "22",
		strictHostKeyChecking: "ask", // ssh -G default
		userKnownHostsFiles:   []string{known},
	}
	cfg, err := buildSSHConfig("ask", eff, nil)
	if err != nil {
		t.Fatal(err)
	}
	remote := &net.TCPAddr{IP: net.ParseIP("192.0.2.6"), Port: 22}
	key := testPublicKey(t)
	if err := cfg.HostKeyCallback("ask.example:22", remote, key); err != nil {
		t.Fatalf("ask must keep TOFU behavior: %v", err)
	}
	if _, err := os.Stat(known); err != nil {
		t.Fatalf("ask should have recorded the key: %v", err)
	}
}

func TestBuildSSHConfigAcceptNewWritesFirstFile(t *testing.T) {
	dir := t.TempDir()
	primary := filepath.Join(dir, "primary")
	secondary := filepath.Join(dir, "secondary")
	eff := effectiveHost{
		hostname:            "fresh.example",
		port:                "22",
		userKnownHostsFiles: []string{primary, secondary},
	}
	cfg, err := buildSSHConfig("fresh", eff, nil)
	if err != nil {
		t.Fatal(err)
	}
	remote := &net.TCPAddr{IP: net.ParseIP("192.0.2.5"), Port: 22}
	key := testPublicKey(t)
	if err := cfg.HostKeyCallback("fresh.example:22", remote, key); err != nil {
		t.Fatalf("accept-new should record a new key: %v", err)
	}
	data, err := os.ReadFile(primary)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, ssh.MarshalAuthorizedKey(key)) {
		t.Fatalf("primary file does not contain the recorded key: %s", strings.TrimSpace(string(data)))
	}
}
