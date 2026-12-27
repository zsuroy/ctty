package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
)

// TestExportSSHRoundTripsOptionsAndCommands guards that an SSH-format export
// writes every field the parser knows about, not just the basic connection
// tuple. `ctty export --format ssh --tags prod > ~/.ssh/config.d/prod.conf`
// is a documented workflow: dropping RemoteCommand, RequestTTY or free-form
// Options (e.g. ServerAliveInterval, StrictHostKeyChecking, SetEnv) silently
// stripped those settings from the exported config on re-read/import.
func TestExportSSHRoundTripsOptionsAndCommands(t *testing.T) {
	tmpDir := t.TempDir()
	in := filepath.Join(tmpDir, "in_config")
	src := `# Tags: prod, web
Host web1
    HostName 10.0.0.1
    User alice
    Port 2222
    IdentityFile ~/.ssh/id_prod
    ProxyJump bastion
    ProxyCommand=ssh -W %h:%p bastion
    RemoteCommand cd /srv && bash -l
    RequestTTY force
    ServerAliveInterval 30
    StrictHostKeyChecking accept-new
    Compression=yes

# Tags: db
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
	outStr := string(out)
	outPath := filepath.Join(tmpDir, "out_config")
	if err := os.WriteFile(outPath, out, 0600); err != nil {
		t.Fatal(err)
	}
	hosts, err := config.ParseSSHConfigFile(outPath)
	if err != nil {
		t.Fatalf("re-parse exported config: %v", err)
	}
	byName := make(map[string]config.SSHHost, len(hosts))
	for _, h := range hosts {
		byName[h.Name] = h
	}

	web, ok := byName["web1"]
	if !ok {
		t.Fatalf("web1 missing from exported config:\n%s", outStr)
	}
	if web.Hostname != "10.0.0.1" || web.User != "alice" || web.Port != "2222" ||
		web.Identity != "~/.ssh/id_prod" || web.ProxyJump != "bastion" ||
		web.ProxyCommand != "ssh -W %h:%p bastion" {
		t.Errorf("basic fields changed on round-trip: %+v\nfull export:\n%s", web, outStr)
	}
	if web.RemoteCommand != "cd /srv && bash -l" {
		t.Errorf("RemoteCommand lost on round-trip: got %q\nfull export:\n%s", web.RemoteCommand, outStr)
	}
	if web.RequestTTY != "force" {
		t.Errorf("RequestTTY lost on round-trip: got %q\nfull export:\n%s", web.RequestTTY, outStr)
	}
	for _, opt := range []string{"ServerAliveInterval 30", "StrictHostKeyChecking accept-new", "Compression=yes"} {
		if !strings.Contains(web.Options, opt) {
			t.Errorf("SSH option %q lost on round-trip: got Options %q\nfull export:\n%s",
				opt, web.Options, outStr)
		}
	}
	for _, tag := range []string{"prod", "web"} {
		if !exportTagsHas(web.Tags, tag) {
			t.Errorf("web1 lost tag %q: got %v\nfull export:\n%s", tag, web.Tags, outStr)
		}
	}

	db, ok := byName["db1"]
	if !ok {
		t.Fatalf("db1 missing from exported config:\n%s", outStr)
	}
	if db.Hostname != "10.0.0.2" || db.User != "bob" || !exportTagsHas(db.Tags, "db") {
		t.Errorf("db1 changed on round-trip: %+v\nfull export:\n%s", db, outStr)
	}
}

// TestExportSSHWithTagsKeepsOptions verifies the documented tag-filtered
// export workflow preserves custom options on the selected hosts only.
func TestExportSSHWithTagsKeepsOptions(t *testing.T) {
	tmpDir := t.TempDir()
	in := filepath.Join(tmpDir, "in_config")
	src := `# Tags: prod
Host web1
    HostName 10.0.0.1
    ServerAliveInterval 60
    RemoteCommand uptime

# Tags: dev
Host web2
    HostName 10.0.0.2
    Compression yes
`
	if err := os.WriteFile(in, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}

	out, err := ExportData(ExportOptions{
		Format:        "ssh",
		SSHConfigFile: in,
		Tags:          []string{"prod"},
	})
	if err != nil {
		t.Fatalf("ExportData ssh: %v", err)
	}
	outStr := string(out)
	outPath := filepath.Join(tmpDir, "out_config")
	if err := os.WriteFile(outPath, out, 0600); err != nil {
		t.Fatal(err)
	}
	hosts, err := config.ParseSSHConfigFile(outPath)
	if err != nil {
		t.Fatalf("re-parse exported config: %v", err)
	}
	if len(hosts) != 1 || hosts[0].Name != "web1" {
		t.Fatalf("tag filter failed: got %+v\nfull export:\n%s", hosts, outStr)
	}
	if hosts[0].RemoteCommand != "uptime" || !strings.Contains(hosts[0].Options, "ServerAliveInterval 60") {
		t.Errorf("tag-filtered export lost options: %+v\nfull export:\n%s", hosts[0], outStr)
	}
}
