package ftpclient

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/zsuroy/ctty/internal/ftpconfig"
)

// fakeFTPServer is a minimal in-process FTP server sufficient to exercise
// STOR/SIZE/RNFR/RNTO/DELE. STOR writes the incoming body straight onto the
// named path even when the client aborts mid-stream — matching FTP servers
// that truncate an existing target as soon as the data connection opens.
type fakeFTPServer struct {
	ln              net.Listener
	mu              sync.Mutex
	files           map[string][]byte
	refuseOverwrite bool
	failPublish     bool
	backupMoved     bool
	renameFrom      string
	pendingData     net.Listener
	storPaths       []string
}

func newFakeFTPServer(t *testing.T) *fakeFTPServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &fakeFTPServer{ln: ln, files: make(map[string][]byte)}
	go s.serve()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

func (s *fakeFTPServer) addr() string { return s.ln.Addr().String() }

func (s *fakeFTPServer) client(t *testing.T) *Client {
	t.Helper()
	c, err := Connect(ftpconfig.FTPSite{Name: "stage-test", Host: "127.0.0.1", Port: s.ln.Addr().(*net.TCPAddr).Port}, "secret")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func (s *fakeFTPServer) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handleControl(conn)
	}
}

func (s *fakeFTPServer) handleControl(conn net.Conn) {
	defer conn.Close()
	_, _ = io.WriteString(conn, "220 test ftp\r\n")
	r := bufio.NewReader(conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		cmd, arg, _ := strings.Cut(line, " ")
		cmd = strings.ToUpper(cmd)
		switch cmd {
		case "USER":
			_, _ = io.WriteString(conn, "331 password required\r\n")
		case "PASS":
			_, _ = io.WriteString(conn, "230 logged in\r\n")
		case "FEAT":
			_, _ = io.WriteString(conn, "211-Features:\r\n UTF8\r\n211 End\r\n")
		case "OPTS", "TYPE", "NOOP", "PWD":
			_, _ = io.WriteString(conn, "200 ok\r\n")
		case "PASV":
			dl, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				_, _ = io.WriteString(conn, "425 cannot open data connection\r\n")
				continue
			}
			s.mu.Lock()
			if s.pendingData != nil {
				_ = s.pendingData.Close()
			}
			s.pendingData = dl
			s.mu.Unlock()
			port := dl.Addr().(*net.TCPAddr).Port
			_, _ = fmt.Fprintf(conn, "227 Entering Passive Mode (127,0,0,1,%d,%d)\r\n", port/256, port%256)
		case "STOR":
			s.mu.Lock()
			dl := s.pendingData
			s.pendingData = nil
			s.storPaths = append(s.storPaths, arg)
			s.mu.Unlock()
			if dl == nil {
				_, _ = io.WriteString(conn, "425 use PASV first\r\n")
				continue
			}
			_, _ = io.WriteString(conn, "150 opening data connection\r\n")
			dc, err := dl.Accept()
			if err == nil {
				body, _ := io.ReadAll(dc)
				_ = dc.Close()
				s.mu.Lock()
				s.files[arg] = body
				s.mu.Unlock()
			}
			_ = dl.Close()
			_, _ = io.WriteString(conn, "226 transfer complete\r\n")
		case "SIZE":
			s.mu.Lock()
			data, ok := s.files[arg]
			s.mu.Unlock()
			if !ok {
				_, _ = io.WriteString(conn, "550 not found\r\n")
			} else {
				_, _ = fmt.Fprintf(conn, "213 %d\r\n", len(data))
			}
		case "RNFR":
			s.mu.Lock()
			s.renameFrom = arg
			s.mu.Unlock()
			_, _ = io.WriteString(conn, "350 ready for RNTO\r\n")
		case "RNTO":
			s.mu.Lock()
			from := s.renameFrom
			s.renameFrom = ""
			src, ok := s.files[from]
			_, dstExists := s.files[arg]
			refuse := s.refuseOverwrite
			fail := s.failPublish && s.backupMoved && strings.Contains(from, ".ctty-") && !strings.Contains(from, ".ctty-bak-")
			if strings.Contains(arg, ".ctty-bak-") {
				s.backupMoved = true
			}
			if ok && !(refuse && dstExists) && !fail {
				s.files[arg] = src
				delete(s.files, from)
				s.mu.Unlock()
				_, _ = io.WriteString(conn, "250 rename ok\r\n")
			} else {
				s.mu.Unlock()
				_, _ = io.WriteString(conn, "550 rename failed\r\n")
			}
		case "DELE":
			s.mu.Lock()
			_, ok := s.files[arg]
			if ok {
				delete(s.files, arg)
			}
			s.mu.Unlock()
			if ok {
				_, _ = io.WriteString(conn, "250 deleted\r\n")
			} else {
				_, _ = io.WriteString(conn, "550 not found\r\n")
			}
		case "QUIT":
			_, _ = io.WriteString(conn, "221 bye\r\n")
			return
		default:
			_, _ = io.WriteString(conn, "502 command not implemented\r\n")
		}
	}
}

