package ssh

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"golang.org/x/crypto/ssh"
)

type mockSSHChannel struct {
	mu        sync.Mutex
	readQueue chan []byte
	out       bytes.Buffer
	writeErr  error
	closeErr  error
	closed    bool
	closeOnce sync.Once
	requests  []string
}

func newMockSSHChannel() *mockSSHChannel {
	return &mockSSHChannel{
		readQueue: make(chan []byte, 16),
	}
}

func (m *mockSSHChannel) Read(data []byte) (int, error) {
	chunk, ok := <-m.readQueue
	if !ok {
		return 0, io.EOF
	}
	return copy(data, chunk), nil
}

func (m *mockSSHChannel) Write(data []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.writeErr != nil {
		return 0, m.writeErr
	}
	if m.closed {
		return 0, io.EOF
	}
	return m.out.Write(data)
}

func (m *mockSSHChannel) Close() error {
	m.mu.Lock()
	err := m.closeErr
	m.closed = true
	m.mu.Unlock()
	m.closeOnce.Do(func() {
		close(m.readQueue)
	})
	return err
}

func (m *mockSSHChannel) CloseWrite() error { return nil }

func (m *mockSSHChannel) SendRequest(name string, _ bool, _ []byte) (bool, error) {
	m.mu.Lock()
	m.requests = append(m.requests, name)
	m.mu.Unlock()
	return true, nil
}

func (m *mockSSHChannel) Stderr() io.ReadWriter { return &bytes.Buffer{} }

func (m *mockSSHChannel) output() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.out.String()
}

func (m *mockSSHChannel) resetOutput() {
	m.mu.Lock()
	m.out.Reset()
	m.mu.Unlock()
}

