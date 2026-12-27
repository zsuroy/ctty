package config

import (
	"os"
	"path/filepath"
	"testing"
)

// The config reader accepts tag comments in several spellings (# Tags:,
// # tags:, #tag:, ...), and ctty's own SSH export writes lowercase "# tags:".
// The edit/delete writers used to recognise only the capitalised "# Tags:",
// so a host carrying a lowercase tag comment could never have its tags
// replaced, and deleting such a host left the comment orphaned where it was
// picked up by the following host. These tests pin the round-trip for every
// spelling the reader accepts.

func writeTagConfig(t *testing.T, content string) string {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(cfg, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func hostTags(t *testing.T, cfg, name string) []string {
	t.Helper()
	host, err := GetSSHHostFromFile(name, cfg)
	if err != nil {
		t.Fatalf("GetSSHHostFromFile(%q): %v", name, err)
	}
	return host.Tags
}

// Editing a host to change its tags must replace a lowercase tag comment, not
// stack a second capitalised one on top of it.
func TestUpdateSSHHostReplacesLowercaseTagComment(t *testing.T) {
	for _, marker := range []string{"# Tags:", "# tags:", "#tag:", "# Tag:"} {
		t.Run(marker, func(t *testing.T) {
			cfg := writeTagConfig(t, marker+" prod,web\nHost web1\n    HostName 10.0.0.1\n")
			newHost := SSHHost{
				Name:     "web1",
				Hostname: "10.0.0.1",
				Tags:     []string{"staging"},
			}
			if err := UpdateSSHHostInFile("web1", newHost, cfg); err != nil {
				t.Fatalf("UpdateSSHHostInFile: %v", err)
			}
			got := hostTags(t, cfg, "web1")
			if len(got) != 1 || got[0] != "staging" {
				t.Fatalf("tags after edit = %v, want [staging]", got)
			}
		})
	}
}

// Clearing tags (new host has none) must remove the tag comment entirely.
func TestUpdateSSHHostClearsLowercaseTagComment(t *testing.T) {
	for _, marker := range []string{"# Tags:", "# tags:", "#tag:"} {
		t.Run(marker, func(t *testing.T) {
			cfg := writeTagConfig(t, marker+" prod,web\nHost web1\n    HostName 10.0.0.1\n")
			newHost := SSHHost{Name: "web1", Hostname: "10.0.0.1"}
			if err := UpdateSSHHostInFile("web1", newHost, cfg); err != nil {
				t.Fatalf("UpdateSSHHostInFile: %v", err)
			}
			if got := hostTags(t, cfg, "web1"); len(got) != 0 {
				t.Fatalf("tags after clearing = %v, want none", got)
			}
		})
	}
}

// Deleting a host must take its tag comment with it; otherwise the orphaned
// comment is applied to the next host in the file.
func TestDeleteSSHHostRemovesLowercaseTagComment(t *testing.T) {
	for _, marker := range []string{"# Tags:", "# tags:", "#tag:"} {
		t.Run(marker, func(t *testing.T) {
			cfg := writeTagConfig(t, marker+" prod,web\nHost web1\n    HostName 10.0.0.1\n\nHost web2\n    HostName 10.0.0.2\n")
			if err := DeleteSSHHostFromFile("web1", cfg); err != nil {
				t.Fatalf("DeleteSSHHostFromFile: %v", err)
			}
			if got := hostTags(t, cfg, "web2"); len(got) != 0 {
				t.Fatalf("web2 tags after deleting web1 = %v, want none (orphaned tag comment leaked)", got)
			}
		})
	}
}
