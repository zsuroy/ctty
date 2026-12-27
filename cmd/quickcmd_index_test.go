package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// rawQuickStore preserves Index fields exactly as they arrive from load/save.
// memQuickStore renumbers on both, which hid stale indices from existing
// tests; real stores don't (the config packages store only label/value/hex).
type rawQuickStore struct {
	slots []quickCmdSlot
	saved []quickCmdSlot
}

func (r *rawQuickStore) store() quickStore {
	return quickStore{
		name: "serial",
		load: func() ([]quickCmdSlot, error) { return rawCloneSlots(r.slots), nil },
		save: func(s []quickCmdSlot) error {
			r.saved = rawCloneSlots(s)
			r.slots = rawCloneSlots(s)
			return nil
		},
	}
}

func rawCloneSlots(in []quickCmdSlot) []quickCmdSlot {
	out := make([]quickCmdSlot, len(in))
	copy(out, in)
	return out
}

func assertSlotIndices(t *testing.T, slots []quickCmdSlot) {
	t.Helper()
	for i, s := range slots {
		if s.Index != i {
			t.Fatalf("slot %d has Index=%d (labels: %v)", i, s.Index, slotLabels(slots))
		}
	}
}

func slotLabels(slots []quickCmdSlot) []string {
	out := make([]string, len(slots))
	for i, s := range slots {
		out[i] = s.Label
	}
	return out
}

// Inserting at slot 1 used to leave the old slots with their previous
// Index values, so the CLI printed "1. FIRST / 1. a / 2. b" and export
// emitted duplicate indices.
func TestQuickCmdInsertRenumbersSlots(t *testing.T) {
	resetQuickFlags()
	r := &rawQuickStore{slots: seedSlots(2)}
	quickAddAt = 1
	out := captureStdout(t, func() error {
		return runQuickCmd(r.store(), "add", []string{"FIRST", "x"})
	})
	assertSlotIndices(t, r.saved)
	if got, want := slotLabels(r.saved), []string{"FIRST", "a", "b"}; !equalStrings(got, want) {
		t.Fatalf("labels = %v, want %v", got, want)
	}
	if !strings.Contains(out, "  1. FIRST") || !strings.Contains(out, "  2. a") || !strings.Contains(out, "  3. b") {
		t.Fatalf("slot numbers in output are not sequential:\n%s", out)
	}
	if strings.Contains(out, "  1. a") {
		t.Fatalf("old first slot still printed as 1:\n%s", out)
	}
}

// Removing a slot used to leave a gap in the displayed/ex numbering.
func TestQuickCmdRemoveRenumbersSlots(t *testing.T) {
	resetQuickFlags()
	r := &rawQuickStore{slots: seedSlots(3)}
	out := captureStdout(t, func() error {
		return runQuickCmd(r.store(), "rm", []string{"2"})
	})
	assertSlotIndices(t, r.saved)
	if got, want := slotLabels(r.saved), []string{"a", "c"}; !equalStrings(got, want) {
		t.Fatalf("labels = %v, want %v", got, want)
	}
	if !strings.Contains(out, "  1. a") || !strings.Contains(out, "  2. c") || strings.Contains(out, "  3. c") {
		t.Fatalf("slot numbers in output are not sequential:\n%s", out)
	}
}

// export writes the Index field verbatim; it must match the slot position.
func TestQuickCmdExportUsesSequentialIndices(t *testing.T) {
	resetQuickFlags()
	quickAddAt = 2
	r := &rawQuickStore{slots: seedSlots(2)}
	if err := runQuickCmd(r.store(), "add", []string{"MID", "x"}); err != nil {
		t.Fatal(err)
	}
	out := captureStdout(t, func() error { return runQuickCmd(r.store(), "export", nil) })
	var exported []quickCmdSlot
	if err := json.Unmarshal([]byte(out), &exported); err != nil {
		t.Fatalf("export is not valid JSON: %v\n%s", err, out)
	}
	assertSlotIndices(t, exported)
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