func TestSSHTerminalPTYEnvAndCapabilities(t *testing.T) {
	ch := newMockSSHChannel()
	st := NewSSHTerminal(ch)

	w, h, err := st.Size()
	if err != nil || w != 80 || h != 24 {
		t.Fatalf("expected initial 80x24 size, got %dx%d err=%v", w, h, err)
	}
	if !st.Capabilities().InSSH {
		t.Fatal("expected InSSH=true by default")
	}

	// Test SSH payload parsing for env, pty-req, window-change.
	if st.handleEnvPayload([]byte{0x01}) {
		t.Fatal("expected malformed env payload to fail")
	}
	if st.handlePTYReqPayload([]byte{0x01}) {
		t.Fatal("expected malformed pty-req payload to fail")
	}
	if st.handleWindowChangePayload([]byte{0x01}) {
		t.Fatal("expected malformed window-change payload to fail")
	}
	if st.handleWindowChangePayload(ssh.Marshal(&windowChangeMsg{Columns: 0, Rows: 0})) {
		t.Fatal("expected zero window-change payload to fail")
	}

	envPayload := ssh.Marshal(&envRequestMsg{Name: "COLORTERM", Value: "truecolor"})
	if !st.handleEnvPayload(envPayload) {
		t.Fatal("expected env payload to succeed")
	}
	// Empty env name is safely ignored.
	st.SetEnv("", "ignored")

	ptyPayload := ssh.Marshal(&ptyRequestMsg{
		Term:    "xterm-kitty",
		Columns: 120,
		Rows:    40,
		Width:   1200,
		Height:  800,
	})
	if !st.handlePTYReqPayload(ptyPayload) {
		t.Fatal("expected pty-req payload to succeed")
	}

	w, h, err = st.Size()
	if err != nil || w != 120 || h != 40 {
		t.Fatalf("expected 120x40 after pty-req, got %dx%d err=%v", w, h, err)
	}
	if st.Term() != "xterm-kitty" {
		t.Fatalf("expected Term xterm-kitty, got %q", st.Term())
	}
	env := st.Env()
	if env["COLORTERM"] != "truecolor" || env["TERM"] != "xterm-kitty" {
		t.Fatalf("unexpected env map: %#v", env)
	}

	caps := st.Capabilities()
	if !caps.InSSH || caps.ColorProfile != style.ProfileTrueColor || !caps.KittyKeyboard {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}
	if st.ColorProfile() != style.ProfileTrueColor {
		t.Fatalf("expected TrueColor profile, got %v", st.ColorProfile())
	}
	if caps.CellWidthPx != 10 || caps.CellHeightPx != 20 {
		t.Fatalf("expected 10x20 cell px, got %dx%d", caps.CellWidthPx, caps.CellHeightPx)
	}

	// Test zero pty-req dims fallback + oversized clamping.
	st.SetPTY("", 0, 0, 0, 0)
	w, h, _ = st.Size()
	if w != 80 || h != 24 {
		t.Fatalf("expected 80x24 fallback, got %dx%d", w, h)
	}
	st.SetPTY("xterm-256color", maxTermCols+500, maxTermRows+500, maxTermPixelDim+5000, maxTermPixelDim+5000)
	w, h, _ = st.Size()
	if w != maxTermCols || h != maxTermRows {
		t.Fatalf("expected clamped dimensions %dx%d, got %dx%d", maxTermCols, maxTermRows, w, h)
	}
	caps = st.Capabilities()
	if caps.CellWidthPx != maxTermPixelDim/maxTermCols || caps.CellHeightPx != maxTermPixelDim/maxTermRows {
		t.Fatalf("expected clamped pixel cell dims %dx%d, got %dx%d",
			maxTermPixelDim/maxTermCols, maxTermPixelDim/maxTermRows, caps.CellWidthPx, caps.CellHeightPx)
	}
	if got := clampUint32(0xffffffff, maxTermPixelDim); got != maxTermPixelDim {
		t.Fatalf("expected clamped uint32 value %d, got %d", maxTermPixelDim, got)
	}

	// Oversized pty-req and window-change SSH payloads are clamped cleanly.
	ptyHuge := ssh.Marshal(&ptyRequestMsg{
		Term:    "xterm-256color",
		Columns: 0xffffffff,
		Rows:    0xffffffff,
		Width:   0xffffffff,
		Height:  0xffffffff,
	})
	if !st.handlePTYReqPayload(ptyHuge) {
		t.Fatal("expected oversized pty-req payload to parse cleanly")
	}
	w, h, _ = st.Size()
	if w != maxTermCols || h != maxTermRows {
		t.Fatalf("expected clamped pty-req dims <= %dx%d, got %dx%d", maxTermCols, maxTermRows, w, h)
	}

	winHuge := ssh.Marshal(&windowChangeMsg{
		Columns: 100000,
		Rows:    100000,
		Width:   1000000,
		Height:  1000000,
	})
	if !st.handleWindowChangePayload(winHuge) {
		t.Fatal("expected oversized window-change payload to parse cleanly")
	}
	w, h, _ = st.Size()
	if w != maxTermCols || h != maxTermRows {
		t.Fatalf("expected clamped window-change dims <= %dx%d, got %dx%d", maxTermCols, maxTermRows, w, h)
	}
	if st.Capabilities().CellWidthPx != 16 || st.Capabilities().CellHeightPx != 32 {
		t.Fatalf("expected clamped cell pixel dims 16x32, got %dx%d", st.Capabilities().CellWidthPx, st.Capabilities().CellHeightPx)
	}

	// Term() falls back to env["TERM"] when pty-req hasn't set termName directly.
	stEnvOnly := NewSSHTerminal(newMockSSHChannel())
	stEnvOnly.SetEnv("TERM", "screen-256color")
	if stEnvOnly.Term() != "screen-256color" {
		t.Fatalf("expected env TERM fallback, got %q", stEnvOnly.Term())
	}
}

func TestSSHTerminalWindowChangeNonBlockingDropOldest(t *testing.T) {
	ch := newMockSSHChannel()
	st := NewSSHTerminal(ch)

	// Overflow resizeCh buffer (capacity 8) without reading; must never block and must retain newest.
	for i := 1; i <= 20; i++ {
		payload := ssh.Marshal(&windowChangeMsg{
			Columns: uint32(80 + i),
			Rows:    uint32(24 + i),
			Width:   uint32((80 + i) * 9),
			Height:  uint32((24 + i) * 18),
		})
		if !st.handleWindowChangePayload(payload) {
			t.Fatalf("window-change %d failed", i)
		}
	}

	var last term.ResizeEvent
	count := 0
drain:
	for {
		select {
		case ev := <-st.ResizeCh():
			last = ev
			count++
		default:
			break drain
		}
	}
	if count != 8 {
		t.Fatalf("expected 8 buffered resize events, got %d", count)
	}
	if last.Width != 100 || last.Height != 44 {
		t.Fatalf("expected newest resize event 100x44, got %+v", last)
	}
	caps := st.Capabilities()
	if caps.CellWidthPx != 9 || caps.CellHeightPx != 18 {
		t.Fatalf("expected 9x18 cell px, got %dx%d", caps.CellWidthPx, caps.CellHeightPx)
	}
}

