//go:build unix

package term

import (
	"bytes"
	"io"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"

	"github.com/nickheyer/matrix/style"
	"golang.org/x/sys/unix"
)

// UnixTerminal is a raw POSIX/Linux/macOS TTY implementation using golang.org/x/sys/unix,
// with safe SIGWINCH resize and SIGTSTP/SIGCONT suspend-resume handling.
type UnixTerminal struct {
	in                 *os.File
	out                *os.File
	orig               *unix.Termios
	mu                 sync.Mutex
	raw                bool
	altScreen          bool
	mouseEnabled       bool
	kittyPushed        bool
	schemeNotifyPushed bool
	caps               Capabilities
	resizeCh           chan ResizeEvent
	sigCh              chan os.Signal
	stopCh             chan struct{}
	sigOnce            sync.Once
	wakeR              *os.File
	wakeW              *os.File
	readWG             sync.WaitGroup
	closed             bool

	// Output gate (see GateOutputOnSuspend). outMu serializes frame writes with the gate.
	outMu sync.Mutex
	gated bool // The consumer acknowledges resumes with ResumeOutput
	held  bool // Writes are being discarded: suspended, or resumed and not yet acknowledged

	// Inline rendering (no alternate screen): inline mirrors !altScreen for the write path,
	// and inlineParked (guarded by outMu) records that a frame saved the cursor position of its
	// block's last row, which suspend goes back to.
	inline       atomic.Bool
	inlineParked bool
}

// stopProcess stops the process on SIGTSTP (replaced by tests, which cannot stop themselves).
var stopProcess atomic.Pointer[func()]

var saveCursorBytes = []byte(SeqSaveCursor)

// OpenDefault opens the active controlling TTY (stdin/stdout).
func OpenDefault() (Terminal, error) {
	return NewUnixTerminal(os.Stdin, os.Stdout)
}

// NewUnixTerminal wraps the given input and output file descriptors.
func NewUnixTerminal(in, out *os.File) (*UnixTerminal, error) {
	wakeR, wakeW, err := os.Pipe()
	if err != nil {
		wakeR, wakeW = nil, nil
	}
	return &UnixTerminal{
		in:        in,
		out:       out,
		altScreen: true,
		caps:      DetectCapabilities(),
		resizeCh:  make(chan ResizeEvent, 8),
		sigCh:     make(chan os.Signal, 8),
		stopCh:    make(chan struct{}),
		wakeR:     wakeR,
		wakeW:     wakeW,
	}, nil
}

// SetAltScreen toggles alternate screen buffer usage (set false for inline CLI mode).
func (t *UnixTerminal) SetAltScreen(enabled bool) {
	t.mu.Lock()
	t.altScreen = enabled
	t.inline.Store(!enabled)
	t.mu.Unlock()
}

// Capabilities returns the detected terminal feature flags.
func (t *UnixTerminal) Capabilities() Capabilities {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.caps
}

// ApplyCapabilities updates active capabilities (e.g. after startup probing) and
// synchronizes optional terminal modes (Kitty keyboard, DEC Mode 2031) if already raw.
func (t *UnixTerminal) ApplyCapabilities(caps Capabilities) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if caps.CellWidthPx == 0 && t.caps.CellWidthPx > 0 {
		caps.CellWidthPx = t.caps.CellWidthPx
	}
	if caps.CellHeightPx == 0 && t.caps.CellHeightPx > 0 {
		caps.CellHeightPx = t.caps.CellHeightPx
	}
	t.caps = caps
	if !t.raw {
		return
	}
	var seq string
	if caps.KittyKeyboard && !t.kittyPushed {
		seq += SeqPushKittyKeyboard
		t.kittyPushed = true
	} else if !caps.KittyKeyboard && t.kittyPushed {
		seq += SeqPopKittyKeyboard
		t.kittyPushed = false
	}
	if caps.ColorSchemeNotify && !t.schemeNotifyPushed {
		seq += SeqEnableColorSchemeNotify
		t.schemeNotifyPushed = true
	} else if !caps.ColorSchemeNotify && t.schemeNotifyPushed {
		seq += SeqDisableColorSchemeNotify
		t.schemeNotifyPushed = false
	}
	if seq != "" {
		_, _ = t.out.WriteString(seq)
	}
}

// EnterRaw switches the TTY into raw mode, configures terminal input protocols,
// and starts signal handlers for resize and suspend/resume.
func (t *UnixTerminal) EnterRaw() error {
	t.mu.Lock()
	if err := t.enterRawLocked(); err != nil {
		t.mu.Unlock()
		return err
	}
	t.mu.Unlock()

	t.sigOnce.Do(func() {
		signal.Notify(t.sigCh, unix.SIGWINCH, unix.SIGTSTP, unix.SIGCONT)
		go t.signalLoop()
	})
	return nil
}

