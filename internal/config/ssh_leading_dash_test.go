package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSSHWritersRejectLeadingDashAlias verifies the write-layer guard against
// aliases that the ssh CLI would interpret as options instead of a hostname.
// Both mutating writers must reject them before touching the file.
func TestSSHWritersRejectLeadingDashAlias(t *testing.T) {
	const initial = "Host good\n    HostName 127.0.0.1\n"

	for _, alias := range []string{"-oBatchMode=yes", "-oProxyCommand=evil", "-F/etc/passwd", "-"} {
		t.Run(alias, func(t *testing.T) {
			for _, write := range []struct {
				name string
				fn   func(path string) error
			}{
				{"add", func(path string) error {
					return AddSSHHostToFile(SSHHost{Name: alias, Hostname: "127.0.0.2", Port: "22"}, path)
				}},
				{"update", func(path string) error {
					return UpdateSSHHostInFile("good", SSHHost{Name: alias, Hostname: "127.0.0.1", Port: "22"}, path)
				}},
			} {
				t.Run(write.name, func(t *testing.T) {
					path := filepath.Join(t.TempDir(), "config")
					if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
						t.Fatal(err)
					}
					if err := write.fn(path); err == nil {
						t.Fatalf("writer accepted leading-dash alias %q", alias)
					}
					data, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					if string(data) != initial {
						t.Errorf("config changed after rejected write:\ngot:\n%s\nwant:\n%s", data, initial)
					}
				})
			}
		})
	}
}