func TestSSHTerminalRawRestoreApplyAndModes(t *testing.T) {
	ch := newMockSSHChannel()
	st := NewSSHTerminal(ch)
	st.SetPTY("xterm-kitty", 80, 24, 0, 0)
	st.SetEnv("WT_SESSION", "1")

	if err := st.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw: %v", err)
	}
	// Second EnterRaw is idempotent.
	if err := st.EnterRaw(); err != nil {
		t.Fatalf("second EnterRaw: %v", err)
	}
	out := ch.output()
	for _, seq := range []string{
		term.SeqEnterAltScreen,
		term.SeqHideCursor,
		term.SeqEnableBracketPaste,
		term.SeqEnableFocus,
		term.SeqEnableMouse,
		term.SeqPushKittyKeyboard,
	} {
		if !strings.Contains(out, seq) {
			t.Fatalf("EnterRaw output missing sequence %q in %q", seq, out)
		}
	}

	ch.resetOutput()
	// Env update while raw before probing toggles Mode 2031 / Kitty cleanly.
	st.SetEnv("TERM", "xterm-256color")
	st.SetEnv("WT_SESSION", "")
	if !strings.Contains(ch.output(), term.SeqPopKittyKeyboard) {
		t.Fatalf("expected Kitty pop on env change, got %q", ch.output())
	}

	ch.resetOutput()
	// ApplyCapabilities preserves pixel size and toggles modes while raw.
	st.SetPTY("xterm-256color", 80, 24, 640, 384)
	st.ApplyCapabilities(term.Capabilities{
		ColorProfile:      style.ProfileTrueColor,
		MouseSGR:          true,
		KittyKeyboard:     true,
		ColorSchemeNotify: true,
		Probed:            true,
	})
	caps := st.Capabilities()
	if !caps.InSSH || caps.CellWidthPx != 8 || caps.CellHeightPx != 16 {
		t.Fatalf("expected preserved cell px and InSSH=true, got %+v", caps)
	}
	if !strings.Contains(ch.output(), term.SeqPushKittyKeyboard) || !strings.Contains(ch.output(), term.SeqEnableColorSchemeNotify) {
		t.Fatalf("expected Kitty & Mode2031 enable sequences, got %q", ch.output())
	}

	// Restore while both KittyKeyboard and ColorSchemeNotify are active disables both.
	ch.resetOutput()
	if err := st.Restore(); err != nil {
		t.Fatalf("Restore with kitty+2031: %v", err)
	}
	restoredBoth := ch.output()
	if !strings.Contains(restoredBoth, term.SeqDisableColorSchemeNotify) || !strings.Contains(restoredBoth, term.SeqPopKittyKeyboard) {
		t.Fatalf("expected Mode2031 & Kitty disable in Restore, got %q", restoredBoth)
	}
	// Re-enter raw with ColorSchemeNotify still enabled in caps.
	if err := st.EnterRaw(); err != nil {
		t.Fatalf("re-EnterRaw: %v", err)
	}

	// Disable both via ApplyCapabilities while raw.
	ch.resetOutput()
	st.ApplyCapabilities(term.Capabilities{
		ColorProfile:      style.ProfileANSI256,
		MouseSGR:          true,
		KittyKeyboard:     false,
		ColorSchemeNotify: false,
		Probed:            true,
	})
	if !strings.Contains(ch.output(), term.SeqPopKittyKeyboard) || !strings.Contains(ch.output(), term.SeqDisableColorSchemeNotify) {
		t.Fatalf("expected Kitty & Mode2031 disable sequences, got %q", ch.output())
	}

	// Restore is idempotent and exits alt-screen/shows cursor/resets SGR.
	ch.resetOutput()
	if err := st.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	restored := ch.output()
	for _, seq := range []string{
		term.SeqDisableFocus,
		term.SeqDisableBracketPaste,
		term.SeqDisableMouse,
		term.SeqResetSGR,
		term.SeqShowCursor,
		term.SeqExitAltScreen,
	} {
		if !strings.Contains(restored, seq) {
			t.Fatalf("Restore missing %q in %q", seq, restored)
		}
	}
	ch.resetOutput()
	if err := st.Restore(); err != nil {
		t.Fatalf("second Restore: %v", err)
	}
	if ch.output() != "" {
		t.Fatalf("expected second Restore to be no-op, got %q", ch.output())
	}

	// Inline mode (SetAltScreen(false)) skips alt screen sequences.
	ch2 := newMockSSHChannel()
	inline := NewSSHTerminal(ch2)
	inline.SetAltScreen(false)
	if err := inline.EnterRaw(); err != nil {
		t.Fatalf("inline EnterRaw: %v", err)
	}
	if strings.Contains(ch2.output(), term.SeqEnterAltScreen) {
		t.Fatalf("inline mode should not emit SeqEnterAltScreen")
	}
	ch2.resetOutput()
	if err := inline.Restore(); err != nil {
		t.Fatalf("inline Restore: %v", err)
	}
	if strings.Contains(ch2.output(), term.SeqExitAltScreen) {
		t.Fatalf("inline mode should not emit SeqExitAltScreen")
	}

	// EnterRaw write error rolls back raw state cleanly.
	chErr := newMockSSHChannel()
	chErr.writeErr = errors.New("write broken")
	errTerm := NewSSHTerminal(chErr)
	if err := errTerm.EnterRaw(); err == nil {
		t.Fatal("expected EnterRaw write error")
	}
	chErr.mu.Lock()
	chErr.writeErr = nil
	chErr.mu.Unlock()
	if err := errTerm.EnterRaw(); err != nil {
		t.Fatalf("expected EnterRaw retry after rollback to succeed, got %v", err)
	}
}