func (t *UnixTerminal) enterRawLocked() error {
	if t.raw {
		return nil
	}
	fd := int(t.in.Fd())
	orig, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if err != nil {
		return err
	}
	if t.orig == nil {
		saved := *orig
		t.orig = &saved
	}

	raw := *orig
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Oflag &^= unix.OPOST
	raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cflag &^= unix.CSIZE | unix.PARENB
	raw.Cflag |= unix.CS8
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0

	if err := unix.IoctlSetTermios(fd, ioctlWriteTermios, &raw); err != nil {
		return err
	}
	t.raw = true

	var seq string
	if t.altScreen {
		seq += SeqEnterAltScreen
	}
	seq += SeqHideCursor + SeqEnableBracketPaste + SeqEnableFocus
	// Mouse reporting belongs to the alternate screen. An inline program does not know where
	// on the screen its block is, so it could not map the reports to its cells - and capturing
	// the mouse would take text selection and scrollback away from the terminal for nothing.
	if t.caps.MouseSGR && t.altScreen {
		seq += SeqEnableMouse
		t.mouseEnabled = true
	}
	if t.caps.KittyKeyboard {
		seq += SeqPushKittyKeyboard
		t.kittyPushed = true
	}
	if t.caps.ColorSchemeNotify {
		seq += SeqEnableColorSchemeNotify
		t.schemeNotifyPushed = true
	}
	_, _ = t.out.WriteString(seq)
	return nil
}

func (t *UnixTerminal) restoreLocked() error {
	if !t.raw {
		return nil
	}
	t.raw = false

	var seq string
	if t.caps.SyncHold {
		// The renderer may have left a synchronized update open ([DiffRenderer.SyncHold]); the
		// shell must not inherit it on exit or suspend.
		seq += SeqEndSyncOutput
	}
	if t.schemeNotifyPushed {
		seq += SeqDisableColorSchemeNotify
		t.schemeNotifyPushed = false
	}
	if t.kittyPushed {
		seq += SeqPopKittyKeyboard
		t.kittyPushed = false
	}
	seq += SeqDisableFocus + SeqDisableBracketPaste
	if t.mouseEnabled {
		seq += SeqDisableMouse
		t.mouseEnabled = false
	}
	seq += SeqResetSGR + SeqShowCursor
	if t.altScreen {
		seq += SeqExitAltScreen
	}
	_, _ = t.out.WriteString(seq)

	if t.orig != nil {
		return unix.IoctlSetTermios(int(t.in.Fd()), ioctlWriteTermios, t.orig)
	}
	return nil
}

func (t *UnixTerminal) signalLoop() {
	for {
		select {
		case <-t.stopCh:
			return
		case sig := <-t.sigCh:
			switch sig {
			case unix.SIGWINCH:
				t.emitCurrentSize(false)
			case unix.SIGTSTP:
				t.suspend()
			case unix.SIGCONT:
				t.resume()
			}
		}
	}
}

// suspend hands the terminal back to the shell and stops the process (SIGTSTP).
func (t *UnixTerminal) suspend() {
	// From here on the screen belongs to the shell: a frame that is still on its way must not
	// land on it, neither before the process stops nor in the first moments after it
	// continues, when the renderer does not know yet that everything it drew is gone.
	t.outMu.Lock()
	if t.gated {
		t.held = true
	}
	parked := t.inlineParked
	t.inlineParked = false
	t.outMu.Unlock()
	// Cleanly restore shell state before suspending process (Ctrl+Z).
	t.mu.Lock()
	if parked && !t.altScreen && t.raw {
		// An inline frame may have left the cursor inside its block (a focused input shows it
		// there). Every inline frame saves the block's last row; going back to it makes the
		// shell's "Stopped" message start below the block instead of inside it.
		_, _ = t.out.WriteString(SeqRestoreCursor)
	}
	_ = t.restoreLocked()
	t.mu.Unlock()
	if stop := stopProcess.Load(); stop != nil {
		(*stop)()
		return
	}
	_ = unix.Kill(os.Getpid(), unix.SIGSTOP)
}

// resume takes the terminal back after the shell continued the process (SIGCONT).
func (t *UnixTerminal) resume() {
	// Re-enter raw mode & trigger full redraw on shell `fg` resume.
	t.mu.Lock()
	_ = t.enterRawLocked()
	t.mu.Unlock()
	t.emitCurrentSize(true)
}

