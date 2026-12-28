package connectivity

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/credential"
)

// fakeSSHReexecEnv marks the child test process that is standing in for `ssh`.
const fakeSSHReexecEnv = "CTTY_FAKE_SSH_CHILD"
const fakeSSHRecordEnv = "CTTY_FAKE_SSH_RECORD"
const fakeSSHModeEnv = "CTTY_FAKE_SSH_MODE"
const fakeSSHAuthMode = "auth"
const fakeSSHLogEnv = "CTTY_FAKE_SSH_LOG"
const fakeSSHAuthPasswordEnv = "CTTY_FAKE_SSH_EXPECT_PASS"
const fakeSSHAuthPromptEnv = "CTTY_FAKE_SSH_PROMPT"
const fakeAskpassChildEnv = "CTTY_FAKE_SSH_ASKPASS_CHILD"

func TestMain(m *testing.M) {
	// The askpass child is the same test binary; check its marker first so it
	// never falls through into the fake-ssh branch.
	if os.Getenv(fakeAskpassChildEnv) == "1" {
		if !credential.IsAskPass() {
			os.Exit(1)
		}
		_ = os.Unsetenv(fakeAskpassChildEnv)
		os.Exit(credential.HandleAskPass())
	}
	if os.Getenv(fakeSSHReexecEnv) == "1" {
		if record := os.Getenv(fakeSSHRecordEnv); record != "" {
			_ = os.WriteFile(record, []byte(strings.Join(os.Args[1:], "\n")), 0o600)
			os.Exit(0)
		}
		if os.Getenv(fakeSSHModeEnv) == fakeSSHAuthMode {
			os.Exit(fakeSSHAuth(os.Args[1:]))
		}
		// Emulate an ssh that connects instantly (ConnectTimeout never trips)
		// but never completes the handshake / remote command.
		time.Sleep(5 * time.Second)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeSSHAuth emulates OpenSSH's authmethod_is_enabled gate: with
// BatchMode=yes the password and keyboard-interactive methods are disabled
// outright, so SSH_ASKPASS is never invoked. When BatchMode is relaxed and
// ctty's askpass helper is forced, the helper is called to answer the single
// password prompt; only the expected password succeeds. argv and the relevant
// env keys are logged so tests can assert the non-interactive guard too.
func fakeSSHAuth(args []string) int {
	if len(args) > 0 && args[0] == "-G" {
		host := args[slices.Index(args, "--")+1]
		user := "alice"
		if host == "bastion" {
			user = "admin"
		}
		fmt.Printf("user %s\nhostname %s\nport 22\n", user, host)
		if host == "pw-jump" {
			fmt.Println("proxyjump bastion")
		}
		return 0
	}

	if path := os.Getenv(fakeSSHLogEnv); path != "" {
		entry := strings.Join(args, "\n") + "\n---\n" +
			"BatchMode=" + firstFakeEnv("BatchMode") + "\n" +
			"SSH_ASKPASS_REQUIRE=" + firstFakeEnv("SSH_ASKPASS_REQUIRE") + "\n" +
			"SSH_ASKPASS=" + firstFakeEnv("SSH_ASKPASS") + "\n"
		_ = os.WriteFile(path, []byte(entry), 0o600)
	}
	if firstFakeBatchMode(args) == "yes" {
		fmt.Fprintln(os.Stderr, "Permission denied (publickey,password).")
		return 255
	}
	askpass := firstFakeEnv("SSH_ASKPASS")
	if askpass == "" || !strings.EqualFold(firstFakeEnv("SSH_ASKPASS_REQUIRE"), "force") {
		fmt.Fprintln(os.Stderr, "Permission denied (publickey).")
		return 255
	}
	askpassCmd := exec.Command(askpass, os.Getenv(fakeSSHAuthPromptEnv))
	askpassCmd.Env = append(os.Environ(), fakeAskpassChildEnv+"=1")
	out, err := askpassCmd.Output()
	if err != nil || strings.TrimRight(string(out), "\r\n") != os.Getenv(fakeSSHAuthPasswordEnv) {
		fmt.Fprintln(os.Stderr, "Permission denied (publickey,password).")
		return 255
	}
	return 0
}

func firstFakeEnv(key string) string {
	prefix := key + "="
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, prefix) {
			return strings.TrimPrefix(kv, prefix)
		}
	}
	return ""
}

// firstFakeBatchMode mirrors OpenSSH's first-obtained-value rule for -o options.
func firstFakeBatchMode(args []string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-o" && i+1 < len(args) {
			a = args[i+1]
		} else if !strings.HasPrefix(strings.ToLower(a), "-obatchmode=") {
			continue
		}
		a = strings.TrimPrefix(a, "-o")
		if k, v, ok := strings.Cut(a, "="); ok && strings.EqualFold(k, "BatchMode") {
			return strings.ToLower(v)
		}
	}
	return ""
}

// installFakeSSH puts a self-reexecuting fake `ssh` at the front of PATH so
// pingWithExternalCommand invokes it. record, when non-empty, makes the child
// dump its argv there and exit immediately; otherwise it hangs, which is the
// tarpit the wall-clock deadline must bound.
func installFakeSSH(t *testing.T, record string) {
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
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(fakeSSHReexecEnv, "1")
	t.Setenv(fakeSSHRecordEnv, record)
}

func installHangingSSH(t *testing.T) {
	t.Helper()
	installFakeSSH(t, "")
}

func TestPingProxyJumpBoundedByTimeout(t *testing.T) {
	installHangingSSH(t)

	timeout := 250 * time.Millisecond
	pm := NewPingManager(timeout, "")
	host := config.SSHHost{Name: "jump", ProxyJump: "bastion"}

	done := make(chan *HostPingResult, 1)
	start := time.Now()
	go func() {
		done <- pm.PingHost(context.Background(), host)
	}()

	select {
	case result := <-done:
		elapsed := time.Since(start)
		if result == nil {
			t.Fatal("expected a ping result")
		}
		if result.Status != StatusOffline {
			t.Fatalf("hanging jump host: got status %v, want Offline", result.Status)
		}
		if elapsed > timeout+750*time.Millisecond {
			t.Fatalf("hanging jump host took %v; want it bounded near --timeout %v", elapsed, timeout)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PingHost hung on a ProxyJump host despite --timeout (no wall-clock deadline)")
	}
}

func TestPingProxyCommandBoundedByTimeout(t *testing.T) {
	installHangingSSH(t)

	timeout := 250 * time.Millisecond
	pm := NewPingManager(timeout, "")
	host := config.SSHHost{Name: "via-proxy", ProxyCommand: "nc %h %p"}

	done := make(chan *HostPingResult, 1)
	go func() {
		done <- pm.PingHost(context.Background(), host)
	}()

	select {
	case result := <-done:
		if result == nil || result.Status != StatusOffline {
			t.Fatalf("hanging proxy host: got %+v, want Offline", result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PingHost hung on a ProxyCommand host despite --timeout")
	}
}
