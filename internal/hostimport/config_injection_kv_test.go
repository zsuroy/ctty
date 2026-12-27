package hostimport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
)

// structuralKeyword returns the ssh_config directive keyword of a line,
// accepting both "Keyword value" and OpenSSH's "Keyword=value" form. It is
// deliberately independent of the production helper so these tests catch a
// missing '=' form even if the production code is broken in the same way.
func structuralKeyword(line string) string {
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

// OpenSSH accepts "Keyword=value" as well as "Keyword value" (verified with
// ssh -G: "Host=pwned" opens a new Host block and "Include=/tmp/evil.conf" is
// honored). The import write guard only checked strings.Fields(line)[0], so an
// untrusted export's options field could still inject a structural directive
// through the '=' form despite run 26's newline/Host guard.
func TestFormatBlocksDropsKeywordEqualsDirectives(t *testing.T) {
	payloads := []string{
		"Host=pwned\n  HostName 6.6.6.6",
		"host=pwned\n  HostName 6.6.6.6",
		"Host= pwned\n  HostName 6.6.6.6",
		"Match=all\n  HostName 6.6.6.6",
		"Include=/tmp/evil.conf",
		"include=evil.conf",
	}
	for _, payload := range payloads {
		h := config.SSHHost{
			Name:     "web",
			Hostname: "10.0.0.1",
			Options:  "ServerAliveInterval 30\n" + payload,
		}
		block := formatBlocks([]config.SSHHost{h})

		hostLines := 0
		for _, line := range strings.Split(block, "\n") {
			switch structuralKeyword(line) {
			case "host":
				hostLines++
			case "match", "include":
				t.Fatalf("structural directive escaped the Host block via %q:\n%s", payload, block)
			}
		}
		if hostLines != 1 {
			t.Fatalf("payload %q produced %d Host block lines, want 1:\n%s", payload, hostLines, block)
		}
	}
}

// End-to-end through Apply: a malicious generic JSON export using the '='
// form must not inject an extra Host block into the installed include file.
func TestApplyDoesNotInjectHostFromKeywordEqualsOptions(t *testing.T) {
	mainCfg := filepath.Join(t.TempDir(), "config")
	dest := filepath.Join(filepath.Dir(mainCfg), "config.d", "json.conf")

	data := []byte(`[{"name":"web","hostname":"10.0.0.1","options":"ServerAliveInterval 30\nHost=pwned\n  HostName 6.6.6.6"}]`)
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
	hosts, err := config.ParseSSHConfigFile(dest)
	if err != nil {
		t.Fatalf("parse installed config: %v\n%s", err, written)
	}
	if len(hosts) != 1 || hosts[0].Name != "web" {
		t.Fatalf("injected Host block reached installed config: %+v\n%s", hosts, written)
	}
}

// An existing "Include=<pattern>" line in ~/.ssh/config (valid OpenSSH) must
// be recognized so Apply does not prepend a duplicate Include on every import.
func TestIncludeCoversRecognizesKeywordEquals(t *testing.T) {
	mainCfg := filepath.Join(t.TempDir(), "config")
	dir := filepath.Dir(mainCfg)
	destAbs := filepath.Join(dir, "config.d", "tabby.conf")

	for _, body := range []string{
		"Include=config.d/*",
		"include=config.d/*",
		"Include= config.d/*",
	} {
		if !includeCovers(body, dir, destAbs) {
			t.Errorf("includeCovers(%q) = false, want true", body)
		}
	}
}
