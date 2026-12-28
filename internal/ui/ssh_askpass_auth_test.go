package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/credential"
)

// Cross-platform fake ssh harness. The test binary re-executes itself as a
// copy named ssh[.exe] on PATH; init() emulates OpenSSH's BatchMode gate and
// invokes ctty's real askpass helper (also this test binary) to answer the
// single password prompt.
const (
	uiFakeSSHChildEnv      = "CTTY_UI_FAKE_SSH_CHILD"
	uiFakeSSHLogEnv        = "CTTY_UI_FAKE_SSH_LOG"
	uiFakeSSHAskpassChild  = "CTTY_UI_FAKE_ASKPASS_CHILD"
	uiFakeSSHExpectPassEnv = "CTTY_UI_FAKE_EXPECT_PASS"
)

func init() {
	if os.Getenv(uiFakeSSHAskpassChild) == "1" {
		if !credential.IsAskPass() {
			os.Exit(1)
		}
		_ = os.Unsetenv(uiFakeSSHAskpassChild)
		os.Exit(credential.HandleAskPass())
	}
	if os.Getenv(uiFakeSSHChildEnv) != "1" {
		return
	}
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "-G" {
		fmt.Print("user alice\nhostname 10.0.0.1\nport 22\n")
		os.Exit(0)
	}

	batch := uiFakeFirstEnv("BatchMode")
	require := uiFakeFirstEnv("SSH_ASKPASS_REQUIRE")
	askpass := uiFakeFirstEnv("SSH_ASKPASS")
	for i, a := range args {
		if a == "-o" && i+1 < len(args) {
			if k, v, ok := strings.Cut(args[i+1], "="); ok && strings.EqualFold(k, "BatchMode") {
				batch = strings.ToLower(v)
			}
		}
	}
	line := strings.Join(args, "\n") + "\n---\nBatchMode=" + batch + "\nSSH_ASKPASS_REQUIRE=" + require + "\nSSH_ASKPASS=" + askpass + "\n"
	if p := os.Getenv(uiFakeSSHLogEnv); p != "" {
		_ = os.WriteFile(p, []byte(line), 0o600)
	}
	// OpenSSH disables password and keyboard-interactive auth while
	// BatchMode=yes, so SSH_ASKPASS is never called in that case.
	if strings.EqualFold(require, "force") {
		if batch != "no" || askpass == "" {
			fmt.Fprintln(os.Stderr, "Permission denied (publickey,password).")
			os.Exit(255)
		}
		cmd := exec.Command(askpass, "alice@10.0.0.1's password: ")
		cmd.Env = append(os.Environ(), uiFakeSSHAskpassChild+"=1")
		out, err := cmd.Output()
		if err != nil || strings.TrimRight(string(out), "\r\n") != os.Getenv(uiFakeSSHExpectPassEnv) {
			fmt.Fprintln(os.Stderr, "Permission denied (publickey,password).")
			os.Exit(255)
		}
	}
	os.Exit(0)
}

func uiFakeFirstEnv(key string) string {
	prefix := key + "="
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, prefix) {
			return strings.TrimPrefix(kv, prefix)
		}
	}
	return ""
}

// installFakeUISSH puts a self-reexecuting fake ssh at the front of PATH and
// returns the path of the log file it writes for each invocation.
func installFakeUISSH(t *testing.T, expectPass string) string {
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
	dst := filepath.Join(dir, name)
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatalf("read test binary: %v", err)
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatalf("write fake ssh: %v", err)
	}
	logPath := filepath.Join(dir, "ssh-log.txt")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(uiFakeSSHChildEnv, "1")
	t.Setenv(uiFakeSSHLogEnv, logPath)
	t.Setenv(uiFakeSSHExpectPassEnv, expectPass)
	return logPath
}

func isolateUIAskpassVault(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	credential.ResetStoreForTest()
	t.Cleanup(func() { credential.ResetStoreForTest() })
}

