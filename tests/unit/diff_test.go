package matrix_test

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestCellContentCannotInjectControlSequences(t *testing.T) {
	const payload = "\x1b]2;pwned\x07\x1b]52;c;cHduZWQ=\x07\x1b[?1049l\u009b2J\r\n\x08\x7f"
	graphemeAt := len([]rune(payload))
	st := utils.NewStage(t, utils.NewVT(60, 2))
	for x, r := range []rune(payload) {
		st.Buffer.SetCell(x, 0, ui.Cell{Rune: r, Width: 1, FG: ui.DefaultColor})
	}
	st.Buffer.SetCell(graphemeAt, 0, ui.Cell{Rune: 'e', Grapheme: "é\x1b]2;pwned2\x07", Width: 1, FG: ui.DefaultColor})
	st.Buffer.DrawText(0, 1, 60, "link", ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "https://x.test/\x1b]2;pwned3\x07\x1b\\é ")
	st.Frame()

	if len(st.VT.Controls) != 0 {
		t.Fatalf("the frame made the terminal execute control characters %q", st.VT.Controls)
	}
	for _, osc := range st.VT.OSCs {
		if !strings.HasPrefix(osc, "8;") {
			t.Fatalf("cell content injected OSC %q", osc)
		}
	}
	if st.VT.Title != "" {
		t.Fatalf("cell content retitled the window to %q", st.VT.Title)
	}
	if st.VT.UsedAlt {
		t.Fatal("cell content switched screens")
	}
	if got := st.VT.At(graphemeAt, 0).Str; got != "�" {
		t.Fatalf("a grapheme with embedded controls is shown as %q, want U+FFFD", got)
	}
	if got := st.VT.At(0, 1); got.Str != "l" || got.Link != "https://x.test/%1B]2;pwned3%07%1B\\%C3%A9%20" {
		t.Fatalf("link cell shows %q linking to %q", got.Str, got.Link)
	}
}

func TestTextThatWouldCombineWithANeighbouringCellIsShownInItsOwnCell(t *testing.T) {
	const prepended, vowelSign = "\u0601", "\u093e"
	tests := []struct {
		name   string
		frames []func(b *ui.Buffer)
		want   []string
	}{
		{"a prepended mark drawn before a digit",
			[]func(*ui.Buffer){func(b *ui.Buffer) { diffDrawPlain(b, 0, prepended); diffDrawPlain(b, 1, "07") }},
			[]string{prepended, "0", "7"}},
		{"a prepended mark separated from a digit by a control character",
			[]func(*ui.Buffer){func(b *ui.Buffer) { diffDrawPlain(b, 0, prepended+"\x140") }},
			[]string{prepended, "0", " "}},
		{"a vowel sign drawn after a letter",
			[]func(*ui.Buffer){func(b *ui.Buffer) { diffDrawPlain(b, 0, "क"); diffDrawPlain(b, 1, vowelSign+"!") }},
			[]string{"क", vowelSign, "!"}},
		{"a vowel sign drawn after a wide glyph",
			[]func(*ui.Buffer){func(b *ui.Buffer) { diffDrawPlain(b, 0, "世"); diffDrawPlain(b, 2, vowelSign) }},
			[]string{"世", "", vowelSign}},
		{"a vowel sign that carries an accent drawn after a letter",
			[]func(*ui.Buffer){func(b *ui.Buffer) { diffDrawPlain(b, 0, "क"); diffDrawPlain(b, 1, vowelSign+"\u0301") }},
			[]string{"क", vowelSign + "\u0301", " "}},
		// U+0E01 and U+0601 differ only above the bits the renderer remembers a rune's answer by.
		{"a prepended mark between a Thai letter and a digit",
			[]func(*ui.Buffer){func(b *ui.Buffer) {
				diffDrawPlain(b, 0, "\u0e01")
				diffDrawPlain(b, 1, prepended)
				diffDrawPlain(b, 2, "0")
			}},
			[]string{"\u0e01", prepended, "0"}},
		{"a Hangul final drawn after a vowel",
			[]func(*ui.Buffer){func(b *ui.Buffer) { diffDrawPlain(b, 0, "\u1161"); diffDrawPlain(b, 1, "\u11a8!") }},
			[]string{"\u1161", "\u11a8", "!"}},
		{"a prepended mark drawn later, before a digit that stays",
			[]func(*ui.Buffer){
				func(b *ui.Buffer) { diffDrawPlain(b, 0, "x0y") },
				func(b *ui.Buffer) { diffDrawPlain(b, 0, prepended); diffDrawPlain(b, 2, "z") },
			},
			[]string{prepended, "0", "z"}},
		{"a vowel sign drawn later, after a letter that stays",
			[]func(*ui.Buffer){
				func(b *ui.Buffer) { diffDrawPlain(b, 0, "xay") },
				func(b *ui.Buffer) { diffDrawPlain(b, 0, "z"); diffDrawPlain(b, 2, vowelSign) },
			},
			[]string{"z", "a", vowelSign}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := utils.NewStage(t, utils.NewVT(3, 1))
			for _, draw := range tt.frames {
				draw(st.Buffer)
				st.Frame()
			}
			shown := make([]string, st.VT.W)
			for x := range shown {
				shown[x] = st.VT.At(x, 0).Str
			}
			if !slices.Equal(shown, tt.want) {
				t.Fatalf("the terminal shows cells %q, want %q", shown, tt.want)
			}
		})
	}
}

