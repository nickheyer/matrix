//go:build windows

package matrix_test

import (
	"errors"
	"io"
	"os"
	"testing"

	ui "github.com/nickheyer/matrix"
)

func TestConsoleTTYStartsWithTheCapabilitiesOfTheEnvironment(t *testing.T) {
	t.Setenv("WT_SESSION", "8f0a")
	t.Setenv("MATRIX_GRAPHICS", "sixel")
	t.Setenv("NO_COLOR", "")
	t.Setenv("STY", "")
	p := openConsoleTTYOnPipes(t)
	if got, want := p.tty.Capabilities(), ui.DetectCapabilities(); got != want {
		t.Fatalf("Capabilities() = %+v, want the detected %+v", got, want)
	}
	if got := p.tty.ColorProfile(); got != ui.ProfileTrueColor {
		t.Fatalf("ColorProfile() = %d, want true color inside Windows Terminal", got)
	}
}

func TestConsoleTTYOnAPipeIsNotAConsole(t *testing.T) {
	p := openConsoleTTYOnPipes(t)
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

func TestConsoleTTYWritesFramesAndTitlesToItsOutput(t *testing.T) {
	p := openConsoleTTYOnPipes(t)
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

func TestConsoleTTYCopiesToTheClipboardOnlyWhenTheTerminalSupportsOSC52(t *testing.T) {
	p := openConsoleTTYOnPipes(t)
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

func TestConsoleTTYApplyCapabilitiesKeepsAKnownCellSize(t *testing.T) {
	p := openConsoleTTYOnPipes(t)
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

func TestConsoleTTYReadAfterCloseIsEOF(t *testing.T) {
	p := openConsoleTTYOnPipes(t)
	if err := p.tty.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
	if _, err := p.tty.Read(make([]byte, 16)); !errors.Is(err, io.EOF) {
		t.Fatalf("Read after Close = %v, want io.EOF", err)
	}
	if err := p.tty.Close(); err != nil {
		t.Fatalf("a second Close = %v", err)
	}
}

// consoleTTY is what the terminal returned by OpenTTY offers on Windows beyond ui.Terminal.
type consoleTTY interface {
	ui.Terminal
	ui.CapabilityProvider
	ui.CapabilityApplier
	ui.AltScreenController
}

// consoleTTYPipes is a TTY opened on two pipes instead of a console.
type consoleTTYPipes struct {
	tty        consoleTTY
	outR, outW *os.File
}

func openConsoleTTYOnPipes(t *testing.T) *consoleTTYPipes {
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
	tty, ok := term.(consoleTTY)
	if !ok {
		t.Fatalf("OpenTTY returned a %T, which lacks one of the optional terminal interfaces", term)
	}
	t.Cleanup(func() {
		_ = tty.Close()
		for _, f := range []*os.File{in, keys, outR, outW} {
			_ = f.Close()
		}
	})
	return &consoleTTYPipes{tty: tty, outR: outR, outW: outW}
}

// written closes the TTY and returns everything it wrote.
func (p *consoleTTYPipes) written(t *testing.T) string {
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
