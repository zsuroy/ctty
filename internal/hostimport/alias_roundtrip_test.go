package hostimport

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
)

func TestSanitizeAliasPatternChars(t *testing.T) {
	cases := []struct {
		name, fallback, want string
	}{
		{"web?1", "10.0.0.1", "web-1"},
		{"db*prod", "10.0.0.2", "db-prod"},
		{`quo"ted`, "10.0.0.3", "quo-ted"},
		{"!negated", "10.0.0.4", "_negated"},
		{"Web Cluster 01", "10.0.0.5", "Web-Cluster-01"},
		{"  spaced  out ", "10.0.0.6", "spaced-out"},
		{"", "fall?back", "fall-back"},
		{"???", "10.0.0.7", "___"},
	}
	for _, c := range cases {
		got := SanitizeAlias(c.name, c.fallback)
		if got != c.want {
			t.Errorf("SanitizeAlias(%q, %q) = %q, want %q", c.name, c.fallback, got, c.want)
		}
	}
}

// An alias created from a display name containing OpenSSH pattern characters
// must survive a config write/read round trip: ctty's own parser discards any
// Host whose name contains '*' or '?', which used to make imported hosts
// silently disappear from the list.
func TestImportedAliasSurvivesConfigRoundTrip(t *testing.T) {
	displayNames := []string{"web?1", "db*prod", "normal-host"}
	dest := filepath.Join(t.TempDir(), "imported.conf")

	var hosts []config.SSHHost
	for _, name := range displayNames {
		hosts = append(hosts, config.SSHHost{
			Name:     SanitizeAlias(name, "fallback"),
			Hostname: "10.0.0.1",
			Port:     "22",
		})
	}
	if err := os.WriteFile(dest, []byte(formatBlocks(hosts)), 0600); err != nil {
		t.Fatal(err)
	}

	got, err := config.ParseSSHConfigFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(displayNames) {
		t.Fatalf("parsed %d hosts, want %d; config:\n%s", len(got), len(displayNames), formatBlocks(hosts))
	}
	byName := make(map[string]bool, len(got))
	for _, h := range got {
		byName[h.Name] = true
	}
	for i, name := range displayNames {
		if !byName[hosts[i].Name] {
			t.Errorf("alias %q (from %q) was written but not read back; parsed=%v", hosts[i].Name, name, byName)
		}
	}
}
