package ui

import (
	"testing"

	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/serialconfig"
	"github.com/zsuroy/ctty/internal/telnetconfig"
)

// TestConnectModeHonorsDocumentedAliases proves that a global start-mode alias
// in config.json resolves to the same view in the TUI as it does in
// ResolveMode directly. config.Normalize*StartMode used to collapse aliases
// like "terminal"/"passthrough"/"monitor" to "auto", so both the TUI and
// 'ctty serial' opened the assistant monitor instead of raw passthrough.
func TestConnectModeHonorsDocumentedAliases(t *testing.T) {
	serialDev := serialconfig.SerialDevice{Name: "console", Device: "COM3"}
	telnetHost := telnetconfig.TelnetHost{Name: "switch", Host: "10.0.0.5"}

	cases := []struct {
		alias string
		want  string
	}{
		{"terminal", serialconfig.ModeRaw},
		{"passthrough", serialconfig.ModeRaw},
		{"direct", serialconfig.ModeRaw},
		{"monitor", serialconfig.ModeAssistant},
		{"assistant-monitor", serialconfig.ModeAssistant},
		{"auto", serialconfig.ModeAssistant},
		{"raw", serialconfig.ModeRaw},
		{"assistant", serialconfig.ModeAssistant},
	}
	for _, tc := range cases {
		m := Model{appConfig: &config.AppConfig{
			SerialStartMode: tc.alias,
			TelnetStartMode: tc.alias,
		}}
		if got := m.serialConnectMode(serialDev); got != tc.want {
			t.Errorf("serialConnectMode(%q) = %q, want %q", tc.alias, got, tc.want)
		}
		if got := m.telnetConnectMode(telnetHost); got != tc.want {
			t.Errorf("telnetConnectMode(%q) = %q, want %q", tc.alias, got, tc.want)
		}
	}
}
