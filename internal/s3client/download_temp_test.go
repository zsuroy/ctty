package s3client

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/zsuroy/ctty/internal/s3config"
)

// TestDownloadDoesNotClobberSiblingTempFile proves that a download stages
// into a unique temporary file rather than the fixed "<dest>.ctty.tmp" name.
// A fixed name is dangerous twice over: a stale/foreign file already at that
// path is truncated and renamed away, and two parallel downloads to the same
// destination share one staging file and corrupt each other.
func TestDownloadDoesNotClobberSiblingTempFile(t *testing.T) {
	ts := mockS3Server(t)
	defer ts.Close()

	c, err := Connect(s3configForTest(ts.URL), "secret")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	dir := t.TempDir()
	local := filepath.Join(dir, "README.md")
	sibling := local + ".ctty.tmp"
	sentinel := []byte("do not clobber: a user file may legitimately live here")
	if err := os.WriteFile(sibling, sentinel, 0600); err != nil {
		t.Fatalf("plant sibling: %v", err)
	}

	if err := c.DownloadWithProgressCtx(context.Background(), "test-bucket-1", "README.md", local, nil); err != nil {
		t.Fatalf("download: %v", err)
	}

	// The downloaded file must be correct.
	got, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("read downloaded: %v", err)
	}
	if string(got) != "Hello, S3 CTTY" {
		t.Fatalf("downloaded content = %q, want %q", got, "Hello, S3 CTTY")
	}

	// The sibling file must be byte-for-byte unchanged. With a fixed staging
	// name the download truncated it, wrote the object into it and renamed it
	// onto localPath — leaving no sibling at all.
	gotSibling, err := os.ReadFile(sibling)
	if err != nil {
		t.Fatalf("fixed-name download clobbered the sibling %q: %v", sibling, err)
	}
	if !bytes.Equal(gotSibling, sentinel) {
		t.Fatalf("sibling content changed: got %q, want %q", gotSibling, sentinel)
	}
}

// s3configForTest builds a path-style site pointing at a test server.
func s3configForTest(endpoint string) s3config.S3Site {
	return s3config.S3Site{
		Name:      "temp-test",
		Endpoint:  endpoint,
		AccessKey: "test-access-key",
		UseSSL:    false,
		PathStyle: true,
	}
}
