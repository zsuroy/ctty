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

func TestCompleteSearchQuery(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		toComplete string
		tagsOnly   bool
		namesOnly  bool
		want       []string
		directive  cobra.ShellCompDirective
	}{
		{
			name:      "empty query offers visible host names and tags",
			want:      []string{"prod-server", "dev-server", "staging-db", "prod", "web", "dev", "db"},
			directive: cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:       "prefix is case insensitive and covers names and tags",
			toComplete: "DEV",
			want:       []string{"dev-server", "dev"},
			directive:  cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:       "hash prefix offers tagged spellings only",
			toComplete: "#w",
			want:       []string{"#web"},
			directive:  cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:       "tags only drops host names",
			toComplete: "pro",
			tagsOnly:   true,
			want:       []string{"prod"},
			directive:  cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:       "names only drops tags",
			toComplete: "dev",
			namesOnly:  true,
			want:       []string{"dev-server"},
			directive:  cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:       "query already supplied",
			args:       []string{"prod"},
			toComplete: "",
			want:       []string{},
			directive:  cobra.ShellCompDirectiveNoFileComp,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, directive := completeSearchQuery(tt.args, tt.toComplete, tt.tagsOnly, tt.namesOnly, testHostLoader())
			if directive != tt.directive {
				t.Errorf("directive = %v, want %v", directive, tt.directive)
			}
			if len(got) != len(tt.want) || (len(got) > 0 && !reflect.DeepEqual(got, tt.want)) {
				t.Errorf("completions = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCompleteSearchQueryLoadError(t *testing.T) {
	load := func() ([]config.SSHHost, error) { return nil, errors.New("boom") }
	got, directive := completeSearchQuery(nil, "", false, false, load)
	if len(got) != 0 {
		t.Errorf("expected no completions on load error, got %v", got)
	}
	if directive != cobra.ShellCompDirectiveError {
		t.Errorf("directive = %v, want ShellCompDirectiveError", directive)
	}
}

func TestSearchCompletionRegistered(t *testing.T) {
	if searchCmd.ValidArgsFunction == nil {
		t.Fatal("search should register a ValidArgsFunction")
	}
	fn, ok := searchCmd.GetFlagCompletionFunc("format")
	if !ok || fn == nil {
		t.Fatal("search should register completion for --format")
	}
	got, directive := fn(searchCmd, nil, "js")
	if directive != cobra.ShellCompDirectiveNoFileComp || !reflect.DeepEqual(got, []string{"json"}) {
		t.Errorf("--format completion = %v, %v; want [json], NoFileComp", got, directive)
	}
}

// TestSearchDynamicCompletion drives Cobra's hidden __complete command to
// confirm the generated completion scripts expose the new candidates.
func TestSearchDynamicCompletion(t *testing.T) {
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

	// Cobra reuses the command between __complete calls in a test process, so
	// reset the package-level flag values before driving each case.
	completeSearch := func(args ...string) string {
		tagsOnly, namesOnly = false, false
		searchCmd.Flags().Lookup("tags").Changed = false
		searchCmd.Flags().Lookup("names").Changed = false
		return runDynamicCompletion(t, args...)
	}

	got := completeSearch("search", "")
	for _, want := range []string{"prod-server", "dev-server", "prod", "web", "dev"} {
		if !strings.Contains(got, want+"\t") && !strings.Contains(got, want+"\n") {
			t.Errorf("__complete search '' should offer %q, got:\n%s", want, got)
		}
	}
	for _, hidden := range []string{"secret-host", "hidden"} {
		if strings.Contains(got, hidden) {
			t.Errorf("__complete search '' should hide %q, got:\n%s", hidden, got)
		}
	}

	got = completeSearch("search", "#w")
	if !strings.Contains(got, "#web") {
		t.Errorf("__complete search '#w' should offer #web, got:\n%s", got)
	}

	got = completeSearch("search", "--tags", "pro")
	if !strings.Contains(got, "prod") {
		t.Errorf("__complete search --tags 'pro' should offer prod, got:\n%s", got)
	}
	if strings.Contains(got, "prod-server") {
		t.Errorf("__complete search --tags 'pro' should not offer host names, got:\n%s", got)
	}

	got = completeSearch("search", "--names", "dev")
	if !strings.Contains(got, "dev-server") {
		t.Errorf("__complete search --names 'dev' should offer dev-server, got:\n%s", got)
	}

	got = completeSearch("search", "--format", "")
	for _, want := range []string{"table", "json", "simple"} {
		if !strings.Contains(got, want) {
			t.Errorf("__complete search --format '' should offer %q, got:\n%s", want, got)
		}
	}

	got = completeSearch("search", "prod", "")
	if strings.Contains(got, "prod-server") {
		t.Errorf("__complete search with a query should not complete again, got:\n%s", got)
	}
}

func TestSearchMutuallyExclusiveFlags(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := filepath.Join(tmpDir, "config")
	if err := os.WriteFile(cfg, []byte("Host example\n    HostName 10.0.0.1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	original := configFile
	defer func() {
		configFile = original
		RootCmd.SetArgs(nil)
	}()
	configFile = cfg

	RootCmd.SetArgs([]string{"search", "--tags", "--names", "example"})
	err := RootCmd.Execute()
	if err == nil {
		t.Fatal("expected an error when --tags and --names are combined")
	}
	if !strings.Contains(err.Error(), "tags") || !strings.Contains(err.Error(), "names") {
		t.Errorf("error should name both conflicting flags, got: %v", err)
	}
}
