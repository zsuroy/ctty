package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
)

// exportedDirectiveKeyword returns the lowercase ssh_config keyword of a line,
// accepting both "Keyword value" and OpenSSH's "Keyword=value" form. Kept local
// to the test so it checks the exported file independently of the implementation.
func exportedDirectiveKeyword(line string) string {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ""
	}
	word := strings.ToLower(fields[0])
	if eq := strings.IndexByte(word, '='); eq >= 0 {
		return word[:eq]
	}
	return word
}

// TestExportSSHOptionsDropsEqualFormStructuralDirectives guards the SSH-format
// export against the same '='-form blind spot as the write-layer guards: a
// host's free-form Options can carry "Match=all" (ctty's parser stores unknown
// keywords verbatim in Options), and OpenSSH honors it as a structural
// directive that opens a Match scope and leaks options into every following
// Host block in the exported config. Both '=' and whitespace forms of
// Host/Match/Include must be dropped while legitimate '='-form options survive.
func TestExportSSHOptionsDropsEqualFormStructuralDirectives(t *testing.T) {
	fixture := `# tags: prod
Host web1
    HostName 10.0.0.1
    Match=all
    Match all
    ServerAliveInterval=30
    Compression=yes
Host web2
    HostName 10.0.0.2
`
	src := filepath.Join(t.TempDir(), "ssh_config")
	if err := os.WriteFile(src, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}

	exported, err := ExportData(ExportOptions{Format: "ssh", SSHConfigFile: src})
	if err != nil {
		t.Fatalf("ExportData: %v", err)
	}
	text := string(exported)

	var hostLines []string
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		switch exportedDirectiveKeyword(trimmed) {
		case "match", "include":
			t.Errorf("exported config contains structural directive %q:\n%s", trimmed, text)
		case "host":
			hostLines = append(hostLines, trimmed)
		}
	}
	if len(hostLines) != 2 || hostLines[0] != "Host web1" || hostLines[1] != "Host web2" {
		t.Fatalf("expected exactly the two original Host blocks, got %v:\n%s", hostLines, text)
	}
	if !strings.Contains(text, "ServerAliveInterval=30") || !strings.Contains(text, "Compression=yes") {
		t.Fatalf("legitimate '='-form options were dropped:\n%s", text)
	}

	// The exported config must round-trip through ctty's own parser with each
	// host keeping its own tags and options (no leftover Match directive).
	out := filepath.Join(t.TempDir(), "exported.conf")
	if err := os.WriteFile(out, exported, 0600); err != nil {
		t.Fatal(err)
	}
	parsed, err := config.ParseSSHConfigFile(out)
	if err != nil {
		t.Fatalf("parse exported config: %v", err)
	}
	if len(parsed) != 2 {
		t.Fatalf("expected 2 parsed hosts, got %d: %+v", len(parsed), parsed)
	}
	if parsed[0].Name != "web1" || len(parsed[0].Tags) != 1 || parsed[0].Tags[0] != "prod" {
		t.Fatalf("web1 tags did not round-trip: %+v", parsed[0])
	}
	for _, line := range strings.Split(parsed[0].Options, "\n") {
		switch exportedDirectiveKeyword(line) {
		case "match", "include", "host":
			t.Errorf("parsed web1 options still contain structural directive %q", line)
		}
	}
	if !strings.Contains(parsed[0].Options, "ServerAliveInterval=30") {
		t.Fatalf("web1 lost its ServerAliveInterval option: %q", parsed[0].Options)
	}
	if parsed[1].Options != "" {
		t.Fatalf("web2 picked up unexpected options: %q", parsed[1].Options)
	}
}
