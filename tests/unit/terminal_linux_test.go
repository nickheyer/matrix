//go:build linux

package matrix_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
	"golang.org/x/sys/unix"
)

// TestMain lets the test binary double as an application on a terminal of its own: the one the
// suspend tests stop and continue with job-control signals, which no test can do to its own
// process and go on to assert, and one that is run on its standard input and output.
func TestMain(m *testing.M) {
	switch os.Getenv(ttyChildEnv) {
	case "suspended":
		os.Exit(runTTYSuspendedApp())
	case "counter":
		os.Exit(runTTYCounterApp())
	}
	os.Exit(m.Run())
}

func TestRunWithNoTerminalOptionTakesOverTheProcessTerminal(t *testing.T) {
	pty, app := startTTYChild(t, "counter")
	shows := func(text string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			vt := utils.NewVT(40, 5)
			vt.Feed(pty.Output())
			if strings.Contains(vt.Text(), text) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("the terminal never showed %q; it shows:\n%s", text, vt.Text())
			}
			time.Sleep(time.Millisecond)
		}
	}
	shows("count 0")
	if !pty.Raw() {
		t.Fatal("the running application has not put its terminal into raw mode")
	}
	pty.Type("\x1b[A")
	shows("count 1")
	pty.Type("q")
	defer ttyKillIfStuck(app)()
	if err := app.Wait(); err != nil {
		t.Fatalf("the application exited with %v after it quit", err)
	}
	if pty.Raw() {
		t.Fatal("the application left its terminal in raw mode")
	}
}

func TestTTYEnterRawSwitchesTheTerminalToRawModeAndRestoreSwitchesBack(t *testing.T) {
	pty, tty := openTTYOnPTY(t, ui.Capabilities{MouseSGR: true, KittyKeyboard: true, ColorSchemeNotify: true})
	if pty.Raw() {
		t.Fatal("a new pseudo-terminal is already in raw mode")
	}

	if err := tty.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw = %v", err)
	}
	if !pty.Raw() {
		t.Fatal("the terminal is not in raw mode after EnterRaw")
	}
	entered := ttyAltOn + ttyCursorHide + ttyPasteOn + ttyFocusOn + ttyMouseOn + ttyKittyPush + ttySchemeOn
	pty.WaitOutput(entered)

	if err := tty.EnterRaw(); err != nil {
		t.Fatalf("a second EnterRaw = %v", err)
	}
	if err := tty.Restore(); err != nil {
		t.Fatalf("Restore = %v", err)
	}
	if pty.Raw() {
		t.Fatal("the terminal is still in raw mode after Restore")
	}
	restored := ttySchemeOff + ttyKittyPop + ttyFocusOff + ttyPasteOff + ttyMouseOff + ttyResetSGR + ttyCursorShow + ttyAltOff
	pty.WaitOutput(restored)
	if got := pty.Output(); got != entered+restored {
		t.Fatalf("the terminal was sent %q, want %q", got, entered+restored)
	}
}

func TestInlineTTYStaysOnTheMainScreenAndLeavesTheMouseToTheTerminal(t *testing.T) {
	pty, tty := openTTYOnPTY(t, ui.Capabilities{MouseSGR: true})
	tty.(ui.AltScreenController).SetAltScreen(false)
	if err := tty.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw = %v", err)
	}
	if err := tty.Restore(); err != nil {
		t.Fatalf("Restore = %v", err)
	}
	want := ttyCursorHide + ttyPasteOn + ttyFocusOn + ttyFocusOff + ttyPasteOff + ttyResetSGR + ttyCursorShow
	pty.WaitOutput(want)
	if got := pty.Output(); got != want {
		t.Fatalf("the terminal was sent %q, want %q", got, want)
	}
}

func TestTTYCapabilityChangeWhileRawSwitchesTheAffectedModes(t *testing.T) {
	pty, tty := openTTYOnPTY(t, ui.Capabilities{})
	if err := tty.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw = %v", err)
	}
	applier := tty.(ui.CapabilityApplier)
	applier.ApplyCapabilities(ui.Capabilities{KittyKeyboard: true, ColorSchemeNotify: true})
	applier.ApplyCapabilities(ui.Capabilities{KittyKeyboard: true})
	applier.ApplyCapabilities(ui.Capabilities{})

	want := ttyAltOn + ttyCursorHide + ttyPasteOn + ttyFocusOn + ttyKittyPush + ttySchemeOn + ttySchemeOff + ttyKittyPop
	pty.WaitOutput(want)
	if got := pty.Output(); got != want {
		t.Fatalf("the terminal was sent %q, want %q", got, want)
	}
}

