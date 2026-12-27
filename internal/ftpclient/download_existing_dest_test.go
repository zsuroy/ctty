package ftpclient

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// prepareExistingDest plants a good copy at the download destination so the
// tests can tell "download failed" from "the old file was destroyed".
func prepareExistingDest(t *testing.T, dir string, content []byte) string {
	t.Helper()
	dest := filepath.Join(dir, "report.bin")
	if err := os.WriteFile(dest, content, 0600); err != nil {
		t.Fatalf("plant existing destination: %v", err)
	}
	return dest
}

func assertDestContents(t *testing.T, dest string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read destination: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("destination = %q, want %q", got, want)
	}
}

func assertNoStagedFiles(t *testing.T, dir string) {
	t.Helper()
	leftovers, err := filepath.Glob(filepath.Join(dir, ".*.ctty-*"))
	if err != nil {
		t.Fatalf("glob staged files: %v", err)
	}
	if len(leftovers) != 0 {
		t.Fatalf("staged files left behind: %v", leftovers)
	}
}

// A failed FTP transfer used to truncate the destination with os.Create and
// then delete it in the failure cleanup, destroying a perfectly good copy
// already at that path (a retry, or a second download of the same file).
func TestCopyDownloadFailClosedKeepsExistingFileOnFailure(t *testing.T) {
	original := []byte("the good copy from before")

	t.Run("mid transfer read error", func(t *testing.T) {
		dir := t.TempDir()
		dest := prepareExistingDest(t, dir, original)
		closer := &errOnClose{Reader: &failAfterN{
			data: []byte("partial"), n: 4, err: errors.New("connection reset"),
		}}
		err := copyDownloadFailClosed(context.Background(), closer, closer, dest, 10, true, nil)
		if err == nil || !strings.Contains(err.Error(), "connection reset") {
			t.Fatalf("want mid-transfer error, got %v", err)
		}
		assertDestContents(t, dest, original)
		assertNoStagedFiles(t, dir)
	})

	t.Run("size mismatch", func(t *testing.T) {
		dir := t.TempDir()
		dest := prepareExistingDest(t, dir, original)
		closer := &errOnClose{Reader: bytes.NewReader([]byte("short"))}
		err := copyDownloadFailClosed(context.Background(), closer, closer, dest, 100, true, nil)
		if err == nil || !strings.Contains(err.Error(), "size mismatch") {
			t.Fatalf("want size mismatch, got %v", err)
		}
		assertDestContents(t, dest, original)
		assertNoStagedFiles(t, dir)
	})

	t.Run("data connection close error", func(t *testing.T) {
		dir := t.TempDir()
		dest := prepareExistingDest(t, dir, original)
		closer := &errOnClose{
			Reader:   bytes.NewReader([]byte("new data")),
			closeErr: errors.New("426 transfer aborted"),
		}
		err := copyDownloadFailClosed(context.Background(), closer, closer, dest, 8, true, nil)
		if err == nil || !strings.Contains(err.Error(), "ftp data close") {
			t.Fatalf("want close error, got %v", err)
		}
		assertDestContents(t, dest, original)
		assertNoStagedFiles(t, dir)
	})
}

// A successful download still replaces the old copy, and keeps its mode.
func TestCopyDownloadFailClosedReplacesExistingFileOnSuccess(t *testing.T) {
	dir := t.TempDir()
	dest := prepareExistingDest(t, dir, []byte("the good copy from before"))
	fresh := []byte("fresh download payload")
	closer := &errOnClose{Reader: bytes.NewReader(fresh)}

	if err := copyDownloadFailClosed(context.Background(), closer, closer, dest, int64(len(fresh)), true, nil); err != nil {
		t.Fatalf("download failed: %v", err)
	}
	assertDestContents(t, dest, fresh)
	assertNoStagedFiles(t, dir)
	if runtime.GOOS != "windows" {
		st, err := os.Stat(dest)
		if err != nil {
			t.Fatalf("stat destination: %v", err)
		}
		if got := st.Mode().Perm(); got != 0600 {
			t.Fatalf("destination mode = %v, want 0600", got)
		}
	}
}
