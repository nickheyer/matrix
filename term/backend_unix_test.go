//go:build unix

package term

import (
	"io"
	"os"
	"testing"
	"time"
)

func TestUnixTerminalCloseUnblocksRead(t *testing.T) {
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inR.Close() }()
	defer func() { _ = inW.Close() }()

	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = outR.Close() }()
	defer func() { _ = outW.Close() }()

	ut, err := NewUnixTerminal(inR, outW)
	if err != nil {
		t.Fatal(err)
	}

	readErrCh := make(chan error, 1)
	go func() {
		var buf [64]byte
		_, rerr := ut.Read(buf[:])
		readErrCh <- rerr
	}()

	// Give the reader goroutine a moment to enter unix.Poll.
	time.Sleep(25 * time.Millisecond)

	if err := ut.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	select {
	case rerr := <-readErrCh:
		if rerr != io.EOF {
			t.Fatalf("expected Read to return io.EOF on Close, got %v", rerr)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("Read did not unblock within 200ms after Close")
	}

	// Verify subsequent input written to the pipe is not stolen by UnixTerminal.
	if _, err := inW.Write([]byte{'x'}); err != nil {
		t.Fatal(err)
	}
	var verifyBuf [1]byte
	n, err := inR.Read(verifyBuf[:])
	if err != nil || n != 1 || verifyBuf[0] != 'x' {
		t.Fatalf("expected unread byte 'x' to remain available on pipe, got n=%d val=%q err=%v", n, verifyBuf[:n], err)
	}
}
