package hostimport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/validation"
)

// Imported display names can begin with '-' or '!'. The resulting alias must
// never be passed to the ssh CLI in option position, and must survive a
// config write/read round trip.
func TestSanitizeAliasLeadingDash(t *testing.T) {
	cases := []struct{ name, fallback, want string }{
		{"-oBatchMode=yes", "10.0.0.1", "_oBatchMode=yes"},
		{"!negated", "10.0.0.4", "_negated"},
		{"-oProxyCommand=evil", "10.0.0.5", "_oProxyCommand=evil"},
		{"---", "10.0.0.6", "___"},
		{"", "-fallback", "_fallback"},
	}
	for _, c := range cases {
		got := SanitizeAlias(c.name, c.fallback)
		if got != c.want {
			t.Errorf("SanitizeAlias(%q, %q) = %q, want %q", c.name, c.fallback, got, c.want)
		}
		if strings.HasPrefix(got, "-") || strings.HasPrefix(got, "!") {
			t.Errorf("SanitizeAlias(%q, %q) = %q starts with an option/pattern marker", c.name, c.fallback, got)
		}
		if !validation.ValidateHostName(got) {
			t.Errorf("SanitizeAlias(%q, %q) = %q fails host-name validation", c.name, c.fallback, got)
		}
	}

	// End-to-end: write a leading-dash display name through the import
	// formatter and read it back as a valid, connectable host.
	hosts := []config.SSHHost{{
		Name:     SanitizeAlias("-oProxyCommand=evil", "10.0.0.9"),
		Hostname: "10.0.0.9",
		Port:     "22",
	}}
	dest := filepath.Join(t.TempDir(), "imported.conf")
	if err := os.WriteFile(dest, []byte(formatBlocks(hosts)), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := config.ParseSSHConfigFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != hosts[0].Name {
		t.Fatalf("parse after import = %+v, want %q", got, hosts[0].Name)
	}
}
