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

// drainPipe collects everything written to r until it is closed.
func drainPipe(r *os.File) <-chan string {
	out := make(chan string, 1)
	go func() {
		var sb strings.Builder
		var buf [4096]byte
		for {
			n, err := r.Read(buf[:])
			sb.Write(buf[:n])
			if err != nil {
				break
			}
		}
		out <- sb.String()
	}()
	return out
}

// Title and clipboard output is application output: it is serialized with frame writes, and
// while the process is suspended (or resumed and not yet repainted) it is dropped like a frame.
func TestUnixTerminalTitleAndClipboardRespectOutputGate(t *testing.T) {
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inR.Close(); _ = inW.Close() }()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = outR.Close() }()
	ut, err := NewUnixTerminal(inR, outW)
	if err != nil {
		t.Fatal(err)
	}
	ut.ApplyCapabilities(Capabilities{ColorProfile: style.ProfileTrueColor, OSC52: true})
	got := drainPipe(outR)

	ut.GateOutputOnSuspend()
	ut.outMu.Lock()
	ut.held = true // what suspend does
	ut.outMu.Unlock()
	if err := ut.SetTitle("while suspended"); err != nil {
		t.Fatal(err)
	}
	if err := ut.CopyClipboard("while suspended"); err != nil {
		t.Fatal(err)
	}

	ut.ResumeOutput()
	if err := ut.SetTitle("live title"); err != nil {
		t.Fatal(err)
	}
	if err := ut.CopyClipboard("live clip"); err != nil {
		t.Fatal(err)
	}

	// A control write waits for a frame write in progress instead of cutting into it.
	ut.outMu.Lock()
	wrote := make(chan struct{})
	go func() {
		_ = ut.SetTitle("after the frame")
		close(wrote)
	}()
	select {
	case <-wrote:
		ut.outMu.Unlock()
		t.Fatal("SetTitle wrote while a frame write held the output lock")
	case <-time.After(50 * time.Millisecond):
	}
	_, _ = ut.out.WriteString("<frame>")
	ut.outMu.Unlock()
	select {
	case <-wrote:
	case <-time.After(2 * time.Second):
		t.Fatal("SetTitle never completed after the frame write finished")
	}

	_ = outW.Close()
	out := <-got
	if strings.Contains(out, "while suspended") || strings.Contains(out, FormatOSC52Clipboard("while suspended")) {
		t.Fatalf("output written while held: %q", out)
	}
	if !strings.Contains(out, FormatWindowTitle("live title")) || !strings.Contains(out, FormatOSC52Clipboard("live clip")) {
		t.Fatalf("live title/clipboard missing: %q", out)
	}
	if !strings.Contains(out, "<frame>"+FormatWindowTitle("after the frame")) {
		t.Fatalf("control write did not follow the frame write: %q", out)
	}
}

// Entering and leaving raw mode write their mode switches under the output lock too, and write
// them even while output is held (they are what hands the terminal over).
func TestUnixTerminalModeSwitchesAreSerializedWithFrames(t *testing.T) {
	master, slave, ok := openTestPTY(t)
	if !ok {
		t.Skip("PTY unavailable")
	}
	defer func() { _ = master.Close() }()
	ut, err := NewUnixTerminal(slave, slave)
	if err != nil {
		t.Fatal(err)
	}
	ut.ApplyCapabilities(Capabilities{ColorProfile: style.ProfileTrueColor})
	got := drainPipe(master)

	ut.outMu.Lock()
	entered := make(chan error, 1)
	go func() { entered <- ut.EnterRaw() }()
	select {
	case <-entered:
		ut.outMu.Unlock()
		t.Fatal("EnterRaw wrote its mode switches while a frame write held the output lock")
	case <-time.After(50 * time.Millisecond):
	}
	ut.outMu.Unlock()
	if err := <-entered; err != nil {
		t.Fatalf("EnterRaw: %v", err)
	}

	ut.GateOutputOnSuspend()
	ut.outMu.Lock()
	ut.held = true
	ut.outMu.Unlock()
	if err := ut.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	_ = slave.Close()
	var out string
	select {
	case out = <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out draining the PTY")
	}
	if !strings.Contains(out, SeqEnterAltScreen) || !strings.Contains(out, SeqExitAltScreen) {
		t.Fatalf("mode switches missing (restore must be written even while output is held): %q", out)
	}
}

