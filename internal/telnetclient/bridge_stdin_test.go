package telnetclient

import (
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/zsuroy/ctty/internal/rawterm"
)

func useFakeRawMode(t *testing.T) {
	t.Helper()
	orig := makeRawFn
	makeRawFn = func() (*rawterm.State, error) { return nil, nil }
	t.Cleanup(func() { makeRawFn = orig })
}

// interruptibleStdin models a terminal stdin whose blocking Read is woken by
// SetReadDeadline (as os.Stdin is on Unix). It reports whether the bridge ever
// cancelled the blocked reader and later cleared the deadline before handing
// stdin back to the caller.
type interruptibleStdin struct {
	mu        sync.Mutex
	script    [][]byte
	unblock   chan struct{}
	unblocked chan struct{}
	cleared   chan struct{}
	once      sync.Once
}

func newInterruptibleStdin(script ...[]byte) *interruptibleStdin {
	return &interruptibleStdin{
		script:    script,
		unblock:   make(chan struct{}),
		unblocked: make(chan struct{}),
		cleared:   make(chan struct{}, 1),
	}
}

func (s *interruptibleStdin) Read(p []byte) (int, error) {
	s.mu.Lock()
	if len(s.script) > 0 {
		chunk := s.script[0]
		s.script = s.script[1:]
		s.mu.Unlock()
		return copy(p, chunk), nil
	}
	s.mu.Unlock()
	<-s.unblock
	return 0, os.ErrDeadlineExceeded
}

func (s *interruptibleStdin) SetReadDeadline(t time.Time) error {
	if t.IsZero() {
		select {
		case s.cleared <- struct{}{}:
		default:
		}
		return nil
	}
	s.once.Do(func() {
		close(s.unblock)
		close(s.unblocked)
	})
	return nil
}

func TestBridgeRunReleasesStdinOnRemoteClose(t *testing.T) {
	useFakeRawMode(t)
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	in := newInterruptibleStdin()

	done := make(chan error, 1)
	go func() { done <- NewBridge(client).Run(in, io.Discard, io.Discard) }()

	// Let both pumps start, then simulate the remote end closing the session.
	time.Sleep(20 * time.Millisecond)
	_ = server.Close()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run() did not return after remote close")
	}

	select {
	case <-in.unblocked:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("stdin pump was left blocked after remote close (leaked reader competing for terminal input)")
	}
	select {
	case <-in.cleared:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("stdin read deadline was not cleared before returning to the caller")
	}
}

func TestBridgeRunDisconnectKeyStopsBothPumps(t *testing.T) {
	useFakeRawMode(t)
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	in := newInterruptibleStdin([]byte{0x1d})

	done := make(chan error, 1)
	go func() { done <- NewBridge(client).Run(in, io.Discard, io.Discard) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run() did not return after Ctrl-]")
	}

	select {
	case <-in.unblocked:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("stdin deadline was not set on disconnect")
	}
	select {
	case <-in.cleared:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("stdin read deadline was not cleared before returning to the caller")
	}
}
