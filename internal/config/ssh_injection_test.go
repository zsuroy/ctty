package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// isolateInjectionConfig points every config-dir knob at a temp dir so backup
// files land there and never touch the developer's real config.
func isolateInjectionConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	t.Setenv("APPDATA", filepath.Join(dir, "appdata"))
	return dir
}

// TestAddSSHHostRejectsInjectedDirectives verifies that every field ctty writes
// verbatim onto a single ssh_config line refuses control characters. A newline
// in such a field previously opened a brand-new Host block, letting a value
// supplied through ctty add/edit append arbitrary directives to ~/.ssh/config.
func TestAddSSHHostRejectsInjectedDirectives(t *testing.T) {
	dir := isolateInjectionConfig(t)
	payload := "\nHost pwned\n    HostName attacker.example"

	tests := []struct {
		name string
		set  func(*SSHHost)
	}{
		{"name", func(h *SSHHost) { h.Name = "web" + payload }},
		{"hostname", func(h *SSHHost) { h.Hostname = "10.0.0.1" + payload }},
		{"user", func(h *SSHHost) { h.User = "root" + payload }},
		{"port", func(h *SSHHost) { h.Port = "22" + payload }},
		{"identity", func(h *SSHHost) { h.Identity = "~/.ssh/id_rsa" + payload }},
		{"proxy-jump", func(h *SSHHost) { h.ProxyJump = "bastion" + payload }},
		{"proxy-command", func(h *SSHHost) { h.ProxyCommand = "ssh -W %h:%p bastion" + payload }},
		{"remote-command", func(h *SSHHost) { h.RemoteCommand = "uname -a" + payload }},
		{"request-tty", func(h *SSHHost) { h.RequestTTY = "yes" + payload }},
		{"tags", func(h *SSHHost) { h.Tags = []string{"prod" + payload} }},
		{"option", func(h *SSHHost) { h.Options = "Compression yes" + payload }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			host := SSHHost{Name: "web", Hostname: "10.0.0.1", Port: "22"}
			tc.set(&host)
			cfg := filepath.Join(dir, "config-"+tc.name)
			if err := AddSSHHostToFile(host, cfg); err == nil {
				t.Fatalf("AddSSHHostToFile accepted %s with an injected Host block; want an error", tc.name)
			}
			if data, rerr := os.ReadFile(cfg); rerr == nil && strings.Contains(string(data), "Host pwned") {
				t.Fatalf("injected Host block was written to %s:\n%s", cfg, data)
			}
		})
	}
}

// TestSSHWriterRejectsControlCharsOnUpdate applies the same guard to the two
// update paths, which assemble and write the block themselves.
func TestSSHWriterRejectsControlCharsOnUpdate(t *testing.T) {
	dir := isolateInjectionConfig(t)
	payload := "\nHost pwned\n    HostName attacker.example"

	t.Run("UpdateSSHHostInFile", func(t *testing.T) {
		cfg := filepath.Join(dir, "config-update")
		base := SSHHost{Name: "web", Hostname: "10.0.0.1", Port: "22"}
		if err := AddSSHHostToFile(base, cfg); err != nil {
			t.Fatalf("seed config: %v", err)
		}
		before, err := os.ReadFile(cfg)
		if err != nil {
			t.Fatal(err)
		}
		updated := base
		updated.ProxyCommand = "ssh bastion" + payload
		if err := UpdateSSHHostInFile("web", updated, cfg); err == nil {
			t.Fatal("UpdateSSHHostInFile accepted an injected ProxyCommand; want an error")
		}
		after, _ := os.ReadFile(cfg)
		if strings.Contains(string(after), "Host pwned") || string(after) != string(before) {
			t.Fatalf("config was modified on a rejected update:\n%s", after)
		}
	})

	t.Run("UpdateMultiHostBlock", func(t *testing.T) {
		cfg := filepath.Join(dir, "config-multi")
		seed := "Host a\n    HostName 10.0.0.1\n\nHost b\n    HostName 10.0.0.2\n"
		if err := os.WriteFile(cfg, []byte(seed), 0600); err != nil {
			t.Fatal(err)
		}
		common := SSHHost{Hostname: "10.0.0.9", Port: "22", ProxyJump: "bastion" + payload}
		if err := UpdateMultiHostBlock([]string{"a", "b"}, []string{"a", "b"}, common, cfg); err == nil {
			t.Fatal("UpdateMultiHostBlock accepted an injected ProxyJump; want an error")
		}
		after, _ := os.ReadFile(cfg)
		if strings.Contains(string(after), "Host pwned") || string(after) != seed {
			t.Fatalf("config was modified on a rejected multi-host update:\n%s", after)
		}
	})
}

// TestSSHWriterAcceptsLegitimateValues guards against over-rejection: real
// ssh values legitimately contain spaces, '=', quoted paths and SSH tokens.
func TestSSHWriterAcceptsLegitimateValues(t *testing.T) {
	dir := isolateInjectionConfig(t)
	host := SSHHost{
		Name:          "web",
		Hostname:      "server.example.com",
		User:          "deploy",
		Port:          "2222",
		Identity:      "~/.ssh/id_rsa-ops",
		ProxyJump:     "bastion.example.com",
		ProxyCommand:  "ssh -W %h:%p FOO=bar gateway",
		RemoteCommand: "tmux new -s work",
		RequestTTY:    "force",
		Tags:          []string{"prod", "web"},
		Options:       "Compression yes\nServerAliveInterval 60",
	}
	cfg := filepath.Join(dir, "config-legit")
	if err := AddSSHHostToFile(host, cfg); err != nil {
		t.Fatalf("AddSSHHostToFile rejected legitimate values: %v", err)
	}
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Host web", "ProxyCommand=ssh -W %h:%p FOO=bar gateway", "# Tags: prod, web"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("written config missing %q:\n%s", want, data)
		}
	}
}
