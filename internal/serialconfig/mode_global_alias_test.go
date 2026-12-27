package serialconfig

import "testing"

// The global start-mode setting is a hand-editable appconfig.json value. It
// must honour the same aliases as the per-device mode and the CLI override —
// otherwise a documented alias such as "terminal" is silently ignored and the
// device opens in the assistant monitor instead of raw passthrough.
func TestResolveModeGlobalAliases(t *testing.T) {
	for _, tc := range []struct {
		global string
		want   string
	}{
		{"assistant", ModeAssistant},
		{"monitor", ModeAssistant},
		{"assistant-monitor", ModeAssistant},
		{"raw", ModeRaw},
		{"terminal", ModeRaw},
		{"passthrough", ModeRaw},
		{"direct", ModeRaw},
		{"  TERMINAL  ", ModeRaw}, // case + whitespace, as NormalizeMode allows
		{"Monitor", ModeAssistant},
	} {
		if got := ResolveMode("", ModeInherit, tc.global); got != tc.want {
			t.Errorf("ResolveMode(\"\", ModeInherit, %q) = %q, want %q", tc.global, got, tc.want)
		}
	}
}

// A global alias must not override an explicit per-device mode or CLI flag.
func TestResolveModeGlobalAliasPrecedence(t *testing.T) {
	// Device's own raw mode wins over a global "monitor" (assistant) alias.
	if got := ResolveMode("", ModeRaw, "monitor"); got != ModeRaw {
		t.Errorf("device raw should beat global monitor alias, got %q", got)
	}
	// An explicit assistant flag wins over a global "terminal" (raw) alias.
	if got := ResolveMode(ModeAssistant, ModeInherit, "terminal"); got != ModeAssistant {
		t.Errorf("assistant flag should beat global terminal alias, got %q", got)
	}
}
