// Package transferpath sanitizes untrusted remote file names before they are
// used to build local paths during recursive downloads.
package transferpath

import (
	"fmt"
	"path/filepath"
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

	dst := filepath.Join(localDir, name)
	// Belt and braces: verify the result is still inside localDir. This also
	// catches any platform-specific normalization not covered above.
	rel, err := filepath.Rel(localDir, dst)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("remote entry %q escapes local directory", name)
	}
	return dst, nil
}
