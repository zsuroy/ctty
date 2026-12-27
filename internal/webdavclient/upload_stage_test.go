package webdavclient

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/zsuroy/ctty/internal/webdavconfig"
)

// uploadTestServer mimics a WebDAV server that writes PUT bodies straight onto
// the target path (as most NAS/WebDAV implementations do), so an aborted PUT
// truncates whatever file was already there. It also supports MOVE for staging.
type uploadTestServer struct {
	mu           sync.Mutex
	files        map[string][]byte
	failMove     bool
	putCount     int
	moveCount    int
	lastPutPath  string
	lastMoveDest string
}

func newUploadTestServer() (*uploadTestServer, *httptest.Server) {
	s := &uploadTestServer{files: make(map[string][]byte)}
	ts := httptest.NewServer(http.HandlerFunc(s.serveHTTP))
	return s, ts
}

func (s *uploadTestServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "OPTIONS":
		w.Header().Set("DAV", "1, 2")
		w.WriteHeader(http.StatusOK)
	case "PUT":
		// Read the body even on client abort, storing whatever arrived — this is
		// what makes a direct PUT destructive to a pre-existing target.
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.putCount++
		s.lastPutPath = r.URL.Path
		s.files[r.URL.Path] = body
		s.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	case "MOVE":
		dest := r.Header.Get("Destination")
		if dest == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if u, err := url.Parse(dest); err == nil {
			dest = u.Path
		}
		s.mu.Lock()
		s.moveCount++
		s.lastMoveDest = dest
		fail := s.failMove
		if !fail {
			if src, ok := s.files[r.URL.Path]; ok {
				s.files[dest] = src
				delete(s.files, r.URL.Path)
			}
		}
		s.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusCreated)
	case "DELETE":
		s.mu.Lock()
		delete(s.files, r.URL.Path)
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *uploadTestServer) content(p string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.files[p]...)
}

func (s *uploadTestServer) snapshot() map[string][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string][]byte, len(s.files))
	for k, v := range s.files {
		out[k] = append([]byte(nil), v...)
	}
	return out
}

func (s *uploadTestServer) counts() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.putCount, s.moveCount
}

func uploadStageClient(t *testing.T, ts *httptest.Server) *Client {
	t.Helper()
	c, err := Connect(webdavconfig.WebDAVSite{Name: "stage-test", URL: ts.URL}, "")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func writeUploadSource(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "upload.bin")
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatalf("write source: %v", err)
	}
	return p
}

// A canceled upload must not destroy an existing good remote file.
func TestWebDAVUploadCancelKeepsExistingRemoteFile(t *testing.T) {
	s, ts := newUploadTestServer()
	defer ts.Close()
	const target = "/dir/report.bin"
	original := []byte("the good remote copy")
	s.files[target] = original

	c := uploadStageClient(t, ts)
	ctx, cancel := context.WithCancel(context.Background())
	src := writeUploadSource(t, strings.Repeat("new-data-", 4096))

	err := c.UploadWithProgressCtx(ctx, src, target, func(done, total int64) {
		if done > 0 {
			cancel()
		}
	})
	if err == nil {
		t.Fatal("expected canceled upload to fail")
	}
	if got := s.content(target); string(got) != string(original) {
		t.Fatalf("existing remote file was clobbered: got %q, want %q", got, original)
	}
	if leftover := s.snapshot(); len(leftover) != 1 {
		t.Fatalf("staged upload files left behind: %v", leftover)
	}
}

// A successful upload replaces the target and cleans up the staging file.
func TestWebDAVUploadReplacesExistingRemoteFile(t *testing.T) {
	s, ts := newUploadTestServer()
	defer ts.Close()
	const target = "/dir/report.bin"
	s.files[target] = []byte("old remote copy")

	c := uploadStageClient(t, ts)
	src := writeUploadSource(t, "fresh upload payload")
	if err := c.UploadWithProgressCtx(context.Background(), src, target, nil); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if got := s.content(target); string(got) != "fresh upload payload" {
		t.Fatalf("target = %q, want fresh upload payload", got)
	}
	if leftover := s.snapshot(); len(leftover) != 1 {
		t.Fatalf("staged upload files left behind: %v", leftover)
	}
	puts, moves := s.counts()
	if puts != 1 || moves != 1 {
		t.Fatalf("expected staged upload (1 PUT + 1 MOVE), got %d PUT / %d MOVE", puts, moves)
	}
}

// If the final MOVE fails, the existing remote file stays intact and staging
// is cleaned up.
func TestWebDAVUploadMoveFailureKeepsExistingRemoteFile(t *testing.T) {
	s, ts := newUploadTestServer()
	defer ts.Close()
	const target = "/dir/report.bin"
	original := []byte("untouched original")
	s.files[target] = original
	s.failMove = true

	c := uploadStageClient(t, ts)
	src := writeUploadSource(t, "replacement bytes")
	err := c.UploadWithProgressCtx(context.Background(), src, target, nil)
	if err == nil || !strings.Contains(err.Error(), "MOVE") {
		t.Fatalf("expected MOVE failure, got: %v", err)
	}
	if got := s.content(target); string(got) != string(original) {
		t.Fatalf("existing remote file was clobbered: got %q, want %q", got, original)
	}
	if leftover := s.snapshot(); len(leftover) != 1 {
		t.Fatalf("staged upload files left behind: %v", leftover)
	}
}
