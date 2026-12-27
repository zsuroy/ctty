package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
)

// Hidden hosts are excluded from search, ping --tags, peek --tags, completion
// and the TUI, while staying explicitly connectable. exec --tags used to be the
// one selection path that exposed them: a host tagged "prod, hidden" matched
// --tags prod, so `ctty exec --tags prod --list-hosts` printed its alias and
// `--tags prod -- <cmd>` executed the remote command on it.
func TestSelectHostsSkipsHiddenOnTagMatch(t *testing.T) {
	hosts := []config.SSHHost{
		{Name: "web1", Tags: []string{"prod", "web"}},
		{Name: "secret", Tags: []string{"prod", "hidden"}},
		{Name: "db1", Tags: []string{"prod", "db"}},
		{Name: "vault", Tags: []string{"prod", "#Hidden"}},
	}

	// Tag selection must never include hidden hosts.
	got := selectHosts(hosts, []string{"prod"}, nil)
	if names := namesOf(got); len(names) != 2 || names[0] != "web1" || names[1] != "db1" {
		t.Fatalf("--tags prod: want [web1 db1], got %v", names)
	}

	// Explicit --hosts still reaches hidden hosts, just like ping --hosts.
	got = selectHosts(hosts, []string{"prod"}, []string{"secret"})
	if names := namesOf(got); len(names) != 3 || names[0] != "web1" || names[1] != "secret" || names[2] != "db1" {
		t.Fatalf("--tags prod + --hosts secret: want [web1 secret db1], got %v", names)
	}

	// A hidden-only selection must not pick up hidden hosts by tag.
	got = selectHosts(hosts, []string{"hidden"}, nil)
	if len(got) != 0 {
		t.Fatalf("--tags hidden: want empty, got %v", namesOf(got))
	}
	got = selectHosts(hosts, []string{"#hidden"}, []string{"vault"})
	if names := namesOf(got); len(names) != 1 || names[0] != "vault" {
		t.Fatalf("--tags #hidden + --hosts vault: want [vault], got %v", names)
	}

	// Hosts without any hidden tag keep their OR semantics.
	got = selectHosts(hosts[:3], []string{"prod"}, []string{"web1"})
	if names := namesOf(got); len(names) != 2 || names[0] != "web1" || names[1] != "db1" {
		t.Fatalf("no hidden hosts: want [web1 db1], got %v", names)
	}
}

func TestExecListHostsExcludesHiddenByTag(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "ssh_config")
	// Tag comments belong BEFORE their Host line — the parser attaches a
	// pending tag comment to the next Host block it opens.
	content := `# tags: prod
Host web1
  HostName 10.0.0.1

# tags: prod, hidden
Host secret
  HostName 10.0.0.2

# tags: prod
Host db1
  HostName 10.0.0.3
`
	if err := os.WriteFile(cfg, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	oldConfig, oldTags, oldHosts, oldFormat, oldList := configFile, execTags, execHosts, execFormat, execListHosts
	t.Cleanup(func() {
		configFile, execTags, execHosts, execFormat, execListHosts = oldConfig, oldTags, oldHosts, oldFormat, oldList
		RootCmd.SetArgs(nil)
	})

	configFile = cfg
	execTags = "prod"
	execHosts = ""
	execFormat = "json"
	execListHosts = true

	out := captureStdout(t, func() error {
		RootCmd.SetArgs([]string{"exec", "--list-hosts", "--format", "json"})
		return RootCmd.Execute()
	})
	var names []string
	if err := json.Unmarshal([]byte(out), &names); err != nil {
		t.Fatalf("parse list-hosts output %q: %v", out, err)
	}
	if len(names) != 2 || names[0] != "web1" || names[1] != "db1" {
		t.Fatalf("exec --tags prod --list-hosts: want [web1 db1], got %v", names)
	}
}
