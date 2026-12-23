package credential

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
)

func TestAskPassProxyJump(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"HOME", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(key, dir)
	}
	t.Setenv("SSH_ASKPASS_PROMPT", "")
	resetDefaultStore(t)
	configFile := filepath.Join(dir, "ssh_config")
	t.Setenv("CTTY_ASKPASS_CONFIG", configFile)
	t.Setenv("CTTY_ASKPASS_TARGET", "app")
	cfg := "Host bastion\n HostName jump.example\n User admin\nHost app\n HostName app.example\n User admin\n ProxyJump bastion\n"
	if err := os.WriteFile(configFile, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	hosts := map[string]string{"bastion": "jump.example", "app": "app.example"}
	for alias := range hosts {
		if err := SetPassword(alias, alias+"-secret"); err != nil {
			t.Fatal(err)
		}
	}
	for alias, host := range hosts {
		got, err := askPassPassword("admin@" + host + "'s password: ")
		if err != nil || got != alias+"-secret" {
			t.Errorf("wrong credential for %s", host)
		}
	}
	for _, prompt := range []string{"other@app.example's password:", "admin@unknown's password:", "Enter passphrase for key 'id_ed25519':"} {
		if got, err := askPassPassword(prompt); err == nil || got != "" {
			t.Errorf("accepted %q", prompt)
		}
	}
	cfg += "Host duplicate\n HostName app.example\n User admin\n"
	if err := os.WriteFile(configFile, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := askPassPassword("admin@app.example's password:"); err != nil || got != "app-secret" {
		t.Fatal("unrelated alias shadowed the target", err)
	}
	t.Setenv("CTTY_ASKPASS_TARGET", "bastion")
	if got, err := askPassPassword("admin@app.example's password:"); err == nil || got != "" {
		t.Fatal("returned credentials outside the connection chain")
	}
}

func TestAskPassManualInput(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"HOME", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(key, dir)
	}
	resetDefaultStore(t)
	path := filepath.Join(dir, "ssh_config")
	if err := os.WriteFile(path, []byte("Host jump\n User alice\n"), 0600); err != nil {
		t.Fatal(err)
	}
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

func TestMatchAskPassHost(t *testing.T) {
	hosts := []config.SSHHost{
		{Name: "gateway", User: "admin", Hostname: "gw.example"},
		{Name: "middle", User: "dev", ProxyJump: "gateway"},
		{Name: "app", User: "dev", ProxyJump: "middle"},
		{Name: "chain", User: "dev", ProxyJump: "admin@gateway:2222,middle"},
		{Name: "duplicate", User: "admin", Hostname: "gw.example", ProxyJump: "gateway"},
		{Name: "loop", User: "dev", ProxyJump: "loop"},
		{Name: "override", ProxyJump: "other@gateway"},
	}
	for _, tc := range []struct{ target, identity, want string }{
		{"app", "admin@gw.example", "gateway"},
		{"app", "dev@middle", "middle"},
		{"chain", "admin@gw.example", "gateway"},
		{"chain", "dev@chain", "chain"},
		{"gateway", "dev@app", ""},
		{"duplicate", "admin@gw.example", ""},
		{"loop", "dev@loop", ""},
		{"override", "other@gw.example", ""},
		{"", "admin@gw.example", ""},
	} {
		got, err := matchAskPassHost(hosts, tc.target, tc.identity)
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("%s via %s: got %q, %v, want %q", tc.identity, tc.target, got, err, tc.want)
		}
	}
}