func TestSSHTerminalTitleClipboardReadWriteAndClose(t *testing.T) {
	ch := newMockSSHChannel()
	st := NewSSHTerminal(ch)
	st.SetPTY("xterm-256color", 80, 24, 0, 0)

	if err := st.SetTitle("Hello Title"); err != nil {
		t.Fatalf("SetTitle: %v", err)
	}
	if !strings.Contains(ch.output(), term.FormatWindowTitle("Hello Title")) {
		t.Fatalf("expected OSC 2 title sequence, got %q", ch.output())
	}

	ch.resetOutput()
	if err := st.CopyClipboard("secret"); err != nil {
		t.Fatalf("CopyClipboard: %v", err)
	}
	if !strings.Contains(ch.output(), term.FormatOSC52Clipboard("secret")) {
		t.Fatalf("expected OSC 52 sequence, got %q", ch.output())
	}
	clip, err := st.ReadClipboard()
	if err != nil || clip != "secret" {
		t.Fatalf("ReadClipboard = (%q, %v), want (\"secret\", nil)", clip, err)
	}

	// On dumb terminal (OSC52=false), CopyClipboard stores locally without writing OSC 52.
	ch.resetOutput()
	st.SetPTY("dumb", 80, 24, 0, 0)
	if err := st.CopyClipboard("local-only"); err != nil {
		t.Fatalf("CopyClipboard dumb: %v", err)
	}
	if ch.output() != "" {
		t.Fatalf("expected no OSC 52 output on dumb terminal, got %q", ch.output())
	}
	if clip, err := st.ReadClipboard(); err != nil || clip != "local-only" {
		t.Fatalf("ReadClipboard = (%q, %v), want (\"local-only\", nil)", clip, err)
	}

	// Read / Write + Close idempotency + beforeClose hook.
	ch.readQueue <- []byte("abc")
	buf := make([]byte, 8)
	n, err := st.Read(buf)
	if err != nil || string(buf[:n]) != "abc" {
		t.Fatalf("Read = (%q, %v), want (\"abc\", nil)", string(buf[:n]), err)
	}
	if _, err := st.Write([]byte("xyz")); err != nil {
		t.Fatalf("Write: %v", err)
	}

	beforeClosed := 0
	st.setBeforeClose(func() { beforeClosed++ })
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if beforeClosed != 1 {
		t.Fatalf("expected beforeClose called once, got %d", beforeClosed)
	}

	if _, err := st.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("Read after Close expected io.EOF, got %v", err)
	}
	if _, err := st.Write([]byte("x")); !errors.Is(err, io.EOF) {
		t.Fatalf("Write after Close expected io.EOF, got %v", err)
	}
	if err := st.SetTitle("closed"); !errors.Is(err, io.EOF) {
		t.Fatalf("SetTitle after Close expected io.EOF, got %v", err)
	}
	if err := st.EnterRaw(); !errors.Is(err, io.EOF) {
		t.Fatalf("EnterRaw after Close expected io.EOF, got %v", err)
	}

	// Nil channel terminal handles Close/Read/Write cleanly.
	nilTerm := NewSSHTerminal(nil)
	if err := nilTerm.Close(); err != nil {
		t.Fatalf("nil channel Close: %v", err)
	}
	if _, err := nilTerm.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("nil channel Read expected io.EOF, got %v", err)
	}
	if _, err := nilTerm.Write([]byte("x")); !errors.Is(err, io.EOF) {
		t.Fatalf("nil channel Write expected io.EOF, got %v", err)
	}
}