// A descriptor that is no longer open makes poll return at once with POLLNVAL, every time.
// Read has to report that as an error instead of polling again for ever at 100% CPU.
func TestUnixTerminalReadOnInvalidDescriptorReturnsError(t *testing.T) {
	var lim unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &lim); err != nil {
		t.Skip("cannot read RLIMIT_NOFILE")
	}
	// A descriptor number beyond the process limit can never be open - nor become open while
	// the test runs - so nothing real is ever read from or closed through it.
	badFD := lim.Max + 1000
	if lim.Max == unix.RLIM_INFINITY || badFD > 1<<30 {
		badFD = 1 << 30
	}
	bad := os.NewFile(uintptr(badFD), "invalid")
	if bad == nil {
		t.Skip("cannot wrap an invalid descriptor")
	}
	_, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = outW.Close() }()
	ut, err := NewUnixTerminal(bad, outW)
	if err != nil {
		t.Fatal(err)
	}
	if ut.wakeR == nil {
		t.Skip("no wake pipe: Read does not poll")
	}

	done := make(chan error, 1)
	go func() {
		var buf [16]byte
		_, rerr := ut.Read(buf[:])
		done <- rerr
	}()
	select {
	case rerr := <-done:
		if rerr == nil {
			t.Fatalf("Read on an invalid descriptor returned no error")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("Read on an invalid descriptor never returned (busy-polling)")
	}
}

// An inline program neither enters the alternate screen nor captures the mouse: it cannot map
// mouse reports to its block (it does not know where on the screen the block is), and capturing
// the mouse would take text selection and scrollback away from the user for nothing.
func TestInlineTerminalDoesNotCaptureMouseOrAltScreen(t *testing.T) {
	master, slave, ok := openTestPTY(t)
	if !ok {
		t.Skip("PTY unavailable")
	}
	defer func() { _ = master.Close() }()

	ut, err := NewUnixTerminal(slave, slave)
	if err != nil {
		t.Fatal(err)
	}
	ut.ApplyCapabilities(Capabilities{ColorProfile: style.ProfileTrueColor, MouseSGR: true})
	ut.SetAltScreen(false)

	out := make(chan string, 1)
	go func() {
		var buf [4096]byte
		var sb strings.Builder
		_ = master.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		for {
			n, rerr := master.Read(buf[:])
			sb.Write(buf[:n])
			if rerr != nil {
				break
			}
		}
		out <- sb.String()
	}()
	if err := ut.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw: %v", err)
	}
	if err := ut.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	// Closing the slave ends the drain: a PTY master read does not honour deadlines everywhere.
	_ = slave.Close()
	var got string
	select {
	case got = <-out:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out draining the PTY")
	}
	if strings.Contains(got, SeqEnterAltScreen) || strings.Contains(got, SeqExitAltScreen) {
		t.Fatalf("inline terminal switched screens: %q", got)
	}
	if strings.Contains(got, SeqEnableMouse) || strings.Contains(got, SeqDisableMouse) {
		t.Fatalf("inline terminal captured the mouse: %q", got)
	}
	if !strings.Contains(got, SeqEnableBracketPaste) {
		t.Fatalf("setup: expected raw-mode setup sequences, got %q", got)
	}
}

