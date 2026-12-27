// Package transferpath sanitizes untrusted remote file names before they are
// used to build local paths during recursive downloads.
package transferpath

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

// SafeJoin joins a remote entry name onto a local directory. Remote servers
// are untrusted: a name containing path separators or traversal segments
// (for example "../evil" or "..\evil") could otherwise escape the download
// directory and overwrite arbitrary local files. Returns an error for any
// name that is not a plain single path component.
func SafeJoin(localDir, name string) (string, error) {
	if name == "" || name == "." || name == ".." {
		return "", fmt.Errorf("unsafe remote entry name %q", name)
	}
	// Reject both separator styles on every platform: a Windows server can
	// send "\", a Unix server can send "/", and filepath.Join on Windows
	// treats both as separators.
	if strings.ContainsAny(name, `/\`) || filepath.IsAbs(name) || filepath.VolumeName(name) != "" {
		return "", fmt.Errorf("unsafe remote entry name %q", name)
	}

	// A remote entry may also be a name that Windows treats specially. The
	// download target is a local Windows file system regardless of what the
	// remote server runs, so reject these on Windows only (they are legal on
	// Unix and must not break downloads there).
	if runtime.GOOS == "windows" && UnsafeWindowsName(name) {
		return "", fmt.Errorf("unsafe remote entry name %q on Windows", name)
	}

	dst := filepath.Join(localDir, name)
	// Belt and braces: verify the result is still inside localDir. This also
	// catches any platform-specific normalization not covered above.
	rel, err := filepath.Rel(localDir, dst)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("remote entry %q escapes local directory", name)
	}
	return dst, nil
}

// UnsafeWindowsName reports whether name is unsafe to use as a plain local
// file name on Windows. NTFS/Win32 give some names and characters special
// meaning, so an untrusted entry using them would either not be written where
// the caller expects (device names, alternate data streams) or be silently
// rewritten on disk (trailing dots/spaces). All such names are legal file
// names on Unix, which is why callers only apply this check on Windows.
//
// It rejects:
//   - reserved device names CON, PRN, AUX, NUL, COM1-9 and LPT1-9, with or
//     without an extension (e.g. "con", "NUL.log", "com1.txt");
//   - trailing spaces or dots, which Win32 strips when creating the file;
//   - the characters Win32 forbids in a name, in particular ':' (an NTFS
//     alternate-data-stream separator, e.g. "report.txt:stream") as well as
//     control characters.
func UnsafeWindowsName(name string) bool {
	// Win32 strips trailing spaces and dots from file names. Left unchecked,
	// "report." and "report" collide, and "report " silently becomes "report".
	if name == "" || name[len(name)-1] == ' ' || name[len(name)-1] == '.' {
		return true
	}

	// Reserved device names, compared without the extension and
	// case-insensitively (Windows file names are case-insensitive).
	stem := name
	if dot := strings.IndexByte(stem, '.'); dot >= 0 {
		stem = stem[:dot]
	}
	switch strings.ToUpper(stem) {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(stem) == 4 {
		prefix, digit := strings.ToUpper(stem[:3]), stem[3]
		if (prefix == "COM" || prefix == "LPT") && digit >= '1' && digit <= '9' {
			return true
		}
	}

	// Characters Win32 cannot represent in a plain file name. '/' and '\'
	// are already rejected by SafeJoin on every platform; the rest matter
	// here, especially ':' which would create an alternate data stream.
	for _, r := range name {
		if r < 0x20 || strings.ContainsRune(`<>:"|?*`, r) {
			return true
		}
	}
	return false
}
