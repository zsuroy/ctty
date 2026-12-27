package serialconfig

import (
	"bytes"
	"errors"
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"go.bug.st/serial"
)

func useFakeSerialRawMode(t *testing.T) {
	t.Helper()
	origRaw := setRawStdinFn
	origRestore := restoreStdinFn
	setRawStdinFn = func() (*termState, error) { return nil, nil }
	restoreStdinFn = func(_ *termState) {}
	t.Cleanup(func() {
		setRawStdinFn = origRaw
		restoreStdinFn = origRestore
	})
}

// interruptibleStdin models a terminal stdin whose blocking Read is woken by
// SetReadDeadline (as os.Stdin is on Unix). It reports whether the exec command
// cancelled the blocked reader and later cleared the deadline before returning
// the terminal to the caller (e.g. the resumed TUI).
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

// closingPort models a serial port that can be closed externally (device
// unplugged / remote end disconnected) while a Read is in flight.
type closingPort struct {
	once     sync.Once
	readDone chan struct{}
}

func newClosingPort() *closingPort {
	return &closingPort{readDone: make(chan struct{})}
}

func (p *closingPort) Close() error {
	p.once.Do(func() { close(p.readDone) })
	return nil
}
func (p *closingPort) Read(_ []byte) (int, error) {
	<-p.readDone
	return 0, errors.New("Port has been closed")
}
func (p *closingPort) Write(b []byte) (int, error)          { return len(b), nil }
func (p *closingPort) SetMode(_ *serial.Mode) error         { return nil }
func (p *closingPort) SetReadTimeout(_ time.Duration) error { return nil }
func (p *closingPort) Drain() error                         { return nil }
func (p *closingPort) ResetInputBuffer() error              { return nil }
func (p *closingPort) ResetOutputBuffer() error             { return nil }
func (p *closingPort) SetDTR(_ bool) error                  { return nil }
func (p *closingPort) SetRTS(_ bool) error                  { return nil }
func (p *closingPort) GetModemStatusBits() (*serial.ModemStatusBits, error) {
	return &serial.ModemStatusBits{}, nil
}
func (p *closingPort) Break(_ time.Duration) error { return nil }

func newSerialTestCommand(in io.Reader, out, errOut io.Writer) *serialExecCommand {
	dev := SerialDevice{Name: "test", Device: "/tmp/fake0", BaudRate: 115200, DataBits: 8, Parity: "none", StopBits: 1}
	cmd := NewExecCommand(dev).WithQuiet(true)
	cmd.SetStdin(in)
	cmd.SetStdout(out)
	cmd.SetStderr(errOut)
	return cmd
}

func TestSerialRunReleasesStdinOnPortClose(t *testing.T) {
	useFakeSerialRawMode(t)
	origOpen := serialOpen
	port := newClosingPort()
	serialOpen = func(_ string, _ *serial.Mode) (serial.Port, error) { return port, nil }
	t.Cleanup(func() { serialOpen = origOpen })

	in := newInterruptibleStdin()
	done := make(chan error, 1)
	go func() { done <- newSerialTestCommand(in, io.Discard, io.Discard).Run() }()

	// Let both pumps start, then simulate the device disappearing.
	time.Sleep(20 * time.Millisecond)
	_ = port.Close()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run() did not return after port close")
	}

	select {
	case <-in.unblocked:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("stdin pump was left blocked after port close (leaked reader competing for terminal input)")
	}
	select {
	case <-in.cleared:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("stdin read deadline was not cleared before returning to the caller")
	}
}

func TestSerialRunReleasesStdinOnDisconnectKey(t *testing.T) {
	useFakeSerialRawMode(t)
	origOpen := serialOpen
	port := newClosingPort()
	serialOpen = func(_ string, _ *serial.Mode) (serial.Port, error) { return port, nil }
	t.Cleanup(func() { serialOpen = origOpen })

	in := newInterruptibleStdin([]byte{0x1d})
	var errOut bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- newSerialTestCommand(in, io.Discard, &errOut).Run() }()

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
