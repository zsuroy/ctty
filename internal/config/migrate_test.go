package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestMigrateConfigDirsWindowsLayout drives the full Windows migration with
// explicit inputs instead of environment variables. The old version of this
// test skipped on every non-Windows host, so the %APPDATA% branch — the only
// one where legacy and active directories differ, and therefore the only one
// that migrates anything — never ran on the Linux CI.
func TestMigrateConfigDirsWindowsLayout(t *testing.T) {
	home := t.TempDir()
	appData := t.TempDir()

	legacyDir := filepath.Join(home, ".config", "ctty")
	if err := os.MkdirAll(legacyDir, 0700); err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"sites":[]}`)
	if err := os.WriteFile(filepath.Join(legacyDir, "ftp.json"), payload, 0600); err != nil {
		t.Fatal(err)
	}

	// A newer file in the destination must never be overwritten.
	activeDir := filepath.Join(appData, "ctty")
	if err := os.MkdirAll(activeDir, 0700); err != nil {
		t.Fatal(err)
	}
	newer := []byte(`{"sites":[{"name":"newer"}]}`)
	if err := os.WriteFile(filepath.Join(activeDir, "ftp.json"), newer, 0600); err != nil {
		t.Fatal(err)
	}
	// A file only in legacy should be moved.
	if err := os.WriteFile(filepath.Join(legacyDir, "webdav.json"), payload, 0600); err != nil {
		t.Fatal(err)
	}

	if errs := migrateConfigDirs("windows", home, appData, ""); len(errs) != 0 {
		t.Fatalf("unexpected migration errors: %v", errs)
	}

	got, err := os.ReadFile(filepath.Join(activeDir, "ftp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(newer) {
		t.Fatalf("destination file was overwritten: %s", got)
	}
	got, err = os.ReadFile(filepath.Join(activeDir, "webdav.json"))
	if err != nil {
		t.Fatalf("legacy file was not migrated: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("migrated content mismatch: %s", got)
	}
	if _, err := os.Stat(filepath.Join(legacyDir, "webdav.json")); !os.IsNotExist(err) {
		t.Fatal("source file should be removed after migration")
	}
}

// TestMigrateConfigDirsWindowsWithXDG covers the case that regressed: a
// Windows user who had XDG_CONFIG_HOME set. Older releases wrote the protocol
// stores under $XDG_CONFIG_HOME/ctty while keeping config.json, history and
// credentials in %APPDATA%\ctty, so the migration must read from the XDG
// directory and write to %APPDATA%.
func TestMigrateConfigDirsWindowsWithXDG(t *testing.T) {
	home := t.TempDir()
	appData := t.TempDir()
	xdg := t.TempDir()

	legacyDir := filepath.Join(xdg, "ctty")
	if err := os.MkdirAll(legacyDir, 0700); err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"sites":[{"name":"xdg-site"}]}`)
	if err := os.WriteFile(filepath.Join(legacyDir, "ftp.json"), payload, 0600); err != nil {
		t.Fatal(err)
	}

	if errs := migrateConfigDirs("windows", home, appData, xdg); len(errs) != 0 {
		t.Fatalf("unexpected migration errors: %v", errs)
	}

	got, err := os.ReadFile(filepath.Join(appData, "ctty", "ftp.json"))
	if err != nil {
		t.Fatalf("file under XDG_CONFIG_HOME was not migrated: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("migrated content mismatch: %s", got)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "ctty", "ftp.json")); !os.IsNotExist(err) {
		t.Fatal("migration should read the XDG directory, not ~/.config/ctty")
	}
}

