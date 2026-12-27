package validation

import (
	"strings"
	"testing"
)

// TestValidateHostnameRejectsConfigInjection verifies that a hostname which
// carries an SSH token can no longer smuggle control characters or a comment
// marker past validation. Such a value is written verbatim as
// "HostName <value>" into ~/.ssh/config, so these characters could inject new
// directives or truncate the line. Regression for the token short-circuit that
// used to return true before any structural check.
func TestValidateHostnameRejectsConfigInjection(t *testing.T) {
	bad := []string{
		"localhost%h\nHost\tevil",     // newline + tab inject a new Host block
		"localhost%h\nHost evil",      // newline injects a new directive
		"localhost%h\rHost evil",      // CR line break
		"localhost%h#comment",         // '#' truncates the value
		"host-%p\tProxyJump attacker", // tab adds a second keyword
		"host%h\x00evil",              // NUL
		"evil\nHost attacker",         // no token, still must be rejected
		"evil\tUser root",
	}
	for _, h := range bad {
		if got := ValidateHostname(h); got {
			t.Errorf("ValidateHostname(%q) = true, want false (config injection)", h)
		}
	}

	// Existing, legitimate token forms must keep working.
	good := []string{
		"%h.server.com",
		"server.com:%p",
		"%r@server.com",
		"%u.example.com",
		"%h.%u.server.com",
		"host-%C.com",
		"example.com",
		"192.168.1.1",
	}
	for _, h := range good {
		if got := ValidateHostname(h); !got {
			t.Errorf("ValidateHostname(%q) = false, want true", h)
		}
	}
}

// TestValidateHostRejectsInjectionHostname checks the same guarantee through
// ValidateHost, the entry point used by both the CLI and the TUI forms.
func TestValidateHostRejectsInjectionHostname(t *testing.T) {
	injections := []string{
		"host%h\nHost evil\n  HostName attacker.example",
		"host%h\tProxyCommand evil",
		"host%h#comment",
	}
	for _, hostname := range injections {
		if err := ValidateHost("alias", hostname, "22", ""); err == nil {
			t.Errorf("ValidateHost with hostname %q returned nil, want error", hostname)
		}
	}
}

// TestValidateIdentityFileRejectsControlChars verifies that the token
// short-circuit can no longer let a newline into an IdentityFile value, which
// formatSSHConfigValue would not quote (it only quotes spaces).
func TestValidateIdentityFileRejectsControlChars(t *testing.T) {
	bad := []string{
		"/keys/id_rsa%h\nHost evil\n  HostName attacker.example",
		"/keys/id_%d\tUser root",
		"%h\nProxyJump evil",
		strings.Repeat("a", 10) + "\rHost evil%h",
	}
	for _, p := range bad {
		if got := ValidateIdentityFile(p); got {
			t.Errorf("ValidateIdentityFile(%q) = true, want false (config injection)", p)
		}
	}

	// Legitimate token paths and literal file names still validate/lookup as
	// before; a token path short-circuits to true even when the file is absent.
	good := []string{
		"%h-key",
		"%d/.ssh/id_rsa",
		"$UNDEFINED_ctty_VAR_XYZ/key",
	}
	for _, p := range good {
		if got := ValidateIdentityFile(p); !got {
			t.Errorf("ValidateIdentityFile(%q) = false, want true", p)
		}
	}
}
