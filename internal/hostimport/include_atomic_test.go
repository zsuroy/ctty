package hostimport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEnsureIncludeReplacesMainConfigAtomically guards against a failed or
// interrupted import destroying the user's entire ~/.ssh/config. ensureInclude
// prepends an Include line to the main SSH config; it used os.WriteFile, which
// truncates the destination before writing a single byte. A disk-full error or
// a killed process mid-write then left a torn main config with no copy to
// restore -- and that file holds every saved host, not just the imported ones.
// Writing through a temp file and renaming into place publishes the change in
// one step and leaves the original untouched on failure.
//
// A hard link to the original makes the two strategies distinguishable on
// every platform: truncate-in-place rewrites the shared inode (the link sees
// the Include-prefixed bytes), while a rename swaps in a fresh inode (the link
// keeps the original bytes).
func TestEnsureIncludeReplacesMainConfigAtomically(t *testing.T) {
	dir := t.TempDir()
	mainCfg := filepath.Join(dir, "config")
	original := "Host existing\n    HostName 10.0.0.1\n"
	if err := os.WriteFile(mainCfg, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}

	alias := filepath.Join(dir, "config-alias")
	if err := os.Link(mainCfg, alias); err != nil {
		t.Skipf("hard links unavailable here: %v", err)
	}

	destFile := filepath.Join(dir, "config.d", "imported.conf")
	added, err := ensureInclude(mainCfg, destFile)
	if err != nil {
		t.Fatalf("ensureInclude: %v", err)
	}
	if !added {
		t.Fatal("expected Include line to be added")
	}

	// The main config must now carry the Include line.
	got, err := os.ReadFile(mainCfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "Include ") {
		t.Fatalf("main config missing Include line: %q", got)
	}

	// The hard link must still hold the ORIGINAL bytes. If ensureInclude
	// truncated mainCfg in place, the alias (same inode) would show the
	// Include-prefixed content instead.
	aliasBytes, err := os.ReadFile(alias)
	if err != nil {
		t.Fatal(err)
	}
	if string(aliasBytes) != original {
		t.Fatalf("main config was rewritten in place, not atomically: alias = %q, want original %q", aliasBytes, original)
	}

	// No staging file may be left behind after a successful publish.
	leftovers, _ := filepath.Glob(filepath.Join(dir, "config.tmp*"))
	if len(leftovers) != 0 {
		t.Fatalf("staging files left behind: %v", leftovers)
	}
}
