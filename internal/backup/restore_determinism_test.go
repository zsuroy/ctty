package backup

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// TestRestoreReportIsDeterministic guards against iterating the fileContents
// map directly in RestoreBackup: RestoredFiles and SkippedFiles (shown by
// "ctty restore" and emitted as JSON) came out in random order on every run,
// making the CLI output unstable and impossible to compare reliably.
func TestRestoreReportIsDeterministic(t *testing.T) {
	entries := map[string]string{
		"manifest.json":     `{"version":"1.0"}`,
		"config.json":       `{"ok":true}`,
		"ctty_history.json": `{}`,
		"ftp.json":          `[]`,
		"s3.json":           `[]`,
		"telnet.json":       `[]`,
		"webdav.json":       `[]`,
	}
	archive := buildArchiveWithEntries(t, entries)

	// Pre-create two destinations so they land in SkippedFiles while the
	// remaining four land in RestoredFiles (dry-run avoids touching config).
	restoreDir := t.TempDir()
	for _, name := range []string{"ftp.json", "s3.json"} {
		if err := os.WriteFile(filepath.Join(restoreDir, name), []byte("existing"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	wantRestored := []string{"config.json", "ctty_history.json", "telnet.json", "webdav.json"}
	wantSkipped := []string{"ftp.json", "s3.json"}
	for run := 0; run < 20; run++ {
		res, err := RestoreBackup(RestoreOptions{
			BackupFile: archive,
			TargetDir:  restoreDir,
			DryRun:     true,
		})
		if err != nil {
			t.Fatalf("run %d: RestoreBackup: %v", run, err)
		}
		if !reflect.DeepEqual(res.RestoredFiles, wantRestored) {
			t.Fatalf("run %d: RestoredFiles = %v, want %v", run, res.RestoredFiles, wantRestored)
		}
		if !reflect.DeepEqual(res.SkippedFiles, wantSkipped) {
			t.Fatalf("run %d: SkippedFiles = %v, want %v", run, res.SkippedFiles, wantSkipped)
		}
	}
}

// TestSafeBackupEntryNameRejectsWin32SpecialNames ensures a crafted archive
// cannot restore a flat entry onto a Windows device name, an NTFS alternate
// data stream, or a name Win32 silently trims. The same guard protects
// untrusted remote download names in internal/transferpath.
func TestSafeBackupEntryNameRejectsWin32SpecialNames(t *testing.T) {
	unsafe := []string{
		"CON",
		"con.txt",
		"NUL",
		"PRN.log",
		"AUX",
		"COM1",
		"lpt9.txt",
		"report.",
		"report ",
		"report.txt:stream",
		"a<b",
		"a|b",
		"a?b",
		"a*b",
	}
	for _, name := range unsafe {
		if safeBackupEntryName(name) {
			t.Errorf("safeBackupEntryName(%q) = true, want false", name)
		}
	}

	// Legitimate flat archive names must remain accepted on every platform.
	for _, name := range []string{"config.json", "vault.json", "ssh_config"} {
		if !safeBackupEntryName(name) {
			t.Errorf("safeBackupEntryName(%q) = false, want true", name)
		}
	}
}

// TestRestoreSkipsWin32SpecialEntries exercises the full restore path for a
// crafted archive on Windows; on Unix these names are legal and the entry is
// expected to restore normally. "report." is used instead of a device name
// like CON so unpatched code fails fast (Win32 trims the trailing dot) rather
// than blocking on the console device.
func TestRestoreSkipsWin32SpecialEntries(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Win32 special names are legal on Unix")
	}
	restoreDir := t.TempDir()
	archive := buildArchiveWithEntries(t, map[string]string{
		"config.json": `{"ok":true}`,
		"report.":     "payload",
	})
	res, err := RestoreBackup(RestoreOptions{
		BackupFile: archive,
		TargetDir:  restoreDir,
		Overwrite:  true,
	})
	if err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}

	warned := strings.Join(res.Warnings, " ")
	if !strings.Contains(warned, "report.") {
		t.Fatalf("expected a warning naming the skipped entry, got %q", warned)
	}
	if _, err := os.Stat(filepath.Join(restoreDir, "report")); err == nil {
		t.Fatal(fmt.Sprintf("unsafe entry report. was written into %s", restoreDir))
	}
	if _, err := os.Stat(filepath.Join(restoreDir, "config.json")); err != nil {
		t.Fatalf("safe entry was not restored: %v", err)
	}
}
