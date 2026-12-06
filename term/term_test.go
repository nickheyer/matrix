package term

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func TestCellBufferUnicodeAndAlphaCompositing(t *testing.T) {
	buf := NewBuffer(20, 4)
	buf.Clear(style.RGB(20, 20, 40))

	// Draw wide CJK and emoji characters.
	w := buf.DrawText(0, 0, 20, "Hi世界🚀!", style.RGB(255, 255, 255), style.NoColor, style.NoColor, style.AttrBold, "")
	if w != 9 { // H(1) i(1) 世(2) 界(2) 🚀(2) !(1)
		t.Fatalf("expected display width 9, got %d", w)
	}
	if buf.At(2, 0).Width != 2 || buf.At(3, 0).Width != 0 {
		t.Fatalf("expected wide char width=2 at x=2 and continuation width=0 at x=3, got %d and %d", buf.At(2, 0).Width, buf.At(3, 0).Width)
	}

	// Overwriting continuation half of wide char must clean up its leading half.
	buf.SetCell(3, 0, Cell{Rune: 'X', Width: 1, FG: style.RGB(255, 0, 0)})
	if buf.At(2, 0).Rune != ' ' || buf.At(2, 0).Width != 1 {
		t.Fatalf("expected orphaned left half of wide char to be cleared to space, got %+v", buf.At(2, 0))
	}

	// Translucent backdrop fill should blend over existing BG while preserving glyphs!
	buf.FillRect(Rect{0, 0, 20, 1}, style.RGBA(0, 0, 0, 128), 0)
	c := buf.At(0, 0)
	if c.Rune != 'H' {
		t.Fatalf("expected translucent FillRect with ch=0 to preserve glyph 'H', got %q", c.Rune)
	}
	if c.BG.B >= 40 {
		t.Fatalf("expected BG blue channel to be darkened from 40, got %d", c.BG.B)
	}
}

func TestDiffRendererIncrementalEfficiency(t *testing.T) {
	dr := NewDiffRenderer(80, 24, style.ProfileTrueColor)
	dr.Back.Clear(style.RGB(22, 22, 30))
	dr.Back.DrawText(2, 2, 40, "Hello Matrix", style.RGB(122, 162, 247), style.NoColor, style.NoColor, style.AttrBold, "")

	var out bytes.Buffer
	st1, err := dr.DiffAndFlush(&out, false)
	if err != nil {
		t.Fatal(err)
	}
	if !st1.FullRedraw || st1.CellsChanged != 80*24 {
		t.Fatalf("expected initial full redraw of %d cells, got %+v", 80*24, st1)
	}
	if !strings.HasPrefix(out.String(), "\x1b[?2026h") || !strings.HasSuffix(out.String(), "\x1b[?2026l") {
		t.Fatalf("expected DEC 2026 synchronized output framing")
	}

	// Now change ONE single cell and verify incremental diff!
	out.Reset()
	dr.Back.SetCell(10, 5, Cell{Rune: '★', Width: 1, FG: style.RGB(0, 245, 160), BG: style.RGB(22, 22, 30)})
	st2, err := dr.DiffAndFlush(&out, false)
	if err != nil {
		t.Fatal(err)
	}
	if st2.FullRedraw || st2.CellsChanged != 1 {
		t.Fatalf("expected incremental diff of exactly 1 cell, got %+v", st2)
	}
	if st2.BytesWritten > 80 {
		t.Fatalf("expected tiny ANSI delta (<80 bytes), got %d bytes", st2.BytesWritten)
	}
}

func TestDiffRendererSpaceFGElisionAndHalfBlockFlip(t *testing.T) {
	dr := NewDiffRenderer(8, 2, style.ProfileTrueColor)
	dr.Back.Clear(style.RGB(10, 20, 30))
	// Row 0: 'A' establishes FG=(1,2,3), BG=(4,5,6); adjacent plain space with different FG=(99,99,99)
	// must NOT emit 38;2;99;99;99, while underlined space MUST emit its FG.
	dr.Back.SetCell(0, 0, Cell{Rune: 'A', Width: 1, FG: style.RGB(1, 2, 3), BG: style.RGB(4, 5, 6)})
	dr.Back.SetCell(1, 0, Cell{Rune: ' ', Width: 1, FG: style.RGB(99, 99, 99), BG: style.RGB(4, 5, 6)})
	dr.Back.SetCell(2, 0, Cell{Rune: ' ', Width: 1, FG: style.RGB(77, 88, 99), BG: style.RGB(4, 5, 6), Attrs: style.AttrUnderline})

	// Row 1: adjacent inverted half-blocks should flip U+2580 -> U+2584 with zero extra SGR color escapes.
	dr.Back.SetCell(0, 1, Cell{Rune: '▀', Width: 1, FG: style.RGB(200, 10, 20), BG: style.RGB(30, 40, 210)})
	dr.Back.SetCell(1, 1, Cell{Rune: '▀', Width: 1, FG: style.RGB(30, 40, 210), BG: style.RGB(200, 10, 20)})

	var out bytes.Buffer
	_, err := dr.DiffAndFlush(&out, true)
	if err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if strings.Contains(s, "38;2;99;99;99") {
		t.Fatalf("plain space should elide invisible FG escape, got %q", s)
	}
	if !strings.Contains(s, "38;2;77;88;99") {
		t.Fatalf("underlined space must preserve FG escape, got %q", s)
	}
	if !strings.Contains(s, "▀▄") {
		t.Fatalf("expected adjacent inverted half-blocks to flip into '▀▄' reusing active colors, got %q", s)
	}
}

