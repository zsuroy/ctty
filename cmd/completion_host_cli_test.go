package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// compHasLine reports whether the __complete output contains the exact
// completion value on its own line (completions without a description have no
// trailing tab).
func compHasLine(output, value string) bool {
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) == value {
			return true
		}
	}
	return false
}

func TestHostCLICompletionRegistered(t *testing.T) {
	for _, cmd := range []*cobra.Command{addCmd, editCmd} {
		for _, flag := range []string{"proxy-jump", "tags", "format"} {
			fn, ok := cmd.GetFlagCompletionFunc(flag)
			if !ok || fn == nil {
				t.Errorf("%s should register completion for --%s", cmd.Name(), flag)
			}
		}
	}
	if addCmd.ValidArgsFunction != nil {
		t.Error("add positional is a NEW alias and should not complete from existing hosts")
	}
	if editCmd.ValidArgsFunction == nil {
		t.Error("edit positional <hostname> should complete from existing hosts")
	}
}

func TestHostCLICompleteProxyJump(t *testing.T) {
	got, directive := completeHostNames(nil, "pro", testHostLoader())
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("directive = %v, want ShellCompDirectiveNoFileComp", directive)
	}
	if len(got) != 1 || got[0] != "prod-server" {
		t.Errorf("completions = %v, want [prod-server]", got)
	}
	// Hidden hosts must never be offered as a bastion alias.
	all, _ := completeHostNames(nil, "", testHostLoader())
	for _, name := range all {
		if name == "secret-host" {
			t.Errorf("hidden host should not be offered, got %v", all)
		}
	}
}

// TestHostCLIDynamicCompletion drives Cobra's hidden __complete command against
// a real config file, so the whole path (flag registration, config parsing,
// visible-host filtering) is exercised end to end for both add and edit.
func TestHostCLIDynamicCompletion(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := filepath.Join(tmpDir, "config")
	sshConfig := `# Tags: prod, web
Host prod-server
    HostName 10.0.0.1

# Tags: dev, web
Host dev-server
    HostName 10.0.0.2

# Tags: hidden
Host secret-host
    HostName 10.0.0.3
`
	if err := os.WriteFile(cfg, []byte(sshConfig), 0600); err != nil {
		t.Fatal(err)
	}

	original := configFile
	defer func() { configFile = original }()
	configFile = cfg
	// __complete parses flag values into the shared host CLI flag variables;
	// restore them (and their Changed state) so later tests start clean.
	resetHostFlags()
	defer resetHostFlags()

	// add --proxy-jump completes host aliases but not hidden hosts.
	got := runDynamicCompletion(t, "add", "--proxy-jump", "")
	if !compHasLine(got, "prod-server") || !compHasLine(got, "dev-server") {
		t.Errorf("__complete add --proxy-jump '' should offer visible hosts, got:\n%s", got)
	}
	if compHasLine(got, "secret-host") {
		t.Errorf("__complete add --proxy-jump '' must not offer hidden hosts, got:\n%s", got)
	}

	// edit --tags completes one comma-separated tag segment at a time.
	got = runDynamicCompletion(t, "edit", "--tags", "we")
	if !strings.Contains(got, "web") {
		t.Errorf("__complete edit --tags 'we' should offer web, got:\n%s", got)
	}

	// --format completes the documented json value.
	got = runDynamicCompletion(t, "add", "--format", "")
	if !strings.Contains(got, "json") {
		t.Errorf("__complete add --format '' should offer json, got:\n%s", got)
	}

	// edit's single positional completes existing hosts; hidden hosts excluded.
	got = runDynamicCompletion(t, "edit", "")
	if !compHasLine(got, "prod-server") || !compHasLine(got, "dev-server") {
		t.Errorf("__complete edit '' should offer existing hosts, got:\n%s", got)
	}
	if compHasLine(got, "secret-host") {
		t.Errorf("__complete edit '' must not offer hidden hosts, got:\n%s", got)
	}
}
