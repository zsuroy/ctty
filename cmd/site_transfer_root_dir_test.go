package cmd

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/zsuroy/ctty/internal/ftpclient"
	"github.com/zsuroy/ctty/internal/webdavclient"
)

// siteTransferRecorder captures the paths the CLI hands to a protocol client
// so path normalization can be tested without a live FTP/WebDAV/S3 server.
type siteTransferRecorder struct {
	remoteDir     bool
	uploadRemote  string
	downloadLocal string
}

type fakeFTPTransferClient struct{ rec *siteTransferRecorder }

func (f *fakeFTPTransferClient) IsRemoteDir(string) (bool, error) { return f.rec.remoteDir, nil }
func (f *fakeFTPTransferClient) UploadPath(_ context.Context, _, remote string, _ ftpclient.ProgressFunc) error {
	f.rec.uploadRemote = remote
	return nil
}
func (f *fakeFTPTransferClient) DownloadPath(_ context.Context, _, local string, _ ftpclient.ProgressFunc) error {
	f.rec.downloadLocal = local
	return nil
}
func (f *fakeFTPTransferClient) Close() error { return nil }

type fakeWebDAVTransferClient struct{ rec *siteTransferRecorder }

func (f *fakeWebDAVTransferClient) IsRemoteDir(string) (bool, error) { return f.rec.remoteDir, nil }
func (f *fakeWebDAVTransferClient) UploadPath(_ context.Context, _, remote string, _ webdavclient.ProgressFunc) error {
	f.rec.uploadRemote = remote
	return nil
}
func (f *fakeWebDAVTransferClient) DownloadPath(_ context.Context, _, local string, _ webdavclient.ProgressFunc) error {
	f.rec.downloadLocal = local
	return nil
}
func (f *fakeWebDAVTransferClient) Close() error { return nil }

type fakeS3TransferClient struct{ rec *siteTransferRecorder }

func (f *fakeS3TransferClient) IsRemoteDir(context.Context, string) (bool, error) {
	return f.rec.remoteDir, nil
}
func (f *fakeS3TransferClient) UploadPath(_ context.Context, _, remote string, _ func(done, total int64)) error {
	f.rec.uploadRemote = remote
	return nil
}
func (f *fakeS3TransferClient) DownloadPath(_ context.Context, _, local string, _ func(done, total int64)) error {
	f.rec.downloadLocal = local
	return nil
}
func (f *fakeS3TransferClient) Close() error { return nil }

type siteTransferProtocol struct {
	name string
	// install wires a fake client that records into rec and returns a cleanup.
	install func(rec *siteTransferRecorder) func()
	runGet  func(remote, local string)
	runPut  func(local, remote string)
}

func siteTransferProtocols() []siteTransferProtocol {
	return []siteTransferProtocol{
		{
			name: "ftp",
			install: func(rec *siteTransferRecorder) func() {
				orig := connectFTPTransferClient
				connectFTPTransferClient = func(string) (ftpTransferClient, error) {
					return &fakeFTPTransferClient{rec: rec}, nil
				}
				return func() { connectFTPTransferClient = orig }
			},
			runGet: func(remote, local string) { runFTPGet("site", remote, local) },
			runPut: func(local, remote string) { runFTPPut("site", local, remote) },
		},
		{
			name: "webdav",
			install: func(rec *siteTransferRecorder) func() {
				orig := connectWebDAVTransferClient
				connectWebDAVTransferClient = func(string) (webdavTransferClient, error) {
					return &fakeWebDAVTransferClient{rec: rec}, nil
				}
				return func() { connectWebDAVTransferClient = orig }
			},
			runGet: func(remote, local string) { runWebDAVGet("site", remote, local) },
			runPut: func(local, remote string) { runWebDAVPut("site", local, remote) },
		},
		{
			name: "s3",
			install: func(rec *siteTransferRecorder) func() {
				orig := connectS3TransferClient
				connectS3TransferClient = func(string) (s3TransferClient, error) {
					return &fakeS3TransferClient{rec: rec}, nil
				}
				return func() { connectS3TransferClient = orig }
			},
			runGet: func(remote, local string) { runS3Get("site", remote, local) },
			runPut: func(local, remote string) { runS3Put("site", local, remote) },
		},
	}
}

// TestSiteCLIRootDirTarget checks that a directory transferred to a filesystem
// root keeps the root path instead of having its separators trimmed away.
// Trimming "/" (or "C:\") produced an empty/relative destination: put uploaded
// into the site's home directory instead of "/", and get failed or wrote to
// the current directory instead of the root.
func TestSiteCLIRootDirTarget(t *testing.T) {
	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("x"), 0600); err != nil {
		t.Fatalf("seed local file: %v", err)
	}

	root := filepath.Join(filepath.VolumeName(localDir), string(os.PathSeparator))
	for _, proto := range siteTransferProtocols() {
		t.Run(proto.name, func(t *testing.T) {
			rec := &siteTransferRecorder{remoteDir: true}
			t.Cleanup(proto.install(rec))

			proto.runPut(localDir, "/")
			if rec.uploadRemote != "/" {
				t.Errorf("put directory to / used remote path %q, want %q", rec.uploadRemote, "/")
			}

			proto.runGet("/remote/dir", root)
			if rec.downloadLocal != root {
				t.Errorf("get directory to %q used local path %q, want %q", root, rec.downloadLocal, root)
			}
		})
	}
}

// TestSiteCLIDirectoryTrailingSeparators guards the normal non-root cases.
func TestSiteCLIDirectoryTrailingSeparators(t *testing.T) {
	localDir := t.TempDir()
	dst := filepath.Join(t.TempDir(), "backup") + string(os.PathSeparator)
	for _, proto := range siteTransferProtocols() {
		t.Run(proto.name, func(t *testing.T) {
			rec := &siteTransferRecorder{remoteDir: true}
			t.Cleanup(proto.install(rec))

			proto.runPut(localDir, "/opt/app/")
			if rec.uploadRemote != "/opt/app" {
				t.Errorf("put directory to /opt/app/ used remote path %q, want %q", rec.uploadRemote, "/opt/app")
			}

			proto.runGet("/remote/dir", dst)
			want := filepath.Clean(dst)
			if rec.downloadLocal != want {
				t.Errorf("get directory to %q used local path %q, want %q", dst, rec.downloadLocal, want)
			}
		})
	}
}
