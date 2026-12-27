package credential

import (
	"encoding/base64"
	"os"
	"strings"
	"testing"
)

func askpassTestVault(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	ResetStoreForTest()
	t.Cleanup(ResetStoreForTest)
}

func envValue(env []string, key string) (string, bool) {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return strings.TrimPrefix(kv, prefix), true
		}
	}
	return "", false
}

func envCount(env []string, key string) int {
	prefix := key + "="
	n := 0
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			n++
		}
	}
	return n
}

// TestAskpassEnvSavedPasswordOverridesStale checks that a saved password fully
// replaces any askpass variables already in the base environment.
func TestAskpassEnvSavedPasswordOverridesStale(t *testing.T) {
	askpassTestVault(t)
	const host = "askpass-host"
	const password = "correct-horse"
	if err := SetPassword(host, password); err != nil {
		t.Fatalf("seed password: %v", err)
	}

	base := []string{
		"PATH=/usr/bin",
		"SSH_ASKPASS=/usr/bin/zenity",
		"SSH_ASKPASS_REQUIRE=never",
		"CTTY_ASKPASS_TOKEN=" + base64.StdEncoding.EncodeToString([]byte("WRONG")),
		"DISPLAY=",
		"HOME=/unchanged",
	}
	env := AskpassEnv(base, host)

	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	for _, key := range askpassEnvKeys {
		if n := envCount(env, key); n != 1 {
			t.Errorf("%s appears %d times, want 1", key, n)
		}
	}
	if got, _ := envValue(env, "SSH_ASKPASS"); got != self {
		t.Errorf("SSH_ASKPASS = %q, want %q", got, self)
	}
	if got, _ := envValue(env, "SSH_ASKPASS_REQUIRE"); got != "force" {
		t.Errorf("SSH_ASKPASS_REQUIRE = %q, want force", got)
	}
	tok, _ := envValue(env, "CTTY_ASKPASS_TOKEN")
	plain, err := base64.StdEncoding.DecodeString(tok)
	if err != nil || string(plain) != password {
		t.Errorf("token decodes to %q (err %v), want %q", plain, err, password)
	}
	if got, _ := envValue(env, "DISPLAY"); got != "ctty:0" {
		t.Errorf("DISPLAY = %q, want ctty:0", got)
	}
	if got, _ := envValue(env, "PATH"); got != "/usr/bin" {
		t.Errorf("unrelated PATH was modified: %q", got)
	}
}

// TestAskpassEnvNoPasswordStripsStale checks that when the host has no saved
// password, any inherited askpass variables are removed so a stale token from
// a reused shell cannot silently authenticate that host with the wrong secret.
func TestAskpassEnvNoPasswordStripsStale(t *testing.T) {
	askpassTestVault(t)
	base := []string{
		"PATH=/usr/bin",
		"SSH_ASKPASS=/usr/bin/zenity",
		"SSH_ASKPASS_REQUIRE=never",
		"CTTY_ASKPASS_TOKEN=" + base64.StdEncoding.EncodeToString([]byte("STALE")),
		"DISPLAY=:0",
	}
	env := AskpassEnv(base, "host-without-password")

	for _, key := range askpassEnvKeys {
		if n := envCount(env, key); n != 0 {
			t.Errorf("%s appears %d times, want 0", key, n)
		}
	}
	if got, _ := envValue(env, "PATH"); got != "/usr/bin" {
		t.Errorf("unrelated PATH was modified: %q", got)
	}
}

// TestStripAskpassEnvHandlesEmptyValue ensures an entry with an empty value
// (e.g. "SSH_ASKPASS=") is still recognised and removed.
func TestStripAskpassEnvHandlesEmptyValue(t *testing.T) {
	base := []string{"SSH_ASKPASS=", "KEEP=1", "DISPLAY=:0"}
	got := stripAskpassEnv(base)
	if len(got) != 1 || got[0] != "KEEP=1" {
		t.Errorf("stripAskpassEnv = %v, want [KEEP=1]", got)
	}
}
