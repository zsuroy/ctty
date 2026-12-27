package cmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/credential"
)

// Cross-platform fake ssh harness: the test binary re-executes itself with a
// marker env var and dumps the argv it was given / sleeps to simulate a hang.
const (
	execFakeSSHEnv    = "CTTY_EXEC_FAKE_SSH_CHILD"
	execFakeSSHArgs   = "CTTY_EXEC_FAKE_SSH_ARGS"
	execFakeSSHRecord = "CTTY_EXEC_FAKE_SSH_RECORD"
	execFakeSSHSleep  = "CTTY_EXEC_FAKE_SSH_SLEEP"
	execFakeSSHOutput = "CTTY_EXEC_FAKE_SSH_OUTPUT"
	execFakeSSHExit   = "CTTY_EXEC_FAKE_SSH_EXIT"
)

func init() {
	if os.Getenv(execFakeSSHEnv) != "1" {
		return
	}
	rec := os.Getenv(execFakeSSHRecord)
	if rec != "" {
		_ = os.WriteFile(rec, []byte(os.Getenv(execFakeSSHArgs)), 0o600)
	}
	if d, err := time.ParseDuration(os.Getenv(execFakeSSHSleep)); err == nil && d > 0 {
		time.Sleep(d)
	}
	if out := os.Getenv(execFakeSSHOutput); out != "" {
		fmt.Print(out)
	}
	if code, err := strconv.Atoi(os.Getenv(execFakeSSHExit)); err == nil {
		os.Exit(code)
	}
	os.Exit(0)
}

type fakeSSHRun struct {
	record string
	args   []string
}

// useFakeSSH redirects execSSHCommand to a re-executing copy of the test
// binary. The real AskpassEnv slice is passed through so the fake sees the
// exact environment ctty would hand to ssh.
func useFakeSSH(t *testing.T, sleep, output, exit string) *fakeSSHRun {
	t.Helper()
	rec := t.TempDir() + "/ssh-argv.txt"
	run := &fakeSSHRun{record: rec}

	orig := execSSHCommand
	t.Cleanup(func() { execSSHCommand = orig })
	execSSHCommand = func(ctx context.Context, bounded bool, env []string, name string, args ...string) *exec.Cmd {
		var cmd *exec.Cmd
		if bounded {
			cmd = exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
		} else {
			cmd = exec.Command(os.Args[0], "-test.run=^$")
		}
		cmd.Env = append(env,
			execFakeSSHEnv+"=1",
			execFakeSSHArgs+"="+strings.Join(args, "\n"),
			execFakeSSHRecord+"="+rec,
			execFakeSSHSleep+"="+sleep,
			execFakeSSHOutput+"="+output,
			execFakeSSHExit+"="+exit,
		)
		return cmd
	}
	return run
}

func (r *fakeSSHRun) argv(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(r.record)
	if err != nil {
		t.Fatalf("fake ssh did not record argv: %v", err)
	}
	if string(data) == "" {
		return nil
	}
	return strings.Split(string(data), "\n")
}

func isolateExecConfig(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	credential.ResetStoreForTest()
	t.Cleanup(func() { credential.ResetStoreForTest() })
}

func TestExecTimeoutBoundsHungHost(t *testing.T) {
	isolateExecConfig(t)
	if err := execCmd.Flags().Set("timeout", "300ms"); err != nil {
		t.Fatalf("exec should expose --timeout: %v", err)
	}
	t.Cleanup(func() {
		_ = execCmd.Flags().Set("timeout", "0s")
		execTimeout = 0
	})
	fake := useFakeSSH(t, "5s", "", "")

	start := time.Now()
	res := runOnHosts([]config.SSHHost{{Name: "web1"}}, []string{"uptime"}, 1)[0]
	elapsed := time.Since(start)

	if res.OK {
		t.Fatal("timed-out host must not be reported OK")
	}
	if !strings.Contains(res.Error, "timed out") {
		t.Fatalf("expected a clear timeout error, got %q", res.Error)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("hung ssh took %s; --timeout was not enforced", elapsed)
	}
	argv := fake.argv(t)
	if !containsArgPair(argv, "-o", "ConnectTimeout=1") {
		t.Fatalf("expected ConnectTimeout option in argv: %v", argv)
	}
}

func TestExecTimeoutPassesConnectTimeout(t *testing.T) {
	isolateExecConfig(t)
	execTimeout = 2500 * time.Millisecond
	t.Cleanup(func() { execTimeout = 0 })
	fake := useFakeSSH(t, "", "ok\n", "")

	res := runOnHosts([]config.SSHHost{{Name: "web1"}}, []string{"uptime"}, 1)[0]
	if !res.OK || res.Stdout != "ok\n" {
		t.Fatalf("successful command: got OK=%v stdout=%q err=%q", res.OK, res.Stdout, res.Error)
	}
	argv := fake.argv(t)
	if !containsArgPair(argv, "-o", "ConnectTimeout=2") {
		t.Fatalf("expected -o ConnectTimeout=2, got %v", argv)
	}
	if !containsArgPair(argv, "--", "web1") {
		t.Fatalf("expected -- web1, got %v", argv)
	}
}

func TestExecSavedPasswordSetsAskpassAuthOptions(t *testing.T) {
	isolateExecConfig(t)
	if err := credential.SetPassword("web1", "secret"); err != nil {
		t.Fatalf("seed saved password: %v", err)
	}
	fake := useFakeSSH(t, "", "ok\n", "")

	res := runSSHCommand("web1", []string{"uptime"})
	if !res.OK {
		t.Fatalf("expected success, got %q", res.Error)
	}
	argv := fake.argv(t)
	if !containsArgPair(argv, "-o", "BatchMode=no") {
		t.Fatalf("saved password requires -o BatchMode=no, got %v", argv)
	}
	if !containsArgPair(argv, "-o", "NumberOfPasswordPrompts=1") {
		t.Fatalf("saved password requires -o NumberOfPasswordPrompts=1, got %v", argv)
	}
}

func TestExecNoSavedPasswordLeavesBatchModeUnchanged(t *testing.T) {
	isolateExecConfig(t)
	fake := useFakeSSH(t, "", "ok\n", "")

	res := runSSHCommand("web1", []string{"uptime"})
	if !res.OK {
		t.Fatalf("expected success, got %q", res.Error)
	}
	argv := fake.argv(t)
	for _, a := range argv {
		if a == "BatchMode=no" {
			t.Fatalf("host without saved password must not relax BatchMode: %v", argv)
		}
	}
	if !containsArgPair(argv, "--", "web1") {
		t.Fatalf("expected -- web1, got %v", argv)
	}
}

func containsArgPair(argv []string, key, val string) bool {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == key && argv[i+1] == val {
			return true
		}
	}
	return false
}
