package webdavclient

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/zsuroy/ctty/internal/webdavconfig"
)

// TestDownloadDoesNotClobberSiblingTempFile proves that a download stages
// into a unique temporary file rather than the fixed "<dest>.ctty.tmp" name.
// A fixed name lets a stale/foreign file at that path be truncated and
// renamed away, and makes parallel downloads to one destination share a
// single staging file.
func TestDownloadDoesNotClobberSiblingTempFile(t *testing.T) {
	ts := mockWebDAVServer()
	defer ts.Close()

	c, err := Connect(webdavconfig.WebDAVSite{Name: "temp-test", URL: ts.URL}, "")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	dir := t.TempDir()
	local := filepath.Join(dir, "hello.txt")
	sibling := local + ".ctty.tmp"
	sentinel := []byte("do not clobber: a user file may legitimately live here")
	if err := os.WriteFile(sibling, sentinel, 0600); err != nil {
		t.Fatalf("plant sibling: %v", err)
	}

	if err := c.DownloadWithProgressCtx(context.Background(), "/test/hello.txt", local, nil); err != nil {
		t.Fatalf("download: %v", err)
	}

	got, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("read downloaded: %v", err)
	}
	if string(got) != "hello webdav" {
		t.Fatalf("downloaded content = %q, want %q", got, "hello webdav")
	}

	gotSibling, err := os.ReadFile(sibling)
	if err != nil {
		t.Fatalf("fixed-name download clobbered the sibling %q: %v", sibling, err)
	}
	if !bytes.Equal(gotSibling, sentinel) {
		t.Fatalf("sibling content changed: got %q, want %q", gotSibling, sentinel)
	}
}
