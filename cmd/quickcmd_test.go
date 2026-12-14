package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/zsuroy/ctty/internal/serialconfig"
)

// memQuickStore is an in-memory quickStore used to exercise runQuickCmd
// without touching the real config dir or triggering os.Exit.
type memQuickStore struct {
	name    string
	slots   []quickCmdSlot
	saveErr error
	saves   int
}

func (m *memQuickStore) store() quickStore {
	return quickStore{
		name: m.name,
		load: func() ([]quickCmdSlot, error) { return cloneSlots(m.slots), nil },
		save: func(s []quickCmdSlot) error {
			m.saves++
			if m.saveErr != nil {
				return m.saveErr
			}
			m.slots = cloneSlots(s)
			return nil
		},
	}
}

func cloneSlots(in []quickCmdSlot) []quickCmdSlot {
	out := make([]quickCmdSlot, len(in))
	copy(out, in)
	for i := range out {
		// Index is derived on load; keep it consistent for assertions.
		out[i].Index = i
	}
	return out
}

func seedSlots(n int) []quickCmdSlot {
	s := make([]quickCmdSlot, n)
	for i := 0; i < n; i++ {
		s[i] = quickCmdSlot{Index: i, Label: string(rune('a' + i)), Value: "v", Hex: false}
	}
	return s
}

func resetQuickFlags() {
	quickListFormat = ""
	quickAddHex = false
	quickAddAt = 0
	quickSetLabel = ""
	quickSetValue = ""
	quickSetHex = ""
}

func TestQuickCmdAddAppendAndInsert(t *testing.T) {
	resetQuickFlags()
	m := &memQuickStore{name: "serial", slots: seedSlots(2)}
	quickAddHex = true
	if err := runQuickCmd(m.store(), "add", []string{"NEW", "01 02"}); err != nil {
		t.Fatal(err)
	}
	if len(m.slots) != 3 || m.slots[2].Label != "NEW" || !m.slots[2].Hex {
		t.Fatalf("append failed: %+v", m.slots)
	}

	resetQuickFlags()
	quickAddAt = 1
	if err := runQuickCmd(m.store(), "add", []string{"FIRST", "x"}); err != nil {
		t.Fatal(err)
	}
	if m.slots[0].Label != "FIRST" || m.slots[1].Label != "a" || m.slots[3].Label != "NEW" {
		t.Fatalf("insert at 1 failed: %+v", m.slots)
	}
	for i, s := range m.slots {
		if s.Index != i {
			t.Fatalf("slot %d index = %d", i, s.Index)
		}
	}
}

func TestQuickCmdAddRejectsBadInput(t *testing.T) {
	resetQuickFlags()
	m := &memQuickStore{name: "serial", slots: seedSlots(2)}

	if err := runQuickCmd(m.store(), "add", []string{"only-one"}); err == nil {
		t.Fatal("add with one arg should fail")
	}
	resetQuickFlags()
	if err := runQuickCmd(m.store(), "add", []string{"", "v"}); err == nil {
		t.Fatal("add with empty label should fail")
	}
	resetQuickFlags()
	quickAddAt = 99
	if err := runQuickCmd(m.store(), "add", []string{"L", "v"}); err == nil {
		t.Fatal("add beyond range should fail")
	}
	if m.saves != 0 {
		t.Fatalf("failed ops must not save, got %d saves", m.saves)
	}
}

func TestQuickCmdSetFields(t *testing.T) {
	resetQuickFlags()
	m := &memQuickStore{name: "telnet", slots: seedSlots(3)}

	// set with no field must fail
	if err := runQuickCmd(m.store(), "set", []string{"1"}); err == nil {
		t.Fatal("set with no field should fail")
	}

	quickSetLabel = "renamed"
	quickSetHex = "true"
	if err := runQuickCmd(m.store(), "set", []string{"2"}); err != nil {
		t.Fatal(err)
	}
	if m.slots[1].Label != "renamed" || !m.slots[1].Hex {
		t.Fatalf("set failed: %+v", m.slots[1])
	}
	if m.slots[0].Label != "a" || m.slots[2].Label != "c" {
		t.Fatalf("set touched other slots: %+v", m.slots)
	}

	resetQuickFlags()
	quickSetHex = "not-bool"
	if err := runQuickCmd(m.store(), "set", []string{"1"}); err == nil {
		t.Fatal("set with invalid --hex-mode should fail")
	}
}

