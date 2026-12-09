//go:build linux

package term

import (
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// endSignalTerminal is a raw UnixTerminal on a PTY whose output is collected, with the hook
// that re-raises a signal replaced by a recorder (a test cannot let SIGTERM end its process).
type endSignalTerminal struct {
	ut     *UnixTerminal
	raised chan os.Signal
	read   chan error // result of the Read that is blocked when the signal arrives

	mu  sync.Mutex
	out strings.Builder
}

func newEndSignalTerminal(t *testing.T, grace time.Duration, altScreen bool) *endSignalTerminal {
	t.Helper()
	master, slave, ok := openTestPTY(t)
	if !ok {
		t.Skip("PTY unavailable")
	}
	ut, err := NewUnixTerminal(slave, slave)
	if err != nil {
		t.Fatal(err)
	}
	ut.endGrace = grace
	ut.SetAltScreen(altScreen)
	e := &endSignalTerminal{ut: ut, raised: make(chan os.Signal, 4), read: make(chan error, 1)}
	raise := func(sig os.Signal) { e.raised <- sig }
	raiseSignal.Store(&raise)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, rerr := master.Read(buf)
			e.mu.Lock()
			e.out.Write(buf[:n])
			e.mu.Unlock()
			if rerr != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = ut.Close()
		_ = slave.Close()
		_ = master.Close()
		raiseSignal.Store(nil)
	})
	if err := ut.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw: %v", err)
	}
	go func() {
		var buf [64]byte
		_, rerr := ut.Read(buf[:])
		e.read <- rerr
	}()
	return e
}

func (e *endSignalTerminal) output() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.out.String()
}

// waitOutput waits until the terminal has been sent want.
func (e *endSignalTerminal) waitOutput(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(e.output(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("the terminal was never sent %q; output: %q", want, e.output())
		}
		time.Sleep(time.Millisecond)
	}
}