func TestTTYSizeIsTheWindowSizeAndMeasuresTheCells(t *testing.T) {
	pty, tty := openTTYOnPTY(t, ui.Capabilities{})
	if w, h, err := tty.Size(); w != 80 || h != 24 || err != nil {
		t.Fatalf("Size() of a window that reports no size = (%d, %d, %v), want the 80x24 fallback", w, h, err)
	}
	pty.SetSize(100, 30, 1000, 600)
	if w, h, err := tty.Size(); w != 100 || h != 30 || err != nil {
		t.Fatalf("Size() = (%d, %d, %v), want (100, 30, nil)", w, h, err)
	}
	if caps := tty.(ui.CapabilityProvider).Capabilities(); caps.CellWidthPx != 10 || caps.CellHeightPx != 20 {
		t.Fatalf("a 1000x600 pixel window of 100x30 cells gave %dx%d pixel cells, want 10x20", caps.CellWidthPx, caps.CellHeightPx)
	}
}

func TestTTYReportsWindowResizes(t *testing.T) {
	pty, tty := openTTYOnPTY(t, ui.Capabilities{})
	if err := tty.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw = %v", err)
	}
	pty.SetSize(120, 40, 0, 0)
	ttySignalSelf(t, unix.SIGWINCH)
	if got, want := ttyNextResize(t, tty), (ui.ResizeEvent{Width: 120, Height: 40}); got != want {
		t.Fatalf("after a window size change the TTY reported %+v, want %+v", got, want)
	}
}

func TestContinuedTTYAsksForARepaint(t *testing.T) {
	pty, tty := openTTYOnPTY(t, ui.Capabilities{})
	pty.SetSize(90, 20, 0, 0)
	if err := tty.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw = %v", err)
	}
	ttySignalSelf(t, unix.SIGCONT)
	if got, want := ttyNextResize(t, tty), (ui.ResizeEvent{Width: 90, Height: 20, Resumed: true}); got != want {
		t.Fatalf("a continued TTY reported %+v, want %+v", got, want)
	}
}

func TestSuspendGivesTheTerminalToTheShellAndResumeTakesItBack(t *testing.T) {
	pty, app := startTTYSuspendedApp(t, false, "<frame-1>")
	pty.WaitOutput("<frame-1>")
	ttyStopApp(t, app)

	if pty.Raw() {
		t.Fatal("the terminal is still in raw mode while the application is stopped")
	}
	shell := ttyFocusOff + ttyPasteOff + ttyResetSGR + ttyCursorShow + ttyAltOff
	pty.WaitOutput("<frame-1>" + shell)

	ttyContinueApp(t, app, pty)
	// The frame the application drew before it acknowledged the resume is not in here.
	want := ttyAltOn + ttyCursorHide + ttyPasteOn + ttyFocusOn + "<frame-1>" + shell +
		ttyAltOn + ttyCursorHide + ttyPasteOn + ttyFocusOn + "<fresh-frame>" + shell
	pty.WaitOutput(want)
	if got := pty.Output(); got != want {
		t.Fatalf("across suspend and resume the terminal was sent %q, want %q", got, want)
	}
}

func TestSuspendLeavesAnInlineBlockThroughItsLastRow(t *testing.T) {
	// An inline frame saves the cursor position below its block before it moves up to where the
	// application's cursor belongs.
	const parked = "row-1\r\nrow-2" + ttySaveCursor + "\x1b[1A"
	cases := []struct {
		name   string
		inline bool
		frame  string
		want   string
	}{
		{"an inline frame that saved its end", true, parked, parked + ttyRestoreCursor + ttyFocusOff},
		{"an inline frame that saved nothing", true, "row-1", "row-1" + ttyFocusOff},
		{"a full-screen frame", false, parked, parked + ttyFocusOff},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pty, app := startTTYSuspendedApp(t, tc.inline, tc.frame)
			pty.WaitOutput(tc.frame)
			ttyStopApp(t, app)
			pty.WaitOutput(tc.want)
			ttyContinueApp(t, app, pty)
			pty.WaitOutput("<fresh-frame>")
		})
	}
}

