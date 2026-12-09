//go:build unix

package term

import (
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix/style"
)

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
