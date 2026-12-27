package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// All three whole-file SSH config writers (edit, delete, multi-host block
// update) used to rewrite the file with os.WriteFile, which truncates the
// destination in place before writing the first byte. A disk-full error or a
// process killed mid-write destroyed the ENTIRE ~/.ssh/config — every saved
// host, not just the one being modified — even though a backup had been made
// earlier. Every other config writer in ctty uses AtomicWriteFile (unique
// temp + sync + rename). These tests pin that guarantee via a hard link:
// truncate-in-place rewrites the shared inode (so the link sees the new
// bytes), while an atomic rename swaps in a fresh inode and leaves the link
// holding the original bytes.

const atomicWriteFixture = `# Tags: prod
Host alpha
    HostName 10.0.0.1
    User alice

# Tags: staging
Host beta
    HostName 10.0.0.2
    User bob
`

func setupAtomicSSHConfig(t *testing.T) (string, string, []byte) {
	t.Helper()
	dir := isolateInjectionConfig(t)
	cfg := filepath.Join(dir, "config")
	if err := os.WriteFile(cfg, []byte(atomicWriteFixture), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "config.snapshot")
	if err := os.Link(cfg, link); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	return cfg, link, []byte(atomicWriteFixture)
}

func assertAtomicSSHWrite(t *testing.T, cfg, link string, original []byte, mutate func() error, wantInConfig ...string) {
	t.Helper()
	if err := mutate(); err != nil {
		t.Fatalf("mutation failed: %v", err)
	}
	gotConfig, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	for _, want := range wantInConfig {
		if !strings.Contains(string(gotConfig), want) {
			t.Fatalf("config does not contain %q after mutation:\n%s", want, gotConfig)
		}
	}
	gotLink, err := os.ReadFile(link)
	if err != nil {
		t.Fatalf("read hard-link snapshot: %v", err)
	}
	if !bytes.Equal(gotLink, original) {
		t.Fatalf("SSH config was truncated in place: hard-link snapshot changed\nwant:\n%s\ngot:\n%s", original, gotLink)
	}
	entries, err := os.ReadDir(filepath.Dir(cfg))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "config.tmp") {
			t.Fatalf("staging temp file left behind: %s", e.Name())
		}
	}
}

func TestUpdateSSHHostInFileWritesAtomically(t *testing.T) {
	cfg, link, original := setupAtomicSSHConfig(t)
	updated := SSHHost{Name: "alpha", Hostname: "10.0.0.9", User: "carol"}
	assertAtomicSSHWrite(t, cfg, link, original, func() error {
		return UpdateSSHHostInFile("alpha", updated, cfg)
	}, "HostName 10.0.0.9", "User carol", "Host beta")
}

func TestDeleteSSHHostFromFileWritesAtomically(t *testing.T) {
	cfg, link, original := setupAtomicSSHConfig(t)
	assertAtomicSSHWrite(t, cfg, link, original, func() error {
		return DeleteSSHHostFromFileWithLine("alpha", cfg, 0)
	}, "Host beta")
	got, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "Host alpha") {
		t.Fatalf("alpha was not deleted:\n%s", got)
	}
}

func TestUpdateMultiHostBlockWritesAtomically(t *testing.T) {
	dir := isolateInjectionConfig(t)
	cfg := filepath.Join(dir, "config")
	original := []byte("# Tags: prod\nHost alpha beta\n    HostName 10.0.0.1\n    User alice\n")
	if err := os.WriteFile(cfg, original, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "config.snapshot")
	if err := os.Link(cfg, link); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	common := SSHHost{Hostname: "10.0.0.10", User: "dave"}
	assertAtomicSSHWrite(t, cfg, link, original, func() error {
		return UpdateMultiHostBlock([]string{"alpha", "beta"}, []string{"gamma", "beta"}, common, cfg)
	}, "Host gamma beta", "HostName 10.0.0.10", "User dave")
}
