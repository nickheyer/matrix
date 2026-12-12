package matrix_test

import (
	"fmt"
	"strings"
	"testing"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestBlitHalfBlockPacksTwoVerticalPixelsIntoEachCell(t *testing.T) {
	bg := ui.RGB(10, 10, 10)
	buf := blitTarget(4, 2, bg)
	pb := ui.NewPixelBuffer(4, 4)
	pb.SetPixel(0, 0, blitRed)
	pb.SetPixel(0, 1, blitBlue)
	pb.SetPixel(1, 0, blitGreen)
	pb.SetPixel(1, 1, blitGreen)
	pb.SetPixel(2, 1, blitYellow)
	buf.BlitHalfBlock(ui.Rect{W: 4, H: 2}, pb)

	expectBlitCell(t, buf, 0, 0, '▀', blitRed, blitBlue)
	expectBlitCell(t, buf, 1, 0, ' ', blitGreen, blitGreen)
	expectBlitCell(t, buf, 2, 0, '▄', blitYellow, bg)
	expectBlitCell(t, buf, 3, 0, ' ', ui.DefaultColor, bg)
	for x := range 4 {
		expectBlitCell(t, buf, x, 1, ' ', ui.DefaultColor, bg)
	}
}

func TestBlitHalfBlockBlendsTranslucentPixelsOverTheCellBackground(t *testing.T) {
	halfRed := ui.RGBA(255, 0, 0, 128)
	redOverBlue := ui.RGB(128, 0, 127)
	greenOverBlue := ui.RGB(0, 128, 127)
	cases := []struct {
		name        string
		top, bottom ui.Color
		glyph       rune
		fg, bg      ui.Color
	}{
		{"translucent top over a transparent bottom", halfRed, ui.NoColor, '▀', redOverBlue, blitBlue},
		{"transparent top over a translucent bottom", ui.NoColor, halfRed, '▄', redOverBlue, blitBlue},
		{"two equal translucent halves", halfRed, halfRed, ' ', redOverBlue, redOverBlue},
		{"two different translucent halves", halfRed, ui.RGBA(0, 255, 0, 128), '▀', redOverBlue, greenOverBlue},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf := blitTarget(1, 1, blitBlue)
			pb := ui.NewPixelBuffer(1, 2)
			pb.SetPixel(0, 0, tc.top)
			pb.SetPixel(0, 1, tc.bottom)
			buf.BlitHalfBlock(ui.Rect{W: 1, H: 1}, pb)
			expectBlitCell(t, buf, 0, 0, tc.glyph, tc.fg, tc.bg)
		})
	}
}

func TestBlitHalfBlockAveragesALargerImageIntoEachHalf(t *testing.T) {
	buf := blitTarget(1, 1, blitBlack)
	pb := ui.NewPixelBuffer(2, 4)
	pb.FillRect(0, 0, 2, 1, blitRed)
	pb.FillRect(0, 1, 2, 1, blitBlue)
	pb.FillRect(0, 2, 2, 2, blitGreen)
	buf.BlitHalfBlock(ui.Rect{W: 1, H: 1}, pb)
	expectBlitCell(t, buf, 0, 0, '▀', ui.RGB(128, 0, 128), blitGreen)
}

func TestBlitQuadrantPaintsTheTopLeftSubpixelWithTheBackgroundColor(t *testing.T) {
	buf := blitTarget(1, 1, blitBlack)
	pb := ui.NewPixelBuffer(2, 2)
	pb.Clear(blitBlack)
	pb.SetPixel(0, 0, blitWhite)
	buf.BlitQuadrant(ui.Rect{W: 1, H: 1}, pb)
	expectBlitCell(t, buf, 0, 0, '▟', blitBlack, blitWhite)
}