func (e *endSignalTerminal) expectEOF(t *testing.T) {
	t.Helper()
	select {
	case rerr := <-e.read:
		if rerr != io.EOF {
			t.Fatalf("Read returned %v after the signal, want io.EOF", rerr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the signal did not end input: Read is still blocked")
	}
}

func (e *endSignalTerminal) expectRaised(t *testing.T, want os.Signal) {
	t.Helper()
	select {
	case sig := <-e.raised:
		if sig != want {
			t.Fatalf("raised %v again, want %v", sig, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("%v was not raised again", want)
	}
}

// A signal that asks the process to end (kill, a service manager, the terminal going away)
// used to end it on the spot, in raw mode on the alternate screen with the mouse captured: the
// shell got a terminal it could not use. The first such signal ends input instead - Read
// reports io.EOF, on which an application shuts down the way it does when it quits - and the
// terminal is left to that shutdown.
func TestEndSignalEndsInputAndLeavesShutdownToTheApplication(t *testing.T) {
	for _, sig := range []os.Signal{unix.SIGTERM, unix.SIGHUP, unix.SIGINT} {
		e := newEndSignalTerminal(t, time.Hour, true)
		e.ut.endCh <- sig
		e.expectEOF(t)
		var buf [8]byte
		if _, err := e.ut.Read(buf[:]); err != io.EOF {
			t.Fatalf("%v: a later Read returned %v, want io.EOF", sig, err)
		}
		if strings.Contains(e.output(), SeqExitAltScreen) {
			t.Fatalf("%v: the terminal was restored before the application had shut down: %q", sig, e.output())
		}
		// The application's shutdown: frames and control output still get through, then the
		// terminal is restored and closed.
		if _, err := e.ut.Write([]byte("<last-frame>")); err != nil {
			t.Fatal(err)
		}
		if err := e.ut.Close(); err != nil {
			t.Fatalf("%v: Close: %v", sig, err)
		}
		e.waitOutput(t, "<last-frame>")
		e.waitOutput(t, SeqShowCursor+SeqExitAltScreen)
		select {
		case got := <-e.raised:
			t.Fatalf("%v was raised again although the application shut down in time", got)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// An application that does not get to its shutdown (its UI goroutine is stuck in user code)
// must not keep the terminal: when the signal comes a second time the terminal is handed back
// to the shell from the signal handler and the signal takes the course it would have taken
// without the handler.
func TestSecondEndSignalHandsTheTerminalBack(t *testing.T) {
	e := newEndSignalTerminal(t, time.Hour, true)
	_, _ = e.ut.Write([]byte("<frame>"))
	e.ut.endCh <- unix.SIGTERM
	e.expectEOF(t)
	e.ut.endCh <- unix.SIGTERM
	e.expectRaised(t, unix.SIGTERM)

	e.waitOutput(t, SeqShowCursor+SeqExitAltScreen)
	e.ut.mu.Lock()
	raw := e.ut.raw
	e.ut.mu.Unlock()
	if raw {
		t.Fatal("the terminal is still in raw mode")
	}
	// The screen is the shell's now: nothing the application still writes may land on it, and
	// a later SIGCONT does not take the terminal back.
	if n, err := e.ut.Write([]byte("<late-frame>")); err != nil || n != len("<late-frame>") {
		t.Fatalf("a write after the hand-back must look successful, got (%d, %v)", n, err)
	}
	_ = e.ut.SetTitle("late title")
	e.ut.resume()
	if err := e.ut.EnterRaw(); err == nil {
		t.Fatal("EnterRaw took a terminal back that was handed to the shell")
	}
	time.Sleep(20 * time.Millisecond)
	out := e.output()
	if strings.Contains(out, "<late-frame>") || strings.Contains(out, "late title") {
		t.Fatalf("output reached the terminal after it was handed back: %q", out)
	}
	if strings.Count(out, SeqEnterAltScreen) != 1 {
		t.Fatalf("the terminal was taken back after the hand-back: %q", out)
	}
}

// The same happens by itself when the application has not closed the terminal within the grace
// period, so that a stuck application still ends on the first signal, as it did without the
// handler.
func TestEndSignalHandsTheTerminalBackAfterTheGracePeriod(t *testing.T) {
	e := newEndSignalTerminal(t, 30*time.Millisecond, true)
	e.ut.endCh <- unix.SIGHUP
	e.expectEOF(t)
	e.expectRaised(t, unix.SIGHUP)
	e.waitOutput(t, SeqShowCursor+SeqExitAltScreen)
}

// An inline application's block stays on the screen; what the shell prints next has to start
// below it, not on the row inside the block where a frame left the cursor.
func TestEndSignalLeavesAnInlineBlockIntact(t *testing.T) {
	e := newEndSignalTerminal(t, time.Hour, false)
	_, _ = e.ut.Write([]byte("row-1" + SeqSaveCursor + "\x1b[1A"))
	e.ut.endCh <- unix.SIGTERM
	e.expectEOF(t)
	e.ut.endCh <- unix.SIGTERM
	e.expectRaised(t, unix.SIGTERM)
	e.waitOutput(t, SeqRestoreCursor+"\r\n")
	e.waitOutput(t, SeqShowCursor)
	if out := e.output(); strings.Contains(out, SeqExitAltScreen) {
		t.Fatalf("an inline terminal left an alternate screen it never entered: %q", out)
	}
}

// EnterRaw is what installs the handler, and Restore removes it: once the terminal is the
// shell's again a signal has its default effect. A signal the process was started ignoring
// (nohup) stays ignored.
func TestEnterRawTakesEndSignalsAndRestoreGivesThemBack(t *testing.T) {
	// The test's own handler keeps a signal that the terminal does not take from ending the
	// test binary.
	safety := make(chan os.Signal, 8)
	signal.Notify(safety, unix.SIGTERM)
	defer signal.Stop(safety)
	signal.Ignore(unix.SIGHUP)
	defer signal.Reset(unix.SIGHUP)

	e := newEndSignalTerminal(t, time.Hour, true)
	if !signal.Ignored(unix.SIGHUP) {
		t.Fatal("EnterRaw took a signal the process was ignoring")
	}
	if err := unix.Kill(os.Getpid(), unix.SIGTERM); err != nil {
		t.Fatal(err)
	}
	e.expectEOF(t)
	<-safety

	if err := e.ut.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if err := unix.Kill(os.Getpid(), unix.SIGTERM); err != nil {
		t.Fatal(err)
	}
	<-safety
	select {
	case sig := <-e.ut.endCh:
		t.Fatalf("the terminal still takes %v after Restore", sig)
	case <-time.After(20 * time.Millisecond):
	}
}
