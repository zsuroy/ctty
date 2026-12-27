package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/serialconfig"
)

// TestValidateQuickCmdPayload pins the rule shared with the TUI editor: only
// hex slots are checked, and the check uses the config packages' own decoder
// so the CLI and the assistant agree on what a valid frame is.
func TestValidateQuickCmdPayload(t *testing.T) {
	cases := []struct {
		name     string
		protocol string
		slot     quickCmdSlot
		wantErr  bool
	}{
		{"ascii anything serial", "serial", quickCmdSlot{Value: "AT+RST"}, false},
		{"ascii anything telnet", "telnet", quickCmdSlot{Value: "ls -la"}, false},
		{"serial spaced hex", "serial", quickCmdSlot{Value: "01 03 00 00 84 0A", Hex: true}, false},
		{"serial 0x hex", "serial", quickCmdSlot{Value: "0x0103", Hex: true}, false},
		{"telnet spaced hex", "telnet", quickCmdSlot{Value: "ff 00", Hex: true}, false},
		{"serial bad hex", "serial", quickCmdSlot{Value: "ZZ", Hex: true}, true},
		{"telnet bad hex", "telnet", quickCmdSlot{Value: "not hex", Hex: true}, true},
		{"serial odd length", "serial", quickCmdSlot{Value: "0", Hex: true}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := validateQuickCmdPayload(c.protocol, c.slot)
			if (err != nil) != c.wantErr {
				t.Fatalf("validateQuickCmdPayload(%q, %+v) = %v, wantErr=%v", c.protocol, c.slot, err, c.wantErr)
			}
		})
	}
}

// TestQuickCmdAddRejectsMalformedHex proves a bad hex frame is refused at
// write time and leaves both the store and its save counter untouched, while
// ordinary ASCII commands and valid hex spellings keep working.
func TestQuickCmdAddRejectsMalformedHex(t *testing.T) {
	resetQuickFlags()
	m := &memQuickStore{name: "serial", slots: seedSlots(2)}
	before := cloneSlots(m.slots)

	quickAddHex = true
	err := runQuickCmd(m.store(), "add", []string{"BAD", "ZZ"})
	if err == nil || !strings.Contains(err.Error(), "invalid hex") {
		t.Fatalf("add --hex with malformed payload should be rejected, got %v", err)
	}
	if m.saves != 0 {
		t.Fatalf("rejected add must not save, got %d saves", m.saves)
	}
	if !reflect.DeepEqual(m.slots, before) {
		t.Fatalf("rejected add mutated slots: %+v", m.slots)
	}

	resetQuickFlags()
	if err := runQuickCmd(m.store(), "add", []string{"CMD", "AT+RST"}); err != nil {
		t.Fatalf("ASCII add should be accepted: %v", err)
	}
	resetQuickFlags()
	quickAddHex = true
	if err := runQuickCmd(m.store(), "add", []string{"FRAME", "0x01 03"}); err != nil {
		t.Fatalf("valid hex add should be accepted: %v", err)
	}
}

func TestQuickCmdSetRejectsMalformedHex(t *testing.T) {
	// New value and hex mode together: reject and leave the store alone.
	resetQuickFlags()
	m := &memQuickStore{name: "telnet", slots: seedSlots(2)}
	before := cloneSlots(m.slots)
	quickSetValue = "XYZ"
	quickSetHex = "true"
	if err := runQuickCmd(m.store(), "set", []string{"1"}); err == nil || !strings.Contains(err.Error(), "invalid hex") {
		t.Fatalf("set with malformed hex value should be rejected, got %v", err)
	}
	if m.saves != 0 || !reflect.DeepEqual(m.slots, before) {
		t.Fatalf("rejected set must not save/mutate: saves=%d slots=%+v", m.saves, m.slots)
	}

	// Flipping an existing ASCII slot to hex with no new value must also be
	// checked — that is exactly how a broken hex slot used to be created.
	resetQuickFlags()
	quickSetHex = "true"
	if err := runQuickCmd(m.store(), "set", []string{"2"}); err == nil || !strings.Contains(err.Error(), "invalid hex") {
		t.Fatalf("set --hex-mode=true on an ASCII value should be rejected, got %v", err)
	}

	// Editing an already-hex slot with a valid frame still works.
	resetQuickFlags()
	hexStore := &memQuickStore{name: "serial", slots: []quickCmdSlot{{Index: 0, Label: "MODBUS", Value: "01 03", Hex: true}}}
	quickSetValue = "ff 00"
	if err := runQuickCmd(hexStore.store(), "set", []string{"1"}); err != nil {
		t.Fatalf("valid hex set should be accepted: %v", err)
	}
	if hexStore.slots[0].Value != "ff 00" {
		t.Fatalf("hex slot not updated: %+v", hexStore.slots[0])
	}
}

