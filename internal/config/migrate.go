package config

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

// legacyConfigFileNames lists the per-protocol files that historically lived
// in ~/.config/ctty while the main config lived in %APPDATA%/ctty on Windows.
// Migrating them makes a single directory authoritative for backups.
var legacyConfigFileNames = []string{
	"config.json",
	"ctty_history.json",
	"credentials.json",
	"snippets.json",
	"serial.json",
	"serial-prefs.json",
	"serial-quick.json",
	"telnet.json",
	"telnet-prefs.json",
	"telnet-quick.json",
	"ftp.json",
	"s3.json",
	"webdav.json",
}

// MigrateLegacyConfigDir moves known config files from every directory a
// previous release could have used into the active config directory. It is a
// no-op for a candidate that resolves to the active directory, and for a
// destination file that already exists (never overwrite newer config). This
// collapses the old split — protocol stores under $XDG_CONFIG_HOME/ctty or
// ~/.config/ctty, snippets always under ~/.config/ctty, and on Windows the
// main config in %APPDATA%\ctty — into one directory. Migration failures are
// returned so callers can surface them without aborting startup.
func MigrateLegacyConfigDir() []error {
	homeDir, err := getHomeDir()
	if err != nil {
		return []error{fmt.Errorf("resolve home dir: %w", err)}
	}
	return migrateConfigDirs(
		runtime.GOOS,
		homeDir,
		os.Getenv("APPDATA"),
		os.Getenv("XDG_CONFIG_HOME"),
	)
}

// migrateConfigDirs drives the migration from explicit inputs so the Windows
// layout can be exercised on the Linux CI, where a runtime.GOOS-keyed test
// would skip every run.
func migrateConfigDirs(goos, homeDir, appData, xdgConfigDir string) []error {
	newDir := activeConfigDir(goos, homeDir, appData, xdgConfigDir)
	var errs []error
	for _, oldDir := range legacyConfigDirs(homeDir, xdgConfigDir) {
		errs = append(errs, migrateDirs(oldDir, newDir)...)
	}
	return errs
}

// migrateDirs performs the actual migration between two explicit directories.
// Split out from MigrateLegacyConfigDir so the move rules can be exercised on
// any platform: the %APPDATA% branch only occurs on Windows, and a test that
// relied on it would skip everywhere else.
func migrateDirs(oldDir, newDir string) []error {
	if filepath.Clean(newDir) == filepath.Clean(oldDir) {
		return nil
	}

	entries, err := os.ReadDir(oldDir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return []error{fmt.Errorf("read legacy config dir: %w", err)}
	}

	present := make(map[string]bool, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			present[e.Name()] = true
		}
	}

	var errs []error
	for _, name := range legacyConfigFileNames {
		if !present[name] {
			continue
		}
		src := filepath.Join(oldDir, name)
		dst := filepath.Join(newDir, name)
		if _, err := os.Stat(dst); err == nil {
			continue // destination wins, never clobber
		} else if !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("stat %s: %w", dst, err))
			continue
		}
		if err := os.MkdirAll(newDir, 0700); err != nil {
			errs = append(errs, fmt.Errorf("create config dir: %w", err))
			break
		}
		if err := moveOrCopyFile(os.Rename, src, dst); err != nil {
			errs = append(errs, fmt.Errorf("migrate %s: %w", name, err))
		}
	}
	return errs
}

// removeFile is injectable so tests can simulate a source-removal failure
// after the copy fallback has already landed (e.g. a locked file).
var removeFile = os.Remove

// moveOrCopyFile moves src to dst, falling back to copy + remove when rename
// fails. The rename step is injected so tests can force the cross-device
// failure path: renaming across filesystems is the only realistic way into the
// fallback, and it cannot be produced inside a single temp dir.
func moveOrCopyFile(rename func(oldpath, newpath string) error, src, dst string) error {
	if err := rename(src, dst); err == nil {
		return nil
	}
	// Cross-device rename fails; fall back to copy + remove.
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = removeFile(dst)
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	// Close the source BEFORE removing it. On Windows an open handle makes
	// os.Remove(src) fail with a sharing violation, leaving the legacy copy
	// behind and reporting a migration error on every startup whenever a
	// cross-device rename fell back to copy + remove.
	if err := in.Close(); err != nil {
		_ = removeFile(dst)
		return err
	}
	if err := removeFile(src); err != nil {
		// The copy did not complete as a move: drop the duplicate destination
		// so the source stays intact and migration can be retried cleanly.
		_ = removeFile(dst)
		return err
	}
	return nil
}
