package cmd

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// A host alias read from a hand-edited or legacy ssh_config can begin with
// '-'. It must be separated from ssh options by '--' so it is never parsed as
// an option when connecting.
func TestConnectToHostSeparatesOptionsWithDoubleDash(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmpDir)
	t.Setenv("HOME", tmpDir)
	t.Setenv("APPDATA", tmpDir)

	alias := "-oBatchMode=yes"
	cfgPath := filepath.Join(tmpDir, "ssh_config")
	cfg := "Host " + alias + "\n    HostName 10.0.0.9\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	origConfigFile := configFile
	configFile = cfgPath
	t.Cleanup(func() { configFile = origConfigFile })

	var gotArgs []string
	var errBuf bytes.Buffer
	code := connectToHostWithDeps(alias, []string{"uptime"}, true, &errBuf, func(args, _ []string, _ io.Writer) int {
		gotArgs = append([]string(nil), args...)
		return 0
	})
	if code != 0 {
		t.Fatalf("connectToHostWithDeps = %d, want 0 (stderr=%q)", code, errBuf.String())
	}
	found := false
	for i := 0; i+1 < len(gotArgs); i++ {
		if gotArgs[i] == "--" && gotArgs[i+1] == alias {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected '-- %q' in ssh args, got %v", alias, gotArgs)
	}
	if len(gotArgs) < 2 || gotArgs[len(gotArgs)-1] != "uptime" {
		t.Fatalf("remote command missing from ssh args: %v", gotArgs)
	}
}