func TestSecondEndSignalHandsTheTerminalBack(t *testing.T) {
	raised := ttyCatchSignal(t, unix.SIGTERM)
	pty, tty := openTTYOnPTY(t, ui.Capabilities{})
	if err := tty.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw = %v", err)
	}
	read := ttyPendingRead(tty)
	if _, err := tty.Write([]byte("<frame>")); err != nil {
		t.Fatal(err)
	}

	ttySignalSelf(t, unix.SIGTERM)
	ttyExpectSignals(t, raised, 1)
	ttyExpectEOF(t, read)
	if !pty.Raw() || strings.Contains(pty.Output(), ttyAltOff) {
		t.Fatal("the first signal already gave the terminal back instead of letting the application shut down")
	}

	ttySignalSelf(t, unix.SIGTERM)
	// The second signal arrives, and the TTY raises it once more for the default action.
	ttyExpectSignals(t, raised, 2)
	pty.WaitOutput(ttyCursorShow + ttyAltOff)
	if pty.Raw() {
		t.Fatal("the terminal is still in raw mode after it was handed back")
	}

	if n, err := tty.Write([]byte("<late-frame>")); n != len("<late-frame>") || err != nil {
		t.Fatalf("a write after the hand-back = (%d, %v), want it to look successful", n, err)
	}
	if err := tty.SetTitle("late title"); err != nil {
		t.Fatalf("SetTitle after the hand-back = %v", err)
	}
	if err := tty.EnterRaw(); err == nil {
		t.Fatal("EnterRaw took back a terminal that was handed to the shell")
	}
	want := ttyAltOn + ttyCursorHide + ttyPasteOn + ttyFocusOn + "<frame>" + ttyFocusOff + ttyPasteOff + ttyResetSGR + ttyCursorShow + ttyAltOff
	if got := pty.Output(); got != want {
		t.Fatalf("the terminal was sent %q, want %q and nothing after the hand-back", got, want)
	}
}

func TestEndSignalHandsTheTerminalBackWhenTheApplicationDoesNotExitInTime(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the 3s an application is given to shut down")
	}
	raised := ttyCatchSignal(t, unix.SIGHUP)
	pty, tty := openTTYOnPTY(t, ui.Capabilities{})
	if err := tty.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw = %v", err)
	}
	read := ttyPendingRead(tty)

	sent := time.Now()
	ttySignalSelf(t, unix.SIGHUP)
	ttyExpectEOF(t, read)
	ttyExpectSignals(t, raised, 2)
	if waited := time.Since(sent); waited < 3*time.Second {
		t.Fatalf("the terminal was handed back %v after the signal, before the application's 3s to shut down were over", waited)
	}
	pty.WaitOutput(ttyCursorShow + ttyAltOff)
	if pty.Raw() {
		t.Fatal("the terminal is still in raw mode after it was handed back")
	}
}

func TestEndSignalLeavesAnInlineBlockIntact(t *testing.T) {
	raised := ttyCatchSignal(t, unix.SIGTERM)
	pty, tty := openTTYOnPTY(t, ui.Capabilities{})
	tty.(ui.AltScreenController).SetAltScreen(false)
	if err := tty.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw = %v", err)
	}
	read := ttyPendingRead(tty)
	const frame = "row-1" + ttySaveCursor + "\x1b[1A"
	if _, err := tty.Write([]byte(frame)); err != nil {
		t.Fatal(err)
	}

	ttySignalSelf(t, unix.SIGTERM)
	ttyExpectSignals(t, raised, 1)
	ttyExpectEOF(t, read)
	ttySignalSelf(t, unix.SIGTERM)
	ttyExpectSignals(t, raised, 2)

	want := ttyCursorHide + ttyPasteOn + ttyFocusOn + frame + ttyRestoreCursor + "\r\n" + ttyFocusOff + ttyPasteOff + ttyResetSGR + ttyCursorShow
	pty.WaitOutput(want)
	if got := pty.Output(); got != want {
		t.Fatalf("the terminal was sent %q, want %q", got, want)
	}
}

