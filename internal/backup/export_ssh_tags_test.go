package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
)

// exportTagsHas reports whether tags contains want (exact match).
func exportTagsHas(tags []string, want string) bool {
	for _, t := range tags {
		if t == want {
			return true
		}
	}
	return false
}

// TestExportSSHRoundTripsTags guards the placement of "# tags:" comments in
// SSH-format exports. The config parser assigns a tag comment to the NEXT Host
// block (tags accumulate until a Host line opens), which is why every ctty
// writer emits the comment before "Host". ExportData used to write it after
// the host's fields instead. With a single host the end-of-file fallback
// happened to hide the mistake, but with two or more hosts every host's tags
// shifted onto the following one and the last host's tags were dropped.
func TestExportSSHRoundTripsTags(t *testing.T) {
	tmpDir := t.TempDir()
	in := filepath.Join(tmpDir, "in_config")
	// Canonical ctty layout: each tag comment precedes the Host it belongs to.
	src := `# Tags: prod, web
Host web1
    HostName 10.0.0.1
    User alice

# Tags: db, internal
Host db1
    HostName 10.0.0.2
    User bob
`
	if err := os.WriteFile(in, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}

	out, err := ExportData(ExportOptions{Format: "ssh", SSHConfigFile: in})
	if err != nil {
		t.Fatalf("ExportData ssh: %v", err)
	}

	// The comment must now sit before each Host line, not inside its block.
	outStr := string(out)
	if strings.Contains(outStr, "    # tags:") {
		t.Errorf("tag comment written inside a Host block:\n%s", outStr)
	}

	// Re-parse the exported config: each host must get back exactly its tags.
	outPath := filepath.Join(tmpDir, "out_config")
	if err := os.WriteFile(outPath, out, 0600); err != nil {
		t.Fatal(err)
	}
	hosts, err := config.ParseSSHConfigFile(outPath)
	if err != nil {
		t.Fatalf("re-parse exported config: %v", err)
	}
	got := make(map[string][]string, len(hosts))
	for _, h := range hosts {
		got[h.Name] = h.Tags
	}

	for _, want := range []struct {
		name string
		tags []string
	}{
		{"web1", []string{"prod", "web"}},
		{"db1", []string{"db", "internal"}},
	} {
		tags := got[want.name]
		for _, tag := range want.tags {
			if !exportTagsHas(tags, tag) {
				t.Errorf("host %q lost tag %q: got tags %v\nfull export:\n%s",
					want.name, tag, tags, outStr)
			}
		}
	}
}

// TestExportSSHNoTagsDoesNotLeak ensures a host without tags does not inherit a
// tag comment that belonged to the previous host after the layout change.
func TestExportSSHNoTagsDoesNotLeak(t *testing.T) {
	tmpDir := t.TempDir()
	in := filepath.Join(tmpDir, "in_config")
	src := `# Tags: prod
Host tagged
    HostName 10.0.0.1

Host untagged
    HostName 10.0.0.2
`
	if err := os.WriteFile(in, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := ExportData(ExportOptions{Format: "ssh", SSHConfigFile: in})
	if err != nil {
		t.Fatalf("ExportData ssh: %v", err)
	}
	outPath := filepath.Join(tmpDir, "out_config")
	if err := os.WriteFile(outPath, out, 0600); err != nil {
		t.Fatal(err)
	}
	hosts, err := config.ParseSSHConfigFile(outPath)
	if err != nil {
		t.Fatalf("re-parse exported config: %v", err)
	}
	got := make(map[string][]string, len(hosts))
	for _, h := range hosts {
		got[h.Name] = h.Tags
	}
	if !exportTagsHas(got["tagged"], "prod") {
		t.Errorf("tagged host lost its tag: %v\nfull export:\n%s", got["tagged"], string(out))
	}
	if len(got["untagged"]) != 0 {
		t.Errorf("untagged host inherited tags: %v\nfull export:\n%s", got["untagged"], string(out))
	}
}
