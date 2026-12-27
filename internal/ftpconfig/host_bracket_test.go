package ftpconfig

import (
	"os"
	"path/filepath"
	"testing"
)

// A bracketed IPv6 literal entered as a site address ("[::1]" or a pasted
// "[2001:db8::5]:2121") must be stored as a bare host so Addr()
// (net.JoinHostPort) brackets it exactly once. ftpclient dials site.Addr(),
// so a stored "[::1]" produced "[[::1]]:21" and the site could never connect;
// a pasted ":port" suffix on a bracketed literal was also never split.
func TestAddBracketedIPv6SiteIsDialable(t *testing.T) {
	isolateConfig(t)
	if err := Add(FTPSite{Name: "v6-nas", Host: "[::1]"}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	s, ok := Find("v6-nas")
	if !ok {
		t.Fatal("saved site not found")
	}
	if s.Host != "::1" {
		t.Errorf("stored Host = %q, want %q", s.Host, "::1")
	}
	if got := s.Addr(); got != "[::1]:21" {
		t.Errorf("Addr() = %q, want [::1]:21", got)
	}
}

func TestAddBracketedIPv6WithPortSplits(t *testing.T) {
	isolateConfig(t)
	if err := Add(FTPSite{Name: "v6-ported", Host: "[2001:db8::5]:2121"}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	s, ok := Find("v6-ported")
	if !ok {
		t.Fatal("saved site not found")
	}
	if s.Host != "2001:db8::5" || s.Port != 2121 {
		t.Errorf("got host=%q port=%d, want host=%q port=2121", s.Host, s.Port, "2001:db8::5")
	}
	if got := s.Addr(); got != "[2001:db8::5]:2121" {
		t.Errorf("Addr() = %q, want [2001:db8::5]:2121", got)
	}
}

func TestNormalizeBracketedSiteHostForms(t *testing.T) {
	cases := []struct {
		name     string
		host     string
		port     int
		wantHost string
		wantPort int
		wantAddr string
	}{
		{"bracketed loopback", "[::1]", 0, "::1", DefaultPort, "[::1]:21"},
		{"bracketed with port", "[::1]:2121", 0, "::1", 2121, "[::1]:2121"},
		{"bracketed with zone and port", "[fe80::1%eth0]:2021", 0, "fe80::1%eth0", 2021, "[fe80::1%eth0]:2021"},
		{"bracketed keeps explicit port", "[::1]", 2222, "::1", 2222, "[::1]:2222"},
		{"bare v6", "::1", 0, "::1", DefaultPort, "[::1]:21"},
		{"host:port", "10.0.0.5:2121", 0, "10.0.0.5", 2121, "10.0.0.5:2121"},
		{"plain host", "nas.example.test", 0, "nas.example.test", DefaultPort, "nas.example.test:21"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := FTPSite{Name: "n", Host: tc.host, Port: tc.port}
			s.normalize()
			if s.Host != tc.wantHost || s.Port != tc.wantPort {
				t.Fatalf("normalize(%q, %d) = host %q port %d, want host %q port %d",
					tc.host, tc.port, s.Host, s.Port, tc.wantHost, tc.wantPort)
			}
			if got := s.Addr(); got != tc.wantAddr {
				t.Errorf("Addr() = %q, want %q", got, tc.wantAddr)
			}
		})
	}
}

// Existing sites saved from a bracketed entry carry the brackets on disk;
// loading must repair them so the site works without being re-created.
func TestLoadRepairsLegacyBracketedSite(t *testing.T) {
	dir := isolateConfig(t)
	cfgDir := filepath.Join(dir, "ctty")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}
	raw := `{"sites":[{"name":"legacy-v6","host":"[::1]","port":21,"user":"anonymous"}]}`
	if err := os.WriteFile(filepath.Join(cfgDir, "ftp.json"), []byte(raw), 0o600); err != nil {
		t.Fatalf("seed ftp.json: %v", err)
	}
	s, ok := Find("legacy-v6")
	if !ok {
		t.Fatal("legacy site not found")
	}
	if s.Host != "::1" {
		t.Errorf("loaded Host = %q, want %q", s.Host, "::1")
	}
	if got := s.Addr(); got != "[::1]:21" {
		t.Fatalf("legacy bracketed site Addr() = %q, want [::1]:21", got)
	}
}
