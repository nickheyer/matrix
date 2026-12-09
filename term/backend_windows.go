//go:build windows

package term

import (
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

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
	// reading is set while Read is inside the blocking console read (see Close).
	reading atomic.Bool
	// outMu serializes frame writes with control sequences (see writeControl).
	outMu sync.Mutex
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
		_, _ = t.writeControl(seq)
	}
}

// writeControl writes a control sequence that is not part of a frame, serialized with frame
// writes so that it never lands in the middle of one (see UnixTerminal.writeControl). outMu
// is the innermost lock: it is taken with mu held, never the other way round.
func (t *WindowsTerminal) writeControl(seq string) (int, error) {
	t.outMu.Lock()
	defer t.outMu.Unlock()
	return t.out.WriteString(seq)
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
	// A handle that is not a console (redirected input or output), or a console too old for
	// virtual terminal sequences, cannot be driven: say so instead of writing escape
	// sequences into a file and reading keys that never come.
	var origIn, origOut uint32
	if err := windows.GetConsoleMode(inH, &origIn); err != nil {
		t.mu.Unlock()
		return fmt.Errorf("matrix: console input mode: %w", err)
	}
	if err := windows.GetConsoleMode(outH, &origOut); err != nil {
		t.mu.Unlock()
		return fmt.Errorf("matrix: console output mode: %w", err)
	}
	t.origIn, t.origOut = origIn, origOut

	// ENABLE_WINDOW_INPUT is deliberately left off (and cleared if the shell had it on): it
	// queues a record for every change of the screen buffer size, which a byte-level read
	// cannot return. Resizes are picked up by watchResize instead.
	inMode := (t.origIn &^ (windows.ENABLE_ECHO_INPUT | windows.ENABLE_LINE_INPUT | windows.ENABLE_PROCESSED_INPUT | windows.ENABLE_WINDOW_INPUT)) | windows.ENABLE_VIRTUAL_TERMINAL_INPUT
	outMode := t.origOut | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING | windows.DISABLE_NEWLINE_AUTO_RETURN
	if err := windows.SetConsoleMode(inH, inMode); err != nil {
		t.mu.Unlock()
		return fmt.Errorf("matrix: enabling virtual terminal input: %w", err)
	}
	if err := windows.SetConsoleMode(outH, outMode); err != nil {
		_ = windows.SetConsoleMode(inH, t.origIn)
		t.mu.Unlock()
		return fmt.Errorf("matrix: enabling virtual terminal output: %w", err)
	}
	t.raw = true

	var seq string
	if t.altScreen {
		seq += SeqEnterAltScreen
	}
	seq += SeqHideCursor + SeqEnableBracketPaste + SeqEnableFocus
	// Mouse reporting belongs to the alternate screen, and to terminals that report it in
	// SGR form (see UnixTerminal.enterRawLocked).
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
	_, _ = t.writeControl(seq)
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
	if t.caps.SyncHold {
		// The renderer may have left a synchronized update open ([DiffRenderer.SyncHold]); the
		// shell must not inherit it.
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
	_, _ = t.writeControl(seq)
	errIn := windows.SetConsoleMode(windows.Handle(t.in.Fd()), t.origIn)
	errOut := windows.SetConsoleMode(windows.Handle(t.out.Fd()), t.origOut)
	if errIn != nil {
		return errIn
	}
	return errOut
}

// Size returns the current Windows console window width and height in cells.
func (t *WindowsTerminal) Size() (int, int, error) {
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(windows.Handle(t.out.Fd()), &info); err != nil {
		return 80, 24, err
	}
	// A console window can momentarily report an empty or inverted rectangle (minimized,
	// mid-resize); a terminal is never smaller than one cell.
	w := max(1, int(info.Window.Right-info.Window.Left+1))
	h := max(1, int(info.Window.Bottom-info.Window.Top+1))
	return w, h, nil
}

var (
	kernel32              = windows.NewLazySystemDLL("kernel32.dll")
	procPeekConsoleInputW = kernel32.NewProc("PeekConsoleInputW")
	procReadConsoleInputW = kernel32.NewProc("ReadConsoleInputW")
)

// discardByteless removes the records at the head of the console input queue that a
// byte-level read would swallow without returning (see consoleRecordYieldsBytes), and reports
// whether a record that does produce bytes is waiting. A handle that is not a console (input
// redirected from a pipe or a file) has no records to look at; it is reported as ready and
// read directly.
func discardByteless(inH windows.Handle) (ready bool) {
	for {
		var rec consoleInputRecord
		var n uint32
		ok, _, _ := procPeekConsoleInputW.Call(uintptr(inH), uintptr(unsafe.Pointer(&rec)), 1, uintptr(unsafe.Pointer(&n)))
		if ok == 0 {
			return true
		}
		if n == 0 {
			return false
		}
		if consoleRecordYieldsBytes(&rec) {
			return true
		}
		ok, _, _ = procReadConsoleInputW.Call(uintptr(inH), uintptr(unsafe.Pointer(&rec)), 1, uintptr(unsafe.Pointer(&n)))
		if ok == 0 || n == 0 {
			return false
		}
	}
}

// Read waits for console input availability and reads raw VT bytes until Close is called.
//
// The input handle is signalled for every kind of console record, while the read below only
// returns characters and blocks through everything else. So the records that carry none
// (focus changes, key releases, bare modifiers, ...) are taken off the queue first, and the
// blocking read is only entered when there is a character for it to return. Close also
// cancels a read that is in progress.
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
		if !discardByteless(inH) {
			continue
		}
		t.reading.Store(true)
		n, err := t.in.Read(p)
		t.reading.Store(false)
		select {
		case <-t.stopCh:
			// Closed while reading (the read may have been cancelled): whatever came back
			// belongs to nobody any more.
			return 0, io.EOF
		default:
		}
		return n, err
	}
}

// Write writes encoded terminal output bytes to the console output handle.
func (t *WindowsTerminal) Write(p []byte) (int, error) {
	t.outMu.Lock()
	defer t.outMu.Unlock()
	return t.out.Write(p)
}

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
	_, err := t.writeControl(FormatWindowTitle(title))
	return err
}

// CopyClipboard copies text to the host clipboard via OSC 52 when supported.
func (t *WindowsTerminal) CopyClipboard(text string) error {
	t.mu.Lock()
	osc52 := t.caps.OSC52
	t.mu.Unlock()
	if !osc52 {
		return nil
	}
	_, err := t.writeControl(FormatOSC52Clipboard(text))
	return err
}

// Close stops the console resize watcher, ends a Read that is in progress, and restores
// console modes.
func (t *WindowsTerminal) Close() error {
	t.mu.Lock()
	justClosed := !t.closed
	if justClosed {
		t.closed = true
		close(t.stopCh)
	}
	t.mu.Unlock()
	if justClosed && t.reading.Load() {
		// Read is past its last look at stopCh, on its way into or inside the blocking read:
		// cancel that. (A Read that is still waiting for the handle sees stopCh within its
		// 50ms timeout.) A cancellation that arrives just before the read has started finds
		// nothing to cancel, so it is repeated for a moment, off this goroutine, until Read
		// is out.
		inH := windows.Handle(t.in.Fd())
		_ = windows.CancelIoEx(inH, nil)
		go func() {
			for i := 0; i < 100 && t.reading.Load(); i++ {
				time.Sleep(10 * time.Millisecond)
				_ = windows.CancelIoEx(inH, nil)
			}
		}()
	}
	return t.Restore()
}
