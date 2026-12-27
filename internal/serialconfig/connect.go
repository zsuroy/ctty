package serialconfig

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"go.bug.st/serial"
)

// serialExecCommand implements tea.ExecCommand so that Bubble Tea's
// tea.Exec() properly suspends the TUI (releases the terminal to
// normal mode) before we take over stdin/stdout for the serial bridge,
// and restores the TUI when we return.
type serialExecCommand struct {
	dev    SerialDevice
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	quiet  bool
}

// NewExecCommand creates an ExecCommand for the given serial device.
// Pass the result to tea.Exec() — Bubble Tea will call SetStdin/SetStdout
// with the real terminal handles, then call Run().
func NewExecCommand(dev SerialDevice) *serialExecCommand {
	return &serialExecCommand{dev: dev}
}

func (c *serialExecCommand) SetStdin(r io.Reader)  { c.stdin = r }
func (c *serialExecCommand) SetStdout(w io.Writer) { c.stdout = w }
func (c *serialExecCommand) SetStderr(w io.Writer) { c.stderr = w }

// WithQuiet suppresses the connection banner written to stderr on startup.
func (c *serialExecCommand) WithQuiet(quiet bool) *serialExecCommand {
	c.quiet = quiet
	return c
}

// Open opens a saved device with its stored parameters. Both the legacy
// passthrough bridge and the in-app monitor use this so port setup stays in
// one place (tests stub serialOpen through the same path).
func Open(dev SerialDevice) (serial.Port, error) {
	mode := &serial.Mode{
		BaudRate: dev.BaudRate,
		DataBits: dev.DataBits,
		Parity:   ParityFromString(dev.Parity),
		StopBits: StopBitsFromString(dev.StopBits),
	}
	return serialOpen(dev.Device, mode)
}

// Run opens the serial port and bridges terminal stdin/stdout to it
// until the user presses or Ctrl+].
func (c *serialExecCommand) Run() error {
	port, err := Open(c.dev)
	if err != nil {
		return fmt.Errorf("opening serial port %s: %w", c.dev.Device, err)
	}
	var closeOnce sync.Once
	closePort := func() {
		closeOnce.Do(func() { _ = port.Close() })
	}
	defer closePort()

	out := c.stdout
	if out == nil {
		out = os.Stdout
	}
	in := c.stdin
	if in == nil {
		in = os.Stdin
	}
	errOut := c.stderr
	if errOut == nil {
		errOut = os.Stderr
	}

	if !c.quiet {
		fmt.Fprintf(errOut, "Connected to %s (%s @ %d baud). Press Ctrl+] to disconnect.\n",
			c.dev.Name, c.dev.Device, c.dev.BaudRate)
	}

	oldState, err := setRawStdinFn()
	if err != nil {
		return fmt.Errorf("setting raw mode: %w", err)
	}
	defer restoreStdinFn(oldState)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	errCh := make(chan error, 2)
	stdinDone := make(chan struct{})
	var stopOnce sync.Once
	var stopped atomic.Bool
	// stop terminates both pumps: it closes the port and, where stdin
	// supports deadlines (a terminal fd on Unix), wakes its blocked Read
	// too. Previously only the stdin path closed the port, so a device
	// disconnect or signal left the stdin goroutine blocked forever —
	// competing with the resumed TUI for terminal input.
	stop := func() {
		stopOnce.Do(func() {
			stopped.Store(true)
			closePort()
			if ds, ok := in.(interface{ SetReadDeadline(time.Time) error }); ok {
				_ = ds.SetReadDeadline(time.Now())
			}
		})
	}
	clearStdinDeadline := func() {
		if ds, ok := in.(interface{ SetReadDeadline(time.Time) error }); ok {
			_ = ds.SetReadDeadline(time.Time{})
		}
	}

	go func() {
		defer func() {
			stop()
			close(stdinDone)
		}()
		buf := make([]byte, 4096)
		for {
			n, rerr := in.Read(buf)
			if stopped.Load() {
				errCh <- nil
				return
			}
			if n > 0 {
				if containsDisconnect(buf[:n]) {
					errCh <- nil
					return
				}
				written := 0
				for written < n {
					m, werr := port.Write(buf[written:n])
					if werr != nil {
						if isPortClosed(werr) {
							errCh <- nil
						} else {
							errCh <- fmt.Errorf("serial write: %w", werr)
						}
						return
					}
					if m == 0 {
						break
					}
					written += m
				}
			}
			if rerr != nil {
				if errors.Is(rerr, io.EOF) {
					errCh <- nil
				} else {
					errCh <- rerr
				}
				return
			}
		}
	}()

	go func() {
		defer stop()
		_, err := io.Copy(out, port)
		if err != nil && isPortClosed(err) {
			err = nil
		}
		errCh <- err
	}()

	var runErr error
	select {
	case err := <-errCh:
		runErr = err
	case <-sigCh:
	}
	stop()

	// Let the stdin pump notice its deadline and release the terminal before
	// clearing it and handing stdin back to the caller (e.g. the resumed TUI).
	// Windows console handles cannot be interrupted this way, so cap the wait.
	select {
	case <-stdinDone:
	case <-time.After(50 * time.Millisecond):
	}
	clearStdinDeadline()

	return runErr
}

func isPortClosed(err error) bool {
	var pe *serial.PortError
	if errors.As(err, &pe) {
		if pe.Code() == serial.PortClosed {
			return true
		}
		if strings.Contains(pe.Error(), "closed") {
			return true
		}
	}
	var peVal serial.PortError
	if errors.As(err, &peVal) {
		if peVal.Code() == serial.PortClosed {
			return true
		}
		if strings.Contains(peVal.Error(), "closed") {
			return true
		}
	}
	if errors.Is(err, syscall.EBADF) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "Port has been closed") ||
		strings.Contains(msg, "bad file descriptor") ||
		strings.Contains(msg, "file descriptor")
}

var serialOpen = serial.Open

var setRawStdinFn = setRawStdin
var restoreStdinFn = restoreStdin

// containsDisconnect reports if chunk carries Ctrl-] (0x1d)
// advertised as disconnect keys for serial. Ctrl+C (0x03) is
// intentionally not treated as a disconnect and is forwarded to the
// serial device instead.
func containsDisconnect(chunk []byte) bool {
	for _, c := range chunk {
		if c == 0x1d {
			return true
		}
	}
	return false
}
