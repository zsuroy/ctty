package sftpconfig

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// TestDownloadCancelWakesBlockedRead reproduces the cancel deadlock: a server
// that accepts a request but never answers used to leave a ctx-based cancel
// waiting forever, because the copy loop only checked ctx.Done() between reads.
func TestDownloadCancelWakesBlockedRead(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	t.Cleanup(func() { _ = serverConn.Close() })

	// Start the peer before NewClientPipe: its INIT write needs a reader.
	// Complete the minimal INIT/VERSION handshake, then consume every request
	// but deliberately never reply, so Open stays blocked until cancellation
	// closes the subsystem.
	go func() {
		buf := make([]byte, 8192)
		if _, err := io.ReadFull(serverConn, buf[:9]); err != nil { // FXP_INIT
			return
		}
		version := []byte{0, 0, 0, 5, 2, 0, 0, 0, 3} // FXP_VERSION, v3
		if _, err := serverConn.Write(version); err != nil {
			return
		}
		for {
			if _, err := serverConn.Read(buf); err != nil {
				return
			}
		}
	}()

	sc, err := sftp.NewClientPipe(clientConn, clientConn)
	if err != nil {
		t.Fatalf("NewClientPipe: %v", err)
	}
	c := &SFTPClient{sftp: &sftpWrapper{client: sc}}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	out := filepath.Join(t.TempDir(), "partial.bin")
	go func() {
		done <- c.DownloadWithProgressCtx(ctx, "/stalled", out, nil)
	}()

	time.Sleep(100 * time.Millisecond) // let the request reach the server
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("download error = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancel did not wake the blocked SFTP read")
	}

	c.mu.Lock()
	stale := c.sftp
	c.mu.Unlock()
	if stale != nil {
		t.Fatal("cancelled subsystem should be dropped so the next operation opens a fresh one")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("cancelled download must not leave a partial file at the destination: %v", err)
	}
	matches, err := filepath.Glob(out + ".ctty-*.tmp")
	if err != nil {
		t.Fatalf("glob temp files: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("cancelled download left temp files: %v", matches)
	}
}
