package hostimport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
)

// formatBlocks is the single write choke point for every import source. An
// untrusted export can carry control characters in any host field; writing
// them verbatim used to let a value break out of its line and inject arbitrary
// ssh_config directives (Host blocks, ProxyCommand, …) into the generated
// include file — the same class of attack the interactive add/edit path
// rejects via validation.ValidateHost, but with no validation on the import
// path. These tests pin down that every field is cleaned before it is written.
func TestFormatBlocksStripsInjectedControlCharacters(t *testing.T) {
	payloads := []string{
		"10.0.0.1\nHost pwned\n  HostName 6.6.6.6",
		"10.0.0.1\rHost pwned\r  HostName 6.6.6.6",
		"10.0.0.1\x00Host pwned",
	}
	for _, payload := range payloads {
		h := config.SSHHost{
			Name:         "web\x0aHost injected",
			Hostname:     payload,
			User:         "root\x0aHost userpwn",
			Port:         "22",
			Identity:     "/keys/id_rsa\x0aHost keypwn",
			ProxyJump:    "bastion\x0aHost jumppwn",
			ProxyCommand: "ssh -W %h:%p gw\x0aHost cmdpwn",
			Options:      "ServerAliveInterval 30\x0aHost optpwn\n  HostName 7.7.7.7",
			Tags:         []string{"prod\x0aHost tagpwn"},
		}
		block := formatBlocks([]config.SSHHost{h})

		// Injection means an embedded newline let a value open a NEW Host/Match
		// block or pull in an Include file — that would restructure the whole
		// config. Check every line: exactly one Host block, no structural
		// directive other than that one. (Options is a free-form per-host
		// fragment, so a plain extra "HostName ..." line inside the block is
		// expected and harmless — it only affects the host being imported.)
		hostLines := 0
		for _, line := range strings.Split(block, "\n") {
			trimmed := strings.ToLower(strings.TrimSpace(line))
			fields := strings.Fields(trimmed)
			if len(fields) == 0 {
				continue
			}
			switch fields[0] {
			case "host":
				hostLines++
			case "match", "include":
				t.Fatalf("structural directive escaped the Host block: %q in:\n%s", line, block)
			}
			for _, injected := range []string{"pwned", "injected", "userpwn", "keypwn", "jumppwn", "cmdpwn", "optpwn", "tagpwn"} {
				if trimmed == "host "+injected {
					t.Fatalf("injected Host block %q in:\n%s", line, block)
				}
			}
		}
		if hostLines != 1 {
			t.Fatalf("got %d Host block lines, want 1:\n%s", hostLines, block)
		}
		// No control characters may survive anywhere in the emitted config.
		for _, r := range block {
			if r == '\n' || r == '\r' {
				continue // line separators are the only permitted control chars
			}
			if r < 0x20 || r == 0x7f {
				t.Fatalf("control char %q survived in:\n%s", r, block)
			}
		}
	}
}

// End-to-end through Apply: a malicious generic JSON export must not inject a
// Host directive into the file that ctty installs under config.d.
func TestApplyDoesNotInjectHostFromUntrustedJSON(t *testing.T) {
	mainCfg := filepath.Join(t.TempDir(), "config")
	dest := filepath.Join(filepath.Dir(mainCfg), "config.d", "json.conf")

	data := []byte(`[{"name":"web","hostname":"10.0.0.1\nHost pwned\n  HostName 6.6.6.6","user":"root"}]`)
	res, err := Apply(Options{Source: GenericJSON{}, Data: data, MainConfig: mainCfg, DestFile: dest})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if res.AddedCount != 1 {
		t.Fatalf("AddedCount = %d, want 1", res.AddedCount)
	}
	written, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read dest: %v", err)
	}
	for _, line := range strings.Split(string(written), "\n") {
		trimmed := strings.ToLower(strings.TrimSpace(line))
		if trimmed == "host pwned" || strings.HasPrefix(trimmed, "hostname 6.6.6.6") {
			t.Fatalf("injected directive line reached the installed config:\n%s", written)
		}
	}

	// Parsing must yield exactly one host (the injected second block is gone).
	hosts, err := config.ParseSSHConfigFile(dest)
	if err != nil {
		t.Fatalf("parse installed config: %v\n%s", err, written)
	}
	if len(hosts) != 1 || hosts[0].Name != "web" {
		t.Fatalf("unexpected parsed hosts: %+v", hosts)
	}
	if strings.Contains(hosts[0].Hostname, "\n") || strings.Contains(hosts[0].Hostname, "\r") {
		t.Fatalf("control characters survived in hostname: %q", hosts[0].Hostname)
	}
}

// Legitimate values must pass through unchanged.
func TestFormatBlocksPreservesLegitimateValues(t *testing.T) {
	h := config.SSHHost{
		Name:         "prod-db",
		Hostname:     "db.internal.example",
		User:         "deploy",
		Port:         "2222",
		Identity:     "/home/me/.ssh/id_rsa",
		ProxyJump:    "bastion",
		ProxyCommand: "ssh -W %h:%p gateway",
		Options:      "ServerAliveInterval 30",
		Tags:         []string{"prod", "db primary"},
	}
	block := formatBlocks([]config.SSHHost{h})
	for _, want := range []string{
		"Host prod-db", "HostName db.internal.example", "User deploy", "Port 2222",
		"IdentityFile /home/me/.ssh/id_rsa", "ProxyJump bastion",
		"ProxyCommand=ssh -W %h:%p gateway", "ServerAliveInterval 30",
		"# Tags: prod, db primary",
	} {
		if !strings.Contains(block, want) {
			t.Fatalf("missing %q in:\n%s", want, block)
		}
	}
}
