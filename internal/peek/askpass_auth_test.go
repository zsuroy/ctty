package peek

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/credential"
)

const (
	fakePeekSSHEnv     = "CTTY_FAKE_PEEK_SSH_CHILD"
	fakePeekAskpassEnv = "CTTY_FAKE_PEEK_ASKPASS_CHILD"
	fakePeekRecordEnv  = "CTTY_FAKE_PEEK_RECORD"
	fakePeekPassEnv    = "CTTY_FAKE_PEEK_EXPECT_PASS"
)

// TestMain lets the test binary stand in for both `ssh` and ctty's askpass
// callback in child processes, so the probe's real argv/env/auth behaviour is
// observable without a network SSH server.
func TestMain(m *testing.M) {
	if os.Getenv(fakePeekAskpassEnv) == "1" {
		if !credential.IsAskPass() {
			os.Exit(1)
		}
		_ = os.Unsetenv(fakePeekAskpassEnv)
		os.Exit(credential.HandleAskPass())
	}
	if os.Getenv(fakePeekSSHEnv) == "1" {
		os.Exit(fakePeekSSH(os.Args[1:]))
	}
	os.Exit(m.Run())
}

const fakePeekProbeOutput = " 21:00:20 up  2:14,  1 user,  load average: 0.10, 0.20, 0.30\n" +
	"---\n" +
	"             total        used        free      shared  buff/cache   available\n" +
	"Mem:            2048         512        1536           0         128        1600\n" +
	"---\n" +
	"Filesystem      Size  Used Avail Use% Mounted on\n" +
	"/dev/sda1        50G   20G   30G  40% /\n"

// fakePeekSSH emulates OpenSSH's authmethod_is_enabled gate: with
// BatchMode=yes, password and keyboard-interactive authentication are
// disabled entirely, so SSH_ASKPASS is never invoked and a password-only host
// fails with Permission denied.
func fakePeekSSH(args []string) int {
	if len(args) > 0 && args[0] == "-G" {
		fmt.Print("user alice\nhostname pw-host\nport 22\n")
		return 0
	}

	if record := os.Getenv(fakePeekRecordEnv); record != "" {
		if err := os.WriteFile(record, []byte(strings.Join(args, "\n")), 0o600); err != nil {
			return 2
		}
		return 0
	}
	if hasBatchModeYes(args) {
		fmt.Fprintln(os.Stderr, "Permission denied (publickey,password).")
		return 255
	}
	askpass := os.Getenv("SSH_ASKPASS")
	if askpass == "" || !strings.EqualFold(os.Getenv("SSH_ASKPASS_REQUIRE"), "force") {
		fmt.Fprintln(os.Stderr, "Permission denied (publickey).")
		return 255
	}
	askpassCmd := exec.Command(askpass, "alice@pw-host's password: ")
	askpassCmd.Env = append(os.Environ(), fakePeekAskpassEnv+"=1")
	out, err := askpassCmd.Output()
	if err != nil || strings.TrimRight(string(out), "\r\n") != os.Getenv(fakePeekPassEnv) {
		fmt.Fprintln(os.Stderr, "Permission denied (publickey,password).")
		return 255
	}
	fmt.Print(fakePeekProbeOutput)
	return 0
}

func hasBatchModeYes(args []string) bool {
	for i, a := range args {
		if a == "-o" && i+1 < len(args) && strings.HasPrefix(strings.ToLower(args[i+1]), "batchmode=yes") {
			return true
		}
		if strings.HasPrefix(strings.ToLower(a), "-obatchmode=yes") {
			return true
		}
	}
	return false
}

func installFakePeekSSH(t *testing.T) {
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
	t.Setenv(fakePeekSSHEnv, "1")
}

func TestFetchHostStatsUsesSavedPasswordAskpass(t *testing.T) {
	isolateAskpassVault(t)
	installFakePeekSSH(t)
	if err := credential.SetPassword("pw-host", "s3cret"); err != nil {
		t.Fatalf("seed password: %v", err)
	}
	t.Setenv(fakePeekPassEnv, "s3cret")

	configFile := filepath.Join(t.TempDir(), "ssh_config")
	if err := os.WriteFile(configFile, []byte("Host pw-host\n User alice\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stats, _, err := FetchHostStats(context.Background(), config.SSHHost{Name: "pw-host", User: "alice"}, configFile, 3*time.Second)
	if err != nil {
		t.Fatalf("FetchHostStats with a saved password failed: %v", err)
	}
	if stats == nil || stats.MemTotalMB != 2048 || stats.MemUsedMB != 512 || stats.DiskPercent != 40 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestFetchHostStatsWithoutSavedPasswordStaysNonInteractive(t *testing.T) {
	isolateAskpassVault(t)
	installFakePeekSSH(t)
	record := filepath.Join(t.TempDir(), "ssh-args.txt")
	t.Setenv(fakePeekRecordEnv, record)

	_, _, _ = FetchHostStats(context.Background(), config.SSHHost{Name: "key-host"}, "", 3*time.Second)
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("fake ssh was not invoked: %v", err)
	}
	args := strings.Split(string(data), "\n")
	if !hasBatchModeYes(args) {
		t.Fatalf("expected BatchMode=yes with no saved password; args: %v", args)
	}
}
