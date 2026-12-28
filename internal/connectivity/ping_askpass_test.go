package connectivity

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/credential"
)

func isolatePingVault(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	credential.ResetStoreForTest()
	t.Cleanup(credential.ResetStoreForTest)
}

// installAuthFakeSSH puts a self-reexecuting fake `ssh` on PATH that emulates
// OpenSSH's BatchMode password gate and calls ctty's askpass helper.
func installAuthFakeSSH(t *testing.T, logPath string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	dir := t.TempDir()
	name := "ssh"
	if runtime.GOOS == "windows" {
		name = "ssh.exe"
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatalf("read test binary: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o755); err != nil {
		t.Fatalf("write fake ssh: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(fakeSSHReexecEnv, "1")
	t.Setenv(fakeSSHModeEnv, fakeSSHAuthMode)
	t.Setenv(fakeSSHLogEnv, logPath)
}

func TestPingProxyJumpUsesSavedPasswordAskpass(t *testing.T) {
	isolatePingVault(t)
	logPath := filepath.Join(t.TempDir(), "ssh-auth.txt")
	installAuthFakeSSH(t, logPath)
	if err := credential.SetPassword("bastion", "s3cret"); err != nil {
		t.Fatalf("seed password: %v", err)
	}
	t.Setenv(fakeSSHAuthPasswordEnv, "s3cret")

	t.Setenv(fakeSSHAuthPromptEnv, "admin@bastion's password: ")
	configFile := filepath.Join(t.TempDir(), "ssh_config")
	if err := os.WriteFile(configFile, []byte("Host pw-jump\n User alice\n ProxyJump bastion\nHost bastion\n User admin\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pm := NewPingManager(3*time.Second, configFile)
	res := pm.PingHost(context.Background(), config.SSHHost{Name: "pw-jump", ProxyJump: "bastion"})
	if res.Status != StatusOnline {
		t.Fatalf("ProxyJump hop with a saved password: got status %v (err=%v), want Online", res.Status, res.Error)
	}
}

func TestPingProxyCommandUsesSavedPasswordAskpass(t *testing.T) {
	isolatePingVault(t)
	logPath := filepath.Join(t.TempDir(), "ssh-auth.txt")
	installAuthFakeSSH(t, logPath)
	if err := credential.SetPassword("pw-proxy", "s3cret"); err != nil {
		t.Fatalf("seed password: %v", err)
	}
	t.Setenv(fakeSSHAuthPasswordEnv, "s3cret")

	t.Setenv(fakeSSHAuthPromptEnv, "alice@pw-proxy's password: ")
	configFile := filepath.Join(t.TempDir(), "ssh_config")
	if err := os.WriteFile(configFile, []byte("Host pw-proxy\n User alice\n ProxyCommand nc %h %p\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pm := NewPingManager(3*time.Second, configFile)
	res := pm.PingHost(context.Background(), config.SSHHost{Name: "pw-proxy", ProxyCommand: "nc %h %p"})
	if res.Status != StatusOnline {
		t.Fatalf("ProxyCommand host with a saved password: got status %v (err=%v), want Online", res.Status, res.Error)
	}
}

func TestPingExternalCommandStripsStaleAskpassWithoutSavedPassword(t *testing.T) {
	isolatePingVault(t)
	logPath := filepath.Join(t.TempDir(), "ssh-auth.txt")
	installAuthFakeSSH(t, logPath)
	t.Setenv("SSH_ASKPASS", "/usr/bin/gnome-ssh-askpass")
	t.Setenv("SSH_ASKPASS_REQUIRE", "force")
	t.Setenv("CTTY_ASKPASS_TOKEN", "c3RhbGU=")

	pm := NewPingManager(3*time.Second, "")
	res := pm.PingHost(context.Background(), config.SSHHost{Name: "key-jump", ProxyJump: "bastion"})
	if res.Status != StatusOffline {
		t.Fatalf("key-only host: got status %v, want Offline", res.Status)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read fake ssh log: %v", err)
	}
	log := string(data)
	if !strings.Contains(log, "BatchMode=yes\n") {
		t.Fatalf("expected BatchMode=yes for a host without a saved password; log:\n%s", log)
	}
	if !strings.Contains(log, "SSH_ASKPASS_REQUIRE=\n") || !strings.Contains(log, "SSH_ASKPASS=\n") {
		t.Fatalf("stale askpass env leaked into child ssh; log:\n%s", log)
	}
}