type strictCloseOrderChannel struct {
	*mockSSHChannel
	writeAfterClose bool
}

func (s *strictCloseOrderChannel) Write(data []byte) (int, error) {
	s.mu.Lock()
	if s.closed {
		s.writeAfterClose = true
	}
	s.mu.Unlock()
	return s.mockSSHChannel.Write(data)
}

func TestSSHTerminalConcurrentCloseWriteEnterRawApplyCapabilities(t *testing.T) {
	for iter := 0; iter < 150; iter++ {
		ch := &strictCloseOrderChannel{mockSSHChannel: newMockSSHChannel()}
		st := NewSSHTerminal(ch)
		st.SetPTY("xterm-256color", 80, 24, 0, 0)

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(5)

		go func() {
			defer wg.Done()
			<-start
			_ = st.EnterRaw()
		}()
		go func() {
			defer wg.Done()
			<-start
			st.ApplyCapabilities(term.Capabilities{
				ColorProfile:      style.ProfileTrueColor,
				MouseSGR:          true,
				KittyKeyboard:     true,
				ColorSchemeNotify: true,
				OSC52:             true,
				Probed:            true,
			})
		}()
		go func() {
			defer wg.Done()
			<-start
			_, _ = st.Write([]byte("FRAME"))
			_ = st.SetTitle("T")
			_ = st.CopyClipboard("C")
		}()
		go func() {
			defer wg.Done()
			<-start
			_ = st.Restore()
		}()
		go func() {
			defer wg.Done()
			<-start
			_ = st.Close()
		}()

		close(start)
		wg.Wait()

		ch.mu.Lock()
		wac := ch.writeAfterClose
		out := ch.out.String()
		ch.mu.Unlock()
		if wac {
			t.Fatalf("iter %d: Write was called on ssh.Channel after Close()", iter)
		}
		if got, want := strings.Count(out, term.SeqEnterAltScreen), strings.Count(out, term.SeqExitAltScreen); got != want {
			t.Fatalf("iter %d: unbalanced alt-screen enter=%d exit=%d in %q", iter, got, want, out)
		}
		if got, want := strings.Count(out, term.SeqPushKittyKeyboard), strings.Count(out, term.SeqPopKittyKeyboard); got != want {
			t.Fatalf("iter %d: unbalanced kitty push=%d pop=%d in %q", iter, got, want, out)
		}
		if got, want := strings.Count(out, term.SeqEnableColorSchemeNotify), strings.Count(out, term.SeqDisableColorSchemeNotify); got != want {
			t.Fatalf("iter %d: unbalanced mode2031 enable=%d disable=%d in %q", iter, got, want, out)
		}
	}
}