func TestBlitQuadrantReproducesEveryTwoColorPattern(t *testing.T) {
	quadrantMasks := map[rune]uint8{
		' ': 0, '▘': 1, '▝': 2, '▀': 3, '▖': 4, '▌': 5, '▞': 6, '▛': 7,
		'▗': 8, '▚': 9, '▐': 10, '▜': 11, '▄': 12, '▙': 13, '▟': 14, '█': 15,
	}
	for pattern := range uint8(16) {
		buf := blitTarget(1, 1, blitBlue)
		buf.BlitQuadrant(ui.Rect{W: 1, H: 1}, blitPattern(2, 2, pattern))
		cell := buf.At(0, 0)
		mask, ok := quadrantMasks[cell.Rune]
		if !ok {
			t.Fatalf("pattern %04b drew %q, which is not a quadrant glyph", pattern, cell.Rune)
		}
		if got, want := blitSubcellColors(cell, mask, 4), blitPatternColors(pattern, 4); got != want {
			t.Errorf("pattern %04b drew %q fg %v bg %v, which shows %s, want %s", pattern, cell.Rune, cell.FG, cell.BG, got, want)
		}
	}
}

func TestBlitQuadrantClustersMoreThanTwoColorsAroundTheMostDistantPair(t *testing.T) {
	buf := blitTarget(1, 1, blitBlue)
	pb := ui.NewPixelBuffer(2, 2)
	pb.SetPixel(0, 0, blitWhite)
	pb.SetPixel(1, 0, ui.RGB(200, 200, 200))
	pb.SetPixel(0, 1, blitBlack)
	pb.SetPixel(1, 1, ui.RGB(50, 50, 50))
	buf.BlitQuadrant(ui.Rect{W: 1, H: 1}, pb)
	expectBlitCell(t, buf, 0, 0, '▄', ui.RGB(25, 25, 25), ui.RGB(228, 228, 228))
}

func TestBlitSextantReproducesEveryTwoColorPattern(t *testing.T) {
	type rendering struct {
		glyph  rune
		fg, bg ui.Color
	}
	drawn := make(map[uint8]rendering, 64)
	for pattern := range uint8(64) {
		buf := blitTarget(1, 1, blitBlue)
		buf.BlitSextant(ui.Rect{W: 1, H: 1}, blitPattern(2, 3, pattern))
		cell := buf.At(0, 0)
		mask, ok := blitSextantMask(cell.Rune)
		if !ok {
			t.Fatalf("pattern %06b drew %q, which is not a sextant glyph", pattern, cell.Rune)
		}
		if got, want := blitSubcellColors(cell, mask, 6), blitPatternColors(pattern, 6); got != want {
			t.Errorf("pattern %06b drew %U fg %v bg %v, which shows %s, want %s", pattern, cell.Rune, cell.FG, cell.BG, got, want)
		}
		drawn[pattern] = rendering{cell.Rune, cell.FG, cell.BG}
	}

	seen := make(map[rendering]uint8, 64)
	for pattern, r := range drawn {
		if prev, dup := seen[r]; dup {
			t.Errorf("patterns %06b and %06b both drew %U fg %v bg %v", prev, pattern, r.glyph, r.fg, r.bg)
		}
		seen[r] = pattern
		if pattern == 0 || pattern == 0x3F {
			continue
		}
		// The top-left subpixel always takes the background color, so a two-color pattern and
		// its complement share one glyph with the colors swapped.
		if comp := drawn[^pattern&0x3F]; comp.glyph != r.glyph || comp.fg != r.bg || comp.bg != r.fg {
			t.Errorf("pattern %06b drew %U %v/%v but its complement drew %U %v/%v", pattern, r.glyph, r.fg, r.bg, comp.glyph, comp.fg, comp.bg)
		}
	}
}

func TestBlitSextantSpecialGlyphs(t *testing.T) {
	cases := []struct {
		name    string
		pattern uint8
		glyph   rune
		fg, bg  ui.Color
	}{
		{"all lit", 0x3F, ' ', blitWhite, blitWhite},
		{"all dark", 0x00, ' ', blitBlack, blitBlack},
		{"left column", 0x15, '▐', blitBlack, blitWhite},
		{"right column", 0x2A, '▐', blitWhite, blitBlack},
		{"top-left only", 0x01, '\U0001FB3B', blitBlack, blitWhite},
		{"top-right only", 0x02, '\U0001FB01', blitWhite, blitBlack},
		{"bottom-right only", 0x20, '\U0001FB1E', blitWhite, blitBlack},
		{"top row", 0x03, '\U0001FB39', blitBlack, blitWhite},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf := blitTarget(1, 1, blitBlue)
			buf.BlitSextant(ui.Rect{W: 1, H: 1}, blitPattern(2, 3, tc.pattern))
			expectBlitCell(t, buf, 0, 0, tc.glyph, tc.fg, tc.bg)
		})
	}
}

