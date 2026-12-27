package peek

import (
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/credential"
)

// isolateAskpassVault points the credential store at a throwaway config dir
// and resets the lazy singleton before and after so no other test's cached
// store can mask which password is in play.
func isolateAskpassVault(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	credential.ResetStoreForTest()
	t.Cleanup(credential.ResetStoreForTest)
}

// firstValue returns the value of the FIRST matching KEY=VALUE entry, which is
// what libc getenv() returns and therefore what OpenSSH actually uses. When a
// name appears twice, the later one is invisible to the child process.
func firstValue(env []string, key string) (string, bool) {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return strings.TrimPrefix(kv, prefix), true
		}
	}
	return "", false
}

// countKey counts how many entries in env are for key.
func countKey(env []string, key string) int {
	prefix := key + "="
	n := 0
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			n++
		}
	}
	return n
}

// TestBuildSSHEnvOverridesStaleAskpass verifies that a saved password always
// wins over askpass variables already present in the shell environment. On a
// desktop Linux box SSH_ASKPASS is commonly set to a keyring helper and
// SSH_ASKPASS_REQUIRE may be "never"; a stale CTTY_ASKPASS_TOKEN would send the
// wrong password. ctty must replace these, not append after them: on Unix the
// CLI hands the slice straight to execve, where getenv returns the first match.
func TestBuildSSHEnvOverridesStaleAskpass(t *testing.T) {
	isolateAskpassVault(t)
	const host = "askpass-probe-host"
	const password = "the-right-password"
	if err := credential.SetPassword(host, password); err != nil {
		t.Fatalf("seed password: %v", err)
	}

	staleToken := base64.StdEncoding.EncodeToString([]byte("the-WRONG-password"))
	t.Setenv("SSH_ASKPASS", "/usr/bin/gnome-ssh-askpass")
	t.Setenv("SSH_ASKPASS_REQUIRE", "never")
	t.Setenv("CTTY_ASKPASS_TOKEN", staleToken)
	t.Setenv("DISPLAY", ":0")

	env := BuildSSHEnv(host)

	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	for _, key := range []string{"SSH_ASKPASS", "SSH_ASKPASS_REQUIRE", "CTTY_ASKPASS_TOKEN", "DISPLAY"} {
		if n := countKey(env, key); n != 1 {
			t.Errorf("%s appears %d times in child env, want exactly 1", key, n)
		}
	}

	if got, _ := firstValue(env, "SSH_ASKPASS"); got != self {
		t.Errorf("effective SSH_ASKPASS = %q, want ctty's own binary %q", got, self)
	}
	if got, _ := firstValue(env, "SSH_ASKPASS_REQUIRE"); got != "force" {
		t.Errorf("effective SSH_ASKPASS_REQUIRE = %q, want %q", got, "force")
	}
	gotToken, _ := firstValue(env, "CTTY_ASKPASS_TOKEN")
	plain, err := base64.StdEncoding.DecodeString(gotToken)
	if err != nil {
		t.Fatalf("decode effective token: %v", err)
	}
	if string(plain) != password {
		t.Errorf("effective askpass token = %q, want the saved password %q", plain, password)
	}
	if got, _ := firstValue(env, "DISPLAY"); got != "ctty:0" {
		t.Errorf("effective DISPLAY = %q, want %q", got, "ctty:0")
	}
}
