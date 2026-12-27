package sftpconfig

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// truncationReaderAt reports size `declared` through Stat but only ever
// yields `payload`. It models a remote file that shrank mid-transfer (or a
// server that lied about the size): the client's Stat says N bytes, but the
// read stream reaches EOF after fewer than N.
type truncationReaderAt struct {
	payload  []byte
	declared int64
}

func (r *truncationReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(r.payload)) {
		return 0, io.EOF
	}
	n := copy(p, r.payload[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

type truncationFileInfo struct {
	name string
	size int64
}

func (fi truncationFileInfo) Name() string       { return fi.name }
func (fi truncationFileInfo) Size() int64        { return fi.size }
func (fi truncationFileInfo) Mode() os.FileMode  { return 0644 }
func (fi truncationFileInfo) ModTime() time.Time { return time.Time{} }
func (fi truncationFileInfo) IsDir() bool        { return false }
func (fi truncationFileInfo) Sys() any           { return nil }

type truncationListerAt struct {
	info truncationFileInfo
}

func (l truncationListerAt) ListAt(dst []os.FileInfo, offset int64) (int, error) {
	if offset > 0 {
		return 0, io.EOF
	}
	dst[0] = l.info
	return 1, io.EOF
}

type truncationHandlers struct {
	reader *truncationReaderAt
}

func (h *truncationHandlers) Fileread(*sftp.Request) (io.ReaderAt, error) {
	return h.reader, nil
}

func (h *truncationHandlers) Filewrite(*sftp.Request) (io.WriterAt, error) {
	return nil, os.ErrPermission
}

func (h *truncationHandlers) Filecmd(*sftp.Request) error {
	return os.ErrPermission
}

func (h *truncationHandlers) Filelist(*sftp.Request) (sftp.ListerAt, error) {
	return truncationListerAt{info: truncationFileInfo{
		name: "truncated.bin",
		size: h.reader.declared,
	}}, nil
}

// newTruncationClient builds an SFTPClient backed by an in-process server
// whose Stat advertises `declared` bytes but whose reader delivers only the
// payload. No network or SSH is involved.
func newTruncationClient(t *testing.T, payload []byte, declared int64) *SFTPClient {
	t.Helper()
	clientConn, serverConn := net.Pipe()

	h := &truncationHandlers{
		reader: &truncationReaderAt{payload: payload, declared: declared},
	}
	server := sftp.NewRequestServer(serverConn, sftp.Handlers{
		FileGet:  h,
		FilePut:  h,
		FileCmd:  h,
		FileList: h,
	})
	go func() { _ = server.Serve() }()

	sc, err := sftp.NewClientPipe(clientConn, clientConn)
	if err != nil {
		_ = server.Close()
		t.Fatalf("NewClientPipe: %v", err)
	}
	t.Cleanup(func() {
		_ = sc.Close()
		_ = server.Close()
		_ = clientConn.Close()
		_ = serverConn.Close()
	})
	return &SFTPClient{sftp: &sftpWrapper{client: sc}}
}

// TestDownloadRejectsTruncatedFile proves that a download whose read stream
// ends before the size reported by Stat is refused: the staged partial must
// never be committed to the destination, and the caller must see an error.
func TestDownloadRejectsTruncatedFile(t *testing.T) {
	client := newTruncationClient(t, []byte("short"), 100)

	dir := t.TempDir()
	out := filepath.Join(dir, "truncated.bin")
	err := client.DownloadWithProgressCtx(context.Background(), "/truncated.bin", out, nil)
	if err == nil {
		t.Fatal("truncated download succeeded; want a size-mismatch error")
	}
	if !strings.Contains(err.Error(), "incomplete") && !strings.Contains(err.Error(), "size mismatch") {
		t.Fatalf("error = %q; want a size-mismatch/incomplete error", err)
	}
	if _, statErr := os.Stat(out); !os.IsNotExist(statErr) {
		t.Fatalf("truncated download left a file at the destination: %v", statErr)
	}
	matches, globErr := filepath.Glob(out + ".ctty-*.tmp")
	if globErr != nil {
		t.Fatalf("glob temp files: %v", globErr)
	}
	if len(matches) != 0 {
		t.Fatalf("truncated download left temp files: %v", matches)
	}
}

// TestDownloadAcceptsCompleteFile guards the success path: when the stream
// delivers exactly the advertised size, the file is committed normally.
func TestDownloadAcceptsCompleteFile(t *testing.T) {
	payload := []byte("complete payload")
	client := newTruncationClient(t, payload, int64(len(payload)))

	dir := t.TempDir()
	out := filepath.Join(dir, "truncated.bin")
	if err := client.DownloadWithProgressCtx(context.Background(), "/truncated.bin", out, nil); err != nil {
		t.Fatalf("complete download failed: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("downloaded content = %q, want %q", got, payload)
	}
}
