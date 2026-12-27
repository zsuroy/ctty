package history

import (
	"path/filepath"
	"testing"
)

// The history getters used to hand out the pointer stored inside the manager.
// A caller that edited the returned value changed the manager's live state
// without recording it; the next unrelated RecordConnection then persisted
// that edit as if the user had chosen it. These tests pin the getters to
// detached copies.
func TestGetPortForwardingConfigReturnsDetachedCopy(t *testing.T) {
	historyPath := filepath.Join(t.TempDir(), "ctty_history.json")
	hm := newHistoryManagerAt(historyPath)

	if err := hm.RecordPortForwarding("web", "local", "8080", "localhost", "80", "127.0.0.1"); err != nil {
		t.Fatalf("record port forwarding: %v", err)
	}

	first := hm.GetPortForwardingConfig("web")
	if first == nil {
		t.Fatal("expected a saved port-forwarding config")
	}
	second := hm.GetPortForwardingConfig("web")
	if second == nil {
		t.Fatal("expected the same config on a second read")
	}

	// Two reads must not share storage either.
	first.LocalPort = "9999"
	if second.LocalPort != "8080" {
		t.Errorf("two reads share the same config pointer: second read has LocalPort %q", second.LocalPort)
	}

	// Mutating the returned value must not change what a later, unrelated
	// write puts on disk.
	first.RemoteHost = "attacker.example"
	if err := hm.RecordConnection("web"); err != nil {
		t.Fatalf("record connection: %v", err)
	}

	reloaded := newHistoryManagerAt(historyPath)
	got := reloaded.GetPortForwardingConfig("web")
	if got == nil {
		t.Fatal("expected the config to survive a reload")
	}
	if got.LocalPort != "8080" || got.RemoteHost != "localhost" {
		t.Errorf("mutating a returned config changed saved history: got LocalPort=%q RemoteHost=%q, want 8080/localhost", got.LocalPort, got.RemoteHost)
	}
}

func TestGetAllConnectionsInfoReturnsDetachedPortForwarding(t *testing.T) {
	historyPath := filepath.Join(t.TempDir(), "ctty_history.json")
	hm := newHistoryManagerAt(historyPath)

	if err := hm.RecordPortForwarding("web", "local", "8080", "localhost", "80", "127.0.0.1"); err != nil {
		t.Fatalf("record port forwarding: %v", err)
	}

	infos := hm.GetAllConnectionsInfo()
	found := false
	for i := range infos {
		if infos[i].HostName == "web" && infos[i].PortForwarding != nil {
			infos[i].PortForwarding.LocalPort = "9999"
			found = true
		}
	}
	if !found {
		t.Fatal("expected the saved config in GetAllConnectionsInfo")
	}

	if err := hm.RecordConnection("other"); err != nil {
		t.Fatalf("record connection: %v", err)
	}

	reloaded := newHistoryManagerAt(historyPath)
	got := reloaded.GetPortForwardingConfig("web")
	if got == nil {
		t.Fatal("expected the config to survive a reload")
	}
	if got.LocalPort != "8080" {
		t.Errorf("mutating a returned connection info changed saved history: LocalPort=%q, want 8080", got.LocalPort)
	}
}