const (
	ttyAltOn         = "\x1b[?1049h"
	ttyAltOff        = "\x1b[?1049l"
	ttyCursorHide    = "\x1b[?25l"
	ttyCursorShow    = "\x1b[?25h"
	ttyPasteOn       = "\x1b[?2004h"
	ttyPasteOff      = "\x1b[?2004l"
	ttyFocusOn       = "\x1b[?1004h"
	ttyFocusOff      = "\x1b[?1004l"
	ttyMouseOn       = "\x1b[?1000h\x1b[?1002h\x1b[?1003h\x1b[?1006h"
	ttyMouseOff      = "\x1b[?1006l\x1b[?1003l\x1b[?1002l\x1b[?1000l"
	ttyKittyPush     = "\x1b[>3u"
	ttyKittyPop      = "\x1b[<u"
	ttySchemeOn      = "\x1b[?2031h"
	ttySchemeOff     = "\x1b[?2031l"
	ttyResetSGR      = "\x1b[0m"
	ttySaveCursor    = "\x1b7"
	ttyRestoreCursor = "\x1b8"
)

const (
	ttyChildEnv           = "MATRIX_TEST_TTY_CHILD"
	ttySuspendedInlineEnv = "MATRIX_TEST_TTY_INLINE"
	ttySuspendedFrameEnv  = "MATRIX_TEST_TTY_FRAME"
)

// openTTYOnPTY opens a TTY with the given capabilities on a new pseudo-terminal, skipping the
// test where there is none.
func openTTYOnPTY(t *testing.T, caps ui.Capabilities) (*utils.PTY, ui.Terminal) {
	t.Helper()
	pty, ok := utils.OpenPTY(t)
	if !ok {
		t.Skip("no pseudo-terminal available")
	}
	tty, err := ui.OpenTTY(pty.Slave, pty.Slave)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tty.Close() })
	tty.(ui.CapabilityApplier).ApplyCapabilities(caps)
	return pty, tty
}

func ttySignalSelf(t *testing.T, sig unix.Signal) {
	t.Helper()
	if err := unix.Kill(os.Getpid(), sig); err != nil {
		t.Fatalf("sending %v to the test process: %v", sig, err)
	}
}

// ttyCatchSignal keeps sig from ending the test process and returns the channel it arrives on.
// It must be called before the TTY under test is opened, so that it is undone after the TTY has
// stopped raising signals.
func ttyCatchSignal(t *testing.T, sig os.Signal) <-chan os.Signal {
	t.Helper()
	ch := make(chan os.Signal, 8)
	signal.Notify(ch, sig)
	t.Cleanup(func() { signal.Stop(ch) })
	return ch
}

func ttyExpectSignals(t *testing.T, ch <-chan os.Signal, n int) {
	t.Helper()
	for i := range n {
		select {
		case <-ch:
		case <-time.After(10 * time.Second):
			t.Fatalf("the test process received %d of the %d signals it was expecting", i, n)
		}
	}
}

func ttyPendingRead(tty ui.Terminal) <-chan error {
	read := make(chan error, 1)
	go func() {
		_, err := tty.Read(make([]byte, 64))
		read <- err
	}()
	return read
}

func ttyExpectEOF(t *testing.T, read <-chan error) {
	t.Helper()
	select {
	case err := <-read:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("Read returned %v after the signal, want io.EOF", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the signal did not end input: Read is still blocked")
	}
}

func ttyNextResize(t *testing.T, tty ui.Terminal) ui.ResizeEvent {
	t.Helper()
	select {
	case ev := <-tty.ResizeCh():
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("the TTY reported no resize")
		return ui.ResizeEvent{}
	}
}

// startTTYSuspendedApp runs runTTYSuspendedApp in a child process on a new pseudo-terminal.
func startTTYSuspendedApp(t *testing.T, inline bool, frame string) (*utils.PTY, *exec.Cmd) {
	t.Helper()
	env := []string{ttySuspendedFrameEnv + "=" + frame}
	if inline {
		env = append(env, ttySuspendedInlineEnv+"=1")
	}
	return startTTYChild(t, "suspended", env...)
}

// startTTYChild runs the test binary as the named application (see TestMain) in a child process
// whose standard input and output are a new 40x5 pseudo-terminal.
func startTTYChild(t *testing.T, child string, env ...string) (*utils.PTY, *exec.Cmd) {
	t.Helper()
	pty, ok := utils.OpenPTY(t)
	if !ok {
		t.Skip("no pseudo-terminal available")
	}
	pty.SetSize(40, 5, 0, 0)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	app := exec.Command(exe)
	// TERM=dumb and none of the caller's environment: the application's terminal modes must not
	// depend on the terminal the tests happen to be started from. GORACE keeps a race-detector
	// build from sleeping for a second when the application exits.
	app.Env = append([]string{"TERM=dumb", "GORACE=atexit_sleep_ms=0", ttyChildEnv + "=" + child}, env...)
	app.Stdin, app.Stdout, app.Stderr = pty.Slave, pty.Slave, os.Stderr
	if err := app.Start(); errors.Is(err, unix.ENOEXEC) {
		t.Skip("the test binary cannot be started as a process of its own here, as under a CPU emulator")
	} else if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = app.Process.Kill()
		_ = app.Wait()
	})
	return pty, app
}