// TestActiveConfigDir covers the per-platform resolution rules. It calls the
// pure helper rather than GetcttyConfigDir so the Windows branch runs on the
// Linux CI, where a runtime.GOOS-keyed rule would never execute. The bug this
// guards is XDG_CONFIG_HOME being honoured on Windows: it moved config.json,
// history and credentials out of %APPDATA%\ctty, where earlier releases had
// written them.
func TestActiveConfigDir(t *testing.T) {
	home := filepath.Join("home", "user")
	appData := filepath.Join("AppData", "Roaming")
	xdg := filepath.Join("xdg", "config")

	tests := []struct {
		name    string
		goos    string
		home    string
		appData string
		xdg     string
		want    string
	}{
		{
			name: "windows prefers APPDATA", goos: "windows",
			home: home, appData: appData,
			want: filepath.Join(appData, "ctty"),
		},
		{
			name: "windows ignores XDG_CONFIG_HOME", goos: "windows",
			home: home, appData: appData, xdg: xdg,
			want: filepath.Join(appData, "ctty"),
		},
		{
			name: "windows falls back to home when APPDATA is empty", goos: "windows",
			home: home, xdg: xdg,
			want: filepath.Join(home, ".config", "ctty"),
		},
		{
			name: "unix honours XDG_CONFIG_HOME", goos: "linux",
			home: home, xdg: xdg,
			want: filepath.Join(xdg, "ctty"),
		},
		{
			name: "unix defaults to ~/.config", goos: "darwin",
			home: home,
			want: filepath.Join(home, ".config", "ctty"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := activeConfigDir(tc.goos, tc.home, tc.appData, tc.xdg); got != tc.want {
				t.Fatalf("activeConfigDir() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestLegacyConfigDirsFollowsOldStoreRules locks in that the candidate list
// reproduces how the old code resolved paths. It disagreed with itself: the
// per-protocol stores honoured XDG_CONFIG_HOME on every platform, while
// snippets.json was hardcoded to ~/.config/ctty. Both directories must be
// candidates, XDG first, or a Unix user with XDG set loses their snippets.
func TestLegacyConfigDirsFollowsOldStoreRules(t *testing.T) {
	home := filepath.Join("home", "user")
	xdg := filepath.Join("xdg", "config")
	homeDir := filepath.Join(home, ".config", "ctty")

	got := legacyConfigDirs(home, xdg)
	want := []string{filepath.Join(xdg, "ctty"), homeDir}
	if len(got) != len(want) {
		t.Fatalf("legacyConfigDirs() with XDG = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("legacyConfigDirs() with XDG[%d] = %q, want %q", i, got[i], want[i])
		}
	}

	got = legacyConfigDirs(home, "")
	if len(got) != 1 || got[0] != homeDir {
		t.Fatalf("legacyConfigDirs() without XDG = %v, want [%s]", got, homeDir)
	}

	// XDG pointing back at ~/.config must not produce a duplicate candidate;
	// the second entry would migrate the same files twice.
	if got = legacyConfigDirs(home, filepath.Join(home, ".config")); len(got) != 1 {
		t.Fatalf("legacyConfigDirs() with XDG=~/.config = %v, want a single entry", got)
	}
}

// TestMigrateLegacyConfigDirUnixXDGFindsSnippets is the regression test for the
// split the old code left behind on Unix: protocol stores honoured
// XDG_CONFIG_HOME while snippets.json was hardcoded to ~/.config/ctty. Migrating
// only the XDG directory would strand every saved snippet. The env wiring is
// exercised here; the directory rules themselves are covered by the pure-function
// tests.
func TestMigrateLegacyConfigDirUnixXDGFindsSnippets(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	// Windows resolves the config dir from %APPDATA%, not XDG_CONFIG_HOME; point
	// both at the same root so the active directory is predictable everywhere.
	t.Setenv("APPDATA", xdg)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	active := filepath.Join(xdg, "ctty")
	stranded := filepath.Join(home, ".config", "ctty")
	if err := os.MkdirAll(stranded, 0700); err != nil {
		t.Fatal(err)
	}
	payload := []byte(`[{"name":"uptime","command":"uptime"}]`)
	if err := os.WriteFile(filepath.Join(stranded, "snippets.json"), payload, 0600); err != nil {
		t.Fatal(err)
	}

	if errs := MigrateLegacyConfigDir(); len(errs) != 0 {
		t.Fatalf("unexpected migration errors: %v", errs)
	}

	got, err := os.ReadFile(filepath.Join(active, "snippets.json"))
	if err != nil {
		t.Fatalf("snippets stranded in ~/.config/ctty were not migrated: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("migrated snippets mismatch: %s", got)
	}
	if _, err := os.Stat(filepath.Join(stranded, "snippets.json")); !os.IsNotExist(err) {
		t.Fatal("legacy snippets should be removed after migration")
	}
}

// TestMigrateConfigDirsSkipsActiveCandidate pins that a legacy candidate equal
// to the active directory is a no-op rather than a self-move, and that the
// remaining candidates still migrate. On Unix with XDG set the active directory
// is the first candidate, so this path runs on every platform's CI.
func TestMigrateConfigDirsSkipsActiveCandidate(t *testing.T) {
	home := t.TempDir()
	xdg := t.TempDir()
	appData := t.TempDir()

	// On Unix the active dir is $XDG/ctty, which is also the first candidate;
	// migrating it must be a no-op rather than a self-move.
	active := filepath.Join(xdg, "ctty")
	if err := os.MkdirAll(active, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(active, "ftp.json"), []byte(`{"sites":[]}`), 0600); err != nil {
		t.Fatal(err)
	}

	stranded := filepath.Join(home, ".config", "ctty")
	if err := os.MkdirAll(stranded, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stranded, "s3.json"), []byte(`{"sites":[]}`), 0600); err != nil {
		t.Fatal(err)
	}

	if errs := migrateConfigDirs("linux", home, appData, xdg); len(errs) != 0 {
		t.Fatalf("unexpected migration errors: %v", errs)
	}

	// The file already in the active dir must survive untouched.
	if _, err := os.Stat(filepath.Join(active, "ftp.json")); err != nil {
		t.Fatalf("active file vanished: %v", err)
	}
	// The stranded file must be pulled in from the second candidate.
	if _, err := os.Stat(filepath.Join(active, "s3.json")); err != nil {
		t.Fatalf("second candidate was not migrated: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stranded, "s3.json")); !os.IsNotExist(err) {
		t.Fatal("source should be removed after migration")
	}
}

// TestMigrateDirsMovesKnownFiles exercises the move rules directly instead of
// going through the platform-dependent directory resolution. The %APPDATA%
// branch only occurs on Windows, so routing the assertions through
// MigrateLegacyConfigDir would skip them on every other platform.
func TestMigrateDirsMovesKnownFiles(t *testing.T) {
	oldDir := t.TempDir()
	newDir := filepath.Join(t.TempDir(), "active")

	payload := []byte(`{"sites":[]}`)
	if err := os.WriteFile(filepath.Join(oldDir, "ftp.json"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	// An unrelated file in the legacy directory must be left alone.
	unrelated := filepath.Join(oldDir, "notes.txt")
	if err := os.WriteFile(unrelated, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}

	if errs := migrateDirs(oldDir, newDir); len(errs) != 0 {
		t.Fatalf("unexpected migration errors: %v", errs)
	}

	got, err := os.ReadFile(filepath.Join(newDir, "ftp.json"))
	if err != nil {
		t.Fatalf("known file was not migrated: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("migrated content mismatch: %s", got)
	}
	if _, err := os.Stat(filepath.Join(oldDir, "ftp.json")); !os.IsNotExist(err) {
		t.Fatal("source file should be removed after migration")
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("unrelated file must not be touched: %v", err)
	}
	if _, err := os.Stat(filepath.Join(newDir, "notes.txt")); !os.IsNotExist(err) {
		t.Fatal("unrelated file must not be copied into the active dir")
	}
}

// TestMigrateDirsNeverOverwritesDestination pins the rule that newer config
// in the active directory wins, on every platform.
func TestMigrateDirsNeverOverwritesDestination(t *testing.T) {
	oldDir := t.TempDir()
	newDir := t.TempDir()

	if err := os.WriteFile(filepath.Join(oldDir, "ftp.json"), []byte(`{"old":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	newer := []byte(`{"old":false}`)
	if err := os.WriteFile(filepath.Join(newDir, "ftp.json"), newer, 0600); err != nil {
		t.Fatal(err)
	}

	if errs := migrateDirs(oldDir, newDir); len(errs) != 0 {
		t.Fatalf("unexpected migration errors: %v", errs)
	}

	got, err := os.ReadFile(filepath.Join(newDir, "ftp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(newer) {
		t.Fatalf("destination was overwritten: %s", got)
	}
	if _, err := os.Stat(filepath.Join(oldDir, "ftp.json")); err != nil {
		t.Fatal("source should be left in place when the destination wins")
	}
}

// TestMoveOrCopyFileCopyFallback forces the cross-device path. Renaming across
// filesystems cannot be produced inside a single temp dir, so the rename is
// stubbed to fail with the same error the syscall would return.
func TestMoveOrCopyFileCopyFallback(t *testing.T) {
	failingRename := func(string, string) error {
		return &os.LinkError{Op: "rename", Err: errors.New("invalid cross-device link")}
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "src.json")
	dst := filepath.Join(dir, "dst.json")
	payload := []byte(`{"moved":true}`)
	if err := os.WriteFile(src, payload, 0640); err != nil {
		t.Fatal(err)
	}

	if err := moveOrCopyFile(failingRename, src, dst); err != nil {
		t.Fatalf("moveOrCopyFile: %v", err)
	}

	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("destination missing after copy fallback: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("content mismatch: %s", got)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	// Windows only models the read-only bit: a writable file always reports
	// 0666 regardless of the mode passed to OpenFile, so exact POSIX bits
	// cannot be preserved there. Check that the file stays writable on
	// Windows, and assert the exact mode on Unix.
	if perm := info.Mode().Perm(); runtime.GOOS == "windows" {
		if perm&0200 == 0 {
			t.Fatalf("permissions not preserved: file became read-only (%o)", perm)
		}
	} else if perm != 0640 {
		t.Fatalf("permissions not preserved: got %o want 0640", perm)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatal("source should be removed after a successful copy")
	}
}

// TestMoveOrCopyFileCopyFallbackCleansUpDestinationOnSourceRemovalFailure
// verifies that when the source cannot be removed after the copy landed, the
// duplicate destination is rolled back so the original stays intact and a
// later migration can retry cleanly.
func TestMoveOrCopyFileCopyFallbackCleansUpDestinationOnSourceRemovalFailure(t *testing.T) {
	failingRename := func(string, string) error {
		return &os.LinkError{Op: "rename", Err: errors.New("invalid cross-device link")}
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "src.json")
	dst := filepath.Join(dir, "dst.json")
	payload := []byte(`{"moved":true}`)
	if err := os.WriteFile(src, payload, 0600); err != nil {
		t.Fatal(err)
	}

	origRemove := removeFile
	t.Cleanup(func() { removeFile = origRemove })
	removeFile = func(path string) error {
		if path == src {
			return errors.New("source is locked by another process")
		}
		return origRemove(path)
	}

	if err := moveOrCopyFile(failingRename, src, dst); err == nil {
		t.Fatal("expected source-removal failure to be reported")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("partial copy destination should be removed when source removal fails")
	}
	got, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("source must survive a failed move: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("source content changed: got %s want %s", got, payload)
	}
}

// TestMoveOrCopyFileCopyFallbackRefusesExistingDestination checks the O_EXCL
// guard: the fallback must not clobber a file that appeared after the caller's
// stat, and must leave the source intact so no data is lost either way.
func TestMoveOrCopyFileCopyFallbackRefusesExistingDestination(t *testing.T) {
	failingRename := func(string, string) error {
		return &os.LinkError{Op: "rename", Err: errors.New("invalid cross-device link")}
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "src.json")
	dst := filepath.Join(dir, "dst.json")
	if err := os.WriteFile(src, []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := moveOrCopyFile(failingRename, src, dst); err == nil {
		t.Fatal("expected the copy fallback to refuse an existing destination")
	}

	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "existing" {
		t.Fatalf("existing destination was clobbered: %s", got)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("source must survive a failed move: %v", err)
	}
}