// GateOutputOnSuspend implements [OutputGate].
func (t *UnixTerminal) GateOutputOnSuspend() {
	t.outMu.Lock()
	t.gated = true
	t.outMu.Unlock()
}

// ResumeOutput implements [OutputGate].
func (t *UnixTerminal) ResumeOutput() {
	t.outMu.Lock()
	t.held = false
	t.outMu.Unlock()
}

func (t *UnixTerminal) emitCurrentSize(resumed bool) {
	if w, h, err := t.Size(); err == nil {
		sendLatestResize(t.resizeCh, ResizeEvent{Width: w, Height: h, Resumed: resumed})
	}
}

// Restore resets terminal modes and restores the saved termios attributes.
func (t *UnixTerminal) Restore() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	signal.Stop(t.sigCh)
	return t.restoreLocked()
}

// Size queries the current terminal dimensions in cells and updates cell pixel metrics if available.
func (t *UnixTerminal) Size() (int, int, error) {
	ws, err := unix.IoctlGetWinsize(int(t.out.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 80, 24, err
	}
	w, h := int(ws.Col), int(ws.Row)
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 24
	}
	if ws.Xpixel > 0 && ws.Ypixel > 0 {
		t.mu.Lock()
		t.caps.CellWidthPx = int(ws.Xpixel) / w
		t.caps.CellHeightPx = int(ws.Ypixel) / h
		t.mu.Unlock()
	}
	return w, h, nil
}

// Read reads raw input bytes from the TTY until data arrives or Close interrupts polling.
func (t *UnixTerminal) Read(p []byte) (int, error) {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return 0, io.EOF
	}
	t.readWG.Add(1)
	wakeFd := int32(-1)
	if t.wakeR != nil {
		wakeFd = int32(t.wakeR.Fd())
	}
	inFile := t.in
	t.mu.Unlock()
	defer t.readWG.Done()

	if wakeFd < 0 {
		return inFile.Read(p)
	}

	fds := []unix.PollFd{
		{Fd: int32(inFile.Fd()), Events: unix.POLLIN},
		{Fd: wakeFd, Events: unix.POLLIN},
	}
	for {
		_, err := unix.Poll(fds, -1)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return 0, err
		}
		if fds[1].Revents != 0 {
			return 0, io.EOF
		}
		if fds[0].Revents&(unix.POLLIN|unix.POLLHUP|unix.POLLERR) != 0 {
			return inFile.Read(p)
		}
	}
}

// Write writes encoded terminal output bytes to the underlying TTY.
func (t *UnixTerminal) Write(p []byte) (int, error) {
	t.outMu.Lock()
	defer t.outMu.Unlock()
	if t.held {
		return len(p), nil
	}
	if t.inline.Load() && !t.inlineParked && bytes.Contains(p, saveCursorBytes) {
		// The renderer saved a cursor position: from now on there is one to go back to on
		// suspend (restoring without a save would send the cursor to the home position).
		t.inlineParked = true
	}
	return t.out.Write(p)
}

// ResizeCh returns the channel receiving terminal resize events triggered by SIGWINCH or SIGCONT.
func (t *UnixTerminal) ResizeCh() <-chan ResizeEvent {
	return t.resizeCh
}

// ColorProfile returns the terminal's active [style.ColorProfile].
func (t *UnixTerminal) ColorProfile() style.ColorProfile {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.caps.ColorProfile
}

// SetTitle updates the terminal window title via OSC 2.
func (t *UnixTerminal) SetTitle(title string) error {
	_, err := t.out.WriteString(FormatWindowTitle(title))
	return err
}

// CopyClipboard copies text to the host clipboard via OSC 52 when supported.
func (t *UnixTerminal) CopyClipboard(text string) error {
	t.mu.Lock()
	osc52 := t.caps.OSC52
	t.mu.Unlock()
	if !osc52 {
		return nil
	}
	_, err := t.out.WriteString(FormatOSC52Clipboard(text))
	return err
}

// Close shuts down the read poll loop and signal watcher and restores the TTY.
func (t *UnixTerminal) Close() error {
	t.mu.Lock()
	var wakeR, wakeW *os.File
	justClosed := false
	if !t.closed {
		t.closed = true
		justClosed = true
		close(t.stopCh)
		wakeR, wakeW = t.wakeR, t.wakeW
		t.wakeR, t.wakeW = nil, nil
	}
	t.mu.Unlock()

	if justClosed {
		if wakeW != nil {
			_, _ = wakeW.Write([]byte{1})
			_ = wakeW.Close()
		}
		t.readWG.Wait()
		if wakeR != nil {
			_ = wakeR.Close()
		}
	}
	return t.Restore()
}
