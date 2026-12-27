package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// OpenSSH accepts "Keyword=value" as well as "Keyword value" — verified with
// ssh -G: "Host=pwned" opens a new Host block and "Include=/tmp/evil.conf" is
// honored. validateHostForWrite only checked strings.Fields(line)[0], so an
// Options line using '=' could still open a new Host/Match/Include scope from
// CLI/TUI add/edit despite the structural-directive guard.
func TestAddSSHHostRejectsKeywordEqualsOptions(t *testing.T) {
	dir := isolateInjectionConfig(t)
	payloads := []string{
		"Host=pwned",
		"host=pwned",
		"Host= pwned",
		"Match=all",
		"match=all",
		"Include=/tmp/evil.conf",
		"include=evil.conf",
	}
	for i, payload := range payloads {
		cfg := filepath.Join(dir, "config-kv-"+string(rune('a'+i)))
		host := SSHHost{
			Name:     "web",
			Hostname: "10.0.0.1",
			Options:  "Compression yes\n" + payload + "\n  HostName 6.6.6.6",
		}
		if err := AddSSHHostToFile(host, cfg); err == nil {
			t.Errorf("AddSSHHostToFile accepted structural directive %q in Options", payload)
		}
		if _, err := os.Stat(cfg); !os.IsNotExist(err) {
			t.Errorf("config file was created for rejected payload %q (stat err: %v)", payload, err)
		}
	}
}

// Legitimate '='-form options (including values containing '=') must still be
// accepted unchanged.
func TestAddSSHHostAcceptsLegitimateKeyValueOptions(t *testing.T) {
	dir := isolateInjectionConfig(t)
	cfg := filepath.Join(dir, "config-kv-legit")
	host := SSHHost{
		Name:     "web",
		Hostname: "10.0.0.1",
		Options:  "ProxyCommand=ssh -W %h:%p FOO=bar gateway\nSetEnv=FOO=bar\nCompression=yes",
	}
	if err := AddSSHHostToFile(host, cfg); err != nil {
		t.Fatalf("AddSSHHostToFile rejected legitimate '=' options: %v", err)
	}
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ProxyCommand=ssh -W %h:%p FOO=bar gateway",
		"SetEnv=FOO=bar",
		"Compression=yes",
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("written config missing %q:\n%s", want, data)
		}
	}
}