func TestBatchExecSavedPasswordWorksWithBatchModeYes(t *testing.T) {
	isolateUIAskpassVault(t)
	if err := credential.SetPassword("batch-host", "s3cr3t"); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	logPath := installFakeUISSH(t, "s3cr3t")

	configFile := filepath.Join(t.TempDir(), "ssh_config")
	if err := os.WriteFile(configFile, []byte("Host batch-host\n HostName 10.0.0.1\n User alice\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	msg := batchExecCmd([]config.SSHHost{{Name: "batch-host", Hostname: "10.0.0.1", User: "alice"}}, configFile, "uptime")()
	done, ok := msg.(batchExecDoneMsg)
	if !ok {
		t.Fatalf("unexpected msg type %T", msg)
	}
	if len(done.results) != 1 {
		t.Fatalf("got %d results, want 1", len(done.results))
	}
	logged, _ := os.ReadFile(logPath)
	if done.results[0].Err != nil {
		t.Fatalf("batch exec with saved password failed: %v\nfake ssh log:\n%s", done.results[0].Err, logged)
	}
	if !strings.Contains(string(logged), "BatchMode=no") || !strings.Contains(string(logged), "NumberOfPasswordPrompts=1") {
		t.Fatalf("expected BatchMode relaxation options; fake ssh log:\n%s", logged)
	}
}

func TestBatchExecNoSavedPasswordStaysNonInteractive(t *testing.T) {
	isolateUIAskpassVault(t)
	logPath := installFakeUISSH(t, "")

	msg := batchExecCmd([]config.SSHHost{{Name: "key-only", Hostname: "10.0.0.2"}}, "", "uptime")()
	done, ok := msg.(batchExecDoneMsg)
	if !ok {
		t.Fatalf("unexpected msg type %T", msg)
	}
	if len(done.results) != 1 || done.results[0].Err != nil {
		t.Fatalf("key-only batch exec failed: %+v", done.results)
	}
	logged, _ := os.ReadFile(logPath)
	if strings.Contains(string(logged), "BatchMode=no") || strings.Contains(string(logged), "SSH_ASKPASS_REQUIRE=force") {
		t.Fatalf("host without saved password must not relax BatchMode or force askpass:\n%s", logged)
	}
}

func TestConfigureSSHAskpassAllExecShapes(t *testing.T) {
	shapes := []struct {
		name string
		args []string
	}{
		{"direct connect", []string{"ssh", "-o", "StrictHostKeyChecking=accept-new", "--", "web1"}},
		{"direct connect with config", []string{"ssh", "-F", "/tmp/ssh config", "-o", "StrictHostKeyChecking=accept-new", "--", "web1"}},
		{"exec", []string{"ssh", "-o", "StrictHostKeyChecking=accept-new", "--", "web1", "uptime"}},
		{"port forward", []string{"ssh", "-N", "-L", "8080:127.0.0.1:80", "-o", "StrictHostKeyChecking=accept-new", "--", "web1"}},
		{"batch with proxy", []string{"ssh", "-J", "bastion", "-o", "ConnectTimeout=5", "-o", "StrictHostKeyChecking=accept-new", "--", "user@10.0.0.1", "uptime"}},
	}

	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			isolateUIAskpassVault(t)
			if err := credential.SetPassword("web1", "s3cr3t"); err != nil {
				t.Fatalf("SetPassword: %v", err)
			}
			cmd := exec.Command(shape.args[0], shape.args[1:]...)
			configureSSHAskpass(cmd, "web1", "", true)

			dashDash := -1
			for i, a := range cmd.Args {
				if a == "--" {
					dashDash = i
				}
			}
			if dashDash < 0 {
				t.Fatalf("missing -- delimiter in %v", cmd.Args)
			}
			if dashDash < 4 || cmd.Args[dashDash-4] != "-o" || cmd.Args[dashDash-3] != "BatchMode=no" ||
				cmd.Args[dashDash-2] != "-o" || cmd.Args[dashDash-1] != "NumberOfPasswordPrompts=1" {
				t.Fatalf("expected BatchMode relaxation immediately before --: %v", cmd.Args)
			}
			wantTail := shape.args[len(shape.args)-(len(cmd.Args)-dashDash):]
			for i, a := range wantTail {
				if cmd.Args[dashDash+i] != a {
					t.Fatalf("destination/command args changed: got %v, want tail %v", cmd.Args[dashDash:], wantTail)
				}
			}
			requireCount := 0
			for _, kv := range cmd.Env {
				if kv == "SSH_ASKPASS_REQUIRE=force" {
					requireCount++
				}
			}
			if requireCount != 1 {
				t.Fatalf("expected exactly one SSH_ASKPASS_REQUIRE=force, got %d", requireCount)
			}

			// A host without a saved password keeps the command unchanged.
			clean := exec.Command(shape.args[0], shape.args[1:]...)
			configureSSHAskpass(clean, "other-host", "", true)
			if strings.Join(clean.Args, "\x00") != strings.Join(shape.args, "\x00") {
				t.Fatalf("no-password command was modified: got %v, want %v", clean.Args, shape.args)
			}
			for _, kv := range clean.Env {
				if strings.HasPrefix(kv, "SSH_ASKPASS_REQUIRE=") || strings.HasPrefix(kv, "CTTY_ASKPASS_TOKEN=") {
					t.Fatalf("no-password command inherited askpass env: %s", kv)
				}
			}
		})
	}
}
