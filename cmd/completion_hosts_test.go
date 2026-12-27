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

func testHostLoader() hostCompletionLoader {
	return func() ([]config.SSHHost, error) {
		return []config.SSHHost{
			{Name: "prod-server", Hostname: "10.0.0.1", Tags: []string{"prod", "web"}},
			{Name: "dev-server", Hostname: "10.0.0.2", Tags: []string{"dev", "web"}},
			{Name: "staging-db", Hostname: "10.0.0.3", Tags: []string{"prod", "db"}},
			{Name: "secret-host", Hostname: "10.0.0.4", Tags: []string{"hidden"}},
		}, nil
	}
}

func TestCompleteHostNames(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		toComplete string
		want       []string
		directive  cobra.ShellCompDirective
	}{
		{
			name:      "empty prefix returns all visible hosts",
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
			name:      "works at later positions and skips used hosts",
			args:      []string{"prod-server", "dev-server"},
			want:      []string{"staging-db"},
			directive: cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:       "used host match is case insensitive",
			args:       []string{"PROD-SERVER"},
			toComplete: "prod",
			want:       []string{},
			directive:  cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:      "all hosts used returns nothing",
			args:      []string{"prod-server", "dev-server", "staging-db", "secret-host"},
			want:      []string{},
			directive: cobra.ShellCompDirectiveNoFileComp,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, directive := completeHostNames(tt.args, tt.toComplete, testHostLoader())
			if directive != tt.directive {
				t.Errorf("directive = %v, want %v", directive, tt.directive)
			}
			if len(got) != len(tt.want) || (len(got) > 0 && !reflect.DeepEqual(got, tt.want)) {
				t.Errorf("completions = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCompleteHostNamesLoadError(t *testing.T) {
	load := func() ([]config.SSHHost, error) { return nil, errors.New("boom") }
	got, directive := completeHostNames(nil, "", load)
	if len(got) != 0 {
		t.Errorf("expected no completions on load error, got %v", got)
	}
	if directive != cobra.ShellCompDirectiveError {
		t.Errorf("directive = %v, want ShellCompDirectiveError", directive)
	}
}

func TestCompleteHostTags(t *testing.T) {
	tests := []struct {
		name       string
		toComplete string
		want       []string
	}{
		{name: "empty prefix lists unique visible tags", want: []string{"prod", "web", "dev", "db"}},
		{name: "prefix filters tags", toComplete: "d", want: []string{"dev", "db"}},
		{name: "csv keeps earlier tags", toComplete: "prod,w", want: []string{"prod,web"}},
		{name: "no match", toComplete: "zzz", want: []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, directive := completeHostTags(tt.toComplete, testHostLoader())
			if directive != cobra.ShellCompDirectiveNoFileComp {
				t.Errorf("directive = %v, want ShellCompDirectiveNoFileComp", directive)
			}
			if len(got) != len(tt.want) || (len(got) > 0 && !reflect.DeepEqual(got, tt.want)) {
				t.Errorf("completions = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMultiHostCompletionRegistered(t *testing.T) {
	for _, cmd := range []*cobra.Command{pingCmd, peekCmd} {
		if cmd.ValidArgsFunction == nil {
			t.Errorf("%s should register a ValidArgsFunction", cmd.Name())
			continue
		}
		for _, flag := range []string{"format", "tags"} {
			fn, ok := cmd.GetFlagCompletionFunc(flag)
			if !ok || fn == nil {
				t.Errorf("%s should register completion for --%s", cmd.Name(), flag)
			}
		}
	}
}

// TestMultiHostDynamicCompletion drives Cobra's hidden __complete command to
// confirm that hosts are offered after the first positional argument and that
// already-typed hosts are not repeated.
func TestMultiHostDynamicCompletion(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := filepath.Join(tmpDir, "config")
	sshConfig := `# Tags: prod, web
Host prod-server
    HostName 10.0.0.1

# Tags: dev, web
Host dev-server
    HostName 10.0.0.2

# Tags: prod, db
Host staging-db
    HostName 10.0.0.3
`
	if err := os.WriteFile(cfg, []byte(sshConfig), 0600); err != nil {
		t.Fatal(err)
	}

	original := configFile
	defer func() { configFile = original }()
	configFile = cfg

	// After one host is typed, the remaining hosts must still be offered.
	got := runDynamicCompletion(t, "ping", "prod-server", "")
	for _, host := range []string{"dev-server", "staging-db"} {
		if !strings.Contains(got, host+"\t") && !strings.Contains(got, host+"\n") {
			t.Errorf("__complete ping prod-server '' should offer %q, got:\n%s", host, got)
		}
	}
	if strings.Contains(got, "prod-server\t") || strings.Contains(got, "prod-server\n") {
		t.Errorf("__complete ping prod-server '' should not repeat the typed host, got:\n%s", got)
	}

	// Same for peek, including a later position with two hosts already typed.
	got = runDynamicCompletion(t, "peek", "prod-server", "dev-server", "")
	if !strings.Contains(got, "staging-db") {
		t.Errorf("__complete peek prod-server dev-server '' should offer staging-db, got:\n%s", got)
	}

	// Flag completions are wired through the generated scripts too.
	got = runDynamicCompletion(t, "ping", "--format", "")
	if !strings.Contains(got, "table") || !strings.Contains(got, "json") {
		t.Errorf("__complete ping --format '' should offer table/json, got:\n%s", got)
	}
	got = runDynamicCompletion(t, "peek", "--tags", "pro")
	if !strings.Contains(got, "prod") {
		t.Errorf("__complete peek --tags 'pro' should offer prod, got:\n%s", got)
	}
}