func TestQuickCmdRm(t *testing.T) {
	resetQuickFlags()
	m := &memQuickStore{name: "serial", slots: seedSlots(3)}
	if err := runQuickCmd(m.store(), "rm", []string{"2"}); err != nil {
		t.Fatal(err)
	}
	if len(m.slots) != 2 || m.slots[0].Label != "a" || m.slots[1].Label != "c" {
		t.Fatalf("rm failed: %+v", m.slots)
	}

	if err := runQuickCmd(m.store(), "rm", []string{"9"}); err == nil {
		t.Fatal("rm out of range should fail")
	}
}

func TestQuickCmdParseSlotIndex(t *testing.T) {
	cases := []struct {
		in      string
		count   int
		want    int
		wantErr bool
	}{
		{"1", 8, 0, false},
		{"8", 8, 7, false},
		{"#3", 8, 2, false},
		{"0", 8, 0, true},
		{"9", 8, 0, true},
		{"abc", 8, 0, true},
	}
	for _, c := range cases {
		got, err := parseSlotIndex(c.in, c.count)
		if (err != nil) != c.wantErr {
			t.Errorf("parseSlotIndex(%q,%d) err=%v wantErr=%v", c.in, c.count, err, c.wantErr)
			continue
		}
		if !c.wantErr && got != c.want {
			t.Errorf("parseSlotIndex(%q,%d) = %d want %d", c.in, c.count, got, c.want)
		}
	}
}

func TestStoreFor(t *testing.T) {
	for _, p := range []string{"serial", "SERIAL", " telnet ", "Telnet"} {
		s, err := storeFor(p)
		if err != nil {
			t.Errorf("storeFor(%q): %v", p, err)
			continue
		}
		if s.load == nil || s.save == nil || s.name == "" {
			t.Errorf("storeFor(%q) returned incomplete store", p)
		}
	}
	if _, err := storeFor("ftp"); err == nil {
		t.Fatal("storeFor(ftp) should fail")
	}
}

func TestQuickCmdRealStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir) // Windows config dir resolution
	t.Setenv("HOME", dir)

	// seed via the real serial API, then mutate through the CLI store
	cmds := serialconfig.DefaultQuickCmds()
	if err := serialconfig.SaveQuickCmds(cmds); err != nil {
		t.Fatal(err)
	}

	resetQuickFlags()
	store := serialQuickStore()
	slots, err := store.load()
	if err != nil {
		t.Fatal(err)
	}
	if len(slots) != 8 {
		t.Fatalf("loaded %d slots, want 8", len(slots))
	}

	quickSetLabel = "CLI-SET"
	quickSetValue = "AT+CLI"
	if err := runQuickCmd(store, "set", []string{"1"}); err != nil {
		t.Fatal(err)
	}

	// reload through the config package the TUI uses
	got, err := serialconfig.LoadQuickCmds()
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Label != "CLI-SET" || got[0].Value != "AT+CLI" {
		t.Fatalf("TUI-facing config did not reflect CLI edit: %+v", got[0])
	}
}

func TestQuickCmdImportExport(t *testing.T) {
	dir := t.TempDir()
	importPath := filepath.Join(dir, "slots.json")
	payload := []quickCmdSlot{
		{Label: "one", Value: "a", Hex: false},
		{Label: "two", Value: "ff 00", Hex: true},
	}
	data, _ := json.Marshal(payload)
	if err := os.WriteFile(importPath, data, 0644); err != nil {
		t.Fatal(err)
	}

	resetQuickFlags()
	m := &memQuickStore{name: "serial", slots: seedSlots(1)}
	if err := runQuickCmd(m.store(), "import", []string{importPath}); err != nil {
		t.Fatal(err)
	}
	want := []quickCmdSlot{
		{Index: 0, Label: "one", Value: "a", Hex: false},
		{Index: 1, Label: "two", Value: "ff 00", Hex: true},
	}
	if !reflect.DeepEqual(m.slots, want) {
		t.Fatalf("import result = %+v, want %+v", m.slots, want)
	}

	// import rejects empty/invalid files without saving
	badPath := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(badPath, []byte("[]"), 0644)
	before := m.saves
	if err := runQuickCmd(m.store(), "import", []string{badPath}); err == nil {
		t.Fatal("import of empty file should fail")
	}
	if m.saves != before {
		t.Fatal("failed import must not save")
	}
}

func TestQuickCmdUnknownProtocolAndAction(t *testing.T) {
	resetQuickFlags()
	if _, err := storeFor("nope"); err == nil {
		t.Fatal("unknown protocol should fail")
	}
	m := &memQuickStore{name: "serial", slots: seedSlots(1)}
	if err := runQuickCmd(m.store(), "bogus", nil); err == nil {
		t.Fatal("unknown action should fail")
	}
}