func (s *fakeFTPServer) content(p string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.files[p]...)
}

func (s *fakeFTPServer) snapshot() map[string][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string][]byte, len(s.files))
	for k, v := range s.files {
		out[k] = append([]byte(nil), v...)
	}
	return out
}

func (s *fakeFTPServer) storPathsSeen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.storPaths...)
}

func writeFTPUploadSource(t *testing.T, content string) string {
	t.Helper()
	p := t.TempDir() + "/upload.bin"
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatalf("write source: %v", err)
	}
	return p
}

// In a canceled upload the existing remote file must stay intact.
func TestFTPUploadCancelKeepsExistingRemoteFile(t *testing.T) {
	s := newFakeFTPServer(t)
	const target = "/dir/report.bin"
	original := []byte("the good remote copy")
	s.files[target] = original

	c := s.client(t)
	ctx, cancel := context.WithCancel(context.Background())
	src := writeFTPUploadSource(t, strings.Repeat("new-data-", 4096))

	err := c.UploadWithProgressCtx(ctx, src, target, func(done, total int64) {
		if done > 0 {
			cancel()
		}
	})
	if err == nil {
		t.Fatal("expected canceled upload to fail")
	}
	if got := s.content(target); string(got) != string(original) {
		t.Fatalf("existing remote file was clobbered: got %d bytes, want %q", len(got), original)
	}
	if leftover := s.snapshot(); len(leftover) != 1 {
		t.Fatalf("staged upload files left behind: %v", keysOf(leftover))
	}
}

// A successful upload replaces the target and cleans up staging.
func TestFTPUploadReplacesExistingRemoteFile(t *testing.T) {
	s := newFakeFTPServer(t)
	const target = "/dir/report.bin"
	s.files[target] = []byte("old remote copy")

	c := s.client(t)
	src := writeFTPUploadSource(t, "fresh upload payload")
	if err := c.UploadWithProgressCtx(context.Background(), src, target, nil); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if got := s.content(target); string(got) != "fresh upload payload" {
		t.Fatalf("target = %q, want fresh upload payload", got)
	}
	if leftover := s.snapshot(); len(leftover) != 1 {
		t.Fatalf("staged upload files left behind: %v", keysOf(leftover))
	}
	paths := s.storPathsSeen()
	if len(paths) != 1 || paths[0] == target {
		t.Fatalf("upload should stage before publishing, STOR paths = %v", paths)
	}
}

// Servers that refuse RNTO over an existing target still need to preserve the
// original file if the replacement rename fails.
func TestFTPUploadRefuseOverwriteKeepsExistingOnFailure(t *testing.T) {
	s := newFakeFTPServer(t)
	const target = "/dir/report.bin"
	original := []byte("untouched original")
	s.files[target] = original
	s.refuseOverwrite = true
	s.failPublish = true

	c := s.client(t)
	src := writeFTPUploadSource(t, "replacement bytes")
	err := c.UploadWithProgressCtx(context.Background(), src, target, nil)
	if err == nil {
		t.Fatal("expected upload failure")
	}
	if got := s.content(target); string(got) != string(original) {
		t.Fatalf("existing remote file was clobbered: got %q, want %q", got, original)
	}
	if leftover := s.snapshot(); len(leftover) != 1 {
		t.Fatalf("staged/backup files left behind: %v", keysOf(leftover))
	}
}

// When overwrite is refused but the replacement succeeds, the old target is
// removed and no staging or backup files remain.
func TestFTPUploadRefuseOverwriteSucceeds(t *testing.T) {
	s := newFakeFTPServer(t)
	const target = "/dir/report.bin"
	s.files[target] = []byte("old remote copy")
	s.refuseOverwrite = true

	c := s.client(t)
	src := writeFTPUploadSource(t, "replacement bytes")
	if err := c.UploadWithProgressCtx(context.Background(), src, target, nil); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if got := s.content(target); string(got) != "replacement bytes" {
		t.Fatalf("target = %q, want replacement bytes", got)
	}
	if leftover := s.snapshot(); len(leftover) != 1 {
		t.Fatalf("staged/backup files left behind: %v", keysOf(leftover))
	}
}

func keysOf(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