func TestInputParserProtocols(t *testing.T) {
	var p InputParser

	// Kitty keyboard protocol: Ctrl+K -> ESC[107;5u
	evs := p.Feed([]byte("\x1b[107;5u"), false)
	if len(evs) != 1 {
		t.Fatalf("expected 1 kitty key event, got %d", len(evs))
	}
	ke, ok := evs[0].(KeyEvent)
	if !ok || !ke.Matches("ctrl+k") {
		t.Fatalf("expected ctrl+k, got %+v (%s)", evs[0], ke.String())
	}

	// SGR 1006 Mouse Press at (15, 8) -> 0-based (14, 7)
	evs = p.Feed([]byte("\x1b[<0;15;8M"), false)
	if len(evs) != 1 {
		t.Fatalf("expected 1 mouse event, got %d", len(evs))
	}
	me, ok := evs[0].(MouseEvent)
	if !ok || me.X != 14 || me.Y != 7 || me.Button != MouseLeft || me.Action != MousePress {
		t.Fatalf("unexpected SGR mouse event: %+v", me)
	}

	// Bracketed paste spanning two chunks
	evs = p.Feed([]byte("\x1b[200~hello "), false)
	if len(evs) != 0 {
		t.Fatalf("expected 0 events mid-paste, got %d", len(evs))
	}
	evs = p.Feed([]byte("world\x1b[201~"), false)
	if len(evs) != 1 {
		t.Fatalf("expected 1 paste event, got %d", len(evs))
	}
	if pe, ok := evs[0].(PasteEvent); !ok || pe.Text != "hello world" {
		t.Fatalf("unexpected paste event: %+v", evs[0])
	}

	// F12 + Focus In
	evs = p.Feed([]byte("\x1b[24~\x1b[I"), false)
	if len(evs) != 2 {
		t.Fatalf("expected 2 events, got %d", len(evs))
	}
	if ke2, ok := evs[0].(KeyEvent); !ok || ke2.Key != KeyF12 {
		t.Fatalf("expected F12, got %+v", evs[0])
	}
	if fe, ok := evs[1].(FocusEvent); !ok || !fe.Focused {
		t.Fatalf("expected FocusIn, got %+v", evs[1])
	}
}

func TestKeyEventCanonicalFormattingAndMatches(t *testing.T) {
	cases := []struct {
		ev      KeyEvent
		wantStr string
		match   []string
		noMatch []string
	}{
		{
			ev:      KeyEvent{Key: KeyRune, Rune: 'g'},
			wantStr: "g",
			match:   []string{"g"},
			noMatch: []string{"G", "shift+g"},
		},
		{
			ev:      KeyEvent{Key: KeyRune, Rune: 'G'},
			wantStr: "shift+g",
			match:   []string{"G", "shift+g", "Shift+G"},
			noMatch: []string{"g"},
		},
		{
			ev:      KeyEvent{Key: KeyRune, Rune: 'G', Mod: ModShift},
			wantStr: "shift+g",
			match:   []string{"G", "shift+g"},
			noMatch: []string{"g"},
		},
		{
			ev:      KeyEvent{Key: KeyRune, Rune: 'g', Mod: ModShift},
			wantStr: "shift+g",
			match:   []string{"G", "shift+g"},
			noMatch: []string{"g"},
		},
		{
			ev:      KeyEvent{Key: KeyRune, Rune: 'D', Mod: ModCtrl | ModShift},
			wantStr: "ctrl+shift+d",
			match:   []string{"ctrl+shift+d", "Ctrl+Shift+D"},
			noMatch: []string{"ctrl+d"},
		},
		{
			ev:      KeyEvent{Key: KeyRune, Rune: '?', Mod: ModShift},
			wantStr: "?",
			match:   []string{"?"},
			noMatch: []string{"shift+?"},
		},
		{
			ev:      KeyEvent{Key: KeyBackTab, Mod: ModShift},
			wantStr: "shift+tab",
			match:   []string{"shift+tab", "Shift+Tab"},
			noMatch: []string{"tab"},
		},
	}

	for _, tc := range cases {
		if got := tc.ev.String(); got != tc.wantStr {
			t.Errorf("%+v.String() = %q, want %q", tc.ev, got, tc.wantStr)
		}
		for _, m := range tc.match {
			if !tc.ev.Matches(m) {
				t.Errorf("%+v.Matches(%q) = false, want true", tc.ev, m)
			}
		}
		for _, nm := range tc.noMatch {
			if tc.ev.Matches(nm) {
				t.Errorf("%+v.Matches(%q) = true, want false", tc.ev, nm)
			}
		}
	}
}

func BenchmarkDiffIncremental240x80(b *testing.B) {
	dr := NewDiffRenderer(240, 80, style.ProfileTrueColor)
	dr.Back.Clear(style.RGB(22, 22, 30))
	_, _ = dr.DiffAndFlush(io.Discard, true)

	b.ReportAllocs()

	for i := 0; b.Loop(); i++ {
		r := rune('A' + (i % 26))
		dr.Back.SetCell(i%240, (i/240)%80, Cell{
			Rune:  r,
			Width: 1,
			FG:    style.RGB(122, 162, 247),
			BG:    style.RGB(22, 22, 30),
		})
		_, _ = dr.DiffAndFlush(io.Discard, false)
	}
}

func BenchmarkDiffFull240x80(b *testing.B) {
	dr := NewDiffRenderer(240, 80, style.ProfileTrueColor)
	dr.Back.Clear(style.RGB(22, 22, 30))
	for y := 0; y < 80; y++ {
		dr.Back.DrawText(0, y, 240, "Matrix concurrent virtual DOM TUI benchmark line with ANSI diffing", style.RGB(192, 202, 245), style.NoColor, style.NoColor, style.AttrNone, "")
	}

	b.ReportAllocs()

	for b.Loop() {
		_, _ = dr.DiffAndFlush(io.Discard, true)
	}
}
