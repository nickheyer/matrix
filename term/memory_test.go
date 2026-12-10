package term

import (
	"io"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func TestMemoryTerminalComprehensive(t *testing.T) {
	mt := NewMemoryTerminal(80, 24)
	if err := mt.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw: %v", err)
	}
	if err := mt.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	w, h, err := mt.Size()
	if err != nil || w != 80 || h != 24 {
		t.Fatalf("Size = (%d,%d,%v), want (80,24,nil)", w, h, err)
	}

	mt.SetSize(120, 40)
	select {
	case ev := <-mt.ResizeCh():
		if ev.Width != 120 || ev.Height != 40 {
			t.Fatalf("unexpected ResizeEvent: %+v", ev)
		}
	default:
		t.Fatal("expected ResizeEvent on ResizeCh")
	}
	// Overflow resizeCh silently drops via default branch without blocking.
	for i := 0; i < 20; i++ {
		mt.SetSize(100+i, 30)
	}

	mt.PushInput([]byte("abc"))
	var buf [8]byte
	n, err := mt.Read(buf[:])
	if err != nil || string(buf[:n]) != "abc" {
		t.Fatalf("Read = (%q,%v), want ('abc',nil)", buf[:n], err)
	}

	if _, err := mt.Write([]byte("hello")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if got := mt.Output(); got != "hello" {
		t.Fatalf("Output = %q, want 'hello'", got)
	}
	mt.ResetOutput()
	if got := mt.Output(); got != "" {
		t.Fatalf("Output after ResetOutput = %q, want empty", got)
	}

	caps := mt.Capabilities()
	if !caps.SyncOutput || mt.ColorProfile() != style.ProfileTrueColor {
		t.Fatalf("unexpected initial capabilities: %+v", caps)
	}
	caps.ColorProfile = style.ProfileANSI256
	caps.KittyGraphics = true
	mt.ApplyCapabilities(caps)
	if mt.ColorProfile() != style.ProfileANSI256 || !mt.Capabilities().KittyGraphics {
		t.Fatalf("ApplyCapabilities did not update state: %+v", mt.Capabilities())
	}

	if err := mt.SetTitle("Matrix"); err != nil || mt.Title() != "Matrix" {
		t.Fatalf("SetTitle/Title failed: %q, %v", mt.Title(), err)
	}
	if err := mt.CopyClipboard("copied"); err != nil || mt.Clipboard() != "copied" {
		t.Fatalf("CopyClipboard/Clipboard failed: %q, %v", mt.Clipboard(), err)
	}

	if err := mt.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := mt.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := mt.Read(buf[:]); err != io.EOF {
		t.Fatalf("Read after Close = %v, want io.EOF", err)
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
