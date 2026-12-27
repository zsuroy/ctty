package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/ftpconfig"
	"github.com/zsuroy/ctty/internal/s3config"
	"github.com/zsuroy/ctty/internal/serialconfig"
	"github.com/zsuroy/ctty/internal/telnetconfig"
	"github.com/zsuroy/ctty/internal/webdavconfig"
)

// resetOutputFormatVars clears package-level flag variables AND Cobra's
// per-command Changed markers so repeated RootCmd.Execute calls in the same
// process do not inherit flag state from earlier tests (e.g. search's
// mutually-exclusive --tags/--names pair).
func resetOutputFormatVars() {
	var resetFlags func(c *cobra.Command)
	resetFlags = func(c *cobra.Command) {
		c.LocalFlags().VisitAll(func(f *pflag.Flag) {
			f.Changed = false
			_ = f.Value.Set(f.DefValue)
		})
		for _, child := range c.Commands() {
			resetFlags(child)
		}
	}
	resetFlags(RootCmd)

	configFile = ""
	hostFlagFormat, hostFlagJSON = "", false
	outputFormat, searchJSON = "table", false
	execFormat, execJSON = "", false
	exportFormat, exportJSON = "", false
	backupFormat, backupJSON = "", false
	restoreFormat, restoreJSON = "", false
	peekFormat, peekJSON = "", false
	pingFormat, pingJSON = "", false
	quickListFormat, quickJSON = "", false
	ftpFormat, ftpJSON, ftpLsFormat, ftpLsJSON = "", false, "", false
	sftpLsFormat, sftpLsJSON = "", false
	webdavFormat, webdavJSON, webdavLsFormat, webdavLsJSON = "", false, "", false
	s3Format, s3JSON, s3LsFormat, s3LsJSON = "", false, "", false
	serialFormat, serialJSON = "", false
	telnetFormat, telnetJSON = "", false
	RootCmd.SetArgs(nil)
}

func captureRootOutput(t *testing.T, args ...string) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w

	var buf bytes.Buffer
	readDone := make(chan error, 1)
	go func() { _, err := io.Copy(&buf, r); readDone <- err }()

	RootCmd.SetArgs(args)
	execErr := RootCmd.Execute()

	_ = w.Close()
	os.Stdout = old
	if err := <-readDone; err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	return buf.String(), execErr
}

// TestJSONShorthandFlagsAndFormatCompletion checks that every agent-facing
// command exposes the --json shorthand and --format value completion.
func TestJSONShorthandFlagsAndFormatCompletion(t *testing.T) {
	commands := []struct {
		path  []string
		want  []string
		jsonF string
	}{
		{[]string{"add"}, []string{"json"}, "json"},
		{[]string{"edit"}, []string{"json"}, "json"},
		{[]string{"search"}, []string{"table", "json", "simple"}, "json"},
		{[]string{"exec"}, []string{"json"}, "json"},
		{[]string{"export"}, []string{"json", "ssh"}, "json"},
		{[]string{"quickcmd"}, []string{"json"}, "json"},
		{[]string{"backup"}, []string{"table", "json"}, "json"},
		{[]string{"restore"}, []string{"table", "json"}, "json"},
		{[]string{"peek"}, []string{"table", "json"}, "json"},
		{[]string{"ping"}, []string{"table", "json"}, "json"},
		{[]string{"ftp"}, []string{"json"}, "json"},
		{[]string{"ftp", "ls"}, []string{"json"}, "json"},
		{[]string{"sftp", "ls"}, []string{"json"}, "json"},
		{[]string{"webdav"}, []string{"json"}, "json"},
		{[]string{"webdav", "ls"}, []string{"json"}, "json"},
		{[]string{"s3"}, []string{"json"}, "json"},
		{[]string{"s3", "ls"}, []string{"json"}, "json"},
		{[]string{"serial"}, []string{"json"}, "json"},
		{[]string{"telnet"}, []string{"json"}, "json"},
	}
	for _, tc := range commands {
		name := strings.Join(tc.path, " ")
		t.Run(name, func(t *testing.T) {
			cmd, _, err := RootCmd.Find(tc.path)
			if err != nil || cmd == nil || cmd.Name() != tc.path[len(tc.path)-1] {
				t.Fatalf("find %q: cmd=%v err=%v", name, cmd, err)
			}
			formatFlag := cmd.Flags().Lookup("format")
			if formatFlag == nil {
				t.Fatalf("%s missing --format flag", name)
			}
			jsonFlag := cmd.Flags().Lookup("json")
			if jsonFlag == nil || jsonFlag.Value.Type() != "bool" {
				t.Fatalf("%s missing bool --json flag", name)
			}
			fn, ok := cmd.GetFlagCompletionFunc("format")
			if !ok || fn == nil {
				t.Fatalf("%s missing --format completion", name)
			}
			got, directive := fn(cmd, nil, "")
			if directive != cobra.ShellCompDirectiveNoFileComp {
				t.Errorf("%s --format completion directive = %v, want NoFileComp", name, directive)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("%s --format completion = %v, want %v", name, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("%s --format completion[%d] = %q, want %q", name, i, got[i], tc.want[i])
				}
			}
		})
	}
}

