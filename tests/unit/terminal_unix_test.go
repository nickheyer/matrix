//go:build unix

package matrix_test

import (
	"errors"
	"io"
	"os"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"golang.org/x/sys/unix"
)

func TestTTYStartsWithTheCapabilitiesOfTheEnvironment(t *testing.T) {
	t.Setenv("TERM", "foot")
	t.Setenv("MATRIX_GRAPHICS", "sixel")
	t.Setenv("NO_COLOR", "")
	t.Setenv("STY", "")
	p := openTTYOnPipes(t)
	if got, want := p.tty.Capabilities(), ui.DetectCapabilities(); got != want {
		t.Fatalf("Capabilities() = %+v, want the detected %+v", got, want)
	}
	if got := p.tty.ColorProfile(); got != ui.ProfileTrueColor {
		t.Fatalf("ColorProfile() = %d, want true color for TERM=foot", got)
	}
}

func TestTTYOnAPipeIsNotATerminal(t *testing.T) {
	p := openTTYOnPipes(t)
	if w, h, err := p.tty.Size(); err == nil || w != 80 || h != 24 {
		t.Errorf("Size() = (%d, %d, %v), want the 80x24 fallback and an error", w, h, err)
	}
	if err := p.tty.EnterRaw(); err == nil {
		t.Error("EnterRaw succeeded on a pipe")
	}
	if err := p.tty.Restore(); err != nil {
		t.Errorf("Restore after a failed EnterRaw = %v", err)
	}
	if out := p.written(t); out != "" {
		t.Errorf("a TTY that never entered raw mode wrote %q", out)
	}
}

func TestTTYWritesFramesAndTitlesToItsOutput(t *testing.T) {
	p := openTTYOnPipes(t)
	if n, err := p.tty.Write([]byte("<frame>")); n != 7 || err != nil {
		t.Fatalf("Write = (%d, %v), want (7, nil)", n, err)
	}
	if err := p.tty.SetTitle("build\x1b]0;x\x07 log\n2"); err != nil {
		t.Fatal(err)
	}
	if got, want := p.written(t), "<frame>"+"\x1b]2;build]0;x log 2\x07"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

func TestTTYCopiesToTheClipboardOnlyWhenTheTerminalSupportsOSC52(t *testing.T) {
	p := openTTYOnPipes(t)
	p.tty.ApplyCapabilities(ui.Capabilities{OSC52: false})
	if err := p.tty.CopyClipboard("dropped"); err != nil {
		t.Fatal(err)
	}
	p.tty.ApplyCapabilities(ui.Capabilities{OSC52: true})
	if err := p.tty.CopyClipboard("hello"); err != nil {
		t.Fatal(err)
	}
	if got, want := p.written(t), "\x1b]52;c;aGVsbG8=\x07"; got != want {
		t.Fatalf("output = %q, want only the supported copy %q", got, want)
	}
}

func TestTTYApplyCapabilitiesKeepsAKnownCellSize(t *testing.T) {
	p := openTTYOnPipes(t)
	p.tty.ApplyCapabilities(ui.Capabilities{ColorProfile: ui.ProfileANSI256, CellWidthPx: 9, CellHeightPx: 18})
	p.tty.ApplyCapabilities(ui.Capabilities{ColorProfile: ui.ProfileANSI16, OSC8: true})
	want := ui.Capabilities{ColorProfile: ui.ProfileANSI16, OSC8: true, CellWidthPx: 9, CellHeightPx: 18}
	if got := p.tty.Capabilities(); got != want {
		t.Fatalf("after an update without a cell size: %+v, want %+v", got, want)
	}
	if got := p.tty.ColorProfile(); got != ui.ProfileANSI16 {
		t.Fatalf("ColorProfile() = %d, want the applied ANSI16", got)
	}
	replaced := ui.Capabilities{CellWidthPx: 10, CellHeightPx: 20}
	p.tty.ApplyCapabilities(replaced)
	if got := p.tty.Capabilities(); got != replaced {
		t.Fatalf("after an update with a cell size: %+v, want %+v", got, replaced)
	}
}

func TestTTYReadReturnsWhatIsTyped(t *testing.T) {
	p := openTTYOnPipes(t)
	if _, err := p.keys.WriteString("ping"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 8)
	if n, err := p.tty.Read(buf); err != nil || string(buf[:n]) != "ping" {
		t.Fatalf("Read = (%q, %v), want (\"ping\", nil)", buf[:n], err)
	}
}

func TestTTYCloseEndsReadsWithoutConsumingInput(t *testing.T) {
	p := openTTYOnPipes(t)
	pending := make(chan error, 1)
	go func() {
		_, err := p.tty.Read(make([]byte, 64))
		pending <- err
	}()
	if err := p.tty.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
	select {
	case err := <-pending:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("the Read that Close interrupted returned %v, want io.EOF", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Read was still blocked 5s after Close")
	}
	if _, err := p.tty.Read(make([]byte, 64)); !errors.Is(err, io.EOF) {
		t.Fatalf("Read after Close = %v, want io.EOF", err)
	}
	if err := p.tty.Close(); err != nil {
		t.Fatalf("a second Close = %v", err)
	}

	if _, err := p.keys.WriteString("x"); err != nil {
		t.Fatal(err)
	}
	next := make([]byte, 1)
	if n, err := p.in.Read(next); err != nil || n != 1 || next[0] != 'x' {
		t.Fatalf("the next reader of the descriptor got (%q, %v), want the byte typed after Close", next[:n], err)
	}
}

func TestTTYReadOnAnInvalidDescriptorFails(t *testing.T) {
	var lim unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &lim); err != nil {
		t.Fatal(err)
	}
	// No descriptor can be open above the hard limit on open files.
	fd := uint64(1 << 30)
	if lim.Max < fd-1000 {
		fd = lim.Max + 1000
	}
	_, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = out.Close() })
	tty, err := ui.OpenTTY(os.NewFile(uintptr(fd), "invalid"), out)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tty.Close() })

	done := make(chan error, 1)
	go func() {
		_, err := tty.Read(make([]byte, 16))
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || errors.Is(err, io.EOF) {
			t.Fatalf("Read on an invalid descriptor returned %v, want the descriptor's error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Read on an invalid descriptor never returned")
	}
}

// unixTTY is what the terminal returned by OpenTTY offers on Unix beyond ui.Terminal.
type unixTTY interface {
	ui.Terminal
	ui.CapabilityProvider
	ui.CapabilityApplier
	ui.AltScreenController
	ui.OutputGate
}

// ttyPipes is a TTY opened on two pipes instead of a terminal device.
type ttyPipes struct {
	tty  unixTTY
	keys *os.File // writes to it are the TTY's input
	in   *os.File // the descriptor the TTY reads

	outR, outW *os.File
}

func openTTYOnPipes(t *testing.T) *ttyPipes {
	t.Helper()
	in, keys, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	term, err := ui.OpenTTY(in, outW)
	if err != nil {
		t.Fatal(err)
	}
	tty, ok := term.(unixTTY)
	if !ok {
		t.Fatalf("OpenTTY returned a %T, which lacks one of the optional terminal interfaces", term)
	}
	t.Cleanup(func() {
		_ = tty.Close()
		for _, f := range []*os.File{in, keys, outR, outW} {
			_ = f.Close()
		}
	})
	return &ttyPipes{tty: tty, keys: keys, in: in, outR: outR, outW: outW}
}

// written closes the TTY and returns everything it wrote.
func (p *ttyPipes) written(t *testing.T) string {
	t.Helper()
	if err := p.tty.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
	_ = p.outW.Close()
	out, err := io.ReadAll(p.outR)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}
