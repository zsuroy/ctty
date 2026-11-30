package config

import (
	"os"
	"path/filepath"
)

// AtomicWriteFile writes data to path through a uniquely named temporary file
// in the same directory followed by a rename, so readers never observe a
// truncated file even if the process dies mid-write, and concurrent writers
// cannot corrupt each other's staging file. os.Rename replaces an existing
// destination on both Unix and Windows.
func AtomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op once the rename below has succeeded

	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	// Flush before the rename: a rename that survives a crash must not point
	// at a file whose contents are still sitting in the page cache.
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
