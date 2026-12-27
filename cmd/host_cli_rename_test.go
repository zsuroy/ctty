package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/credential"
)

// setupHostRenameTest isolates both the SSH config and the credential vault
// in a temp directory so a rename test never touches the machine's real
// saved passwords.
func setupHostRenameTest(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config")
	if err := os.WriteFile(cfgPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	// Windows resolves the config dir from %APPDATA%, not XDG_CONFIG_HOME.
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	credential.ResetStoreForTest()
	t.Cleanup(credential.ResetStoreForTest)

	origConfigFile := configFile
	configFile = cfgPath
	t.Cleanup(func() { configFile = origConfigFile })

	resetHostFlags()
	t.Cleanup(resetHostFlags)

	if err := config.AddSSHHostToFile(config.SSHHost{
		Name: "web1", Hostname: "10.0.0.1", Port: "22",
	}, cfgPath); err != nil {
		t.Fatalf("seed host: %v", err)
	}
	return cfgPath
}

// captureHostCLIOutput keeps the success payload of editHostNonInteractive
// from leaking into the test log (and lets us check it when needed).
func captureHostCLIOutput(t *testing.T, run func()) string {
	t.Helper()
	oldStdout, oldStderr := os.Stdout, os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = w, w
	run()
	_ = w.Close()
	os.Stdout, os.Stderr = oldStdout, oldStderr
	var out bytes.Buffer
	_, _ = out.ReadFrom(r)
	return out.String()
}

func TestEditRenameMigratesSavedCredential(t *testing.T) {
	cfgPath := setupHostRenameTest(t)
	if err := credential.SetPassword("web1", "s3cret"); err != nil {
		t.Fatalf("seed password: %v", err)
	}

	hostFlagName = "web2"
	hostFlagFormat = "json"
	if err := editCmd.Flags().Set("name", "web2"); err != nil {
		t.Fatal(err)
	}
	out := captureHostCLIOutput(t, func() { editHostNonInteractive(editCmd, "web1") })
	if !strings.Contains(out, `"ok":true`) {
		t.Fatalf("unexpected CLI result: %s", out)
	}

	hosts, err := config.ParseSSHConfigFile(cfgPath)
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	if len(hosts) != 1 || hosts[0].Name != "web2" {
		t.Fatalf("renamed host not found: %+v", hosts)
	}

	if pw, ok := credential.GetPassword("web2"); !ok || pw != "s3cret" {
		t.Fatalf("password did not follow the rename: got %q, found=%v", pw, ok)
	}
	if _, ok := credential.GetPassword("web1"); ok {
		t.Fatal("stale password left under the old alias")
	}
}

func TestEditWithoutRenameKeepsSavedCredential(t *testing.T) {
	cfgPath := setupHostRenameTest(t)
	if err := credential.SetPassword("web1", "s3cret"); err != nil {
		t.Fatalf("seed password: %v", err)
	}

	hostFlagHostname = "10.0.0.2"
	hostFlagFormat = "json"
	if err := editCmd.Flags().Set("hostname", "10.0.0.2"); err != nil {
		t.Fatal(err)
	}
	captureHostCLIOutput(t, func() { editHostNonInteractive(editCmd, "web1") })

	hosts, err := config.ParseSSHConfigFile(cfgPath)
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	if len(hosts) != 1 || hosts[0].Hostname != "10.0.0.2" {
		t.Fatalf("hostname not updated: %+v", hosts)
	}
	if pw, ok := credential.GetPassword("web1"); !ok || pw != "s3cret" {
		t.Fatalf("unrelated edit lost the password: got %q, found=%v", pw, ok)
	}
}

func TestEditRenameWithNewPasswordOverridesMigratedOne(t *testing.T) {
	cfgPath := setupHostRenameTest(t)
	if err := credential.SetPassword("web1", "old-secret"); err != nil {
		t.Fatalf("seed password: %v", err)
	}

	hostFlagName = "web2"
	hostFlagPassword = "fresh-secret"
	hostFlagFormat = "json"
	if err := editCmd.Flags().Set("name", "web2"); err != nil {
		t.Fatal(err)
	}
	if err := editCmd.Flags().Set("password", "fresh-secret"); err != nil {
		t.Fatal(err)
	}
	captureHostCLIOutput(t, func() { editHostNonInteractive(editCmd, "web1") })

	hosts, err := config.ParseSSHConfigFile(cfgPath)
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	if len(hosts) != 1 || hosts[0].Name != "web2" {
		t.Fatalf("renamed host not found: %+v", hosts)
	}
	if pw, ok := credential.GetPassword("web2"); !ok || pw != "fresh-secret" {
		t.Fatalf("re-entered password did not win: got %q, found=%v", pw, ok)
	}
	if _, ok := credential.GetPassword("web1"); ok {
		t.Fatal("stale password left under the old alias")
	}
}