func TestCellAfterTextThatCombinesWithItsNeighbourIsPositionedExplicitly(t *testing.T) {
	tests := []struct {
		name            string
		before, joining string
		next            string
	}{
		{"a vowel sign after a letter", "क", "\u093e", "\x1b[1;3H!"},
		{"a vowel sign after a wide glyph", "世", "\u093e", "\x1b[1;4H!"},
		{"a prepended mark", "x", "\u0601", "\x1b[1;3H!"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := utils.NewStage(t, utils.NewVT(6, 1))
			st.Frame()
			x := 0
			for _, text := range []string{tt.before, tt.joining, "!"} {
				x = diffDrawPlain(st.Buffer, x, text)
			}
			if out := st.Frame(); !strings.Contains(out, tt.next) {
				t.Fatalf("the cell after %q is not addressed with %q, a terminal that drew %q onto %q would misplace it: %q", tt.joining, tt.next, tt.joining, tt.before, out)
			}
		})
	}
}

func TestTextThatDoesNotCombineIsWrittenWithoutRepositioning(t *testing.T) {
	for _, text := range []string{"कख", "a世", "ab"} {
		st := utils.NewStage(t, utils.NewVT(6, 1))
		st.Frame()
		diffDrawPlain(st.Buffer, 0, text)
		if out := st.Frame(); !strings.Contains(out, text) {
			t.Errorf("%q is not written in one piece: %q", text, out)
		}
	}
}

func TestTerminalShowsEveryFrameOfRandomDrawing(t *testing.T) {
	glyphs := []string{"a", "b", " ", "世", "界", "é", "é", "👍", "❤", "─", "▀", "x", "👨‍👩‍👧", "ｱ", "Z", "\u0601", "\u093e", "🇺", "\u1100", "\u1161", "\u11a8"}
	colors := []ui.Color{ui.DefaultColor, ui.RGB(10, 20, 30), ui.RGB(200, 0, 0), ui.ANSI256(33), ui.ANSI16(3), ui.ANSI16(12)}
	attrs := []ui.TextAttr{0, ui.AttrBold, ui.AttrUnderline, ui.AttrReverse, ui.AttrDim | ui.AttrItalic, ui.AttrStrikethrough, ui.AttrCurlyUnderline}
	links := []string{"", "", "https://a", "https://b"}
	seeds := int64(300)
	if testing.Short() {
		seeds = 60
	}
	for seed := range seeds {
		r := rand.New(rand.NewSource(seed))
		pick := func(list []string) string { return list[r.Intn(len(list))] }
		color := func() ui.Color { return colors[r.Intn(len(colors))] }
		solid := func() ui.Color { return colors[1+r.Intn(len(colors)-1)] }
		w, h := 3+r.Intn(14), 1+r.Intn(5)
		st := utils.NewStage(t, utils.NewVT(w, h))
		st.Frame()
		// redrawn shows the same buffer but repaints it whole onto a new terminal for every frame.
		redrawn := utils.NewStage(t, utils.NewVT(w, h))
		redrawn.Buffer = st.Buffer
		redrawn.Frame()
		for frame := range 12 {
			at := fmt.Sprintf("seed %d frame %d", seed, frame)
			b := st.Buffer
			if frame == 0 || r.Intn(4) == 0 {
				b.Clear(color())
			}
			for range r.Intn(w * h) {
				x, y := r.Intn(w), r.Intn(h)
				switch r.Intn(9) {
				case 0:
					b.FillRect(ui.Rect{X: x, Y: y, W: 1 + r.Intn(4), H: 1 + r.Intn(2)}, solid(), ' ')
				case 1:
					b.DrawText(x, y, w, pick(glyphs)+pick(glyphs), color(), color(), color(), attrs[r.Intn(len(attrs))], pick(links))
				case 6:
					layer := ui.NewBuffer(1+r.Intn(w), 1+r.Intn(h))
					layer.ClearTransparent()
					layer.DrawText(r.Intn(layer.Width), r.Intn(layer.Height), layer.Width, pick(glyphs)+pick(glyphs), color(), solid(), ui.NoColor, 0, "")
					b.Blit(layer, x-1, y)
				case 7:
					src := ui.NewBuffer(w, h)
					src.Clear(solid())
					for range 4 {
						src.DrawText(r.Intn(w), r.Intn(h), w, pick(glyphs), color(), ui.NoColor, ui.NoColor, 0, "")
					}
					b.BlitRect(src, ui.Rect{X: x, Y: y, W: 1 + r.Intn(4), H: 1})
				case 8:
					b.PushClip(ui.Rect{X: x, Y: 0, W: 1 + r.Intn(3), H: h})
					b.DrawText(x-1, y, w, pick(glyphs)+pick(glyphs)+pick(glyphs), color(), color(), ui.NoColor, 0, "")
					b.FillRect(ui.Rect{X: x - 1, Y: y, W: 3, H: 1}, ui.RGBA(0, 0, 0, 100), 0)
					b.PopClip()
				default:
					b.DrawText(x, y, w-x, pick(glyphs), color(), color(), ui.NoColor, attrs[r.Intn(len(attrs))], "")
				}
				if bad := diffSplitWideGlyph(b); bad != "" {
					t.Fatalf("%s: a drawing operation at (%d,%d) left %s", at, x, y, bad)
				}
			}
			if r.Intn(3) == 0 {
				st.Cursor = ui.CursorRequest{Active: r.Intn(2) == 0, X: r.Intn(w), Y: r.Intn(h)}
			}
			if r.Intn(10) == 0 {
				st.Redraw()
			}
			st.Frame()
			if d := utils.DiffBuffers(st.Harness.Screen(), b); d != "" {
				t.Fatalf("%s: the frame is not what was drawn: %s", at, d)
			}
			if d := st.Mismatch(0); d != "" {
				t.Fatalf("%s: %s\nterminal:\n%s", at, d, st.VT.Text())
			}

			redrawn.VT = utils.NewVT(w, h)
			redrawn.Redraw()
			for y := range h {
				for x := range w {
					if got, want := st.VT.At(x, y), redrawn.VT.At(x, y); got.W != 0 && got.Link != want.Link {
						t.Fatalf("%s: cell (%d,%d) %q links to %q after incremental updates, to %q when the same frame is drawn onto a new terminal", at, x, y, got.Str, got.Link, want.Link)
					}
				}
			}
		}
	}
}

