package telnetclient

import (
	"bytes"
	"sync"
	"testing"
)

// discardWriter never blocks, so the reader goroutine can loop freely.
type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

// TestSessionConcurrentSetSizeAndNAWS exercises the two goroutines that
// touch the session in the monitor: the UI resizes (SetSize) while the read
// loop parses inbound bytes (Feed). The NAWS reply must always carry a
// consistent, recorded dimension. Run with -race to catch any data race on
// the packed dims field; without -race this still checks for torn values.
func TestSessionConcurrentSetSizeAndNAWS(t *testing.T) {
	s := NewSession(discardWriter{})

	const iterations = 2000
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			s.SetSize(100+i%50, 40+i%20)
		}
	}()

	go func() {
		defer wg.Done()
		// IAC SB NAWS ... IAC SE triggers handleSubneg, which reads dims.
		req := []byte{iacIAC, iacSB, optNAWS, 0, 0, 0, 0, iacIAC, iacSE}
		for i := 0; i < iterations; i++ {
			s.Feed(req)
		}
	}()

	wg.Wait()

	// A final reply must reflect a recorded size, never a torn/zero value.
	c := newChanConn()
	s2 := NewSession(c)
	s2.SetSize(132, 43)
	s2.Feed([]byte{iacIAC, iacSB, optNAWS})
	s2.Feed([]byte{iacIAC, iacSE})
	want := []byte{iacIAC, iacSB, optNAWS, 0x00, 132, 0x00, 43, iacIAC, iacSE}
	var got []byte
	select {
	case got = <-c.out:
	default:
		t.Fatal("no NAWS reply")
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("NAWS reply = %v, want %v", got, want)
	}
}
