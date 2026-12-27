package serialconfig

import "testing"

// A HEX slot's payload is its Value decoded as hex. An empty Value (or one
// made only of separators/prefixes, which normalizeHex strips to nothing)
// used to decode to zero bytes with no error: ByteCount reported 0 instead of
// -1, the live editor did not flag the slot, and the CLI validator accepted a
// frame that could never send anything. A named command that sends zero bytes
// is never what someone means, so an empty hex frame must be an error.
func TestQuickCmdEmptyHexPayloadRejected(t *testing.T) {
	for _, v := range []string{"", "   ", "0x", `\x`, "-:-", "0x -- :\t"} {
		c := QuickCmd{Label: "RESET", Value: v, Hex: true}
		if b, err := c.Payload(); err == nil {
			t.Errorf("Payload(%q) = % X, nil; want error for empty hex frame", v, b)
		}
		if n := c.ByteCount(); n != -1 {
			t.Errorf("ByteCount(%q) = %d; want -1", v, n)
		}
	}
}

// The label fallback still applies to ASCII slots, and a real hex frame is
// unaffected by the empty-value guard.
func TestQuickCmdEmptyHexGuardKeepsValidSlots(t *testing.T) {
	if b, err := (QuickCmd{Label: "AT+RST"}).Payload(); err != nil || string(b) != "AT+RST" {
		t.Fatalf("ASCII label fallback broke: %q, %v", b, err)
	}
	if b, err := (QuickCmd{Label: "MODBUS", Value: "01 03 00 00 00 01 84 0A", Hex: true}).Payload(); err != nil || len(b) != 8 {
		t.Fatalf("valid hex frame broke: % X, %v", b, err)
	}
}
