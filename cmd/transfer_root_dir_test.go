package cmd

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/zsuroy/ctty/internal/sftpconfig"
)

// recordingTransferClient captures the paths the CLI hands to the SFTP client
// so path normalization can be tested without a live SSH server.
type recordingTransferClient struct {
	dir           os.FileInfo
	uploadRemote  string
	downloadLocal string
}

func (f *recordingTransferClient) Stat(string) (os.FileInfo, error) { return f.dir, nil }
func (f *recordingTransferClient) UploadPath(_ context.Context, _, remote string, _ sftpconfig.ProgressFunc) error {
	f.uploadRemote = remote
	return nil
}
func (f *recordingTransferClient) DownloadPath(_ context.Context, _, local string, _ sftpconfig.ProgressFunc) error {
	f.downloadLocal = local
	return nil
}
func (f *recordingTransferClient) Close() error { return nil }

// TestTransferRootDirTarget checks that a directory transferred to a filesystem
// root keeps the root path instead of having its separators trimmed away.
// Trimming "/" (or "C:\") produced an empty/relative destination: put uploaded
// into the SFTP home directory instead of "/", and get failed or wrote to the
// current directory instead of the root.
func TestTransferRootDirTarget(t *testing.T) {
	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("x"), 0600); err != nil {
		t.Fatalf("seed local file: %v", err)
	}
	info, err := os.Stat(localDir)
	if err != nil {
		t.Fatalf("stat local dir: %v", err)
	}

	orig := connectTransferClient
	fake := &recordingTransferClient{dir: info}
	connectTransferClient = func(string) (transferClient, error) { return fake, nil }
	t.Cleanup(func() { connectTransferClient = orig })

	runPut("web1", localDir, "/")
	if fake.uploadRemote != "/" {
		t.Errorf("put directory to / used remote path %q, want %q", fake.uploadRemote, "/")
	}

	root := filepath.Join(filepath.VolumeName(localDir), string(os.PathSeparator))
	runGet("web1", "/remote/dir", root)
	if fake.downloadLocal != root {
		t.Errorf("get directory to %q used local path %q, want %q", root, fake.downloadLocal, root)
	}
}

// TestTransferDirectoryTrailingSeparators guards the normal non-root cases.
func TestTransferDirectoryTrailingSeparators(t *testing.T) {
	localDir := t.TempDir()
	info, err := os.Stat(localDir)
	if err != nil {
		t.Fatalf("stat local dir: %v", err)
	}

	orig := connectTransferClient
	fake := &recordingTransferClient{dir: info}
	connectTransferClient = func(string) (transferClient, error) { return fake, nil }
	t.Cleanup(func() { connectTransferClient = orig })

	runPut("web1", localDir, "/opt/app/")
	if fake.uploadRemote != "/opt/app" {
		t.Errorf("put directory to /opt/app/ used remote path %q, want %q", fake.uploadRemote, "/opt/app")
	}

	dst := filepath.Join(t.TempDir(), "backup") + string(os.PathSeparator)
	runGet("web1", "/remote/dir", dst)
	want := filepath.Clean(dst)
	if fake.downloadLocal != want {
		t.Errorf("get directory to %q used local path %q, want %q", dst, fake.downloadLocal, want)
	}
}
