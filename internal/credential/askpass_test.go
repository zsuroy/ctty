package credential

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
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
		"CTTY_ASKPASS_TARGET=other",
		"SSH_ASKPASS_PROMPT=confirm",
		"DISPLAY=",
		"HOME=/unchanged",
	}
	env := AskpassEnv(base, host, "/tmp/ssh config", true)

	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	for key, want := range map[string]string{
		"SSH_ASKPASS": self, "SSH_ASKPASS_REQUIRE": "force", "DISPLAY": "ctty:0",
		"CTTY_ASKPASS_TARGET": host, "CTTY_ASKPASS_CONFIG": "/tmp/ssh config",
		"CTTY_ASKPASS_INTERACTIVE": "true",
	} {
		if got, _ := envValue(env, key); got != want || envCount(env, key) != 1 {
			t.Errorf("%s = %q, want exactly one entry with value %q", key, got, want)
		}
	}
	for _, key := range []string{"CTTY_ASKPASS_TOKEN", "SSH_ASKPASS_PROMPT"} {
		if _, ok := envValue(env, key); ok {
			t.Errorf("stale %s remained in child environment", key)
		}
	}
	values := strings.Join(env, "\n")
	if strings.Contains(values, password) || strings.Contains(values, base64.StdEncoding.EncodeToString([]byte(password))) {
		t.Fatal("saved password leaked into child environment")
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
	env := AskpassEnv(base, "host-without-password", "", false)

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

func askpassConfigFile(t *testing.T, contents string) string {
	t.Helper()
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("OpenSSH is required")
	}
	path := filepath.Join(t.TempDir(), "ssh_config")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAskPassProxyJump(t *testing.T) {
	configFile := askpassConfigFile(t, `Host bastion
    HostName jump.example
    User admin
Host app duplicate
    HostName app.example
    User admin
    ProxyJump bastion:2222
Host bast*
    HostKeyAlias jump-key
    Port 2222
`)
	askpassTestVault(t)
	t.Setenv("SSH_ASKPASS_PROMPT", "")
	t.Setenv("CTTY_ASKPASS_CONFIG", configFile)
	t.Setenv("CTTY_ASKPASS_TARGET", "app")

	if err := SetPassword("bastion", "jump-secret"); err != nil {
		t.Fatal(err)
	}
	if err := SetPassword("app", "app-secret"); err != nil {
		t.Fatal(err)
	}
	for prompt, want := range map[string]string{
		"admin@jump-key's password: ":    "jump-secret",
		"admin@app.example's password: ": "app-secret",
	} {
		if got, err := askPassPassword(prompt); err != nil || got != want {
			t.Errorf("%q did not return the expected password: %v", prompt, err)
		}
	}
	if got, err := askPassPassword("Enter passphrase for key 'id_ed25519':"); err == nil || got != "" {
		t.Fatal("answered a private key passphrase prompt with a saved password")
	}
	t.Setenv("CTTY_ASKPASS_TARGET", "bastion")
	if got, err := askPassPassword("admin@app.example's password:"); err == nil || got != "" {
		t.Fatal("returned credentials outside the connection chain")
	}
}

func TestAskPassManualInput(t *testing.T) {
	path := askpassConfigFile(t, "Host jump\n User alice\n")
	askpassTestVault(t)
	t.Setenv("CTTY_ASKPASS_CONFIG", path)
	t.Setenv("CTTY_ASKPASS_TARGET", "jump")
	t.Setenv("SSH_ASKPASS_PROMPT", "")
	const prompt = "alice@jump's password: "
	read := func(got string) (string, error) {
		if got != prompt {
			t.Fatal("unexpected prompt")
		}
		return "manual", nil
	}
	t.Setenv("CTTY_ASKPASS_INTERACTIVE", "false")
	if got, err := askPassResponse(prompt, read); err == nil || got != "" {
		t.Fatal("non-interactive operation requested input")
	}
	t.Setenv("CTTY_ASKPASS_INTERACTIVE", "true")
	if got, err := askPassResponse(prompt, read); err != nil || got != "manual" {
		t.Fatal("missing manual fallback", err)
	}
	if err := SetPassword("jump", "saved"); err != nil {
		t.Fatal(err)
	}
	if got, err := askPassResponse(prompt, read); err != nil || got != "saved" {
		t.Fatal("saved password should take priority", err)
	}
	t.Setenv("SSH_ASKPASS_PROMPT", "confirm")
	if got, err := askPassResponse(prompt, read); err == nil || got != "" {
		t.Fatal("confirmation treated as a password prompt")
	}
}

func TestAskpassChain(t *testing.T) {
	hosts := []config.SSHHost{
		{Name: "gateway"},
		{Name: "middle", ProxyJump: "gateway"},
		{Name: "nested", ProxyJump: "middle"},
		{Name: "listed", ProxyJump: "admin@gateway:2222,middle"},
		{Name: "loop", ProxyJump: "loop"},
	}
	for _, target := range []string{"nested", "listed"} {
		t.Run(target, func(t *testing.T) {
			hops, err := askpassChain(hosts, target)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, hop := range hops {
				names = append(names, hop.host.Name)
			}
			if want := []string{target, "middle", "gateway"}; !slices.Equal(names, want) {
				t.Fatalf("hosts = %v, want %v", names, want)
			}
		})
	}
	for _, target := range []string{"loop", ""} {
		if _, err := askpassChain(hosts, target); err == nil {
			t.Errorf("accepted invalid target %q", target)
		}
	}
}

func TestMatchAskPassHost(t *testing.T) {
	app := askpassHop{
		host: config.SSHHost{Name: "app"}, effectiveUser: "deploy", promptHost: "app.example",
	}
	jump := askpassHop{
		host: config.SSHHost{Name: "bastion", User: "admin"}, effectiveUser: "admin",
		promptHost: "jump-key", port: "2222", configuredPort: "2222", effectivePort: "2222",
	}
	collision := jump
	collision.effectiveUser, collision.host.User, collision.promptHost = "deploy", "deploy", "app.example"
	otherPort := jump
	otherPort.port, otherPort.effectivePort = "22", "22"
	otherUser := jump
	otherUser.effectiveUser = "other"

	for _, tc := range []struct {
		name, prompt, want string
		hops               []askpassHop
	}{
		{"jump host key alias", "admin@jump-key", "bastion", []askpassHop{app, jump}},
		{"ambiguous alias", "deploy@app.example", "", []askpassHop{app, collision}},
		{"different port", "admin@jump-key", "", []askpassHop{app, otherPort}},
		{"destination after port override", "deploy@app.example", "app", []askpassHop{app, otherPort}},
		{"overridden user", "other@jump-key", "", []askpassHop{app, otherUser}},
		{"wrong login", "other@app.example", "", []askpassHop{app, jump}},
		{"outside chain", "admin@jump-key", "", []askpassHop{app}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := matchAskPassHost(tc.hops, tc.prompt)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("match %q = %q, %v; want %q", tc.prompt, got, err, tc.want)
			}
		})
	}
}