func TestBlitSextantUsesTheLeftHalfBlockWhenAMidtoneJoinsTheDarkColumn(t *testing.T) {
	buf := blitTarget(1, 1, blitBlue)
	pb := ui.NewPixelBuffer(2, 3)
	pb.Clear(blitWhite)
	pb.SetPixel(0, 0, ui.RGB(60, 60, 60))
	pb.SetPixel(0, 1, blitBlack)
	pb.SetPixel(0, 2, blitBlack)
	buf.BlitSextant(ui.Rect{W: 1, H: 1}, pb)
	expectBlitCell(t, buf, 0, 0, '▌', ui.RGB(20, 20, 20), blitWhite)
}

func TestQuadrantAndSextantBlitsShowTheCellBackgroundThroughTransparentPixels(t *testing.T) {
	assumedDark, assumedLight := ui.RGB(18, 20, 28), ui.RGB(250, 250, 250)
	cases := []struct {
		name              string
		caps              ui.Capabilities
		first, second     ui.Color // the top-left and the top-right pixel
		last              ui.Color // the bottom-right pixel
		quadrant, sextant rune
		fg, bg            ui.Color
	}{
		{name: "a dot in the first pixel", first: blitWhite,
			quadrant: '▘', sextant: '\U0001FB00', fg: blitWhite, bg: ui.DefaultColor},
		{name: "a dot in the last pixel", last: blitWhite,
			quadrant: '▗', sextant: '\U0001FB1E', fg: blitWhite, bg: ui.DefaultColor},
		{name: "a dot of the color a dark terminal is assumed to have", first: assumedDark,
			quadrant: '▘', sextant: '\U0001FB00', fg: assumedDark, bg: ui.DefaultColor},
		{name: "on a light terminal, transparent pixels pair up with the light pixel",
			caps: ui.Capabilities{HasBackground: true}, first: blitBlack, second: assumedLight,
			quadrant: '▟', sextant: '\U0001FB3B', fg: assumedLight, bg: blitBlack},
	}
	for _, tc := range cases {
		for _, blitter := range []struct {
			name  string
			blit  func(*ui.Buffer, ui.Rect, *ui.PixelBuffer)
			w, h  int
			glyph rune
		}{
			{"BlitQuadrant", (*ui.Buffer).BlitQuadrant, 2, 2, tc.quadrant},
			{"BlitSextant", (*ui.Buffer).BlitSextant, 2, 3, tc.sextant},
		} {
			t.Run(blitter.name+"/"+tc.name, func(t *testing.T) {
				buf := blitTarget(1, 1, ui.DefaultColor)
				buf.Caps = tc.caps
				pb := ui.NewPixelBuffer(blitter.w, blitter.h)
				pb.SetPixel(0, 0, tc.first)
				pb.SetPixel(1, 0, tc.second)
				pb.SetPixel(blitter.w-1, blitter.h-1, tc.last)
				blitter.blit(buf, ui.Rect{W: 1, H: 1}, pb)
				expectBlitCell(t, buf, 0, 0, blitter.glyph, tc.fg, tc.bg)
			})
		}
	}
}

func TestBlitBrailleLightsOneDotPerPixelAndKeepsTheBackground(t *testing.T) {
	bg := ui.RGB(10, 10, 10)
	buf := blitTarget(1, 1, bg)
	pb := ui.NewPixelBuffer(2, 4)
	pb.SetPixel(0, 0, blitWhite)
	pb.SetPixel(1, 3, blitWhite)
	buf.BlitBraille(ui.Rect{W: 1, H: 1}, pb)
	expectBlitCell(t, buf, 0, 0, '⢁', blitWhite, bg)
}

func TestBlitBrailleMapsEachPixelToItsBrailleDot(t *testing.T) {
	dots := [4][2]rune{
		{'⠁', '⠈'},
		{'⠂', '⠐'},
		{'⠄', '⠠'},
		{'⡀', '⢀'},
	}
	for y, row := range dots {
		for x, want := range row {
			buf := blitTarget(1, 1, blitBlack)
			pb := ui.NewPixelBuffer(2, 4)
			pb.SetPixel(x, y, blitWhite)
			buf.BlitBraille(ui.Rect{W: 1, H: 1}, pb)
			if got := buf.At(0, 0).Rune; got != want {
				t.Errorf("pixel (%d,%d) drew %U, want %U", x, y, got, want)
			}
		}
	}
}

