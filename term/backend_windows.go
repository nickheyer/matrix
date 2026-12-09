//go:build windows

package term

import (
	"io"
	"os"
	"sync"
	"time"

	"github.com/nickheyer/matrix/style"
	"golang.org/x/sys/windows"
)

// WindowsTerminal enables Virtual Terminal Processing on Windows consoles
// and monitors console viewport resize changes.
type WindowsTerminal struct {
	in                 *os.File
	out                *os.File
	origIn             uint32
	origOut            uint32
	mu                 sync.Mutex
	raw                bool
	altScreen          bool
	mouseEnabled       bool
	kittyPushed        bool
	schemeNotifyPushed bool
	caps               Capabilities
	resizeCh           chan ResizeEvent
	stopCh             chan struct{}
	watchOnce          sync.Once
	closed             bool
}

// OpenDefault opens the Windows console handles.
func OpenDefault() (Terminal, error) {
	return &WindowsTerminal{
		in:        os.Stdin,
		out:       os.Stdout,
		altScreen: true,
		caps:      DetectCapabilities(),
		resizeCh:  make(chan ResizeEvent, 8),
		stopCh:    make(chan struct{}),
	}, nil
}

// SetAltScreen toggles alternate screen buffer usage.
func (t *WindowsTerminal) SetAltScreen(enabled bool) {
	t.mu.Lock()
	t.altScreen = enabled
	t.mu.Unlock()
}

// Capabilities returns the detected terminal feature flags.
func (t *WindowsTerminal) Capabilities() Capabilities {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.caps
}

// ApplyCapabilities updates active capabilities and syncs optional VT modes when raw.
func (t *WindowsTerminal) ApplyCapabilities(caps Capabilities) {
	t.mu.Lock()
	defer t.mu.Unlock()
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

// EnterRaw switches the Windows console into Virtual Terminal raw mode and starts resize watching.
func (t *WindowsTerminal) EnterRaw() error {
	t.mu.Lock()
	if t.raw {
		t.mu.Unlock()
		return nil
	}
	inH := windows.Handle(t.in.Fd())
	outH := windows.Handle(t.out.Fd())
	_ = windows.GetConsoleMode(inH, &t.origIn)
	_ = windows.GetConsoleMode(outH, &t.origOut)

	inMode := (t.origIn &^ (windows.ENABLE_ECHO_INPUT | windows.ENABLE_LINE_INPUT | windows.ENABLE_PROCESSED_INPUT)) | windows.ENABLE_VIRTUAL_TERMINAL_INPUT | windows.ENABLE_WINDOW_INPUT
	outMode := t.origOut | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING | windows.DISABLE_NEWLINE_AUTO_RETURN
	_ = windows.SetConsoleMode(inH, inMode)
	_ = windows.SetConsoleMode(outH, outMode)
	t.raw = true

	var seq string
	if t.altScreen {
		seq += SeqEnterAltScreen
	}
	seq += SeqHideCursor
	// Mouse reporting belongs to the alternate screen (see UnixTerminal.enterRawLocked).
	if t.altScreen {
		seq += SeqEnableMouse
		t.mouseEnabled = true
	}
	seq += SeqEnableBracketPaste
	if t.caps.KittyKeyboard {
		seq += SeqPushKittyKeyboard
		t.kittyPushed = true
	}
	if t.caps.ColorSchemeNotify {
		seq += SeqEnableColorSchemeNotify
		t.schemeNotifyPushed = true
	}
	_, _ = t.out.WriteString(seq)
	t.mu.Unlock()

	t.watchOnce.Do(func() {
		go t.watchResize()
	})
	return nil
}

func (t *WindowsTerminal) watchResize() {
	lastW, lastH, _ := t.Size()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-t.stopCh:
			return
		case <-ticker.C:
			w, h, err := t.Size()
			if err == nil && (w != lastW || h != lastH) {
				lastW, lastH = w, h
				sendLatestResize(t.resizeCh, ResizeEvent{Width: w, Height: h})
			}
		}
	}
}

// Restore resets VT modes and restores the saved Windows console input/output modes.
func (t *WindowsTerminal) Restore() error {
	t.mu.Lock()
	defer t.mu.Unlock()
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
	seq += SeqDisableBracketPaste
	if t.mouseEnabled {
		seq += SeqDisableMouse
		t.mouseEnabled = false
	}
	seq += SeqResetSGR + SeqShowCursor
	if t.altScreen {
		seq += SeqExitAltScreen
	}
	_, _ = t.out.WriteString(seq)
	_ = windows.SetConsoleMode(windows.Handle(t.in.Fd()), t.origIn)
	_ = windows.SetConsoleMode(windows.Handle(t.out.Fd()), t.origOut)
	return nil
}

// Size returns the current Windows console window width and height in cells.
func (t *WindowsTerminal) Size() (int, int, error) {
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(windows.Handle(t.out.Fd()), &info); err != nil {
		return 80, 24, err
	}
	w := int(info.Window.Right - info.Window.Left + 1)
	h := int(info.Window.Bottom - info.Window.Top + 1)
	return w, h, nil
}

// Read waits for console input availability and reads raw VT bytes until Close is called.
func (t *WindowsTerminal) Read(p []byte) (int, error) {
	inH := windows.Handle(t.in.Fd())
	for {
		select {
		case <-t.stopCh:
			return 0, io.EOF
		default:
		}
		ev, err := windows.WaitForSingleObject(inH, 50)
		if err != nil {
			return 0, err
		}
		if ev == uint32(windows.WAIT_TIMEOUT) {
			continue
		}
		select {
		case <-t.stopCh:
			return 0, io.EOF
		default:
		}
		return t.in.Read(p)
	}
}

// Write writes encoded terminal output bytes to the console output handle.
func (t *WindowsTerminal) Write(p []byte) (int, error) { return t.out.Write(p) }

// ResizeCh returns the channel receiving console window resize events.
func (t *WindowsTerminal) ResizeCh() <-chan ResizeEvent { return t.resizeCh }

// ColorProfile returns the terminal's active [style.ColorProfile].
func (t *WindowsTerminal) ColorProfile() style.ColorProfile {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.caps.ColorProfile
}

// SetTitle updates the console window title via OSC 2.
func (t *WindowsTerminal) SetTitle(title string) error {
	_, err := t.out.WriteString(FormatWindowTitle(title))
	return err
}

// CopyClipboard copies text to the host clipboard via OSC 52.
func (t *WindowsTerminal) CopyClipboard(text string) error {
	_, err := t.out.WriteString(FormatOSC52Clipboard(text))
	return err
}

// Close stops the console resize watcher and restores console modes.
func (t *WindowsTerminal) Close() error {
	t.mu.Lock()
	if !t.closed {
		t.closed = true
		close(t.stopCh)
	}
	t.mu.Unlock()
	return t.Restore()
}