func TestCursorRequestMovesShapesAndHidesTheHardwareCursor(t *testing.T) {
	st := utils.NewStage(t, utils.NewVT(12, 3))
	st.Buffer.DrawText(0, 0, 12, "name: _", ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
	st.Frame()
	if st.VT.CursorVisible {
		t.Fatal("the hardware cursor is visible although nothing requested it")
	}

	for _, tc := range []struct {
		shape    ui.CursorShape
		decscusr int
	}{{ui.CursorBlock, 2}, {ui.CursorUnderline, 4}, {ui.CursorBar, 6}} {
		st.Cursor = ui.CursorRequest{Active: true, X: 6, Y: 0, Shape: tc.shape}
		st.Frame()
		if !st.VT.CursorVisible || st.VT.X != 6 || st.VT.Y != 0 || st.VT.CursorShape != tc.decscusr {
			t.Fatalf("cursor shape %d: terminal cursor visible=%v at (%d,%d) with DECSCUSR %d, want visible at (6,0) with %d",
				tc.shape, st.VT.CursorVisible, st.VT.X, st.VT.Y, st.VT.CursorShape, tc.decscusr)
		}
	}

	st.Cursor = ui.CursorRequest{Active: true, X: 40, Y: 0}
	st.Frame()
	if st.VT.CursorVisible {
		t.Fatal("a cursor requested outside the element is shown")
	}
}

func TestUnchangedFrameWritesNothing(t *testing.T) {
	st := utils.NewStage(t, utils.NewVT(20, 4))
	st.Buffer.Clear(ui.RGB(16, 16, 24))
	st.Buffer.DrawText(1, 1, 18, "steady", ui.RGB(200, 200, 200), ui.NoColor, ui.NoColor, ui.AttrBold, "https://example.com")
	if out := st.Frame(); out == "" {
		t.Fatal("the first frame wrote nothing")
	}
	if out := st.Frame(); out != "" {
		t.Fatalf("a frame identical to the previous one wrote %q", out)
	}
}

func TestSynchronizedOutputBracketsFramesOnlyWhereSupported(t *testing.T) {
	const begin, end = "\x1b[?2026h", "\x1b[?2026l"
	sync := ui.Capabilities{ColorProfile: ui.ProfileTrueColor, SyncOutput: true}
	for name, tc := range map[string]struct {
		caps ui.Capabilities
		opts []ui.Option
		want bool
	}{
		"supported":            {sync, nil, true},
		"unsupported":          {ui.Capabilities{ColorProfile: ui.ProfileTrueColor}, nil, false},
		"disabled by the app":  {sync, []ui.Option{ui.WithoutSyncOutput()}, false},
		"supported and inline": {sync, []ui.Option{ui.WithInlineMode()}, true},
	} {
		h := utils.Render(t, ui.Text("frame"), utils.WithSize(10, 2), utils.WithCapabilities(tc.caps), utils.WithRootOptions(tc.opts...))
		out := h.Terminal().TakeOutput()
		if got := strings.HasPrefix(out, begin) && strings.HasSuffix(out, end); got != tc.want {
			t.Errorf("%s: frame bracketed by a synchronized update = %v, want %v: %q", name, got, tc.want, out)
		}
		if !tc.want && (strings.Contains(out, begin) || strings.Contains(out, end)) {
			t.Errorf("%s: frame contains a synchronized update sequence: %q", name, out)
		}
	}
}

func TestSyncHoldKeepsASynchronizedUpdateOpenBetweenFrames(t *testing.T) {
	caps := ui.Capabilities{ColorProfile: ui.ProfileTrueColor, SyncOutput: true, SyncHold: true}
	h := utils.Render(t, ui.Text("one"), utils.WithSize(10, 2), utils.WithCapabilities(caps))
	first := h.Terminal().TakeOutput()
	h.ReRender(ui.Text("two"))
	second := h.Terminal().TakeOutput()
	for i, out := range []string{first, second} {
		if !strings.HasSuffix(out, "\x1b[?2026l\x1b[?2026h") {
			t.Fatalf("frame %d does not end by closing and reopening the held update: %q", i+1, out)
		}
	}
}

func TestSyncHoldIsReleasedWhenTheApplicationExits(t *testing.T) {
	caps := ui.Capabilities{ColorProfile: ui.ProfileTrueColor, SyncOutput: true, SyncHold: true}
	l := utils.Run(t, ui.Text("held"), utils.WithSize(10, 2), utils.WithCapabilities(caps))
	l.WaitText("held")
	_ = l.Stop()
	out := l.Terminal().Output()
	if opened, closed := strings.LastIndex(out, "\x1b[?2026h"), strings.LastIndex(out, "\x1b[?2026l"); opened < 0 || closed < opened {
		t.Fatalf("the application exited with a synchronized update still open: %q", out)
	}
}

func TestInlineBlockFollowsTheShellPromptOnRandomFrames(t *testing.T) {
	seeds := int64(60)
	if testing.Short() {
		seeds = 12
	}
	for seed := int64(1); seed <= seeds; seed++ {
		diffRunInlineBlock(t, seed, 120, false)
		diffRunInlineBlock(t, seed, 120, true)
	}
}

func TestInlineApplicationLeavesTheCursorBelowItsBlockOnExit(t *testing.T) {
	app := ui.Col(ui.Props{}, ui.Text("first row"), ui.Text("second row"), ui.Text("last row"))
	l := utils.Run(t, app, utils.WithSize(20, 8), utils.WithRootOptions(ui.WithInlineMode()))
	l.WaitFor(func() bool { return strings.Contains(l.Terminal().Output(), "last row") }, 0)
	_ = l.Stop()
	vt := utils.NewVT(20, 8)
	vt.TypeLine("$ run")
	vt.Feed(l.Terminal().Output())
	if vt.RowText(0) != "$ run" || vt.RowText(1) != "first row" || vt.RowText(3) != "last row" {
		t.Fatalf("the block is not below the shell line:\n%s", vt.Text())
	}
	if vt.X != 0 || vt.Y != 4 {
		t.Fatalf("after exit the cursor is at (%d,%d), want column 0 of the row below the block (row 4)", vt.X, vt.Y)
	}
	if vt.UsedAlt || vt.UsedCUP {
		t.Fatalf("an inline application used the alternate screen (%v) or absolute cursor addressing (%v)", vt.UsedAlt, vt.UsedCUP)
	}
}

func FuzzFrameShowsDrawnText(f *testing.F) {
	f.Add("hello world", uint8(0), uint8(16), uint8(4), uint8(0), false)
	f.Add("Hi世界🚀! é", uint8(2), uint8(10), uint8(3), uint8(1), true)
	f.Add("supercalifragilisticexpialidocious\n\nline2", uint8(3), uint8(20), uint8(6), uint8(2), false)
	f.Add("", uint8(1), uint8(4), uint8(2), uint8(3), true)
	f.Add("0000000000000000000\u0601\x140", uint8(0), uint8(10), uint8(4), uint8(2), false)

	f.Fuzz(func(t *testing.T, text string, modeRaw, wRaw, hRaw, profileRaw uint8, redraw bool) {
		w, h := int(wRaw%32)+1, int(hRaw%12)+1
		profile := ui.ColorProfile(profileRaw % 4)
		st := utils.NewStage(t, utils.NewVT(w, h), utils.WithCapabilities(ui.Capabilities{ColorProfile: profile}))
		st.Buffer.Clear(ui.RGB(15, 20, 30))
		st.Frame()

		for y, line := range ui.WrapText(text, w, ui.TextWrap(modeRaw%4)) {
			if y >= h {
				break
			}
			st.Buffer.DrawText(0, y, w, line, ui.RGB(200, 220, 240), ui.RGBA(40, 10, 80, 180), ui.RGB(255, 200, 0), ui.AttrBold|ui.AttrUnderline, "https://fuzz.dev")
		}
		st.Buffer.SetCell(w/2, 0, ui.Cell{Rune: 'X', Width: 1, FG: ui.RGB(255, 0, 0), BG: ui.RGB(0, 0, 0)})
		st.Buffer.SetCell(0, h-1, ui.Cell{Rune: '界', Width: 2, FG: ui.RGB(0, 255, 0), BG: ui.RGB(0, 0, 0)})
		if bad := diffSplitWideGlyph(st.Buffer); bad != "" {
			t.Fatalf("drawing left %s", bad)
		}
		if redraw {
			st.Redraw()
		}
		st.Frame()

		if d := utils.DiffBuffers(st.Harness.Screen(), st.Buffer); d != "" {
			t.Fatalf("the frame is not what was drawn: %s", d)
		}
		if profile == ui.ProfileTrueColor {
			if d := st.Mismatch(0); d != "" {
				t.Fatal(d)
			}
			return
		}
		if len(st.VT.Controls) > 0 {
			t.Fatalf("the frame made the terminal execute control characters %q", st.VT.Controls)
		}
		for y := range h {
			for x := range w {
				if want, got := st.Buffer.At(x, y), st.VT.At(x, y); want.Width != 0 && (got.Str != utils.CellGlyph(want) || got.W != int(want.Width)) {
					t.Fatalf("cell (%d,%d): terminal shows %q (w=%d), drawn %q (w=%d)", x, y, got.Str, got.W, utils.CellGlyph(want), want.Width)
				}
			}
		}
	})
}

func BenchmarkFullRedraw240x80(b *testing.B) {
	st := utils.NewStage(b, utils.NewVT(240, 80))
	st.Buffer.Clear(ui.RGB(22, 22, 30))
	for y := range 80 {
		st.Buffer.DrawText(0, y, 240, "Matrix concurrent virtual DOM TUI benchmark line with ANSI diffing", ui.RGB(192, 202, 245), ui.NoColor, ui.NoColor, ui.AttrNone, "")
	}
	st.Frame()
	b.ReportAllocs()
	for b.Loop() {
		st.Harness.Resize(240, 80)
		st.Harness.Terminal().ResetOutput()
	}
}

func TestColorToleranceSkipsSmallDriftWithoutAccumulatingError(t *testing.T) {
	st := utils.NewStage(t, utils.NewVT(4, 1), utils.WithRootOptions(ui.WithColorTolerance(4)))
	st.Buffer.SetCell(0, 0, ui.Cell{Rune: '▀', Width: 1, FG: ui.RGB(100, 100, 100), BG: ui.RGB(20, 20, 20)})
	st.Frame()

	// Drift by +3 (<= 4): must emit zero wire bytes and preserve Front at 100.
	st.Buffer.SetCell(0, 0, ui.Cell{Rune: '▀', Width: 1, FG: ui.RGB(103, 100, 100), BG: ui.RGB(20, 20, 20)})
	if out := st.Frame(); out != "" {
		t.Fatalf("drift within tolerance emitted %d bytes (%q), want 0", len(out), out)
	}
	if got := st.VT.At(0, 0).FG; got.R != 100 {
		t.Fatalf("VT cell R = %d after skipped drift, want 100", got.R)
	}

	// Drift by another +3 (total +6 > 4 from Front's 100): must flush exact 106 (no error drift).
	st.Buffer.SetCell(0, 0, ui.Cell{Rune: '▀', Width: 1, FG: ui.RGB(106, 100, 100), BG: ui.RGB(20, 20, 20)})
	if out := st.Frame(); out == "" {
		t.Fatal("cumulative drift exceeding tolerance emitted 0 bytes")
	}
	if got := st.VT.At(0, 0).FG; got.R != 106 {
		t.Fatalf("VT cell R = %d after threshold crossing, want exact 106", got.R)
	}
}

func TestMaxFrameBytesPrioritizesHighContrastAndConvergesExactly(t *testing.T) {
	const w, h = 100, 20
	st := utils.NewStage(t, utils.NewVT(w, h), utils.WithRootOptions(ui.WithMaxFrameBytes(4096)))
	for y := range h {
		for x := range w {
			st.Buffer.SetCell(x, y, ui.Cell{Rune: '▀', Width: 1, FG: ui.RGB(40, 40, 60), BG: ui.RGB(40, 40, 60)})
		}
	}
	st.Frame()

	// Subtle +8 drift across all 2,000 cells (~60 KB uncapped) plus a multi-row 4x4 bright object
	// at rows 15..18 (after 1,500+ subtle cells exceeding the 4 KiB budget).
	for y := range h {
		for x := range w {
			st.Buffer.SetCell(x, y, ui.Cell{Rune: '▀', Width: 1, FG: ui.RGB(48, 48, 68), BG: ui.RGB(48, 48, 68)})
		}
	}
	for y := 15; y <= 18; y++ {
		for x := 10; x < 14; x++ {
			st.Buffer.SetCell(x, y, ui.Cell{Rune: '▀', Width: 1, FG: ui.RGB(255, 255, 0), BG: ui.RGB(255, 255, 0)})
		}
	}

	out := st.Frame()
	if len(out) > 4600 {
		t.Fatalf("budgeted frame wrote %d bytes, want <= 4600 (budget 4096 + framing)", len(out))
	}
	// Every cell of the multi-row high-contrast object must arrive intact on frame 1 (zero tearing).
	for y := 15; y <= 18; y++ {
		for x := 10; x < 14; x++ {
			if got := st.VT.At(x, y).FG; got.R != 255 || got.G != 255 || got.B != 0 {
				t.Fatalf("high-contrast cell at (%d,%d) = %+v on first budgeted frame, want bright yellow (255,255,0)", x, y, got)
			}
		}
	}

	// Flush remaining deferred subtle rows until exact convergence.
	for range 32 {
		st.Harness.Flush()
		if st.Sync() == "" {
			break
		}
	}
	if d := st.Mismatch(0); d != "" {
		t.Fatalf("budgeted frames did not converge to exact screen: %s", d)
	}
}

// diffSplitWideGlyph describes the first cell of b that is half of a wide glyph ("" if none).
// diffDrawPlain draws s unstyled on row 0 from column x and returns the column after it.
func diffDrawPlain(b *ui.Buffer, x int, s string) int {
	return x + b.DrawText(x, 0, b.Width-x, s, ui.DefaultColor, ui.NoColor, ui.NoColor, ui.AttrNone, "")
}

func diffSplitWideGlyph(b *ui.Buffer) string {
	for y := range b.Height {
		for x := range b.Width {
			c := b.At(x, y)
			switch {
			case c.Width == 2 && (x+1 >= b.Width || b.At(x+1, y).Width != 0):
				return fmt.Sprintf("cell (%d,%d) %q as the left half of a wide glyph without its right half", x, y, utils.CellGlyph(c))
			case c.Width == 0 && (c.FG.IsSet() || c.BG.IsSet()) && (x == 0 || b.At(x-1, y).Width != 2):
				return fmt.Sprintf("cell (%d,%d) as the right half of a wide glyph without its left half", x, y)
			}
		}
	}
	return ""
}

type diffInlineImage struct {
	rect     ui.Rect
	protocol ui.GraphicsMode
	shade    uint8
}

// diffInlineBlock is an inline application together with the model of where its block must be on
// the terminal.
type diffInlineBlock struct {
	*utils.Stage
	images []diffInlineImage

	top   int            // scrollback-absolute row of the block's first row
	shell map[int]string // shell lines above the block, by scrollback-absolute row
}

// begin records that a block starts at the terminal's cursor row, below what the shell printed.
func (b *diffInlineBlock) begin() {
	b.top = b.VT.Y + b.VT.Scrolled
	b.shell = map[int]string{}
	for y := range b.VT.Y {
		b.shell[y+b.VT.Scrolled] = b.VT.RowText(y)
	}
}

func (b *diffInlineBlock) drawImages(frame *ui.Buffer, rect ui.Rect) {
	for i, img := range b.images {
		pb := ui.NewPixelBuffer(4, 4)
		pb.Clear(ui.RGB(img.shade, uint8(40*i), 200))
		frame.DrawImageWithID(uint32(10+i), ui.Rect{X: rect.X + img.rect.X, Y: rect.Y + img.rect.Y, W: img.rect.W, H: img.rect.H}, pb, img.protocol)
	}
}

// resizeBuffer gives the block a w x h buffer holding what fits of the old one.
func (b *diffInlineBlock) resizeBuffer(w, h int) {
	next := ui.NewBuffer(w, h)
	next.Blit(b.Buffer, 0, 0)
	b.Buffer = next
}

var diffInlinePalette = []ui.Color{ui.DefaultColor, ui.RGB(200, 30, 30), ui.RGB(30, 200, 30), ui.ANSI256(33)}

func (b *diffInlineBlock) scribble(rng *rand.Rand, n int) {
	color := func() ui.Color { return diffInlinePalette[rng.Intn(len(diffInlinePalette))] }
	for range n {
		x, y := rng.Intn(b.Buffer.Width), rng.Intn(b.Buffer.Height)
		switch rng.Intn(7) {
		case 0:
			b.Buffer.SetCell(x, y, ui.Cell{Rune: ' ', Width: 1, FG: ui.DefaultColor, BG: ui.DefaultColor})
		case 1:
			b.Buffer.SetCell(x, y, ui.Cell{Rune: '中', Width: 2, FG: color(), BG: color()})
		case 2:
			b.Buffer.DrawText(x, y, 1, string(rune('a'+rng.Intn(26))), color(), color(), ui.NoColor, 0, fmt.Sprintf("https://e.x/%d", rng.Intn(3)))
		default:
			b.Buffer.SetCell(x, y, ui.Cell{Rune: rune('a' + rng.Intn(26)), Width: 1, FG: color(), BG: color()})
		}
	}
}

// moveAfterResize moves the model along with what the terminal emulator did to the rows on
// screen when its window was resized.
func (b *diffInlineBlock) moveAfterResize() {
	for row, line := range b.shell {
		b.shell[row] = strings.TrimRight(ui.Truncate(line, b.VT.W, ""), " ")
	}
	if b.VT.KeepBottom {
		// The emulator kept the cursor's row in view, so the block is wherever the cursor is.
		b.top = max(0, b.VT.Y-b.cursorRow()) + b.VT.Scrolled
		return
	}
	b.top = max(b.top, b.VT.Scrolled)
}

// cursorRow returns the block row the last frame left the terminal cursor on: the row of the
// shown cursor, or the block's last row where a hidden cursor is parked.
func (b *diffInlineBlock) cursorRow() int {
	if b.ShowsCursor() {
		return b.Cursor.Y
	}
	return b.Harness.Screen().Height - 1
}

// diverges describes how the terminal differs from the model of the block ("" if it does not).
func (b *diffInlineBlock) diverges() string {
	vt, frame := b.VT, b.Harness.Screen()
	top := b.top - vt.Scrolled
	dump := func() string {
		var sb strings.Builder
		for y := range vt.H {
			mark := "  "
			if y == vt.Y {
				mark = "> "
			}
			fmt.Fprintf(&sb, "%s%d |%s|\n", mark, y, vt.RowText(y))
		}
		return sb.String()
	}
	switch {
	case vt.UsedCUP:
		return "an inline frame used absolute cursor addressing"
	case vt.UsedAlt:
		return "an inline frame entered the alternate screen"
	case top < 0 || top+frame.Height > vt.H:
		return fmt.Sprintf("block rows [%d,%d) are not on the %d-row screen\n%s", top, top+frame.Height, vt.H, dump())
	}
	for y := range top {
		if want, ok := b.shell[y+vt.Scrolled]; ok && vt.RowText(y) != want {
			return fmt.Sprintf("shell line on screen row %d changed to %q, want %q\n%s", y, vt.RowText(y), want, dump())
		}
	}
	for y := top + frame.Height; y < vt.H; y++ {
		if row := vt.RowText(y); row != "" {
			return fmt.Sprintf("screen row %d below the %d-row block is not blank: %q\n%s", y, frame.Height, row, dump())
		}
	}
	if d := b.Mismatch(top); d != "" {
		return d + "\n" + dump()
	}
	if want := top + frame.Height - 1; !b.ShowsCursor() && vt.Y != want {
		return fmt.Sprintf("the hidden cursor is parked on screen row %d, want the block's last row %d\n%s", vt.Y, want, dump())
	}
	return ""
}

// diffRunInlineBlock drives an inline application through random frames, block-height changes,
// window resizes (noticed at once or late), redraws and suspend/resume cycles, and after every
// frame holds the terminal to the model of an inline block: it sits where the shell left the
// cursor, the shell's lines above it are untouched, nothing is drawn below it, its cells are the
// rendered frame, and the cursor is parked on its last row unless the application shows it.
func diffRunInlineBlock(t *testing.T, seed int64, steps int, keepBottom bool) {
	t.Helper()
	rng := rand.New(rand.NewSource(seed))
	w, h := 4+rng.Intn(9), 2+rng.Intn(8)
	vt := utils.NewVT(w, h)
	vt.KeepBottom = keepBottom
	typeShellLines := func(n int, tag string) {
		for i := range n {
			vt.TypeLine(fmt.Sprintf("$ %s%d", tag, i))
		}
	}
	typeShellLines(rng.Intn(h+2), "l")

	caps := ui.Capabilities{
		ColorProfile: ui.ProfileTrueColor, KittyGraphics: true, Sixel: true, CellWidthPx: 2, CellHeightPx: 2,
		SyncOutput: rng.Intn(2) == 0,
	}
	caps.SyncHold = caps.SyncOutput && rng.Intn(3) == 0
	blk := &diffInlineBlock{Stage: utils.NewStage(t, vt, utils.WithCapabilities(caps), utils.WithRootOptions(ui.WithInlineMode()))}
	blk.Draw = blk.drawImages
	blk.Buffer = ui.NewBuffer(w, 1+rng.Intn(h))
	blk.begin()
	blk.scribble(rng, w*blk.Buffer.Height)
	blk.Frame()

	for step := range steps {
		at := fmt.Sprintf("seed %d step %d (keepBottom=%v, terminal %dx%d, block %d rows)", seed, step, keepBottom, vt.W, vt.H, blk.Buffer.Height)
		switch op := rng.Intn(14); {
		case op == 0:
			blk.resizeBuffer(vt.W, 1+rng.Intn(vt.H))
			blk.scribble(rng, rng.Intn(vt.W*blk.Buffer.Height+1))
		case op == 1:
			blk.Redraw()
		case op == 2:
			nw, nh := 4+rng.Intn(9), 2+rng.Intn(8)
			vt.Resize(nw, nh)
			blk.moveAfterResize()
			blk.resizeBuffer(nw, max(1, min(blk.Buffer.Height+rng.Intn(3)-1, nh)))
			blk.scribble(rng, rng.Intn(nw*blk.Buffer.Height+1))
			blk.Harness.Resize(nw, nh)
		case op == 3:
			nw, nh := vt.W+rng.Intn(3), blk.Harness.Screen().Height+rng.Intn(4)
			vt.Resize(nw, nh)
			for range rng.Intn(3) {
				blk.scribble(rng, 1+rng.Intn(4))
				blk.Frame()
				if want := blk.top - vt.Scrolled + blk.cursorRow(); !keepBottom && vt.Y != want {
					t.Fatalf("%s: a frame drawn before the application learned of a resize left the cursor on screen row %d, want %d", at, vt.Y, want)
				}
			}
			blk.moveAfterResize()
			blk.resizeBuffer(nw, max(1, min(blk.Buffer.Height+rng.Intn(3)-1, nh)))
			blk.scribble(rng, rng.Intn(nw*blk.Buffer.Height+1))
			blk.Harness.Resize(nw, nh)
		case op == 4:
			// Suspend: the terminal driver returns to the row saved by the last frame and the
			// shell prints below the block. Resume starts a new block at the cursor.
			vt.Feed("\x1b8\r\n")
			typeShellLines(rng.Intn(3), fmt.Sprintf("s%d-", step))
			blk.begin()
			blk.Harness.Dispatch(ui.ResizeEvent{Width: vt.W, Height: vt.H, Resumed: true})
		case op == 5:
			blk.Cursor = ui.CursorRequest{Active: rng.Intn(3) > 0, X: rng.Intn(vt.W + 1), Y: rng.Intn(blk.Buffer.Height + 1), Shape: ui.CursorShape(rng.Intn(3))}
		case op == 6:
			blk.images = blk.images[:0]
			for range rng.Intn(3) {
				x, y := rng.Intn(vt.W), rng.Intn(blk.Buffer.Height)
				blk.images = append(blk.images, diffInlineImage{
					rect:     ui.Rect{X: x, Y: y, W: 1 + rng.Intn(vt.W-x), H: 1 + rng.Intn(blk.Buffer.Height-y)},
					protocol: []ui.GraphicsMode{ui.GraphicsKitty, ui.GraphicsSixel}[rng.Intn(2)],
					shade:    uint8(rng.Intn(4) * 80),
				})
			}
		case op <= 8:
		default:
			blk.scribble(rng, 1+rng.Intn(4))
		}
		blk.Frame()
		if d := blk.diverges(); d != "" {
			t.Fatalf("%s: %s", at, d)
		}
	}
}

func TestDiffSextantConsecutiveCellsEmitNoRedundantCursorMoves(t *testing.T) {
	const cols = 20
	st := utils.NewStage(t, utils.NewVT(cols, 2))
	fg, bg := ui.RGB(200, 100, 50), ui.RGB(20, 30, 40)
	for x := range cols {
		st.Buffer.SetCell(x, 0, ui.Cell{
			Rune:  rune(0x1FB00 + x),
			Width: 1,
			FG:    fg,
			BG:    bg,
		})
	}
	raw := st.Frame()

	for x := range cols {
		want := string(rune(0x1FB00 + x))
		if got := st.VT.At(x, 0).Str; got != want {
			t.Fatalf("cell (%d,0) = %q, want %q", x, got, want)
		}
	}
	for col := 2; col <= cols; col++ {
		seq := fmt.Sprintf("\x1b[1;%dH", col)
		if strings.Contains(raw, seq) {
			t.Fatalf("consecutive sextant cells emitted redundant cursor move %q in %q", seq, raw)
		}
	}
}