func TestBlitBrailleLightsOnlyPixelsThatStandOut(t *testing.T) {
	bg := ui.RGB(10, 10, 10)
	cases := []struct {
		name   string
		cellBG ui.Color
		pixel  ui.Color
		glyph  rune
	}{
		{"distinct color", bg, ui.RGB(30, 10, 10), '⠁'},
		{"too close to the background", bg, ui.RGB(29, 10, 10), ' '},
		{"mostly transparent", bg, ui.RGBA(255, 255, 255, 63), ' '},
		{"translucent enough", bg, ui.RGBA(255, 255, 255, 64), '⠁'},
		{"same as a default background", ui.DefaultColor, blitBlack, '⠁'},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf := blitTarget(1, 1, tc.cellBG)
			pb := ui.NewPixelBuffer(2, 4)
			pb.SetPixel(0, 0, tc.pixel)
			buf.BlitBraille(ui.Rect{W: 1, H: 1}, pb)
			if got := buf.At(0, 0).Rune; got != tc.glyph {
				t.Fatalf("drew %U, want %U", got, tc.glyph)
			}
		})
	}
}

func TestBlitBrailleColorsTheGlyphWithTheAverageOfItsLitPixels(t *testing.T) {
	buf := blitTarget(1, 1, blitBlack)
	pb := ui.NewPixelBuffer(2, 4)
	pb.SetPixel(0, 0, blitRed)
	pb.SetPixel(1, 0, blitBlue)
	buf.BlitBraille(ui.Rect{W: 1, H: 1}, pb)
	expectBlitCell(t, buf, 0, 0, '⠉', ui.RGB(128, 0, 128), blitBlack)
}

func TestBlitASCIIPicksAGlyphByLuminance(t *testing.T) {
	cases := []struct {
		pixel ui.Color
		glyph rune
		fg    ui.Color
	}{
		{blitBlack, ' ', blitBlack},
		{ui.RGB(0, 0, 255), '.', blitBlue},
		{ui.RGB(255, 0, 0), ':', blitRed},
		{ui.RGB(128, 128, 128), '=', ui.RGB(128, 128, 128)},
		{ui.RGB(0, 255, 0), '+', blitGreen},
		{blitWhite, '@', blitWhite},
		{ui.RGBA(255, 255, 255, 128), '=', ui.RGB(128, 128, 128)},
	}
	for _, tc := range cases {
		t.Run(tc.pixel.String(), func(t *testing.T) {
			buf := blitTarget(1, 1, blitBlack)
			pb := ui.NewPixelBuffer(1, 1)
			pb.SetPixel(0, 0, tc.pixel)
			buf.BlitASCII(ui.Rect{W: 1, H: 1}, pb)
			expectBlitCell(t, buf, 0, 0, tc.glyph, tc.fg, blitBlack)
		})
	}
}

func TestBlitASCIISkipsMostlyTransparentPixels(t *testing.T) {
	buf := blitTarget(1, 1, blitBlue)
	pb := ui.NewPixelBuffer(1, 1)
	pb.SetPixel(0, 0, ui.RGBA(255, 255, 255, 63))
	buf.BlitASCII(ui.Rect{W: 1, H: 1}, pb)
	expectBlitCell(t, buf, 0, 0, ' ', ui.DefaultColor, blitBlue)
}

func TestBlitASCIIStretchesASmallerImage(t *testing.T) {
	buf := blitTarget(3, 1, blitBlack)
	pb := ui.NewPixelBuffer(1, 1)
	pb.SetPixel(0, 0, blitWhite)
	buf.BlitASCII(ui.Rect{W: 3, H: 1}, pb)
	if got := buf.PlainText(); got != "@@@" {
		t.Fatalf("a 1x1 white image stretched over 3 cells drew %q, want %q", got, "@@@")
	}
}