// TERM arrives with pty-req and env requests and is kept for the whole session as Session.Term.
// A terminal type name is short: one longer than maxTermNameLen is refused, as an env request
// over the environment budget is, and the refused request changes nothing.
func TestTermNameLengthIsBounded(t *testing.T) {
	st := NewSSHTerminal(newMockSSHChannel())

	huge := strings.Repeat("x", 100<<10)
	if st.handlePTYReqPayload(ssh.Marshal(&ptyRequestMsg{Term: huge, Columns: 100, Rows: 30})) {
		t.Errorf("pty-req with a %d-byte TERM was accepted", len(huge))
	}
	if got := st.Term(); got != "" {
		t.Errorf("Term() = %d bytes after a refused pty-req, want empty", len(got))
	}
	if v, ok := st.Env()["TERM"]; ok {
		t.Errorf("env TERM = %d bytes after a refused pty-req, want unset", len(v))
	}
	if w, h, _ := st.Size(); w != defaultTermWidth || h != defaultTermHeight {
		t.Errorf("refused pty-req resized the terminal to %dx%d", w, h)
	}
	// The refused TERM is not charged to the environment budget.
	if !st.handleEnvPayload(ssh.Marshal(&envRequestMsg{Name: "LANG", Value: strings.Repeat("u", maxEnvBytes-len("LANG"))})) {
		t.Error("env request within the budget refused after a refused pty-req")
	}

	// TERM forwarded with an env request is held to the same bound.
	st2 := NewSSHTerminal(newMockSSHChannel())
	long := strings.Repeat("x", maxTermNameLen+1)
	if st2.handleEnvPayload(ssh.Marshal(&envRequestMsg{Name: "TERM", Value: long})) {
		t.Errorf("env TERM of %d bytes was accepted", len(long))
	}
	if got := st2.Term(); got != "" {
		t.Errorf("Term() = %d bytes after a refused env TERM, want empty", len(got))
	}

	// Real names, and names up to the bound, still work through both requests.
	edge := strings.Repeat("t", maxTermNameLen)
	if !st2.handleEnvPayload(ssh.Marshal(&envRequestMsg{Name: "TERM", Value: "screen-256color"})) || st2.Term() != "screen-256color" {
		t.Errorf("env TERM screen-256color: Term() = %q", st2.Term())
	}
	if !st2.handlePTYReqPayload(ssh.Marshal(&ptyRequestMsg{Term: edge, Columns: 100, Rows: 30})) || st2.Term() != edge {
		t.Errorf("pty-req with a %d-byte TERM refused", len(edge))
	}
	if !st2.handlePTYReqPayload(ssh.Marshal(&ptyRequestMsg{Term: "xterm-256color", Columns: 100, Rows: 30})) || st2.Term() != "xterm-256color" {
		t.Errorf("pty-req xterm-256color: Term() = %q", st2.Term())
	}
	if w, h, _ := st2.Size(); w != 100 || h != 30 {
		t.Errorf("Size() = %dx%d after pty-req 100x30", w, h)
	}
}

// Columns and rows are clamped each on their own, and a window-change that carries only one of
// them keeps the other, so the terminal never exceeds maxTermCols x maxTermRows cells.
func TestWindowChangeClampsEachDimension(t *testing.T) {
	st := NewSSHTerminal(newMockSSHChannel())
	steps := []struct {
		cols, rows   uint32
		wantW, wantH int
	}{
		{0xffffffff, 0, maxTermCols, defaultTermHeight},
		{0, 0xffffffff, maxTermCols, maxTermRows},
		{90, 0, 90, maxTermRows},
		{0, 30, 90, 30},
		{0xffffffff, 0xffffffff, maxTermCols, maxTermRows},
	}
	for _, s := range steps {
		if !st.handleWindowChangePayload(ssh.Marshal(&windowChangeMsg{Columns: s.cols, Rows: s.rows})) {
			t.Fatalf("window-change %dx%d refused", s.cols, s.rows)
		}
		if w, h, _ := st.Size(); w != s.wantW || h != s.wantH {
			t.Fatalf("window-change %dx%d: Size() = %dx%d, want %dx%d", s.cols, s.rows, w, h, s.wantW, s.wantH)
		}
	}
	st.Resize(1<<30, -1, 0, 0)
	if w, h, _ := st.Size(); w != maxTermCols || h != maxTermRows {
		t.Fatalf("Resize(1<<30, -1): Size() = %dx%d", w, h)
	}
}
