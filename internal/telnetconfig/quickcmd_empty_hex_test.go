package telnetconfig

import "testing"

// Same guard as the serial assistant: a HEX slot whose Value normalizes to
// nothing used to decode to zero bytes with no error, so neither the editor
// (ByteCount == 0) nor the CLI validator noticed a slot that cannot send.
func TestTelnetQuickCmdEmptyHexPayloadRejected(t *testing.T) {
	for _, v := range []string{"", "   ", "0x", `\x`, "-:-", "0x -- :\t"} {
		c := TelnetQuickCmd{Label: "RESET", Value: v, Hex: true}
		if b, err := c.Payload(); err == nil {
			t.Errorf("Payload(%q) = % X, nil; want error for empty hex frame", v, b)
		}
		if n := c.ByteCount(); n != -1 {
			t.Errorf("ByteCount(%q) = %d; want -1", v, n)
		}
	}
}

func TestTelnetQuickCmdEmptyHexGuardKeepsValidSlots(t *testing.T) {
	if b, err := (TelnetQuickCmd{Label: "show log"}).Payload(); err != nil || string(b) != "show log" {
		t.Fatalf("ASCII label fallback broke: %q, %v", b, err)
	}
	if b, err := (TelnetQuickCmd{Label: "FF", Value: "0x0103", Hex: true}).Payload(); err != nil || len(b) != 2 {
		t.Fatalf("valid hex frame broke: % X, %v", b, err)
	}
}