// TestOutputFormatCaseInsensitiveAndJSONShorthand drives the real CLI with
// mixed-case --format values and --json shorthands on commands that can run
// without network access, asserting machine-readable output in each case.
func TestOutputFormatCaseInsensitiveAndJSONShorthand(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)

	cfg := filepath.Join(dir, "ssh_config")
	if err := os.WriteFile(cfg, []byte("Host web1\n  HostName 10.0.0.1\n  User alice\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ftpconfig.Add(ftpconfig.FTPSite{Name: "nas", Host: "nas.test", Port: 21}); err != nil {
		t.Fatal(err)
	}
	if err := s3config.Add(s3config.S3Site{Name: "minio", Endpoint: "http://minio.test", AccessKey: "ak"}); err != nil {
		t.Fatal(err)
	}
	if err := webdavconfig.Add(webdavconfig.WebDAVSite{Name: "drive", URL: "http://dav.test"}); err != nil {
		t.Fatal(err)
	}
	if err := serialconfig.Add(serialconfig.SerialDevice{Name: "tty1", Device: "COM1"}); err != nil {
		t.Fatal(err)
	}
	if err := telnetconfig.Add(telnetconfig.TelnetHost{Name: "sw1", Host: "10.0.0.2"}); err != nil {
		t.Fatal(err)
	}

	defer resetOutputFormatVars()

	tests := []struct {
		name  string
		args  []string
		check func(t *testing.T, out string)
	}{
		{
			name: "search --format JSON",
			args: []string{"search", "--format", "JSON"},
			check: func(t *testing.T, out string) {
				var hosts []config.SSHHost
				if err := json.Unmarshal([]byte(out), &hosts); err != nil || len(hosts) != 1 || hosts[0].Name != "web1" {
					t.Fatalf("expected JSON host list, got %q (%v)", out, err)
				}
			},
		},
		{
			name: "search --json",
			args: []string{"search", "--json"},
			check: func(t *testing.T, out string) {
				var hosts []config.SSHHost
				if err := json.Unmarshal([]byte(out), &hosts); err != nil || len(hosts) != 1 {
					t.Fatalf("expected JSON host list, got %q (%v)", out, err)
				}
			},
		},
		{
			name: "search --format SIMPLE",
			args: []string{"search", "--format", " SIMPLE "},
			check: func(t *testing.T, out string) {
				if !strings.Contains(out, "web1") || strings.Contains(out, "[") {
					t.Fatalf("expected simple output, got %q", out)
				}
			},
		},
		{
			name: "export --format SSH",
			args: []string{"export", "--format", "SSH"},
			check: func(t *testing.T, out string) {
				if !strings.Contains(out, "Host web1") || !strings.Contains(out, "HostName 10.0.0.1") {
					t.Fatalf("expected OpenSSH config, got %q", out)
				}
			},
		},
		{
			name: "export --json",
			args: []string{"export", "--json"},
			check: func(t *testing.T, out string) {
				if !json.Valid([]byte(out)) || strings.Contains(out, "Host web1") {
					t.Fatalf("expected JSON export, got %q", out)
				}
			},
		},
		{
			name: "ftp --format JSON list",
			args: []string{"ftp", "--format", " Json ", "list"},
			check: func(t *testing.T, out string) {
				var sites []ftpconfig.FTPSite
				if err := json.Unmarshal([]byte(out), &sites); err != nil || len(sites) != 1 || sites[0].Name != "nas" {
					t.Fatalf("expected JSON FTP site list, got %q (%v)", out, err)
				}
			},
		},
		{
			name: "ftp --json list",
			args: []string{"ftp", "--json", "list"},
			check: func(t *testing.T, out string) {
				var sites []ftpconfig.FTPSite
				if err := json.Unmarshal([]byte(out), &sites); err != nil || len(sites) != 1 {
					t.Fatalf("expected JSON FTP site list, got %q (%v)", out, err)
				}
			},
		},
		{
			name: "s3 --format JSON list",
			args: []string{"s3", "--format", "JSON", "list"},
			check: func(t *testing.T, out string) {
				var sites []s3config.S3Site
				if err := json.Unmarshal([]byte(out), &sites); err != nil || len(sites) != 1 || sites[0].Name != "minio" {
					t.Fatalf("expected JSON S3 site list, got %q (%v)", out, err)
				}
			},
		},
		{
			name: "webdav --format JSON list",
			args: []string{"webdav", "--format", "JSON", "list"},
			check: func(t *testing.T, out string) {
				var sites []webdavconfig.WebDAVSite
				if err := json.Unmarshal([]byte(out), &sites); err != nil || len(sites) != 1 || sites[0].Name != "drive" {
					t.Fatalf("expected JSON WebDAV site list, got %q (%v)", out, err)
				}
			},
		},
		{
			name: "serial --format JSON list",
			args: []string{"serial", "--format", "JSON", "list"},
			check: func(t *testing.T, out string) {
				var hosts []serialconfig.SerialDevice
				if err := json.Unmarshal([]byte(out), &hosts); err != nil || len(hosts) != 1 || hosts[0].Name != "tty1" {
					t.Fatalf("expected JSON serial host list, got %q (%v)", out, err)
				}
			},
		},
		{
			name: "telnet --format JSON list",
			args: []string{"telnet", "--format", "JSON", "list"},
			check: func(t *testing.T, out string) {
				var hosts []telnetconfig.TelnetHost
				if err := json.Unmarshal([]byte(out), &hosts); err != nil || len(hosts) != 1 || hosts[0].Name != "sw1" {
					t.Fatalf("expected JSON telnet host list, got %q (%v)", out, err)
				}
			},
		},
		{
			name: "quickcmd serial list --format JSON",
			args: []string{"quickcmd", "serial", "list", "--format", "JSON"},
			check: func(t *testing.T, out string) {
				var list quickCmdList
				if err := json.Unmarshal([]byte(out), &list); err != nil || list.Protocol != "serial" {
					t.Fatalf("expected JSON quickcmd list, got %q (%v)", out, err)
				}
			},
		},
		{
			name: "quickcmd serial list --json",
			args: []string{"quickcmd", "serial", "list", "--json"},
			check: func(t *testing.T, out string) {
				var list quickCmdList
				if err := json.Unmarshal([]byte(out), &list); err != nil || list.Protocol != "serial" {
					t.Fatalf("expected JSON quickcmd list, got %q (%v)", out, err)
				}
			},
		},
		{
			name: "add --json",
			args: []string{"add", "--name", "web2", "--hostname", "10.0.0.9", "--json"},
			check: func(t *testing.T, out string) {
				var res map[string]interface{}
				if err := json.Unmarshal([]byte(out), &res); err != nil || res["ok"] != true {
					t.Fatalf("expected JSON add result, got %q (%v)", out, err)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetOutputFormatVars()
			configFile = cfg
			out, err := captureRootOutput(t, tt.args...)
			if err != nil {
				t.Fatalf("%v: %v", tt.args, err)
			}
			tt.check(t, out)
		})
	}
}
