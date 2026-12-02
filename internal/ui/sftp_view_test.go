package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestSFTPInputUnicodeRunes(t *testing.T) {
	got := appendInputRunes("", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("中文")})
	if got != "中文" {
		t.Fatalf("paste of multiple runes was dropped: %q", got)
	}
	got = appendInputRunes(got, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	if got != "中文a" {
		t.Fatalf("single rune append failed: %q", got)
	}
	got = popInputRune(got)
	if got != "中文" {
		t.Fatalf("backspace cut a byte instead of a rune: %q", got)
	}
	got = popInputRune(got)
	if got != "中" {
		t.Fatalf("backspace cut a CJK rune in half: %q", got)
	}
}

func TestPortForwardValidateBeforeSubmit(t *testing.T) {
	m := &portForwardModel{typeVal: "local", localPortVal: "8080", remotePortVal: "80"}
	if got := m.validateBeforeSubmit(); got != "" {
		t.Fatalf("valid form rejected: %s", got)
	}
	m.localPortVal = "abc"
	if got := m.validateBeforeSubmit(); got == "" {
		t.Fatal("invalid local port accepted")
	}
	m.localPortVal = "8080"
	m.remotePortVal = "99999"
	if got := m.validateBeforeSubmit(); got == "" {
		t.Fatal("out-of-range remote port accepted")
	}
	m.typeVal = "dynamic"
	m.remotePortVal = ""
	if got := m.validateBeforeSubmit(); got != "" {
		t.Fatalf("dynamic forward should not need remote port: %s", got)
	}
}
