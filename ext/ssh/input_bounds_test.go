package ssh_test

import (
	"bytes"
	"io"
	"runtime"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	matrixssh "github.com/nickheyer/matrix/ext/ssh"
	"golang.org/x/crypto/ssh"
)

// Any client of a network transport (an anonymous one, with NoClientAuth) can open a bracketed
// paste and never close it. The core input parser used to append everything after ESC [ 200 ~
// to one buffer until ESC [ 201 ~ arrived, so the server process grew by every byte sent until
// it was killed - taking every other session with it. The parser now hands a large paste on in
// pieces (term.InputParser) and the engine's input queue holds the sender back.
func TestCoreUnterminatedPasteIsBounded(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node { return matrix.Text("PASTE_SINK") }
	_, addr, _ := startTestServer(t, matrixssh.StaticHandler(app, matrix.WithoutProbe()), matrixssh.Config{NoClientAuth: true})

	client := dialSSH(t, addr, "paster")
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	var out syncBuffer
	sess.Stdout = &out
	in, err := sess.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = sess.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{})
	if err := sess.Shell(); err != nil {
		t.Fatal(err)
	}
	waitForOutputContains(t, &out, "PASTE_SINK", 3*time.Second)

	heap := func() uint64 {
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		return ms.HeapAlloc
	}
	before := heap()

	const sent = 64 << 20
	if _, err := io.WriteString(in, "\x1b[200~"); err != nil {
		t.Fatal(err)
	}
	chunk := bytes.Repeat([]byte("p"), 256<<10)
	for n := 0; n < sent; n += len(chunk) {
		if _, err := in.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	// Let the server consume what was sent (its channel window is only 2 MiB, so by now all
	// but the last window has been read by the engine).
	time.Sleep(500 * time.Millisecond)

	grown := int64(heap()) - int64(before)
	if grown > 16<<20 {
		t.Fatalf("server heap grew by %d MiB while a client streamed %d MiB into an unterminated paste: input is buffered without bound",
			grown>>20, sent>>20)
	}
}

// The engine used to read the terminal as fast as input arrived and queue every parsed event
// without limit, on the premise that a person cannot type faster than frames render. A network
// client is not a person: whenever a session's render loop fell behind (here: one slow key
// handler), the server kept draining the client and turned every input byte into a queued
// event, so memory grew with whatever the client sent. The engine's input queue is now bounded
// and holds the reader back, which closes the SSH channel window on the sender.
func TestCoreInputFloodIsBounded(t *testing.T) {
	stall := make(chan struct{})
	release := make(chan struct{})
	app := func(c *matrix.Ctx) matrix.Node {
		matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
			if e.Matches("b") {
				close(stall)
				<-release // one slow frame
			}
		})
		return matrix.Text("FLOOD_SINK")
	}
	_, addr, _ := startTestServer(t, matrixssh.StaticHandler(app, matrix.WithoutProbe()), matrixssh.Config{NoClientAuth: true})

	client := dialSSH(t, addr, "flooder")
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	var out syncBuffer
	sess.Stdout = &out
	in, err := sess.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = sess.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{})
	if err := sess.Shell(); err != nil {
		t.Fatal(err)
	}
	waitForOutputContains(t, &out, "FLOOD_SINK", 3*time.Second)

	heap := func() uint64 {
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		return ms.HeapAlloc
	}
	_, _ = io.WriteString(in, "b")
	<-stall
	before := heap()

	// Writes that the server does not take (back-pressure) must not hang the test.
	const sent = 4 << 20
	go func() {
		chunk := bytes.Repeat([]byte("a"), 64<<10)
		for n := 0; n < sent; n += len(chunk) {
			if _, err := in.Write(chunk); err != nil {
				return
			}
		}
	}()
	time.Sleep(2 * time.Second)
	grown := int64(heap()) - int64(before)
	close(release)
	if grown > 32<<20 {
		t.Fatalf("server heap grew by %d MiB while one session's render loop was busy and its client sent %d MiB of keystrokes: input is queued without bound",
			grown>>20, sent>>20)
	}
}
