//go:build unix

package term

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix/style"
	"golang.org/x/sys/unix"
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

func TestUnixTerminalMethodsWithPipeAndPTY(t *testing.T) {
	// OpenDefault just wraps os.Stdin/os.Stdout without modifying termios; safe to close immediately.
	defTerm, err := OpenDefault()
	if err != nil {
		t.Fatalf("OpenDefault failed: %v", err)
	}
	_ = defTerm.Close()

	// Pipe-backed tests for non-TTY methods, Read of real data, SetTitle, CopyClipboard, ApplyCapabilities.
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inR.Close(); _ = inW.Close() }()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = outR.Close(); _ = outW.Close() }()

	ut, err := NewUnixTerminal(inR, outW)
	if err != nil {
		t.Fatal(err)
	}

	ut.SetAltScreen(false)
	_ = ut.ResizeCh()
	if _, _, err := ut.Size(); err == nil {
		t.Fatal("expected Size() on pipe to return ioctl error")
	}
	if err := ut.EnterRaw(); err == nil {
		t.Fatal("expected EnterRaw() on pipe to fail ioctl")
	}

	// ApplyCapabilities before raw preserves probed CellWidthPx/CellHeightPx
	ut.ApplyCapabilities(Capabilities{ColorProfile: style.ProfileANSI256, CellWidthPx: 9, CellHeightPx: 18, OSC52: true})
	ut.ApplyCapabilities(Capabilities{ColorProfile: style.ProfileTrueColor, OSC52: false})
	if ut.ColorProfile() != style.ProfileTrueColor {
		t.Fatalf("unexpected ColorProfile: %v", ut.ColorProfile())
	}
	if caps := ut.Capabilities(); caps.CellWidthPx != 9 || caps.CellHeightPx != 18 {
		t.Fatalf("expected cell pixel dims preserved, got %+v", caps)
	}

	// CopyClipboard when OSC52 is false is a no-op; when true writes OSC 52
	if err := ut.CopyClipboard("ignored"); err != nil {
		t.Fatalf("CopyClipboard(no-op): %v", err)
	}
	ut.ApplyCapabilities(Capabilities{ColorProfile: style.ProfileTrueColor, OSC52: true})
	if err := ut.CopyClipboard("hello"); err != nil {
		t.Fatalf("CopyClipboard(osc52): %v", err)
	}
	if err := ut.SetTitle("MatrixTitle"); err != nil {
		t.Fatalf("SetTitle: %v", err)
	}
	if _, err := ut.Write([]byte("FRAME")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	_ = outW.Close()
	outBytes, _ := io.ReadAll(outR)
	outStr := string(outBytes)
	if !strings.Contains(outStr, FormatOSC52Clipboard("hello")) ||
		!strings.Contains(outStr, FormatWindowTitle("MatrixTitle")) ||
		!strings.Contains(outStr, "FRAME") {
		t.Fatalf("unexpected output written to out pipe: %q", outStr)
	}

	// Read actual bytes via poll loop
	if _, err := inW.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	var rbuf [8]byte
	n, err := ut.Read(rbuf[:])
	if err != nil || string(rbuf[:n]) != "ping" {
		t.Fatalf("Read got (%q,%v), want ('ping',nil)", rbuf[:n], err)
	}
	if err := ut.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Read after Close returns io.EOF immediately
	if _, err := ut.Read(rbuf[:]); err != io.EOF {
		t.Fatalf("Read after Close = %v, want io.EOF", err)
	}

	// Real PTY coverage for EnterRaw, Restore, Size (with pixel geometry), emitCurrentSize, and raw ApplyCapabilities.
	master, slave, ok := openTestPTY(t)
	if !ok {
		t.Log("PTY unavailable; skipping PTY raw/winsize subtest")
		return
	}
	defer func() { _ = master.Close(); _ = slave.Close() }()

	if err := unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{
		Row:    30,
		Col:    100,
		Xpixel: 1000,
		Ypixel: 600,
	}); err != nil {
		t.Fatalf("TIOCSWINSZ failed: %v", err)
	}

	ptyTerm, err := NewUnixTerminal(slave, slave)
	if err != nil {
		t.Fatal(err)
	}
	ptyTerm.ApplyCapabilities(Capabilities{
		ColorProfile:      style.ProfileTrueColor,
		MouseSGR:          true,
		KittyKeyboard:     true,
		ColorSchemeNotify: true,
	})
	// Drain master concurrently while EnterRaw/ApplyCapabilities/Restore write to slave,
	// closing slave before waiting on drainDone and finally closing master.
	drainDone := make(chan string, 1)
	go func() {
		var buf [4096]byte
		var sb strings.Builder
		_ = master.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		for {
			n, rerr := master.Read(buf[:])
			if n > 0 {
				sb.Write(buf[:n])
			}
			if rerr != nil {
				break
			}
		}
		drainDone <- sb.String()
	}()

	if err := ptyTerm.EnterRaw(); err != nil {
		t.Fatalf("PTY EnterRaw failed: %v", err)
	}
	// Idempotent second EnterRaw
	if err := ptyTerm.EnterRaw(); err != nil {
		t.Fatalf("PTY second EnterRaw failed: %v", err)
	}

	w, h, err := ptyTerm.Size()
	if err != nil || w != 100 || h != 30 {
		t.Fatalf("PTY Size = (%d,%d,%v), want (100,30,nil)", w, h, err)
	}
	if caps := ptyTerm.Capabilities(); caps.CellWidthPx != 10 || caps.CellHeightPx != 20 {
		t.Fatalf("expected cell pixel size 10x20, got %dx%d", caps.CellWidthPx, caps.CellHeightPx)
	}

	ptyTerm.emitCurrentSize(false)
	select {
	case ev := <-ptyTerm.ResizeCh():
		if ev.Width != 100 || ev.Height != 30 {
			t.Fatalf("unexpected emitCurrentSize ResizeEvent: %+v", ev)
		}
	default:
		t.Fatal("expected ResizeEvent from emitCurrentSize")
	}

	// Toggle capabilities while raw (pops Kitty & disables 2031, then pushes back)
	ptyTerm.ApplyCapabilities(Capabilities{ColorProfile: style.ProfileTrueColor, MouseSGR: true})
	ptyTerm.ApplyCapabilities(Capabilities{ColorProfile: style.ProfileTrueColor, MouseSGR: true, KittyKeyboard: true, ColorSchemeNotify: true})

	if err := ptyTerm.Close(); err != nil {
		t.Fatalf("PTY Close failed: %v", err)
	}
	_ = slave.Close()
	ptyOut := <-drainDone
	_ = master.Close()
	if !strings.Contains(ptyOut, SeqEnterAltScreen) || !strings.Contains(ptyOut, SeqExitAltScreen) {
		t.Fatalf("expected alt screen enter/exit in PTY output, got %q", ptyOut)
	}
}
