package term

import (
	"bytes"
	"io"
	"testing"
	"time"
)

// readUntil reads t with a reader-sized buffer until the collected bytes end with marker.
func readUntil(tb testing.TB, r io.Reader, bufSize int, marker []byte) []byte {
	tb.Helper()
	done := make(chan []byte, 1)
	go func() {
		var got []byte
		buf := make([]byte, bufSize)
		for !bytes.HasSuffix(got, marker) {
			n, err := r.Read(buf)
			got = append(got, buf[:n]...)
			if err != nil {
				break
			}
		}
		done <- got
	}()
	select {
	case got := <-done:
		return got
	case <-time.After(5 * time.Second):
		tb.Fatal("reader blocked: input was lost")
		return nil
	}
}

// MemoryTerminal is the transport of headless tests: input pushed in one piece (a large
// bracketed paste, a burst of key sequences) must reach the reader completely even when the
// reader's buffer is smaller than the chunk, as with a real TTY.
func TestMemoryTerminalReadDeliversWholeChunks(t *testing.T) {
	mt := NewMemoryTerminal(10, 5)
	paste := append([]byte("\x1b[200~"), bytes.Repeat([]byte("0123456789"), 1000)...)
	paste = append(paste, "\x1b[201~"...)
	mt.PushInput(paste)
	mt.PushInput([]byte("END"))
	got := readUntil(t, mt, 4096, []byte("END"))
	if want := append(append([]byte(nil), paste...), "END"...); !bytes.Equal(got, want) {
		t.Fatalf("reader got %d bytes, want %d", len(got), len(want))
	}

	var p InputParser
	evs := p.Feed(got, false)
	if pe, ok := evs[0].(PasteEvent); !ok || len(pe.Text) != 10000 {
		t.Fatalf("paste lost in transit: %#v", evs[0])
	}
}

// Input pushed after the terminal was closed (a test driver racing the application's exit) is
// dropped; it must not panic, and the reader still drains what was queued before Close.
func TestMemoryTerminalPushAfterClose(t *testing.T) {
	mt := NewMemoryTerminal(10, 5)
	mt.PushInput([]byte("ab"))
	if err := mt.Close(); err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("PushInput after Close panicked: %v", r)
			}
		}()
		mt.PushInput([]byte("late"))
	}()
	buf := make([]byte, 8)
	if n, err := mt.Read(buf); err != nil || string(buf[:n]) != "ab" {
		t.Fatalf("Read = %q, %v; want queued input before EOF", buf[:n], err)
	}
	if _, err := mt.Read(buf); err != io.EOF {
		t.Fatalf("Read after drain = %v, want EOF", err)
	}
}

// A burst of resizes faster than they are consumed must never lose the final size: the newest
// event is the one that matters (UnixTerminal already drops the oldest instead).
func TestResizeBurstKeepsLatestSize(t *testing.T) {
	mt := NewMemoryTerminal(10, 5)
	for i := 1; i <= 40; i++ {
		mt.SetSize(10+i, 5)
	}
	var last ResizeEvent
	for {
		select {
		case ev := <-mt.ResizeCh():
			last = ev
			continue
		default:
		}
		break
	}
	if last != (ResizeEvent{Width: 50, Height: 5}) {
		t.Fatalf("last delivered resize = %+v, want the final size 50x5", last)
	}

	ch := make(chan ResizeEvent, 2)
	for i := 1; i <= 5; i++ {
		sendLatestResize(ch, ResizeEvent{Width: i, Height: i})
	}
	if a, b := <-ch, <-ch; a.Width != 4 || b.Width != 5 {
		t.Fatalf("sendLatestResize kept %+v %+v, want the two newest", a, b)
	}
}
