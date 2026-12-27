package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/zsuroy/ctty/internal/config"
)

func TestCompleteSingleHostName(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		toComplete string
		want       []string
		directive  cobra.ShellCompDirective
	}{
		{
			name:      "empty prefix returns only visible hosts",
			want:      []string{"prod-server", "dev-server", "staging-db"},
			directive: cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:       "prefix is case insensitive",
			toComplete: "DEV",
			want:       []string{"dev-server"},
			directive:  cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:       "hidden host is never offered even with exact prefix",
			toComplete: "secret",
			want:       []string{},
			directive:  cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:       "later positional arguments are not completed",
			args:       []string{"prod-server"},
			toComplete: "dev",
			want:       nil,
			directive:  cobra.ShellCompDirectiveNoFileComp,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, directive := completeSingleHostName(tt.args, tt.toComplete, testHostLoader())
			if directive != tt.directive {
				t.Errorf("directive = %v, want %v", directive, tt.directive)
			}
			if len(got) != len(tt.want) || (len(got) > 0 && !reflect.DeepEqual(got, tt.want)) {
				t.Errorf("completions = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCompleteSingleHostNameLoadError(t *testing.T) {
	load := func() ([]config.SSHHost, error) { return nil, errors.New("boom") }
	got, directive := completeSingleHostName(nil, "", load)
	if len(got) != 0 {
		t.Errorf("expected no completions on load error, got %v", got)
	}
	if directive != cobra.ShellCompDirectiveError {
		t.Errorf("directive = %v, want ShellCompDirectiveError", directive)
	}
}

// TestSingleHostCommandsHideHiddenHosts drives Cobra's __complete command for
// the root connect command and `ctty info`, both of which take a single host
// positional. Hidden hosts must stay out of completion just as they stay out
// of the host list.
func TestSingleHostCommandsHideHiddenHosts(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := filepath.Join(tmpDir, "config")
	sshConfig := `# Tags: prod, web
Host prod-server
    HostName 10.0.0.1

# Tags: hidden
Host secret-host
    HostName 10.0.0.2

Host plain-server
    HostName 10.0.0.3
`
	if err := os.WriteFile(cfg, []byte(sshConfig), 0600); err != nil {
		t.Fatal(err)
	}

	original := configFile
	defer func() { configFile = original }()
	configFile = cfg

	for _, cmdArgs := range [][]string{{}, {"info"}} {
		got := runDynamicCompletion(t, append(cmdArgs, "")...)
		name := "root"
		if len(cmdArgs) > 0 {
			name = cmdArgs[0]
		}
		for _, host := range []string{"prod-server", "plain-server"} {
			if !strings.Contains(got, host+"\t") && !strings.Contains(got, host+"\n") {
				t.Errorf("__complete %s '' should offer %q, got:\n%s", name, host, got)
			}
		}
		if strings.Contains(got, "secret-host\t") || strings.Contains(got, "secret-host\n") {
			t.Errorf("__complete %s '' must not offer hidden host secret-host, got:\n%s", name, got)
		}
	}

	// A second positional argument is not completed for either command.
	got := runDynamicCompletion(t, "info", "prod-server", "")
	if strings.Contains(got, "plain-server\t") || strings.Contains(got, "plain-server\n") {
		t.Errorf("__complete info prod-server '' should not complete a second host, got:\n%s", got)
	}
}