func TestQuickCmdImportRejectsMalformedHex(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "slots.json")
	payload := []quickCmdSlot{
		{Label: "GOOD", Value: "01 03", Hex: true},
		{Label: "BAD", Value: "ZZ", Hex: true},
	}
	data, _ := json.Marshal(payload)
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}

	resetQuickFlags()
	m := &memQuickStore{name: "serial", slots: seedSlots(1)}
	err := runQuickCmd(m.store(), "import", []string{path})
	if err == nil || !strings.Contains(err.Error(), "slot 2") || !strings.Contains(err.Error(), "invalid hex") {
		t.Fatalf("import of malformed hex slot should be rejected with slot context, got %v", err)
	}
	if m.saves != 0 || len(m.slots) != 1 {
		t.Fatalf("rejected import must not save: saves=%d slots=%+v", m.saves, m.slots)
	}
}

// TestQuickCmdRealStoreRejectsMalformedHex drives the actual config file so
// the guard is proven to protect what the assistant will later read, not just
// the in-memory test double.
func TestQuickCmdRealStoreRejectsMalformedHex(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)

	if err := serialconfig.SaveQuickCmds(serialconfig.DefaultQuickCmds()); err != nil {
		t.Fatal(err)
	}

	resetQuickFlags()
	quickAddHex = true
	if err := runQuickCmd(serialQuickStore(), "add", []string{"BROKEN", "ZZ"}); err == nil {
		t.Fatal("real store must reject a malformed hex frame")
	}
	got, err := serialconfig.LoadQuickCmds()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 8 {
		t.Fatalf("config was modified by rejected add: %d slots", len(got))
	}
	for _, c := range got {
		if c.Label == "BROKEN" {
			t.Fatal("rejected add was persisted to the on-disk config")
		}
	}
}

// TestQuickCmdEmptyHexRejected proves the CLI cannot persist a HEX slot that
// sends zero bytes. hex.DecodeString("") succeeds with empty output, so before
// the guard these all passed validation and wrote a slot the assistant can
// never usefully fire. add takes an explicit empty value, set flips a
// label-only ASCII slot, and import carries an empty-value hex slot.
func TestQuickCmdEmptyHexRejected(t *testing.T) {
	// add --hex with an empty value.
	resetQuickFlags()
	m := &memQuickStore{name: "serial", slots: seedSlots(1)}
	before := cloneSlots(m.slots)
	quickAddHex = true
	if err := runQuickCmd(m.store(), "add", []string{"EMPTY", ""}); err == nil || !strings.Contains(err.Error(), "invalid hex") {
		t.Fatalf("add --hex with empty value should be rejected, got %v", err)
	}
	if m.saves != 0 || !reflect.DeepEqual(m.slots, before) {
		t.Fatalf("rejected empty-hex add must not save/mutate: saves=%d slots=%+v", m.saves, m.slots)
	}

	// set --hex-mode=true on a label-only slot (empty value) — this used to
	// flip it into a zero-byte hex slot.
	resetQuickFlags()
	m2 := &memQuickStore{name: "telnet", slots: []quickCmdSlot{{Index: 0, Label: "RESET", Value: "", Hex: false}}}
	quickSetHex = "true"
	if err := runQuickCmd(m2.store(), "set", []string{"1"}); err == nil || !strings.Contains(err.Error(), "invalid hex") {
		t.Fatalf("set --hex-mode=true on a label-only slot should be rejected, got %v", err)
	}
	if m2.saves != 0 || m2.slots[0].Hex {
		t.Fatalf("rejected set must not save/flip: saves=%d slot=%+v", m2.saves, m2.slots[0])
	}

	// import with an empty-value hex slot, even when other slots are valid.
	resetQuickFlags()
	dir := t.TempDir()
	path := filepath.Join(dir, "slots.json")
	data, _ := json.Marshal([]quickCmdSlot{
		{Label: "GOOD", Value: "01 03", Hex: true},
		{Label: "EMPTY", Value: "0x", Hex: true},
	})
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	m3 := &memQuickStore{name: "serial", slots: seedSlots(1)}
	if err := runQuickCmd(m3.store(), "import", []string{path}); err == nil || !strings.Contains(err.Error(), "slot 2") {
		t.Fatalf("import with empty-value hex slot should be rejected with slot context, got %v", err)
	}
	if m3.saves != 0 || len(m3.slots) != 1 {
		t.Fatalf("rejected import must not save: saves=%d slots=%+v", m3.saves, m3.slots)
	}
}