func TestBlittersLeaveCellsAloneWithoutPixelsToDraw(t *testing.T) {
	transparent := ui.NewPixelBuffer(2, 4)
	opaque := ui.NewPixelBuffer(2, 4)
	opaque.Clear(blitWhite)
	cases := []struct {
		name string
		rect ui.Rect
		pb   *ui.PixelBuffer
	}{
		{"nil image", ui.Rect{W: 2, H: 1}, nil},
		{"empty image", ui.Rect{W: 2, H: 1}, ui.NewPixelBuffer(0, 0)},
		{"fully transparent image", ui.Rect{W: 2, H: 1}, transparent},
		{"empty rectangle", ui.Rect{W: 0, H: 1}, opaque},
		{"rectangle outside the buffer", ui.Rect{X: 5, Y: 5, W: 2, H: 1}, opaque},
	}
	for blitter, blit := range blitters() {
		for _, tc := range cases {
			buf := blitTarget(2, 1, blitBlue)
			blit(buf, tc.rect, tc.pb)
			for x := range 2 {
				if c := buf.At(x, 0); c.Rune != ' ' || c.BG != blitBlue {
					t.Errorf("%s with %s changed cell (%d,0) to %q bg %v", blitter, tc.name, x, c.Rune, c.BG)
				}
			}
		}
	}
}

func TestBlittersDrawOnlyInsideTheClip(t *testing.T) {
	pb := ui.NewPixelBuffer(4, 4)
	pb.Clear(blitWhite)
	for blitter, blit := range blitters() {
		buf := blitTarget(2, 1, blitBlue)
		buf.PushClip(ui.Rect{W: 1, H: 1})
		blit(buf, ui.Rect{W: 2, H: 1}, pb)
		buf.PopClip()
		if c := buf.At(0, 0); c.Rune == ' ' && c.BG == blitBlue {
			t.Errorf("%s left the clipped-in cell (0,0) untouched", blitter)
		}
		if c := buf.At(1, 0); c.Rune != ' ' || c.BG != blitBlue {
			t.Errorf("%s drew %q bg %v outside the clip at (1,0)", blitter, c.Rune, c.BG)
		}
	}
}

func blitters() map[string]func(*ui.Buffer, ui.Rect, *ui.PixelBuffer) {
	return map[string]func(*ui.Buffer, ui.Rect, *ui.PixelBuffer){
		"BlitHalfBlock": (*ui.Buffer).BlitHalfBlock,
		"BlitQuadrant":  (*ui.Buffer).BlitQuadrant,
		"BlitSextant":   (*ui.Buffer).BlitSextant,
		"BlitBraille":   (*ui.Buffer).BlitBraille,
		"BlitASCII":     (*ui.Buffer).BlitASCII,
	}
}

func blitTarget(w, h int, bg ui.Color) *ui.Buffer {
	buf := ui.NewBuffer(w, h)
	buf.Clear(bg)
	return buf
}

func expectBlitCell(t *testing.T, buf *ui.Buffer, x, y int, glyph rune, fg, bg ui.Color) {
	t.Helper()
	if c := buf.At(x, y); c.Rune != glyph || c.FG != fg || c.BG != bg {
		t.Errorf("cell (%d,%d) = %q fg %v bg %v, want %q fg %v bg %v", x, y, c.Rune, c.FG, c.BG, glyph, fg, bg)
	}
}

// blitPattern returns a w x h image whose pixel i (row-major) is white when bit i of pattern is set
// and black otherwise.
func blitPattern(w, h int, pattern uint8) *ui.PixelBuffer {
	pb := ui.NewPixelBuffer(w, h)
	for i := range w * h {
		c := blitBlack
		if pattern&(1<<i) != 0 {
			c = blitWhite
		}
		pb.SetPixel(i%w, i/w, c)
	}
	return pb
}

func blitPatternColors(pattern uint8, n int) string {
	var s string
	for i := range n {
		if pattern&(1<<i) != 0 {
			s += "W"
		} else {
			s += "B"
		}
	}
	return s
}

// blitSubcellColors describes the subpixels a glyph cell shows, in the notation of
// blitPatternColors: a subpixel covered by the glyph shows FG, the rest show BG.
func blitSubcellColors(cell ui.Cell, mask uint8, n int) string {
	name := func(c ui.Color) string {
		switch c {
		case blitWhite:
			return "W"
		case blitBlack:
			return "B"
		}
		return fmt.Sprintf("(%v)", c)
	}
	var s string
	for i := range n {
		if mask&(1<<i) != 0 {
			s += name(cell.FG)
		} else {
			s += name(cell.BG)
		}
	}
	return s
}