// runTTYCounterApp is a counter run with no options at all: Up counts and q quits.
func runTTYCounterApp() int {
	counter := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, setN := ui.UseState(c, 0)
		quit := ui.UseApp(c).Quit
		ui.UseKey(c, func(ev *ui.KeyEvent) {
			switch {
			case ev.Key == ui.KeyUp:
				setN(n + 1)
			case ev.Matches("q"):
				quit()
			}
		})
		return ui.Textf(ui.Style{}, "count %d", n)
	})
	if err := ui.Run(counter()); err != nil {
		fmt.Fprintf(os.Stderr, "counter app: Run: %v\n", err)
		return 1
	}
	return 0
}

// runTTYSuspendedApp is the application the suspend tests run as a child process: on the
// terminal at its stdin and stdout it draws one frame, waits to be suspended and continued, and
// then draws the way a root does, once before it has acknowledged the resume and once after.
func runTTYSuspendedApp() int {
	fail := func(what string, err error) int {
		fmt.Fprintf(os.Stderr, "suspended app: %s: %v\n", what, err)
		return 1
	}
	tty, err := ui.OpenTTY(os.Stdin, os.Stdout)
	if err != nil {
		return fail("OpenTTY", err)
	}
	tty.(ui.AltScreenController).SetAltScreen(os.Getenv(ttySuspendedInlineEnv) == "")
	gate := tty.(ui.OutputGate)
	gate.GateOutputOnSuspend()
	if err := tty.EnterRaw(); err != nil {
		return fail("EnterRaw", err)
	}
	if _, err := tty.Write([]byte(os.Getenv(ttySuspendedFrameEnv))); err != nil {
		return fail("writing the first frame", err)
	}
	for ev := range tty.ResizeCh() {
		if ev.Resumed {
			break
		}
	}
	if n, err := tty.Write([]byte("<stale-frame>")); n != len("<stale-frame>") || err != nil {
		return fail("a write before the resume was acknowledged did not look successful", fmt.Errorf("(%d, %v)", n, err))
	}
	gate.ResumeOutput()
	if _, err := tty.Write([]byte("<fresh-frame>")); err != nil {
		return fail("writing after the resume", err)
	}
	if err := tty.Close(); err != nil {
		return fail("Close", err)
	}
	return 0
}

// ttyStopApp suspends the application the way Ctrl+Z does and waits until it has stopped.
func ttyStopApp(t *testing.T, app *exec.Cmd) {
	t.Helper()
	if err := app.Process.Signal(unix.SIGTSTP); err != nil {
		t.Fatal(err)
	}
	defer ttyKillIfStuck(app)()
	for {
		var status unix.WaitStatus
		_, err := unix.Wait4(app.Process.Pid, &status, unix.WUNTRACED, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || !status.Stopped() {
			t.Fatalf("the application did not stop on SIGTSTP: wait status %#x, error %v", uint32(status), err)
		}
		return
	}
}

// ttyKillIfStuck kills the application if the returned function has not been called within 10s,
// so that waiting for an application that misbehaves fails the test instead of hanging it.
func ttyKillIfStuck(app *exec.Cmd) (done func() bool) {
	return time.AfterFunc(10*time.Second, func() { _ = app.Process.Kill() }).Stop
}

// ttyContinueApp continues a stopped application and waits for it to exit.
func ttyContinueApp(t *testing.T, app *exec.Cmd, pty *utils.PTY) {
	t.Helper()
	if err := app.Process.Signal(unix.SIGCONT); err != nil {
		t.Fatal(err)
	}
	defer ttyKillIfStuck(app)()
	if err := app.Wait(); err != nil {
		t.Fatalf("the application failed after it was continued: %v; the terminal was sent %q", err, pty.Output())
	}
}
