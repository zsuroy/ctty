package connectivity

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/zsuroy/ctty/internal/config"
)

func TestNewPingManager(t *testing.T) {
	pm := NewPingManager(5*time.Second, "")
	if pm == nil {
		t.Error("NewPingManager() returned nil")
	}
	if pm.results == nil {
		t.Error("PingManager.results map not initialized")
	}
}

// closedLocalPort binds 127.0.0.1:0 and closes the listener so the port
// is almost certainly closed, without relying on external DNS or :22.
func closedLocalPort(t *testing.T) (host, port string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	host, port, err = net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("split addr %q: %v", addr, err)
	}
	return host, port
}

func TestPingManager_PingHost(t *testing.T) {
	pm := NewPingManager(1*time.Second, "")
	ctx := context.Background()

	// Test ping method exists and doesn't panic
	host := config.SSHHost{Name: "test", Hostname: "127.0.0.1", Port: "22"}
	result := pm.PingHost(ctx, host)
	if result == nil {
		t.Error("Expected ping result to be returned")
	}

	closedHost, closedPort := closedLocalPort(t)
	invalidHost := config.SSHHost{Name: "invalid", Hostname: closedHost, Port: closedPort}
	result = pm.PingHost(ctx, invalidHost)
	if result == nil {
		t.Fatal("Expected ping result to be returned even for a closed port")
	}
	if result.Status != StatusOffline {
		t.Errorf("Expected Offline for a closed port, got %v (err=%v)", result.Status, result.Error)
	}
}

func TestPingManager_GetStatus(t *testing.T) {
	pm := NewPingManager(1*time.Second, "")

	// Test unknown host
	status := pm.GetStatus("unknown.host")
	if status != StatusUnknown {
		t.Errorf("Expected StatusUnknown for unknown host, got %v", status)
	}

	// Test after ping
	ctx := context.Background()
	host := config.SSHHost{Name: "test", Hostname: "127.0.0.1", Port: "22"}
	pm.PingHost(ctx, host)
	status = pm.GetStatus("test")
	if status == StatusUnknown {
		t.Error("Expected status to be set after ping")
	}
}

func TestPingManager_PingMultipleHosts(t *testing.T) {
	closedHost, closedPort := closedLocalPort(t)
	pm := NewPingManager(1*time.Second, "")
	hosts := []config.SSHHost{
		{Name: "localhost", Hostname: "127.0.0.1", Port: "22"},
		{Name: "invalid", Hostname: closedHost, Port: closedPort},
	}

	ctx := context.Background()

	// Ping each host individually
	for _, host := range hosts {
		result := pm.PingHost(ctx, host)
		if result == nil {
			t.Errorf("Expected ping result for host %s", host.Name)
		}

		// Check that status was set
		status := pm.GetStatus(host.Name)
		if status == StatusUnknown {
			t.Errorf("Expected status to be set for host %s after ping", host.Name)
		}
	}
}

func TestPingManager_GetResult(t *testing.T) {
	pm := NewPingManager(1*time.Second, "")
	ctx := context.Background()

	// Test getting result for unknown host
	result, exists := pm.GetResult("unknown")
	if exists || result != nil {
		t.Error("Expected no result for unknown host")
	}

	// Test after ping
	host := config.SSHHost{Name: "test", Hostname: "127.0.0.1", Port: "22"}
	pm.PingHost(ctx, host)

	result, exists = pm.GetResult("test")
	if !exists || result == nil {
		t.Error("Expected result to exist after ping")
	}
	if result.HostName != "test" {
		t.Errorf("Expected hostname 'test', got '%s'", result.HostName)
	}
}

