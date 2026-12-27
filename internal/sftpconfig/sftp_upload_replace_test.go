package sftpconfig

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// uploadHandlers is an in-memory SFTP server that can refuse to overwrite an
// existing target on Rename (like some SFTP implementations) and inject a
// transient failure on a staged upload's rename.
type uploadHandlers struct {
	mu              sync.Mutex
	files           map[string][]byte
	refuseOverwrite bool
	failTmpRenameAt int
	tmpRenameCalls  int
}

type uploadFileInfo struct {
	name string
	size int64
}

func (fi uploadFileInfo) Name() string       { return fi.name }
func (fi uploadFileInfo) Size() int64        { return fi.size }
func (fi uploadFileInfo) Mode() os.FileMode  { return 0644 }
func (fi uploadFileInfo) ModTime() time.Time { return time.Time{} }
func (fi uploadFileInfo) IsDir() bool        { return false }
func (fi uploadFileInfo) Sys() any           { return nil }

type uploadListerAt struct {
	info uploadFileInfo
}

func (l uploadListerAt) ListAt(dst []os.FileInfo, offset int64) (int, error) {
	if offset > 0 {
		return 0, io.EOF
	}
	dst[0] = l.info
	return 1, io.EOF
}

type uploadFileWriter struct {
	h    *uploadHandlers
	path string
}

func (w *uploadFileWriter) WriteAt(p []byte, off int64) (int, error) {
	w.h.mu.Lock()
	defer w.h.mu.Unlock()
	cur := w.h.files[w.path]
	end := int(off) + len(p)
	if end > len(cur) {
		grown := make([]byte, end)
		copy(grown, cur)
		cur = grown
	}
	copy(cur[off:], p)
	w.h.files[w.path] = cur
	return len(p), nil
}

func (h *uploadHandlers) Fileread(*sftp.Request) (io.ReaderAt, error) {
	return nil, os.ErrPermission
}

func (h *uploadHandlers) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.files == nil {
		h.files = make(map[string][]byte)
	}
	return &uploadFileWriter{h: h, path: r.Filepath}, nil
}

func (h *uploadHandlers) Filecmd(r *sftp.Request) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch r.Method {
	case "Rename":
		if strings.Contains(r.Filepath, ".ctty-") && strings.HasSuffix(r.Filepath, ".tmp") {
			h.tmpRenameCalls++
			if h.failTmpRenameAt > 0 && h.tmpRenameCalls == h.failTmpRenameAt {
				return os.ErrPermission
			}
		}
		if h.refuseOverwrite {
			if _, exists := h.files[r.Target]; exists {
				return os.ErrExist
			}
		}
		data, ok := h.files[r.Filepath]
		if !ok {
			return os.ErrNotExist
		}
		delete(h.files, r.Filepath)
		h.files[r.Target] = data
		return nil
	case "Remove":
		if _, ok := h.files[r.Filepath]; !ok {
			return os.ErrNotExist
		}
		delete(h.files, r.Filepath)
		return nil
	case "Setstat":
		// Chmod/Chtimes are best-effort in the uploader.
		return nil
	default:
		return os.ErrPermission
	}
}

func (h *uploadHandlers) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	data, ok := h.files[r.Filepath]
	if !ok {
		return nil, os.ErrNotExist
	}
	return uploadListerAt{info: uploadFileInfo{
		name: filepath.Base(r.Filepath),
		size: int64(len(data)),
	}}, nil
}

func (h *uploadHandlers) snapshot() map[string]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string]string, len(h.files))
	for k, v := range h.files {
		out[k] = string(v)
	}
	return out
}

func newUploadClient(t *testing.T, h *uploadHandlers) *SFTPClient {
	t.Helper()
	clientConn, serverConn := net.Pipe()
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

func writeUploadFixture(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "payload.bin")
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatalf("write local fixture: %v", err)
	}
	return p
}

// TestUploadReplaceKeepsExistingTargetOnTransientFailure verifies that when a
// server refuses to overwrite an existing target on rename and the retry rename
// fails, the previously uploaded remote file is NOT destroyed.
func TestUploadReplaceKeepsExistingTargetOnTransientFailure(t *testing.T) {
	h := &uploadHandlers{
		files:           map[string][]byte{"/target.txt": []byte("original important data")},
		refuseOverwrite: true,
		failTmpRenameAt: 2,
	}
	client := newUploadClient(t, h)
	local := writeUploadFixture(t, "replacement data")

	err := client.UploadWithProgress(local, "/target.txt", nil)
	if err == nil {
		t.Fatal("upload succeeded despite transient rename failure; want an error")
	}
	files := h.snapshot()
	if got := files["/target.txt"]; got != "original important data" {
		t.Fatalf("existing remote target = %q, want %q (files: %v)", got, "original important data", files)
	}
	for path := range files {
		if strings.Contains(path, ".ctty-bak-") {
			t.Fatalf("upload left a backup file behind: %s (files: %v)", path, files)
		}
	}
}

// TestUploadReplaceSucceedsWhenOverwriteRefused guards the normal path where
// the server refuses overwrites: the new content is installed and no backup
// staging file is left behind.
func TestUploadReplaceSucceedsWhenOverwriteRefused(t *testing.T) {
	h := &uploadHandlers{
		files:           map[string][]byte{"/target.txt": []byte("old data")},
		refuseOverwrite: true,
	}
	client := newUploadClient(t, h)
	local := writeUploadFixture(t, "new data")

	if err := client.UploadWithProgress(local, "/target.txt", nil); err != nil {
		t.Fatalf("upload failed: %v", err)
	}
	files := h.snapshot()
	if got := files["/target.txt"]; got != "new data" {
		t.Fatalf("remote target = %q, want %q (files: %v)", got, "new data", files)
	}
	for path := range files {
		if strings.Contains(path, ".ctty-bak-") || strings.HasSuffix(path, ".tmp") {
			t.Fatalf("upload left a staging file behind: %s (files: %v)", path, files)
		}
	}
}
