package telnetconfig

import (
	"os"
	"path/filepath"
	"testing"
)

// Bracketed IPv6 literals ("[::1]", "[2001:db8::5]:2323") are accepted by
// telnetclient.ParseHostPort for direct connections and are a natural way to
// type or paste an IPv6 target into the add/edit form. A saved host must
// store the bare address so Addr() (net.JoinHostPort) can wrap it in exactly
// one pair of brackets. Keeping the brackets made Addr() emit "[[::1]]:23"
// (an invalid dial target, so connecting always failed) and a pasted
// ":port" suffix was never split from the bracketed address.
func TestAddBracketedIPv6HostIsDialable(t *testing.T) {
	isolateConfig(t)
	if err := Add(TelnetHost{Name: "v6-lo", Host: "[::1]"}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	h, ok := Find("v6-lo")
	if !ok {
		t.Fatal("saved host not found")
	}
	if h.Host != "::1" {
		t.Errorf("stored Host = %q, want %q", h.Host, "::1")
	}
	if got := h.Addr(); got != "[::1]:23" {
		t.Errorf("Addr() = %q, want [::1]:23", got)
	}
}

func TestAddBracketedIPv6WithPortSplits(t *testing.T) {
	isolateConfig(t)
	if err := Add(TelnetHost{Name: "v6-ported", Host: "[2001:db8::5]:2323"}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	h, ok := Find("v6-ported")
	if !ok {
		t.Fatal("saved host not found")
	}
	if h.Host != "2001:db8::5" || h.Port != 2323 {
		t.Errorf("got host=%q port=%d, want host=%q port=2323", h.Host, h.Port, "2001:db8::5")
	}
	if got := h.Addr(); got != "[2001:db8::5]:2323" {
		t.Errorf("Addr() = %q, want [2001:db8::5]:2323", got)
	}
}

func TestNormalizeBracketedHostForms(t *testing.T) {
	cases := []struct {
		name     string
		host     string
		port     int
		wantHost string
		wantPort int
		wantAddr string
	}{
		{"bracketed loopback", "[::1]", 0, "::1", DefaultPort, "[::1]:23"},
		{"bracketed with port", "[::1]:2323", 0, "::1", 2323, "[::1]:2323"},
		{"bracketed with zone and port", "[fe80::1%eth0]:2001", 0, "fe80::1%eth0", 2001, "[fe80::1%eth0]:2001"},
		{"bracketed keeps explicit port", "[::1]", 2222, "::1", 2222, "[::1]:2222"},
		{"bare v6", "::1", 0, "::1", DefaultPort, "[::1]:23"},
		{"host:port", "10.0.0.5:2001", 0, "10.0.0.5", 2001, "10.0.0.5:2001"},
		{"plain host", "console.example", 0, "console.example", DefaultPort, "console.example:23"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := TelnetHost{Name: "n", Host: tc.host, Port: tc.port}
			h.normalize()
			if h.Host != tc.wantHost || h.Port != tc.wantPort {
				t.Fatalf("normalize(%q, %d) = host %q port %d, want host %q port %d",
					tc.host, tc.port, h.Host, h.Port, tc.wantHost, tc.wantPort)
			}
			if got := h.Addr(); got != tc.wantAddr {
				t.Errorf("Addr() = %q, want %q", got, tc.wantAddr)
			}
		})
	}
}

// A host previously saved from a bracketed input stays wrapped in brackets on
// disk; loading it must repair the stored value so existing users can connect
// without re-entering the device.
func TestLoadRepairsLegacyBracketedHost(t *testing.T) {
	dir := isolateConfig(t)
	cfgDir := filepath.Join(dir, "ctty")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}
	raw := `{"hosts":[{"name":"legacy-v6","host":"[::1]","port":23}]}`
	if err := os.WriteFile(filepath.Join(cfgDir, "telnet.json"), []byte(raw), 0o600); err != nil {
		t.Fatalf("seed telnet.json: %v", err)
	}
	h, ok := Find("legacy-v6")
	if !ok {
		t.Fatal("legacy host not found")
	}
	if h.Host != "::1" {
		t.Errorf("loaded Host = %q, want %q", h.Host, "::1")
	}
	if got := h.Addr(); got != "[::1]:23" {
		t.Fatalf("legacy bracketed host Addr() = %q, want [::1]:23", got)
	}
}