// blitSextantMask decodes a sextant glyph into its 6-bit cell mask (bit 0 top-left, bit 5
// bottom-right). Unicode lists the sextants U+1FB00..U+1FB3B in mask order 1..62, skipping the
// masks of the empty, left-half, right-half and full blocks, which already had glyphs.
func blitSextantMask(r rune) (uint8, bool) {
	switch r {
	case ' ':
		return 0, true
	case '▌':
		return 0x15, true
	case '▐':
		return 0x2A, true
	case '█':
		return 0x3F, true
	}
	if r < 0x1FB00 || r > 0x1FB3B {
		return 0, false
	}
	m := uint8(r-0x1FB00) + 1
	if m >= 0x15 {
		m++
	}
	if m >= 0x2A {
		m++
	}
	return m, true
}

var (
	blitBlack  = ui.RGB(0, 0, 0)
	blitWhite  = ui.RGB(255, 255, 255)
	blitRed    = ui.RGB(255, 0, 0)
	blitGreen  = ui.RGB(0, 255, 0)
	blitBlue   = ui.RGB(0, 0, 255)
	blitYellow = ui.RGB(255, 255, 0)
)

func TestBlitQualityControlsUniformQuantizationGenerically(t *testing.T) {
	const cols, rows = 48, 10
	pb := ui.NewPixelBuffer(cols, rows*2)
	for y := range pb.Height {
		for x := range pb.Width {
			// Dark-to-mid gradient covering the 0..95 range where uneven palettes would band or checker.
			r := uint8((x * 95) / (pb.Width - 1))
			g := uint8((y * 95) / (pb.Height - 1))
			b := uint8(((x + y) * 95) / (pb.Width + pb.Height - 2))
			pb.SetPixel(x, y, ui.RGB(r, g, b))
		}
	}

	renderWire := func(q ui.BlitQuality, inVSCode bool) (*ui.Buffer, string) {
		caps := ui.Capabilities{
			ColorProfile: ui.ProfileTrueColor,
			InVSCode:     inVSCode,
		}
		st := utils.NewStage(t, utils.NewVT(cols, rows), utils.WithCapabilities(caps), utils.WithRootOptions(ui.WithBlitQuality(q)))
		st.Buffer.Caps = caps
		st.Buffer.BlitQuality = q
		st.Buffer.BlitHalfBlock(ui.Rect{W: cols, H: rows}, pb)
		return st.Buffer, st.Frame()
	}

	exactBuf, exactWire := renderWire(ui.BlitExact, false)
	// BlitDefault with InVSCode=true must behave identically to BlitExact (no hidden terminal coupling).
	defaultVSCodeBuf, _ := renderWire(ui.BlitDefault, true)
	for y := range rows {
		for x := range cols {
			if exactBuf.At(x, y) != defaultVSCodeBuf.At(x, y) {
				t.Fatalf("BlitDefault with InVSCode=true diverged from BlitExact at (%d,%d): got %+v, want %+v",
					x, y, defaultVSCodeBuf.At(x, y), exactBuf.At(x, y))
			}
		}
	}

	for _, tc := range []struct {
		name      string
		quality   ui.BlitQuality
		edgeTolU8 uint8
	}{
		{"balanced", ui.BlitBalanced, 9},
		{"compact", ui.BlitCompact, 19},
	} {
		t.Run(tc.name, func(t *testing.T) {
			qBuf, qWire := renderWire(tc.quality, false)
			for y := range rows {
				var prevR uint8
				for x := range cols {
					nc := exactBuf.At(x, y)
					qc := qBuf.At(x, y)
					if !strings.HasPrefix(qc.FG.String(), "#") || !strings.HasPrefix(qc.BG.String(), "#") {
						t.Fatalf("quality %s cell (%d,%d) = fg %v bg %v, want uniform TrueColor RGB", tc.name, x, y, qc.FG, qc.BG)
					}
					nr, ng, nb := nc.FG.ResolveRGB()
					qr, qg, qb := qc.FG.ResolveRGB()
					if absDiffU8(nr, qr) > 6 || absDiffU8(ng, qg) > 6 || absDiffU8(nb, qb) > 6 {
						t.Fatalf("quality %s cell (%d,%d) quantized (%d,%d,%d) too far from (%d,%d,%d) (max err 6)",
							tc.name, x, y, qr, qg, qb, nr, ng, nb)
					}
					if qc.Rune != ' ' {
						t.Fatalf("quality %s smooth gradient cell (%d,%d) rune = %q, want solid ' '", tc.name, x, y, qc.Rune)
					}
					// Monotonic dark ramp: proves zero checkerboard reversals.
					if x > 0 && qr < prevR {
						t.Fatalf("quality %s dark ramp reversed at (%d,%d): R=%d < prev=%d", tc.name, x, y, qr, prevR)
					}
					prevR = qr
				}
			}

			// Verify a high-contrast subpixel edge preserves '▀' within the quality's uniform tolerance.
			edgePB := ui.NewPixelBuffer(1, 2)
			edgePB.SetPixel(0, 0, ui.RGB(250, 200, 100))
			edgePB.SetPixel(0, 1, ui.RGB(10, 20, 40))
			edgeBuf := ui.NewBuffer(1, 1)
			edgeBuf.Caps = ui.Capabilities{ColorProfile: ui.ProfileTrueColor}
			edgeBuf.BlitQuality = tc.quality
			edgeBuf.BlitHalfBlock(ui.Rect{W: 1, H: 1}, edgePB)
			ec := edgeBuf.At(0, 0)
			if ec.Rune != '▀' {
				t.Fatalf("quality %s high-contrast edge rune = %q, want '▀'", tc.name, ec.Rune)
			}
			efr, efg, efb := ec.FG.ResolveRGB()
			ebr, ebg, ebb := ec.BG.ResolveRGB()
			if absDiffU8(250, efr) > tc.edgeTolU8 || absDiffU8(200, efg) > tc.edgeTolU8 || absDiffU8(100, efb) > tc.edgeTolU8 ||
				absDiffU8(10, ebr) > tc.edgeTolU8 || absDiffU8(20, ebg) > tc.edgeTolU8 || absDiffU8(40, ebb) > tc.edgeTolU8 {
				t.Fatalf("quality %s edge colors FG=(%d,%d,%d) BG=(%d,%d,%d) exceeded tolerance %d",
					tc.name, efr, efg, efb, ebr, ebg, ebb, tc.edgeTolU8)
			}

			if !strings.Contains(qWire, "38;2;") && !strings.Contains(qWire, "48;2;") {
				t.Fatalf("quality %s wire output missing TrueColor SGR sequences (38;2;/48;2;)", tc.name)
			}
			if strings.Contains(qWire, "38;5;") || strings.Contains(qWire, "48;5;") {
				t.Fatalf("quality %s wire output unexpectedly emitted ANSI256 SGR sequences", tc.name)
			}
			if len(qWire) >= len(exactWire) {
				t.Fatalf("quality %s wire bytes = %d, want smaller than BlitExact wire bytes = %d", tc.name, len(qWire), len(exactWire))
			}
		})
	}
}

