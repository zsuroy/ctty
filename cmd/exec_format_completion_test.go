package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/zsuroy/ctty/internal/config"
)

func captureExecOutput(t *testing.T, args ...string) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	RootCmd.SetArgs(args)
	execErr := RootCmd.Execute()
	_ = w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, r); err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	return buf.String(), execErr
}

func resetExecFlagVars() {
	configFile = ""
	execTags, execHosts, execFormat = "", "", ""
	execJSON = false
	execListHosts, execDryRun, execConcurrency, execTimeout = false, false, 8, 0
	RootCmd.SetArgs(nil)
}

func TestExecWantsJSON(t *testing.T) {
	tests := []struct {
		name   string
		format string
		json   bool
		want   bool
	}{
		{"default human", "", false, false},
		{"plain json", "json", false, true},
		{"uppercase JSON", "JSON", false, true},
		{"mixed case with spaces", " Json ", false, true},
		{"table format", "table", false, false},
		{"unknown format stays human", "yaml", false, false},
		{"shorthand alone", "", true, true},
		{"shorthand overrides table", "table", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			execFormat, execJSON = tt.format, tt.json
			if got := execWantsJSON(); got != tt.want {
				t.Errorf("execWantsJSON(format=%q, json=%v) = %v, want %v", tt.format, tt.json, got, tt.want)
			}
			listFmt := execListFormat()
			wantFmt := tt.format
			if tt.json {
				wantFmt = "json"
			}
			if listFmt != wantFmt {
				t.Errorf("execListFormat() = %q, want %q", listFmt, wantFmt)
			}
		})
	}
	resetExecFlagVars()
}

func TestPrintExecHostListJSONCaseInsensitive(t *testing.T) {
	hosts := []config.SSHHost{{Name: "web1"}, {Name: "db1"}}
	for _, format := range []string{"json", "JSON", " Json "} {
		out := captureStdout(t, func() error {
			return printExecHostList(hosts, format)
		})
		var names []string
		if err := json.Unmarshal([]byte(out), &names); err != nil {
			t.Fatalf("printExecHostList(%q) = %q: %v", format, out, err)
		}
		if !reflect.DeepEqual(names, []string{"web1", "db1"}) {
			t.Fatalf("printExecHostList(%q) = %v, want [web1 db1]", format, names)
		}
	}
	out := captureStdout(t, func() error {
		return printExecHostList(hosts, "")
	})
	if out != "web1\ndb1\n" {
		t.Fatalf("printExecHostList(\"\") = %q, want plain lines", out)
	}
}

// TestExecListHostsJSONFlags drives the real CLI flags (including --json and
// case-insensitive --format) through --list-hosts, which never launches ssh.
func TestExecListHostsJSONFlags(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "ssh_config")
	content := `# tags: prod
Host web1
  HostName 10.0.0.1

# tags: prod, hidden
Host secret
  HostName 10.0.0.2

# tags: dev
Host db1
  HostName 10.0.0.3
`
	if err := os.WriteFile(cfg, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	defer resetExecFlagVars()

	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"uppercase format", []string{"exec", "--tags", "prod", "--list-hosts", "--format", "JSON"}, []string{"web1"}},
		{"mixed case padded format", []string{"exec", "--tags", "prod", "--list-hosts", "--format", " Json "}, []string{"web1"}},
		{"json shorthand", []string{"exec", "--tags", "prod", "--list-hosts", "--json"}, []string{"web1"}},
		{"json shorthand with explicit hidden host", []string{"exec", "--hosts", "secret", "--list-hosts", "--json"}, []string{"secret"}},
		{"plain format stays human", []string{"exec", "--tags", "prod", "--list-hosts", "--format", "table"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configFile = cfg
			resetExecFlagVars()
			configFile = cfg
			out, err := captureExecOutput(t, tt.args...)
			if err != nil {
				t.Fatalf("exec %v: %v", tt.args, err)
			}
			if tt.want == nil {
				if strings.Contains(out, "[") {
					t.Fatalf("expected plain lines for %v, got %q", tt.args, out)
				}
				return
			}
			var names []string
			if err := json.Unmarshal([]byte(out), &names); err != nil {
				t.Fatalf("expected JSON array for %v, got %q: %v", tt.args, out, err)
			}
			if !reflect.DeepEqual(names, tt.want) {
				t.Fatalf("exec %v = %v, want %v", tt.args, names, tt.want)
			}
		})
	}
}

func TestCompleteCSVHostNames(t *testing.T) {
	load := func() ([]config.SSHHost, error) {
		return []config.SSHHost{
			{Name: "web1", Tags: []string{"prod"}},
			{Name: "web2", Tags: []string{"dev"}},
			{Name: "db1", Tags: []string{"prod"}},
			{Name: "secret", Tags: []string{"hidden"}},
		}, nil
	}
	tests := []struct {
		name       string
		toComplete string
		want       []string
	}{
		{"all visible", "", []string{"web1", "web2", "db1"}},
		{"case-insensitive prefix", "WEB", []string{"web1", "web2"}},
		{"second csv segment keeps prefix and skips selected host", "web1,we", []string{"web1,web2"}},
		{"skips already selected case-insensitively", "WEB1,", []string{"WEB1,web2", "WEB1,db1"}},
		{"hidden excluded", "s", []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, directive := completeCSVHostNames(tt.toComplete, load)
			if directive != cobra.ShellCompDirectiveNoFileComp {
				t.Errorf("directive = %v, want NoFileComp", directive)
			}
			if len(got) != len(tt.want) || (len(got) > 0 && !reflect.DeepEqual(got, tt.want)) {
				t.Errorf("completeCSVHostNames(%q) = %v, want %v", tt.toComplete, got, tt.want)
			}
		})
	}

	got, directive := completeCSVHostNames("", func() ([]config.SSHHost, error) {
		return nil, errors.New("boom")
	})
	if directive != cobra.ShellCompDirectiveError || len(got) != 0 {
		t.Errorf("load error -> %v, %v; want empty + Error", got, directive)
	}
}

func TestExecDynamicCompletion(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "ssh_config")
	content := `# tags: prod, web
Host web1
  HostName 10.0.0.1

# tags: dev
Host db1
  HostName 10.0.0.2

# tags: prod, hidden
Host secret
  HostName 10.0.0.3
`
	if err := os.WriteFile(cfg, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	original := configFile
	defer func() {
		configFile = original
		resetExecFlagVars()
	}()
	configFile = cfg

	got := runDynamicCompletion(t, "exec", "--format", "")
	if !strings.Contains(got, "json\n") || !strings.Contains(got, ":4") {
		t.Errorf("__complete exec --format '' should offer json with NoFileComp, got:\n%s", got)
	}

	got = runDynamicCompletion(t, "exec", "--tags", "pro")
	if !strings.Contains(got, "prod") {
		t.Errorf("__complete exec --tags pro should offer prod, got:\n%s", got)
	}
	if strings.Contains(got, "web1") || strings.Contains(got, "hidden") {
		t.Errorf("__complete exec --tags pro should not offer host names or hidden tags, got:\n%s", got)
	}

	got = runDynamicCompletion(t, "exec", "--hosts", "web1,d")
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) != 2 || lines[0] != "web1,db1" || lines[1] != ":4" {
		t.Errorf("__complete exec --hosts web1,d should offer only web1,db1 with NoFileComp, got:\n%s", got)
	}
	if strings.Contains(got, "secret") || strings.Contains(got, "web1,web1") {
		t.Errorf("__complete exec --hosts web1,d must exclude hidden and already-typed hosts, got:\n%s", got)
	}
}