func TestPingStatus_String(t *testing.T) {
	tests := []struct {
		status   PingStatus
		expected string
	}{
		{StatusUnknown, "unknown"},
		{StatusConnecting, "connecting"},
		{StatusOnline, "online"},
		{StatusOffline, "offline"},
		{PingStatus(999), "unknown"}, // Invalid status
	}

	for _, tt := range tests {
		t.Run(tt.expected, func(t *testing.T) {
			if got := tt.status.String(); got != tt.expected {
				t.Errorf("PingStatus.String() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestPingHost_Basic(t *testing.T) {
	// Test that the ping functionality exists
	pm := NewPingManager(1*time.Second, "")
	ctx := context.Background()
	host := config.SSHHost{Name: "test", Hostname: "127.0.0.1", Port: "22"}

	// Just ensure the function doesn't panic
	result := pm.PingHost(ctx, host)
	if result == nil {
		t.Error("Expected ping result to be returned")
	}

	// Test that status is set
	status := pm.GetStatus("test")
	if status == StatusUnknown {
		t.Error("Expected status to be set after ping attempt")
	}
}

func TestPingHost_SilentPeerOffline(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	accepted := make(chan net.Conn, 4)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- c
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(io.Discard, c)
			}(c)
		}
	}()
	t.Cleanup(func() {
		for {
			select {
			case c := <-accepted:
				_ = c.Close()
			default:
				return
			}
		}
	})

	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}

	timeout := 400 * time.Millisecond
	pm := NewPingManager(timeout, "")
	host := config.SSHHost{Name: "silent", Hostname: "127.0.0.1", Port: port}

	done := make(chan *HostPingResult, 1)
	go func() {
		done <- pm.PingHost(context.Background(), host)
	}()

	margin := 2 * time.Second
	select {
	case result := <-done:
		if result == nil {
			t.Fatal("expected ping result")
		}
		if result.Status != StatusOffline {
			t.Fatalf("silent peer: got status %v, want Offline (err=%v)", result.Status, result.Error)
		}
		if result.Error == nil {
			t.Fatal("silent peer: expected a handshake error")
		}
		if result.Duration > timeout+margin {
			t.Fatalf("silent peer: handshake took %v, want around %v", result.Duration, timeout)
		}
	case <-time.After(timeout + margin):
		t.Fatal("PingHost hung on a silent peer; handshake is not bounded")
	}
}

func TestPingHost_BannerThenCloseOnline(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = c.Write([]byte("SSH-2.0-ctty-test\r\n"))
			}(c)
		}
	}()

	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}

	timeout := 400 * time.Millisecond
	pm := NewPingManager(timeout, "")
	host := config.SSHHost{Name: "banner", Hostname: "127.0.0.1", Port: port}

	done := make(chan *HostPingResult, 1)
	go func() {
		done <- pm.PingHost(context.Background(), host)
	}()

	select {
	case result := <-done:
		if result == nil {
			t.Fatal("expected ping result")
		}
		if result.Status != StatusOnline {
			t.Fatalf("banner-then-close: got status %v, want Online (TCP reachable; err=%v)", result.Status, result.Error)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PingHost hung on a banner-then-close peer")
	}
}

func TestIsConnectionError(t *testing.T) {
	timeoutErr := &net.DNSError{Err: "i/o timeout", IsTimeout: true}
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "deadline exceeded", err: os.ErrDeadlineExceeded, want: true},
		{name: "wrapped deadline", err: fmt.Errorf("ssh: handshake failed: %w", os.ErrDeadlineExceeded), want: true},
		{name: "context deadline", err: context.DeadlineExceeded, want: true},
		{name: "context canceled", err: context.Canceled, want: true},
		{name: "net closed", err: net.ErrClosed, want: false},
		{name: "net timeout", err: timeoutErr, want: true},
		{name: "connection refused", err: errors.New("dial tcp 127.0.0.1:1: connection refused"), want: true},
		{name: "auth failure", err: errors.New("ssh: handshake failed: ssh: unable to authenticate, attempted methods [none], no supported methods remain"), want: false},
		{name: "eof", err: io.EOF, want: false},
		{name: "use of closed network connection", err: errors.New("ssh: handshake failed: read tcp 127.0.0.1:1->127.0.0.1:2: use of closed network connection"), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isConnectionError(tt.err); got != tt.want {
				t.Fatalf("isConnectionError(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}