func absDiffU8(a, b uint8) uint8 {
	if a >= b {
		return a - b
	}
	return b - a
}

func BenchmarkBlitHalfBlock200x60(b *testing.B) {
	buf := ui.NewBuffer(200, 60)
	pb := ui.NewPixelBuffer(200, 120)
	for y := range pb.Height {
		for x := range pb.Width {
			off := (y*pb.Width + x) * 4
			pb.Pix[off+0] = uint8(x * 255 / pb.Width)
			pb.Pix[off+1] = uint8(y * 255 / pb.Height)
			pb.Pix[off+2] = uint8((x + y) & 255)
			pb.Pix[off+3] = 255
		}
	}
	rect := ui.Rect{W: 200, H: 60}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		buf.BlitHalfBlock(rect, pb)
	}
}

func BenchmarkBlitSextant200x60(b *testing.B) {
	buf := ui.NewBuffer(200, 60)
	pb := ui.NewPixelBuffer(400, 180)
	for y := range pb.Height {
		for x := range pb.Width {
			off := (y*pb.Width + x) * 4
			pb.Pix[off+0] = uint8(x * 255 / pb.Width)
			pb.Pix[off+1] = uint8(y * 255 / pb.Height)
			pb.Pix[off+2] = uint8((x ^ y) & 255)
			pb.Pix[off+3] = 255
		}
	}
	rect := ui.Rect{W: 200, H: 60}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		buf.BlitSextant(rect, pb)
	}
}
