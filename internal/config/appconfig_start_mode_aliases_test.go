package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestNormalizeStartModeAliases guards the documented alias set for the
// global serial/telnet start modes. serialconfig.NormalizeMode and
// telnetconfig.NormalizeMode accept "monitor", "assistant-monitor",
// "terminal", "passthrough" and "direct" in ~/.ssh/config-style global
// settings, but config.Normalize*StartMode used to collapse those aliases
// to "auto" (assistant), silently discarding a user's raw-mode preference
// on the CLI and in the TUI settings form.
func TestNormalizeStartModeAliases(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"auto", "auto"},
		{"", "auto"},
		{"assistant", "assistant"},
		{"monitor", "assistant"},
		{"assistant-monitor", "assistant"},
		{"  MONITOR  ", "assistant"},
		{"raw", "raw"},
		{"terminal", "raw"},
		{"passthrough", "raw"},
		{"direct", "raw"},
		{"  Terminal ", "raw"},
		{"nonsense", "auto"},
	}
	for _, tc := range cases {
		if got := NormalizeSerialStartMode(tc.in); got != tc.want {
			t.Errorf("NormalizeSerialStartMode(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if got := NormalizeTelnetStartMode(tc.in); got != tc.want {
			t.Errorf("NormalizeTelnetStartMode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestStartModeAliasesSurviveSettingsRoundTrip proves an alias in config.json
// keeps its meaning across LoadAppConfig -> SaveAppConfig -> LoadAppConfig,
// as happens when the user opens and saves the TUI settings form.
func TestStartModeAliasesSurviveSettingsRoundTrip(t *testing.T) {
	isolateAppConfig(t)
	configPath, err := GetAppConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	seed := map[string]string{
		"serial_start_mode": "passthrough",
		"telnet_start_mode": "terminal",
	}
	data, err := json.Marshal(seed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(configPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, data, 0600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadAppConfig()
	if err != nil {
		t.Fatalf("LoadAppConfig: %v", err)
	}
	if got := NormalizeSerialStartMode(cfg.SerialStartMode); got != SerialStartRaw {
		t.Fatalf("serial start mode = %q (normalized %q), want raw", cfg.SerialStartMode, got)
	}
	if got := NormalizeTelnetStartMode(cfg.TelnetStartMode); got != TelnetStartRaw {
		t.Fatalf("telnet start mode = %q (normalized %q), want raw", cfg.TelnetStartMode, got)
	}

	if err := SaveAppConfig(cfg); err != nil {
		t.Fatalf("SaveAppConfig: %v", err)
	}
	again, err := LoadAppConfig()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := NormalizeSerialStartMode(again.SerialStartMode); got != SerialStartRaw {
		t.Fatalf("serial start mode after save = %q (normalized %q), want raw", again.SerialStartMode, got)
	}
	if got := NormalizeTelnetStartMode(again.TelnetStartMode); got != TelnetStartRaw {
		t.Fatalf("telnet start mode after save = %q (normalized %q), want raw", again.TelnetStartMode, got)
	}
}

// TestSaveAppConfigNormalizesAllLayouts verifies that SaveAppConfig and
// GetDefaultAppConfig agree with mergeWithDefaults on all four protocol
// layouts, so an invalid or missing WebDAV/S3 layout can never be written.
func TestSaveAppConfigNormalizesAllLayouts(t *testing.T) {
	isolateAppConfig(t)

	def := GetDefaultAppConfig()
	if def.S3Layout != S3LayoutDual {
		t.Errorf("GetDefaultAppConfig().S3Layout = %q, want dual", def.S3Layout)
	}

	cfg := AppConfig{
		WebDAVLayout: WebDAVLayout("bogus"),
		S3Layout:     S3Layout("bogus"),
	}
	if err := SaveAppConfig(&cfg); err != nil {
		t.Fatalf("SaveAppConfig: %v", err)
	}
	if cfg.WebDAVLayout != WebDAVLayoutDual {
		t.Errorf("cfg.WebDAVLayout after save = %q, want dual", cfg.WebDAVLayout)
	}
	if cfg.S3Layout != S3LayoutDual {
		t.Errorf("cfg.S3Layout after save = %q, want dual", cfg.S3Layout)
	}
	loaded, err := LoadAppConfig()
	if err != nil {
		t.Fatalf("LoadAppConfig: %v", err)
	}
	if loaded.WebDAVLayout != WebDAVLayoutDual || loaded.S3Layout != S3LayoutDual {
		t.Errorf("loaded layouts = (%q, %q), want (dual, dual)", loaded.WebDAVLayout, loaded.S3Layout)
	}
}