// Job control: from the moment the program is suspended until its consumer has acknowledged the
// resume, the screen is the shell's. A frame still on its way when the suspend happens, or
// produced right after the resume from a renderer that does not know yet that its screen is
// gone, must not reach the terminal - an inline frame would move the cursor up into the
// shell's lines and erase them.
func TestOutputIsGatedFromSuspendUntilTheResumeIsAcknowledged(t *testing.T) {
	master, slave, ok := openTestPTY(t)
	if !ok {
		t.Skip("PTY unavailable")
	}
	ut, err := NewUnixTerminal(slave, slave)
	if err != nil {
		t.Fatal(err)
	}
	ut.SetAltScreen(false)
	stopped := 0
	stop := func() { stopped++ }
	stopProcess.Store(&stop)
	defer stopProcess.Store(nil)
	var gate OutputGate = ut
	gate.GateOutputOnSuspend()

	out := make(chan string, 1)
	go func() {
		var sb strings.Builder
		buf := make([]byte, 4096)
		for {
			n, rerr := master.Read(buf)
			sb.Write(buf[:n])
			if rerr != nil {
				break
			}
		}
		out <- sb.String()
	}()

	if err := ut.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw: %v", err)
	}
	_, _ = ut.Write([]byte("<frame-1>"))
	ut.suspend()
	if stopped != 1 {
		t.Fatalf("suspend did not stop the process")
	}
	_, _ = ut.Write([]byte("<late-frame>")) // was already on its way
	ut.resume()
	select {
	case ev := <-ut.ResizeCh():
		if !ev.Resumed {
			t.Fatalf("resume reported %+v, want Resumed", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no resize event after resume")
	}
	if n, err := ut.Write([]byte("<stale-frame>")); err != nil || n != len("<stale-frame>") {
		t.Fatalf("a gated write must look successful to the renderer, got (%d, %v)", n, err)
	}
	gate.ResumeOutput()
	_, _ = ut.Write([]byte("<fresh-frame>"))

	_ = ut.Close()
	_ = slave.Close()
	var got string
	select {
	case got = <-out:
	case <-time.After(5 * time.Second):
		t.Fatal("PTY drain timed out")
	}
	_ = master.Close()
	for _, want := range []string{"<frame-1>", "<fresh-frame>"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%s did not reach the terminal: %q", want, got)
		}
	}
	for _, bad := range []string{"<late-frame>", "<stale-frame>"} {
		if strings.Contains(got, bad) {
			t.Fatalf("%s reached the terminal while it belonged to the shell: %q", bad, got)
		}
	}
	// The shell got its modes back before the process stopped, and raw mode is re-entered on
	// resume even while frames are held back.
	if i, j := strings.Index(got, SeqShowCursor), strings.LastIndex(got, SeqHideCursor); i < 0 || j < i {
		t.Fatalf("expected the cursor to be shown for the shell and hidden again on resume: %q", got)
	}
}

// A frame of an inline block may leave the cursor inside the block (a focused input shows it
// there). When the program is suspended, the shell's message has to start below the block all
// the same: every inline frame saves the block's last row, and suspend goes back to it before
// handing the terminal over.
func TestSuspendLeavesAnInlineBlockThroughItsLastRow(t *testing.T) {
	run := func(t *testing.T, inline bool, frames ...string) string {
		master, slave, ok := openTestPTY(t)
		if !ok {
			t.Skip("PTY unavailable")
		}
		ut, err := NewUnixTerminal(slave, slave)
		if err != nil {
			t.Fatal(err)
		}
		ut.SetAltScreen(!inline)
		stop := func() {}
		stopProcess.Store(&stop)
		defer stopProcess.Store(nil)
		out := make(chan string, 1)
		go func() {
			var sb strings.Builder
			buf := make([]byte, 4096)
			for {
				n, rerr := master.Read(buf)
				sb.Write(buf[:n])
				if rerr != nil {
					break
				}
			}
			out <- sb.String()
		}()
		if err := ut.EnterRaw(); err != nil {
			t.Fatalf("EnterRaw: %v", err)
		}
		for _, f := range frames {
			_, _ = ut.Write([]byte(f))
		}
		ut.suspend()
		_ = ut.Close()
		_ = slave.Close()
		var got string
		select {
		case got = <-out:
		case <-time.After(5 * time.Second):
			t.Fatal("PTY drain timed out")
		}
		_ = master.Close()
		return got
	}

	// The renderer's own frame: a 3-row block with the cursor shown on its first row.
	dr := NewDiffRenderer(20, 3, style.ProfileTrueColor)
	dr.Inline = true
	dr.SyncOutput = false
	dr.Back.DrawText(0, 0, 20, "name: _", style.Default, style.NoColor, style.NoColor, 0, "")
	dr.Back.DrawText(0, 2, 20, "last row", style.Default, style.NoColor, style.NoColor, 0, "")
	dr.Cursor = CursorState{X: 6, Y: 0, Visible: true}
	frame, _ := dr.DiffEncode(true)

	got := run(t, true, string(frame))
	i := strings.LastIndex(got, SeqRestoreCursor)
	j := strings.Index(got, SeqDisableBracketPaste)
	if i < 0 || j < 0 || i > j {
		t.Fatalf("suspend did not go back to the saved row before restoring the terminal: %q", got)
	}

	// Nothing was ever saved: restoring would send the cursor to the home position.
	if got := run(t, true, "<a frame without a saved cursor>"); strings.Contains(got, SeqRestoreCursor) {
		t.Fatalf("suspend restored a cursor position nobody saved: %q", got)
	}
	// A full-screen program leaves through the alternate screen; its cursor is not touched.
	if got := run(t, false, string(frame)); strings.Count(got, SeqRestoreCursor) != 0 {
		t.Fatalf("a full-screen program's suspend restored a cursor position: %q", got)
	}
}
