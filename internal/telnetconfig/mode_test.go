package telnetconfig

import (
	"testing"
)

func TestResolveModePrecedence(t *testing.T) {
	cases := []struct {
		name                     string
		override, device, global string
		want                     string
	}{
		{"flag beats everything", ModeAssistant, ModeRaw, ModeRaw, ModeAssistant},
		{"raw flag beats device assistant", ModeRaw, ModeAssistant, ModeAssistant, ModeRaw},
		{"device beats global", "", ModeAssistant, ModeRaw, ModeAssistant},
		{"device raw beats global assistant", "", ModeRaw, ModeAssistant, ModeRaw},
		{"global beats default", "", ModeInherit, ModeRaw, ModeRaw},
		{"default is assistant", "", ModeInherit, "auto", ModeAssistant},
		{"empty everything is assistant", "", ModeInherit, "", ModeAssistant},
		{"legacy alias normalises", "passthrough", "", "", ModeRaw},
		{"garbage inherits", "nonsense", "", "", ModeAssistant},
	}
	for _, c := range cases {
		if got := ResolveMode(c.override, c.device, c.global); got != c.want {
			t.Errorf("%s: ResolveMode(%q,%q,%q) = %q, want %q",
				c.name, c.override, c.device, c.global, got, c.want)
		}
	}
}

func TestNormalizeModeAliases(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"assistant", ModeAssistant},
		{"Monitor", ModeAssistant},
		{"assistant-monitor", ModeAssistant},
		{"raw", ModeRaw},
		{"TERMINAL", ModeRaw},
		{"passthrough", ModeRaw},
		{"direct", ModeRaw},
		{"", ModeInherit},
		{"  ", ModeInherit},
		{"junk", ModeInherit},
	} {
		if got := NormalizeMode(tc.in); got != tc.want {
			t.Errorf("NormalizeMode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSetModePersistsPerHost(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	// Windows resolves the config dir from %APPDATA%, not XDG_CONFIG_HOME.
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)

	host := DefaultHost()
	host.Name = "Board"
	host.Host = "10.0.0.5"
	if err := Add(host); err != nil {
		t.Fatal(err)
	}
	if err := SetMode("Board", "raw"); err != nil {
		t.Fatal(err)
	}
	got, ok := Find("Board")
	if !ok || got.Mode != ModeRaw {
		t.Fatalf("stored mode = %q, want %q", got.Mode, ModeRaw)
	}
	// Unknown names are a no-op, not an error, so a stale form cannot fail.
	if err := SetMode("Ghost", ModeAssistant); err != nil {
		t.Fatalf("unknown host should be a no-op, got %v", err)
	}
}

func TestLoadNormalizesModeField(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	// Windows resolves the config dir from %APPDATA%, not XDG_CONFIG_HOME.
	t.Setenv("APPDATA", dir)
	if err := Add(TelnetHost{Name: "H", Host: "h", Mode: "PASSTHROUGH"}); err != nil {
		t.Fatal(err)
	}
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Mode != ModeRaw {
		t.Fatalf("mode not normalized on load: %+v", got)
	}
}
