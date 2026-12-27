package validation

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
)

// TestValidateHostNameRejectsPatternChars covers aliases that ctty cannot
// round-trip through ~/.ssh/config. The config parser skips Host names
// containing '*' or '?' (they are OpenSSH patterns, not concrete hosts),
// strips surrounding quotes, and treats a leading '!' as a negated pattern.
// Accepting them at add/edit time writes a host that disappears on the next
// read — validation must reject them up front.
func TestValidateHostNameRejectsPatternChars(t *testing.T) {
	for _, name := range []string{
		"web?1",
		"db*prod",
		"host[1]",
		`"quoted"`,
		"!backup",
	} {
		t.Run(name, func(t *testing.T) {
			if ValidateHostName(name) {
				t.Errorf("ValidateHostName(%q) = true, want false (alias cannot round-trip through ssh_config)", name)
			}
		})
	}
}

// TestValidateHostRejectsPatternAlias is the CLI/TUI boundary version of the
// above: both add_form and host_cli call ValidateHost before writing.
func TestValidateHostRejectsPatternAlias(t *testing.T) {
	if err := ValidateHost("web?1", "127.0.0.1", "22", ""); err == nil {
		t.Error("ValidateHost accepted a wildcard alias 'web?1': the host would be written but silently dropped on the next read")
	}
	if err := ValidateHost("ordinary-host", "127.0.0.1", "22", ""); err != nil {
		t.Errorf("ValidateHost rejected an ordinary alias: %v", err)
	}
}

// TestPatternAliasIsDroppedByConfigParser documents the reason for the
// validation above. It writes a raw ssh_config fragment directly (bypassing
// ctty's now-guarded writer) and shows the parser drops the alias — so
// accepting these names at the CLI boundary could never produce a usable host.
func TestPatternAliasIsDroppedByConfigParser(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ssh_config")
	alias := "web?1"
	raw := "Host " + alias + "\n    HostName 127.0.0.1\n    Port 22\n"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	hosts, err := config.ParseSSHConfigFile(path)
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	for _, h := range hosts {
		if h.Name == alias {
			t.Fatalf("parser unexpectedly kept pattern alias %q", alias)
		}
	}
}
