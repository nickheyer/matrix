//go:build unix

package term

import (
	"io"
	"os"
	"os/signal"
	"sync"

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
}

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
	if t.caps.MouseSGR {
		seq += SeqEnableMouse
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
	if t.schemeNotifyPushed {
		seq += SeqDisableColorSchemeNotify
		t.schemeNotifyPushed = false
	}
	if t.kittyPushed {
		seq += SeqPopKittyKeyboard
		t.kittyPushed = false
	}
	seq += SeqDisableFocus + SeqDisableBracketPaste
	if t.caps.MouseSGR {
		seq += SeqDisableMouse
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
				t.emitCurrentSize()
			case unix.SIGTSTP:
				// Cleanly restore shell state before suspending process (Ctrl+Z).
				t.mu.Lock()
				_ = t.restoreLocked()
				t.mu.Unlock()
				_ = unix.Kill(os.Getpid(), unix.SIGSTOP)
			case unix.SIGCONT:
				// Re-enter raw mode & trigger full redraw on shell `fg` resume.
				t.mu.Lock()
				_ = t.enterRawLocked()
				t.mu.Unlock()
				t.emitCurrentSize()
			}
		}
	}
}

func (t *UnixTerminal) emitCurrentSize() {
	if w, h, err := t.Size(); err == nil {
		select {
		case t.resizeCh <- ResizeEvent{Width: w, Height: h}:
		default:
			select {
			case <-t.resizeCh:
			default:
			}
			t.resizeCh <- ResizeEvent{Width: w, Height: h}
		}
	}
}

func (t *UnixTerminal) Restore() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	signal.Stop(t.sigCh)
	return t.restoreLocked()
}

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

func (t *UnixTerminal) Write(p []byte) (int, error) {
	return t.out.Write(p)
}

func (t *UnixTerminal) ResizeCh() <-chan ResizeEvent {
	return t.resizeCh
}

func (t *UnixTerminal) ColorProfile() style.ColorProfile {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.caps.ColorProfile
}

func (t *UnixTerminal) SetTitle(title string) error {
	_, err := t.out.WriteString(FormatWindowTitle(title))
	return err
}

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
