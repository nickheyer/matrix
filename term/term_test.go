package term

import (
	"bytes"
	"fmt"
	"io"
	"math/rand"
	randv2 "math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nickheyer/matrix/style"
	"github.com/rivo/uniseg"
)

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

// A title embedded in the top border never touches the corner glyphs, for every alignment and
// every title length up to far longer than the box is wide.
func TestDrawBorderTitleNeverOverwritesCorners(t *testing.T) {
	g := style.BorderRounded.Glyphs()
	for _, align := range []style.TextAlign{style.TextLeft, style.TextCenter, style.TextRight} {
		for w := 3; w <= 14; w++ {
			for n := 1; n <= 20; n++ {
				b := NewBuffer(20, 3)
				b.Clear(style.Default)
				r := Rect{X: 2, Y: 0, W: w, H: 3}
				b.DrawBorder(r, style.BorderRounded, style.BorderAll, style.Default, style.Default, strings.Repeat("T", n), align, style.NoColor)
				if got := b.At(r.X, 0).Rune; got != g.TopLeft {
					t.Fatalf("align %v, width %d, title %d: top-left corner is %q", align, w, n, got)
				}
				if got := b.At(r.X+w-1, 0).Rune; got != g.TopRight {
					t.Fatalf("align %v, width %d, title %d: top-right corner is %q", align, w, n, got)
				}
				if got := b.At(r.X+w, 0).Rune; got != ' ' {
					t.Fatalf("align %v, width %d, title %d: title ran past the box (%q)", align, w, n, got)
				}
				if got := b.At(r.X-1, 0).Rune; got != ' ' {
					t.Fatalf("align %v, width %d, title %d: title ran before the box (%q)", align, w, n, got)
				}
			}
		}
	}

	// Without a right border there is no corner, but the title still ends with the box.
	b := NewBuffer(20, 3)
	b.Clear(style.Default)
	b.DrawBorder(Rect{X: 0, Y: 0, W: 8, H: 3}, style.BorderRounded, style.BorderTop|style.BorderLeft, style.Default, style.Default, "a long title", style.TextLeft, style.NoColor)
	if got := b.At(8, 0).Rune; got != ' ' {
		t.Fatalf("title ran past a box without a right border (%q)", got)
	}

	// A title that fits is still placed where it was: one cell in from the left corner.
	b = NewBuffer(20, 3)
	b.Clear(style.Default)
	b.DrawBorder(Rect{X: 0, Y: 0, W: 12, H: 3}, style.BorderRounded, style.BorderAll, style.Default, style.Default, "ab", style.TextLeft, style.NoColor)
	if row := b.PlainText(); !strings.HasPrefix(row, string(g.TopLeft)+string(g.Top)+" ab "+string(g.Top)) {
		t.Fatalf("left-aligned title moved: %q", strings.SplitN(row, "\n", 2)[0])
	}
}

func TestBufferPrimitivesBordersTextAndImages(t *testing.T) {
	// Negative bounds and Resize
	b := NewBuffer(-5, -2)
	if b.Width != 0 || b.Height != 0 {
		t.Fatalf("unexpected clamped buffer dims: %dx%d", b.Width, b.Height)
	}
	b.Resize(16, 8)
	b.Resize(12, 6) // shrink reusing capacity
	b.Resize(-1, -1)
	b.Resize(20, 8)

	if !TransparentCell().IsTransparent() {
		t.Fatal("TransparentCell should report IsTransparent=true")
	}
	b.ClearTransparent()
	if !b.At(0, 0).IsTransparent() {
		t.Fatal("ClearTransparent should fill with transparent cells")
	}
	if b.At(-1, 0) != (Cell{}) || b.At(100, 0) != (Cell{}) {
		t.Fatal("out-of-bounds At should return zero Cell")
	}

	// Clip stack
	b.PushClip(Rect{2, 1, 10, 4})
	if b.Clip() != (Rect{2, 1, 10, 4}) {
		t.Fatalf("unexpected Clip: %+v", b.Clip())
	}
	b.PopClip()
	if b.Clip() != (Rect{0, 0, 20, 8}) {
		t.Fatalf("unexpected Clip after PopClip: %+v", b.Clip())
	}
	b.MarkAllDirty()

	// Link interning
	if b.InternLink("") != 0 || b.LinkURL(0) != "" || b.LinkURL(999) != "" {
		t.Fatal("unexpected empty/invalid link handling")
	}
	id1 := b.InternLink("https://example.com")
	id2 := b.InternLink("https://example.com")
	if id1 == 0 || id1 != id2 || b.LinkURL(id1) != "https://example.com" {
		t.Fatalf("unexpected link interning: id1=%d id2=%d url=%q", id1, id2, b.LinkURL(id1))
	}

	// SetCell wide-char edge cases: out of clip, wide char at right edge, overwriting left half of wide char
	b.Clear(style.RGB(10, 20, 30))
	b.SetCell(-1, 0, Cell{Rune: 'A', Width: 1})
	b.SetCell(19, 0, Cell{Rune: '界', Width: 2, FG: style.RGB(255, 255, 255)})
	if b.At(19, 0).Rune != ' ' || b.At(19, 0).Width != 1 {
		t.Fatalf("wide char at right edge should collapse to space, got %+v", b.At(19, 0))
	}
	b.SetCell(5, 0, Cell{Rune: '界', Width: 2, FG: style.RGB(255, 255, 255)})
	b.SetCell(4, 0, Cell{Rune: '世', Width: 2, FG: style.RGB(255, 255, 255)}) // collides at x+1 with previous wide char at x=5!
	if b.At(6, 0).Rune != ' ' || b.At(6, 0).Width != 1 {
		t.Fatalf("expected displaced wide continuation at x=6 to clear, got %+v", b.At(6, 0))
	}
	b.SetCell(4, 0, Cell{Rune: 'Z', Width: 1}) // overwrite left half -> cleans x=5
	if b.At(5, 0).Rune != ' ' || b.At(5, 0).Width != 1 {
		t.Fatalf("expected right continuation at x=5 to clear, got %+v", b.At(5, 0))
	}
	// Translucent FG & zero-rune normalization
	b.SetCell(1, 1, Cell{Rune: 0, Width: 0, FG: style.RGBA(255, 0, 0, 128), BG: style.NoColor})
	if b.At(1, 1).Rune != ' ' || b.At(1, 1).Width != 1 {
		t.Fatalf("expected zero cell to normalize to space, got %+v", b.At(1, 1))
	}

	// FillRect non-opaque paths + DrawShadow
	b.FillRect(Rect{100, 100, 5, 5}, style.RGB(0, 0, 0), 'x') // empty intersect
	b.FillRect(Rect{0, 0, 4, 2}, style.NoColor, '.')
	b.FillRect(Rect{0, 0, 4, 2}, style.RGBA(50, 50, 50, 128), '+')
	b.DrawShadow(Rect{}, style.RGBA(0, 0, 0, 128))
	b.DrawShadow(Rect{2, 2, 4, 2}, style.RGBA(0, 0, 0, 128))

	// DrawText & DrawGradientText with graphemes, links, clipping
	b.Clear(style.RGB(0, 0, 0))
	if w := b.DrawText(0, 0, 0, "abc", style.Default, style.NoColor, style.NoColor, 0, ""); w != 0 {
		t.Fatalf("expected maxW=0 DrawText=0, got %d", w)
	}
	w := b.DrawText(0, 0, 12, "e\u0301 世\nignored", style.RGB(255, 255, 255), style.NoColor, style.NoColor, 0, "https://x.dev")
	if w != 4 || b.At(0, 0).Grapheme == "" || b.At(0, 0).LinkID == 0 {
		t.Fatalf("unexpected grapheme DrawText: w=%d cell=%+v", w, b.At(0, 0))
	}
	// Wide char clipped by maxW
	if w2 := b.DrawText(0, 1, 1, "界", style.Default, style.NoColor, style.NoColor, 0, ""); w2 != 0 {
		t.Fatalf("wide char in maxW=1 should consume 0 cols, got %d", w2)
	}
	if gw := b.DrawGradientText(0, 2, 0, "abc", style.RGB(255, 0, 0), style.RGB(0, 0, 255), style.NoColor, style.NoColor, 0, ""); gw != 0 {
		t.Fatalf("expected maxW=0 gradient=0, got %d", gw)
	}
	gw := b.DrawGradientText(0, 2, 6, "e\u0301界XYZZ", style.RGB(255, 0, 0), style.RGB(0, 0, 255), style.NoColor, style.NoColor, style.AttrBold, "")
	if gw != 6 {
		t.Fatalf("expected gradient width=6, got %d", gw)
	}

	// DrawBorder across styles, sides, alignments, and narrow box
	b.DrawBorder(Rect{}, style.BorderRounded, style.BorderAll, style.Default, style.NoColor, "", style.TextLeft, style.NoColor)
	b.DrawBorder(Rect{0, 0, 18, 5}, style.BorderRounded, style.BorderAll, style.RGB(100, 100, 200), style.NoColor, "Very Long Border Title", style.TextCenter, style.NoColor)
	b.DrawBorder(Rect{0, 0, 18, 5}, style.BorderDouble, style.BorderTop|style.BorderLeft, style.RGB(100, 100, 200), style.NoColor, "Right", style.TextRight, style.RGB(255, 255, 0))
	b.DrawBorder(Rect{0, 0, 18, 5}, style.BorderHeavy, style.BorderBottom|style.BorderRight, style.RGB(100, 100, 200), style.NoColor, "", style.TextLeft, style.NoColor)
	if txt := b.PlainText(); !strings.Contains(txt, "Right") {
		t.Fatalf("expected PlainText to contain border title, got %q", txt)
	}

	// Blit & BlitRect (fast opaque, transparent layer, link remap, image shift, BlitRect fallback & fast copy)
	src := NewBuffer(20, 8)
	src.Clear(style.RGB(10, 20, 30))
	b.Blit(src, 0, 0) // fast full opaque copy
	b.Blit(nil, 0, 0)
	b.Blit(src, 100, 100) // empty clip

	layer := NewBuffer(6, 4)
	layer.ClearTransparent()
	layer.DrawText(0, 0, 6, "Link", style.RGB(255, 255, 255), style.RGBA(10, 20, 30, 128), style.NoColor, 0, "https://layer.dev")
	layer.DrawText(0, 1, 6, "界", style.RGB(255, 255, 255), style.RGB(10, 20, 30), style.NoColor, 0, "")
	layer.Images = append(layer.Images,
		ImagePlacement{ID: 7, Rect: Rect{0, 0, 2, 2}, Protocol: GraphicsKitty},
		ImagePlacement{ID: 8, Rect: Rect{50, 50, 2, 2}, Protocol: GraphicsKitty},
	)
	b.Blit(layer, 2, 2)
	if len(b.Images) != 1 || b.Images[0].Rect != (Rect{2, 2, 2, 2}) {
		t.Fatalf("unexpected shifted images after Blit: %+v", b.Images)
	}

	b.BlitRect(layer, Rect{0, 0, 4, 4}) // non-opaque -> falls back to Blit
	b.BlitRect(src, Rect{100, 100, 2, 2})
	b.BlitRect(src, Rect{1, 1, 4, 3})

	// Truncate & WrapText
	if got := Truncate("hello", 0, "…"); got != "" {
		t.Fatalf("Truncate maxW=0 = %q", got)
	}
	if got := Truncate("hello", 1, "…"); got != "h" {
		t.Fatalf("Truncate maxW=1 with ellW=1 = %q, want 'h'", got)
	}
	if WrapText("abc", 0, style.WrapWord) != nil {
		t.Fatal("expected nil WrapText for maxW=0")
	}
	if lines := WrapText("a\nb", 2, style.WrapNone); len(lines) != 2 || lines[1] != "b" {
		t.Fatalf("WrapNone failed: %v", lines)
	}
	if lines := WrapText("hello world", 5, style.WrapTruncate); len(lines) != 1 || lines[0] != "hell…" {
		t.Fatalf("WrapTruncate failed: %v", lines)
	}
	if lines := WrapText("abcdef", 3, style.WrapChar); len(lines) != 2 || lines[0] != "abc" || lines[1] != "def" {
		t.Fatalf("WrapChar failed: %v", lines)
	}
	lines := WrapText("\n   \nshort superlongword nextword\nsuperlongstart", 5, style.WrapWord)
	if len(lines) < 5 {
		t.Fatalf("WrapWord edge cases unexpected: %#v", lines)
	}
}

func TestDiffRendererProfilesSGRLinksCursorAndGraphics(t *testing.T) {
	// Test ProfileANSI256, ProfileANSI16, ProfileNone, UnderlineColor, all Attrs, OSC8, Cursor shapes, Kitty/Sixel diffing
	for _, prof := range []style.ColorProfile{style.ProfileTrueColor, style.ProfileANSI256, style.ProfileANSI16, style.ProfileNone} {
		dr := NewDiffRenderer(12, 4, prof)
		dr.SyncOutput = prof != style.ProfileNone
		dr.Back.Clear(style.RGB(10, 20, 30))
		allAttrs := style.AttrBold | style.AttrDim | style.AttrItalic | style.AttrUnderline |
			style.AttrCurlyUnderline | style.AttrDottedUnderline | style.AttrDashedUnderline |
			style.AttrBlink | style.AttrReverse | style.AttrStrikethrough
		dr.Back.DrawText(0, 0, 12, "Hi", style.RGB(255, 100, 100), style.RGB(0, 100, 200), style.RGB(255, 255, 0), allAttrs, "https://a.test")
		// Transition to different link, different ANSI16 bright color (>=8), and reset attrs
		dr.Back.SetCell(3, 0, Cell{Rune: 'B', Width: 1, FG: style.ANSI16(12), BG: style.ANSI16(10), LinkID: dr.Back.InternLink("https://b.test")})
		// Leave trailing link active on last cell so curLink!=0 closes at end of DiffEncode
		dr.Back.SetCell(11, 3, Cell{Rune: 'Z', Width: 1, FG: style.Default, BG: style.Default, LinkID: dr.Back.InternLink("https://tail.test")})
		// Wide char + multi-byte rune + grapheme
		dr.Back.DrawText(0, 1, 10, "界é\u0301★", style.RGB(200, 200, 200), style.NoColor, style.NoColor, 0, "")

		dr.Cursor = CursorState{X: 1, Y: 1, Visible: true, Shape: CursorBar}
		out, st := dr.DiffEncode(false)
		if len(out) == 0 || st.CellsChanged == 0 {
			t.Fatalf("expected non-empty output for profile %v", prof)
		}

		// Incremental color-only change on ProfileNone hits !wrote SGR trim
		dr.Cursor.Shape = CursorUnderline
		dr.Back.SetCell(4, 0, Cell{Rune: ' ', Width: 1, FG: style.RGB(1, 2, 3), BG: style.RGB(4, 5, 6)})
		_, _ = dr.DiffEncode(false)
		dr.Cursor.Shape = CursorBlock
		dr.Back.SetCell(4, 0, Cell{Rune: ' ', Width: 1, FG: style.RGB(9, 8, 7), BG: style.RGB(6, 5, 4)})
		_, _ = dr.DiffEncode(false)
	}

	// Kitty + Sixel frame-to-frame diff, move, and ClearGraphics
	dr := NewDiffRenderer(10, 6, style.ProfileTrueColor)
	dr.Back.Clear(style.RGB(0, 0, 0))
	pb := NewPixelBuffer(8, 8)
	pb.FillRect(0, 0, 8, 8, style.RGB(255, 0, 0))
	dr.Back.Images = []ImagePlacement{
		{ID: 1, Rect: Rect{0, 0, 2, 2}, Protocol: GraphicsKitty, Pixels: pb, Hash: pb.ContentHash()},
		{ID: 2, Rect: Rect{4, 0, 2, 2}, Protocol: GraphicsSixel, Pixels: pb, Hash: pb.ContentHash()},
	}
	out1, _ := dr.DiffEncode(false)
	if !bytes.Contains(out1, []byte("\x1b_G")) || !bytes.Contains(out1, []byte("\x1bP0;1;0q")) {
		t.Fatalf("expected both Kitty and Sixel placements in frame 1")
	}

	// Touch a cell inside Sixel rect -> forces Sixel re-emit while Kitty stays cached
	dr.Back.SetCell(4, 0, Cell{Rune: 'X', Width: 1, FG: style.RGB(255, 255, 255), BG: style.RGB(0, 0, 0)})
	out2, _ := dr.DiffEncode(false)
	if bytes.Contains(out2, []byte("\x1b_G")) || !bytes.Contains(out2, []byte("\x1bP0;1;0q")) {
		t.Fatalf("expected Sixel re-emit and cached Kitty skip on frame 2")
	}

	// Move Kitty placement and remove Sixel -> re-puts the Kitty placement (atomic move, no
	// delete, no re-upload) and invalidates the vacated Sixel front rect
	dr.Back.Images = []ImagePlacement{
		{ID: 1, Rect: Rect{1, 1, 2, 2}, Protocol: GraphicsKitty, Pixels: pb, Hash: pb.ContentHash()},
	}
	out3, _ := dr.DiffEncode(false)
	if !bytes.Contains(out3, []byte("\x1b[2;2H\x1b_Ga=p,i=")) || bytes.Contains(out3, []byte("a=d")) || bytes.Contains(out3, []byte("a=t")) {
		t.Fatalf("expected Kitty re-put without delete on move, got %q", out3)
	}

	var cg bytes.Buffer
	if err := dr.ClearGraphics(&cg); err != nil || !bytes.Contains(cg.Bytes(), []byte("a=d,d=I,i=")) || bytes.Contains(cg.Bytes(), []byte("d=A")) {
		t.Fatalf("ClearGraphics must free exactly its own stored images: err=%v out=%q", err, cg.String())
	}
	// ClearGraphics when empty is a no-op
	if err := dr.ClearGraphics(&cg); err != nil {
		t.Fatalf("empty ClearGraphics: %v", err)
	}

	dr.Resize(14, 8)
	if dr.Front.Width != 14 || dr.Back.Height != 8 {
		t.Fatalf("Resize failed: %dx%d", dr.Front.Width, dr.Front.Height)
	}
}

// halfColor is one visible half of a block-element cell: the colour it is painted with, whether
// that colour is the terminal's default FOREGROUND or default BACKGROUND (they differ), and
// whether it is drawn dimmed.
type halfColor struct {
	c         vtColor
	defaultFG bool
	dim       bool
}

func screenHalves(c vtCell) (top, bottom halfColor) {
	fg := halfColor{c: c.fg, defaultFG: c.fg.kind == 0, dim: c.attrs&style.AttrDim != 0}
	bg := halfColor{c: c.bg}
	switch c.s {
	case "▀":
		return fg, bg
	case "▄":
		return bg, fg
	}
	return bg, bg
}

func bufferHalves(c Cell) (top, bottom halfColor) {
	fg := halfColor{c: vtExpectColor(c.FG), defaultFG: !c.FG.IsSet() || c.FG.Kind == style.ColorDefault, dim: c.Attrs&style.AttrDim != 0}
	bg := halfColor{c: vtExpectColor(c.BG)}
	if c.Rune == '▀' {
		return fg, bg
	}
	return bg, fg
}

// Every placement gets an id no other placement of the frame has and a z-index above everything
// it overlaps. The index that answers both must agree with a scan of all placements, also after
// Images was edited behind its back (truncated, replaced, cut up by an overlay).
func TestImagePlacementIDsAndZIndicesMatchAFullScan(t *testing.T) {
	rng := randv2.New(randv2.NewPCG(3, 9))
	pb := NewPixelBuffer(8, 8)
	for i := range pb.Pix {
		pb.Pix[i] = 255
	}
	for round := 0; round < 200; round++ {
		buf := NewBuffer(40, 20)
		buf.Caps.KittyGraphics = true
		for step := 0; step < 60; step++ {
			switch rng.IntN(11) {
			case 0:
				buf.Images = buf.Images[:rng.IntN(len(buf.Images)+1)]
			case 1:
				buf.OccludeImagesInRect(Rect{X: rng.IntN(40), Y: rng.IntN(20), W: 1 + rng.IntN(6), H: 1 + rng.IntN(4)})
			case 2:
				buf.DemoteImagesInRect(Rect{X: rng.IntN(40), Y: rng.IntN(20), W: 1 + rng.IntN(6), H: 1 + rng.IntN(4)})
			default:
				rect := Rect{X: rng.IntN(36), Y: rng.IntN(18), W: 1 + rng.IntN(8), H: 1 + rng.IntN(4)}
				vis := rect.Intersect(Rect{W: 40, H: 20})
				id := uint32(rng.IntN(6)) // few ids, many collisions; 0 derives one from the rect
				var wantZ int32
				for _, p := range buf.Images {
					if !p.Rect.Intersect(vis).Empty() && p.ZIndex >= wantZ {
						wantZ = p.ZIndex + 1
					}
				}
				before := len(buf.Images)
				buf.DrawImagePrehashed(id, rect, pb, 42, GraphicsKitty)
				if len(buf.Images) != before+1 {
					t.Fatalf("round %d step %d: the placement was not added", round, step)
				}
				got := buf.Images[before]
				if got.ZIndex != wantZ {
					t.Fatalf("round %d step %d: z-index %d, a scan of the %d placements says %d", round, step, got.ZIndex, before, wantZ)
				}
				for _, p := range buf.Images[:before] {
					if p.ID == got.ID {
						t.Fatalf("round %d step %d: placement id %d is used twice", round, step, got.ID)
					}
				}
			}
		}
	}
}

// Adding placements must cost the same per placement however many there are already.
func BenchmarkDrawImagePlacements(b *testing.B) {
	for _, n := range []int{100, 1000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			buf := NewBuffer(240, 80)
			buf.Caps.KittyGraphics = true
			pb := NewPixelBuffer(16, 16)
			for i := range pb.Pix {
				pb.Pix[i] = 255
			}
			b.ReportAllocs()
			for b.Loop() {
				clear(buf.Images)
				buf.Images = buf.Images[:0]
				for i := 0; i < n; i++ {
					buf.DrawImagePrehashed(uint32(i+1), Rect{X: (i * 7) % 230, Y: (i * 3) % 78, W: 4, H: 1}, pb, 42, GraphicsKitty)
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/float64(n), "ns/placement")
		})
	}
}

func benchPhoto(w, h int) *PixelBuffer {
	pb := NewPixelBuffer(w, h)
	for i := 0; i < len(pb.Pix); i += 4 {
		v := uint32(i) * 2654435761
		pb.Pix[i], pb.Pix[i+1], pb.Pix[i+2], pb.Pix[i+3] = byte(v), byte(v>>8), byte(v>>16), 255
	}
	return pb
}

func BenchmarkDrawKittyImage1080p(b *testing.B) {
	pb := benchPhoto(1920, 1080)
	buf := NewBuffer(160, 48)
	buf.Caps = Capabilities{KittyGraphics: true}
	b.ReportAllocs()
	for b.Loop() {
		buf.Clear(style.Default)
		buf.DrawImageWithID(7, Rect{X: 10, Y: 2, W: 120, H: 34}, pb, GraphicsKitty)
	}
}

var inlinePalette = []style.Color{style.Default, style.RGB(200, 30, 30), style.RGB(30, 200, 30), style.ANSI256(33)}

// inlineScribble writes n random cells (ASCII, spaces, wide glyphs, hyperlinked text; random
// colours) into d.Back.
func inlineScribble(rng *rand.Rand, d *DiffRenderer, n int) {
	b := d.Back
	if b.Width == 0 || b.Height == 0 {
		return
	}
	for i := 0; i < n; i++ {
		x, y := rng.Intn(b.Width), rng.Intn(b.Height)
		c := Cell{Rune: rune('a' + rng.Intn(26)), Width: 1, FG: inlinePalette[rng.Intn(len(inlinePalette))], BG: inlinePalette[rng.Intn(len(inlinePalette))]}
		switch rng.Intn(7) {
		case 0:
			c.Rune, c.FG, c.BG = ' ', style.Default, style.Default
		case 1:
			c.Rune, c.Width = '中', 2
		case 2:
			c.LinkID = b.InternLink(fmt.Sprintf("https://e.x/%d", rng.Intn(3)))
		}
		b.SetCell(x, y, c)
	}
}

// inlineImages replaces d.Back's native image placements with up to two random Kitty or Sixel
// placements inside the block.
func inlineImages(rng *rand.Rand, d *DiffRenderer) {
	b := d.Back
	clear(b.Images)
	b.Images = b.Images[:0]
	for i, n := 0, rng.Intn(3); i < n; i++ {
		pb := NewPixelBuffer(4, 4)
		for p := range pb.Pix {
			pb.Pix[p] = byte(rng.Intn(4) * 80)
		}
		r := Rect{X: rng.Intn(b.Width), Y: rng.Intn(b.Height)}
		r.W, r.H = 1+rng.Intn(b.Width-r.X), 1+rng.Intn(b.Height-r.Y)
		proto := GraphicsKitty
		if rng.Intn(2) == 0 {
			proto = GraphicsSixel
		}
		b.Images = append(b.Images, ImagePlacement{ID: uint32(10 + i), Rect: r, Protocol: proto, Pixels: pb, Hash: pb.ContentHash()})
	}
	b.ExternalDirty = true
}

// TestInlineModelProperty drives an inline renderer through random frames - random
// content, hyperlinks, Kitty and Sixel placements, block height changes, forced repaints, frames
// with nothing to write, cursor visibility and moves, terminal resizes (narrower, wider,
// shorter, taller), and suspend/resume - exactly the calls the runtime makes, and after every
// frame checks the emulated terminal against what the renderer believes.
func TestInlineModelProperty(t *testing.T) {
	seeds := int64(250)
	if raceBuild {
		seeds = 30
	}
	for seed := int64(1); seed <= seeds; seed++ {
		runInlineSeed(t, seed, 200, false)
		runInlineSeed(t, seed, 200, true)
	}
}

// runInlineSeed runs one random sequence. keepBottom selects xterm's resize behaviour (the
// bottom line stays fixed) instead of Konsole's (the cursor line stays, rows below are cut).
func runInlineSeed(t *testing.T, seed int64, steps int, keepBottom bool) {
	t.Helper()
	rng := rand.New(rand.NewSource(seed))
	W, H := 4+rng.Intn(9), 2+rng.Intn(8)
	vt := newRVVT(W, H)
	vt.keepBottom = keepBottom
	for i, n := 0, rng.Intn(H+2); i < n; i++ {
		vt.typeLine(fmt.Sprintf("$ l%d", i))
	}
	d := NewDiffRenderer(W, H, style.ProfileTrueColor)
	d.Inline = true
	d.SyncOutput = rng.Intn(2) == 0
	d.SyncHold = d.SyncOutput && rng.Intn(3) == 0
	d.SetInlineHeight(1 + rng.Intn(H))
	blk := startInlineBlock(vt)
	inlineScribble(rng, d, W*d.Back.Height)

	for step := 0; step < steps; step++ {
		force := false
		switch op := rng.Intn(16); {
		case op == 0:
			d.SetInlineHeight(1 + rng.Intn(vt.h))
			inlineScribble(rng, d, rng.Intn(vt.w*d.Back.Height+1))
		case op == 1:
			force = true
		case op == 2:
			// A resize event that changes nothing on the terminal.
			d.Resize(vt.w, d.Back.Height)
			inlineScribble(rng, d, rng.Intn(vt.w*d.Back.Height+1))
			force = true
		case op == 3:
			// The window is resized. The terminal adjusts its screen first; then the runtime
			// calls Resize(width, block height), refits the block in the next layout, and
			// forces a frame.
			nw, nh := 4+rng.Intn(9), 2+rng.Intn(8)
			vt.resize(nw, nh)
			for k, s := range blk.shell {
				blk.shell[k] = inlineTruncate(s, nw)
			}
			// The block now starts where the cursor's block row says it does, or at the top
			// of the screen if its first row went into the history.
			blk.topAbs = inlineTopAfterResize(vt, d, blk)
			d.Resize(nw, d.Back.Height)
			d.SetInlineHeight(min(d.Back.Height+rng.Intn(3)-1, nh))
			inlineScribble(rng, d, rng.Intn(nw*d.Back.Height+1))
			force = true
		case op == 4:
			// Suspend: the program hands the terminal back, the shell prints, the program resumes.
			if err := d.ClearGraphics(vt); err != nil {
				t.Fatal(err)
			}
			for i, n := 0, rng.Intn(3); i < n; i++ {
				vt.typeLine(fmt.Sprintf("$ s%d", step))
			}
			d.ResetInline()
			d.Resize(vt.w, d.Back.Height)
			blk = startInlineBlock(vt)
			force = true
		case op == 5:
			d.Cursor = CursorState{X: rng.Intn(vt.w + 1), Y: rng.Intn(d.Back.Height + 1), Visible: rng.Intn(3) > 0, Shape: CursorShape(rng.Intn(3))}
		case op == 6:
			inlineImages(rng, d)
		case op == 7:
			// The renderer hands the terminal back (ClearGraphics) and is then drawn again
			// without a ResetInline: a new block starts below the old one.
			if err := d.ClearGraphics(vt); err != nil {
				t.Fatal(err)
			}
			blk = startInlineBlock(vt)
		case op == 8:
			// The window is resized and frames are written before the program hears of it.
			// (The window keeps room for the block and does not get narrower: narrower
			// windows wrap the old frame's long rows, which no renderer can predict.)
			nw, nh := vt.w+rng.Intn(3), d.Back.Height+rng.Intn(4)
			vt.resize(nw, nh)
			for k := rng.Intn(3); k > 0; k-- {
				inlineScribble(rng, d, 1+rng.Intn(4))
				out, _ := d.DiffEncode(false)
				_, _ = vt.Write(out)
				if top := blk.topAbs - vt.scrolled; !keepBottom && vt.y != top+d.inlineRow {
					t.Fatalf("seed %d step %d: frame across a resize: terminal cursor on block row %d, renderer believes %d", seed, step, vt.y-top, d.inlineRow)
				}
			}
			blk.topAbs = inlineTopAfterResize(vt, d, blk)
			d.Resize(nw, d.Back.Height)
			d.SetInlineHeight(min(d.Back.Height+rng.Intn(3)-1, nh))
			inlineScribble(rng, d, rng.Intn(nw*d.Back.Height+1))
			force = true
		case op <= 10:
			// Nothing changes: the frame must be discarded without losing track of the cursor.
		default:
			inlineScribble(rng, d, 1+rng.Intn(4))
		}
		out, _ := d.DiffEncode(force)
		_, _ = vt.Write(out)
		inlineCheck(t, vt, d, blk, fmt.Sprintf("seed %d step %d (W=%d H=%d h=%d)", seed, step, vt.w, vt.h, d.Back.Height))
	}

	if err := d.ClearGraphics(vt); err != nil {
		t.Fatal(err)
	}
	top := blk.topAbs - vt.scrolled
	want := min(top+d.Front.Height, vt.h-1)
	if vt.y != want || vt.x != 0 {
		t.Fatalf("seed %d: cursor after exit at (%d,%d), want (0,%d) below the block", seed, vt.x, vt.y, want)
	}
	// A second ClearGraphics has nothing left to do.
	var again inlineSink
	if err := d.ClearGraphics(&again); err != nil || len(again) != 0 {
		t.Fatalf("seed %d: second ClearGraphics wrote %q (err %v)", seed, []byte(again), err)
	}
}

// inlineTopAfterResize is the absolute line the block is redrawn from by the frame that follows a
// resize: the line its first row is on, or the top of the screen if that line went into the
// history. On xterm a shorter window can push the cursor's own line into the history, which
// leaves the cursor on the top row, on a line of the block further down or below it: then the
// block is redrawn from wherever the renderer's relative move to its first row ends.
func inlineTopAfterResize(vt *inlineVT, d *DiffRenderer, blk *inlineBlock) int {
	if vt.keepBottom {
		return max(0, vt.y-d.inlineRow) + vt.scrolled
	}
	return max(blk.topAbs, vt.scrolled)
}

// inlineTruncate cuts s to the cells of a w-column line (a wide glyph cut in half is dropped).
func inlineTruncate(s string, w int) string {
	out, used := "", 0
	for _, r := range s {
		rw := uniseg.StringWidth(string(r))
		if used+rw > w {
			break
		}
		out += string(r)
		used += rw
	}
	return strings.TrimRight(out, " ")
}

type inlineSink []byte

func (s *inlineSink) Write(p []byte) (int, error) { *s = append(*s, p...); return len(p), nil }

// inlineVT models a terminal's normal screen (xterm semantics: autowrap with a pending-wrap flag,
// line feeds that scroll at the bottom row, relative and absolute cursor movement, erase
// functions with background colour erase, DECSC/DECRC) on top of testVT's cell, SGR, and wide
// glyph model. It counts how many lines scrolled off the top, so a test knows where an inline
// block that started on a given line is now, and it records any absolute cursor addressing.
type inlineVT struct {
	*testVT
	scrolled int
	history  []string
	usedCUP  bool
	usedAlt  bool
	saved    struct {
		x, y    int
		pending bool
		pen     vtCell
	}
	// keepBottom selects xterm's default resize behaviour instead of Konsole's.
	keepBottom bool
}

func newRVVT(w, h int) *inlineVT {
	return &inlineVT{testVT: newTestVT(w, h)}
}

func (vt *inlineVT) Write(p []byte) (int, error) {
	vt.feed(p)
	return len(p), nil
}

func (vt *inlineVT) typeLine(s string) { _, _ = vt.Write([]byte(s + "\r\n")) }

func (vt *inlineVT) row(y int) string {
	var sb strings.Builder
	for x := 0; x < vt.w; x++ {
		c := vt.at(x, y)
		if c.w == 0 {
			continue
		}
		sb.WriteString(c.s)
	}
	return strings.TrimRight(sb.String(), " ")
}

func (vt *inlineVT) feed(p []byte) {
	text := make([]byte, 0, 64)
	flush := func() {
		if len(text) == 0 {
			return
		}
		gr := uniseg.NewGraphemes(string(text))
		for gr.Next() {
			vt.print(gr.Str(), gr.Width())
		}
		text = text[:0]
	}
	for i := 0; i < len(p); {
		c := p[i]
		switch {
		case c == 0x1b:
			flush()
			i = vt.escape(p, i)
		case c < 0x20 || c == 0x7f:
			flush()
			switch c {
			case '\r':
				vt.x, vt.wrapPending = 0, false
			case '\n':
				vt.lineFeed()
			default:
				vt.controls = append(vt.controls, rune(c))
			}
			i++
		default:
			r, sz := utf8.DecodeRune(p[i:])
			if r >= 0x80 && r <= 0x9f {
				flush()
				vt.controls = append(vt.controls, r)
				i += sz
				continue
			}
			text = append(text, p[i:i+sz]...)
			i += sz
		}
	}
	flush()
}

func (vt *inlineVT) lineFeed() {
	vt.wrapPending = false
	if vt.y < vt.h-1 {
		vt.y++
		return
	}
	vt.scrollUp()
}

// scrollUp moves the screen up one line into the history; the cursor stays on its screen row.
func (vt *inlineVT) scrollUp() {
	vt.history = append(vt.history, vt.row(0))
	vt.scrolled++
	copy(vt.cells, vt.cells[vt.w:])
	for i := len(vt.cells) - vt.w; i < len(vt.cells); i++ {
		vt.blank(i)
	}
}

// resize changes the screen size the way Konsole's Screen::resizeImage does (without reflow):
// when the window gets shorter, lines are scrolled into the history only as far as needed to
// keep the cursor on screen, and the lines below the new bottom are dropped; a narrower window
// truncates every line, a wider or taller one adds blank cells.
func (vt *inlineVT) resize(w, h int) {
	if vt.keepBottom {
		vt.resizeKeepBottom(w, h)
		return
	}
	if vt.y > h-1 {
		n := vt.y - (h - 1)
		for i := 0; i < n; i++ {
			vt.scrollUp()
		}
		vt.y -= n
	}
	cells := make([]vtCell, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := vtCell{s: " ", w: 1}
			if y < vt.h && x < vt.w {
				c = vt.cells[y*vt.w+x]
			}
			cells[y*w+x] = c
		}
		if last := cells[y*w+w-1]; last.w == 2 {
			cells[y*w+w-1] = vtCell{s: " ", w: 1}
		}
	}
	vt.cells, vt.w, vt.h = cells, w, h
	vt.x, vt.wrapPending = min(vt.x, w-1), false
}

// resizeKeepBottom resizes the way xterm does with its default resizeGravity (SouthWest): the
// bottom line stays fixed, so a shorter window scrolls lines off the top into the history (the
// cursor moves up with its line, and stops at the top row if its line went into the history),
// and a taller one brings lines back from the history above.
func (vt *inlineVT) resizeKeepBottom(w, h int) {
	old := make([][]vtCell, 0, len(vt.history)+vt.h)
	for _, s := range vt.history {
		row := make([]vtCell, 0, vt.w)
		for _, r := range s {
			if uniseg.StringWidth(string(r)) == 2 {
				row = append(row, vtCell{s: string(r), w: 2}, vtCell{w: 0})
			} else {
				row = append(row, vtCell{s: string(r), w: 1})
			}
		}
		old = append(old, row)
	}
	for y := 0; y < vt.h; y++ {
		old = append(old, append([]vtCell(nil), vt.cells[y*vt.w:(y+1)*vt.w]...))
	}
	// The screen is the last h lines; whatever is above is history.
	first := max(0, len(old)-h)
	cursorAbs := len(vt.history) + vt.y
	vt.history = vt.history[:0]
	for _, row := range old[:first] {
		// Lines are cut to the new width wherever they are, like the ones on screen.
		var sb strings.Builder
		for x, c := range row {
			if x >= w || (c.w == 2 && x+1 >= w) {
				break
			}
			if c.w != 0 {
				sb.WriteString(c.s)
			}
		}
		vt.history = append(vt.history, strings.TrimRight(sb.String(), " "))
	}
	vt.scrolled = first
	cells := make([]vtCell, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := vtCell{s: " ", w: 1}
			if src := first + y; src < len(old) && x < len(old[src]) {
				c = old[src][x]
			}
			cells[y*w+x] = c
		}
		if last := cells[y*w+w-1]; last.w == 2 {
			cells[y*w+w-1] = vtCell{s: " ", w: 1}
		}
	}
	vt.cells, vt.w, vt.h = cells, w, h
	vt.y = max(0, cursorAbs-first)
	if vt.y > h-1 {
		vt.y = h - 1
	}
	vt.x, vt.wrapPending = min(vt.x, w-1), false
}

func (vt *inlineVT) print(cluster string, width int) {
	if width <= 0 {
		return
	}
	if vt.wrapPending {
		vt.x = 0
		vt.lineFeed()
	}
	if width == 2 && vt.x == vt.w-1 {
		vt.x = 0
		vt.lineFeed()
	}
	vt.eraseOverlap(vt.x)
	if width == 2 {
		vt.eraseOverlap(vt.x + 1)
	}
	row := vt.y * vt.w
	cell := vt.pen
	cell.s, cell.w = cluster, width
	vt.cells[row+vt.x] = cell
	if width == 2 {
		cont := vt.pen
		cont.s, cont.w = "", 0
		vt.cells[row+vt.x+1] = cont
	}
	vt.x += width
	if vt.x >= vt.w {
		vt.x = vt.w - 1
		vt.wrapPending = true
	}
}

func (vt *inlineVT) escape(p []byte, i int) int {
	if i+1 >= len(p) {
		return len(p)
	}
	switch p[i+1] {
	case '7':
		vt.saved.x, vt.saved.y, vt.saved.pending, vt.saved.pen = vt.x, vt.y, vt.wrapPending, vt.pen
		return i + 2
	case '8':
		vt.x, vt.y, vt.wrapPending, vt.pen = vt.saved.x, vt.saved.y, vt.saved.pending, vt.saved.pen
		return i + 2
	case '[':
		j := i + 2
		for j < len(p) && (p[j] < 0x40 || p[j] > 0x7e) {
			j++
		}
		if j >= len(p) {
			return len(p)
		}
		vt.csi(string(p[i+2:j]), p[j])
		return j + 1
	case ']', 'P', '_', '^', 'X':
		kind := p[i+1]
		j := i + 2
		for j < len(p) {
			if kind == ']' && p[j] == 0x07 {
				vt.osc(string(p[i+2 : j]))
				return j + 1
			}
			if p[j] == 0x1b && j+1 < len(p) && p[j+1] == '\\' {
				if kind == ']' {
					vt.osc(string(p[i+2 : j]))
				}
				return j + 2
			}
			j++
		}
		return len(p)
	default:
		return i + 2
	}
}

func (vt *inlineVT) csi(params string, final byte) {
	num := func(def int) int {
		if v, err := strconv.Atoi(strings.SplitN(params, ";", 2)[0]); err == nil && v > 0 {
			return v
		}
		return def
	}
	switch final {
	case 'A':
		vt.y = max(0, vt.y-num(1))
		vt.wrapPending = false
	case 'B':
		vt.y = min(vt.h-1, vt.y+num(1))
		vt.wrapPending = false
	case 'C':
		vt.x = min(vt.w-1, vt.x+num(1))
		vt.wrapPending = false
	case 'D':
		vt.x = max(0, vt.x-num(1))
		vt.wrapPending = false
	case 'G':
		vt.x = min(vt.w-1, num(1)-1)
		vt.wrapPending = false
	case 'H', 'f', 'd':
		vt.usedCUP = true
		vt.testVT.csi(params, 'H')
	case 'K':
		from, to := vt.x, vt.w
		switch params {
		case "1":
			from, to = 0, vt.x+1
		case "2":
			from = 0
		}
		vt.eraseCells(vt.y, from, to)
	case 'J':
		switch params {
		case "", "0":
			vt.eraseCells(vt.y, vt.x, vt.w)
			for y := vt.y + 1; y < vt.h; y++ {
				vt.eraseCells(y, 0, vt.w)
			}
		case "1":
			for y := 0; y < vt.y; y++ {
				vt.eraseCells(y, 0, vt.w)
			}
			vt.eraseCells(vt.y, 0, vt.x+1)
		default:
			for y := 0; y < vt.h; y++ {
				vt.eraseCells(y, 0, vt.w)
			}
		}
	case 'h', 'l':
		switch params {
		case "?1049", "?47", "?1047":
			vt.usedAlt = vt.usedAlt || final == 'h'
		}
		vt.testVT.csi(params, final)
	default:
		vt.testVT.csi(params, final)
	}
}

// eraseCells blanks cells [from, to) of row y with the current background (xterm's background
// colour erase), splitting any wide glyph cut by the range.
func (vt *inlineVT) eraseCells(y, from, to int) {
	from, to = max(0, from), min(vt.w, to)
	if from >= to {
		return
	}
	row := y * vt.w
	if from > 0 && vt.cells[row+from].w == 0 {
		vt.blank(row + from - 1)
	}
	if to < vt.w && vt.cells[row+to].w == 0 {
		vt.blank(row + to)
	}
	for x := from; x < to; x++ {
		vt.cells[row+x] = vtCell{s: " ", w: 1, bg: vt.pen.bg}
	}
}

// inlineBlock tracks where an inline block lives on an inlineVT: the absolute line (screen row plus
// lines scrolled off) its first row was started on, and the shell lines above it.
type inlineBlock struct {
	topAbs int
	shell  map[int]string
}

// startBlock records that the next inline frame starts a block on the cursor's line.
func startInlineBlock(vt *inlineVT) *inlineBlock {
	b := &inlineBlock{topAbs: vt.y + vt.scrolled, shell: map[int]string{}}
	for y := 0; y < vt.y; y++ {
		b.shell[y+vt.scrolled] = vt.row(y)
	}
	return b
}

// inlineCheck fails t unless the screen shows exactly what the renderer believes: the block's rows
// equal d.Front, the terminal cursor is on the block row d tracks, the lines above the block are
// the untouched shell output, the lines below it are blank, and no absolute addressing was used.
func inlineCheck(t *testing.T, vt *inlineVT, d *DiffRenderer, b *inlineBlock, step string) {
	t.Helper()
	top := b.topAbs - vt.scrolled
	dump := func() string {
		var sb strings.Builder
		for y := 0; y < vt.h; y++ {
			mark := "  "
			if y == vt.y {
				mark = "> "
			}
			sb.WriteString(mark)
			sb.WriteString(strconv.Itoa(y))
			sb.WriteString(" |")
			sb.WriteString(vt.row(y))
			sb.WriteString("|\n")
		}
		return sb.String()
	}
	if vt.usedCUP {
		t.Fatalf("%s: an inline frame used absolute cursor addressing", step)
	}
	if vt.usedAlt {
		t.Fatalf("%s: an inline frame entered the alternate screen", step)
	}
	if len(vt.controls) > 0 {
		t.Fatalf("%s: stray control characters %q", step, vt.controls)
	}
	if d.inlineRows != d.Front.Height {
		t.Fatalf("%s: renderer reserved %d rows for a %d-row frame", step, d.inlineRows, d.Front.Height)
	}
	if top < 0 || top+d.inlineRows > vt.h {
		t.Fatalf("%s: block rows [%d,%d) are not on a %d-row screen\n%s", step, top, top+d.inlineRows, vt.h, dump())
	}
	if want := top + d.inlineRow; vt.y != want {
		t.Fatalf("%s: terminal cursor on screen row %d (block row %d), renderer believes block row %d (screen row %d)\n%s",
			step, vt.y, vt.y-top, d.inlineRow, want, dump())
	}
	for y := 0; y < top; y++ {
		if want, ok := b.shell[y+vt.scrolled]; ok && vt.row(y) != want {
			t.Fatalf("%s: shell line on screen row %d changed: %q, want %q\n%s", step, y, vt.row(y), want, dump())
		}
	}
	for y := top + d.inlineRows; y < vt.h; y++ {
		if r := vt.row(y); r != "" {
			t.Fatalf("%s: screen row %d below the %d-row block is not blank: %q\n%s", step, y, d.inlineRows, r, dump())
		}
	}
	buf := d.Front
	for y := 0; y < buf.Height; y++ {
		for x := 0; x < buf.Width; x++ {
			want := buf.Cells[y*buf.Width+x]
			if want.Width == 0 {
				continue
			}
			got := vt.at(x, top+y)
			if want.Rune == '▀' && want.Grapheme == "" {
				// The renderer may send the lower half block with the colours swapped: what counts
				// is the colour of each half.
				wt, wb := bufferHalves(want)
				gt, gb := screenHalves(got)
				if wt != gt || wb != gb {
					t.Fatalf("%s: block cell (%d,%d): screen shows %q with halves %+v/%+v, renderer believes %+v/%+v\n%s",
						step, x, y, got.s, gt, gb, wt, wb, dump())
				}
				continue
			}
			if got.s != cellGlyph(want) || got.w != int(want.Width) {
				t.Fatalf("%s: block cell (%d,%d): screen shows %q (w=%d), renderer believes %q (w=%d)\n%s",
					step, x, y, got.s, got.w, cellGlyph(want), want.Width, dump())
			}
			if got.bg != vtExpectColor(want.BG) {
				t.Fatalf("%s: block cell (%d,%d) %q: screen BG %+v, renderer believes %+v\n%s", step, x, y, got.s, got.bg, want.BG, dump())
			}
			if got.s != " " && got.fg != vtExpectColor(want.FG) {
				t.Fatalf("%s: block cell (%d,%d) %q: screen FG %+v, renderer believes %+v\n%s", step, x, y, got.s, got.fg, want.FG, dump())
			}
		}
	}
	wantCursor := d.Cursor.Visible && d.Cursor.X >= 0 && d.Cursor.Y >= 0 && d.Cursor.X < buf.Width && d.Cursor.Y < buf.Height
	if wantCursor {
		if !vt.cursorVisible || vt.y != top+d.Cursor.Y || vt.x != d.Cursor.X {
			t.Fatalf("%s: hardware cursor shown=%v at screen (%d,%d), want shown at (%d,%d)\n%s",
				step, vt.cursorVisible, vt.x, vt.y, d.Cursor.X, top+d.Cursor.Y, dump())
		}
	} else if vt.cursorVisible {
		t.Fatalf("%s: hardware cursor visible although the frame hides it", step)
	}
}

// rejectRig drives a DiffRenderer with a manual clock for store-bookkeeping tests.
type rejectRig struct {
	dr    *DiffRenderer
	clock time.Time
	out   bytes.Buffer
}

func newRejectRig() *rejectRig {
	r := &rejectRig{dr: NewDiffRenderer(30, 8, style.ProfileTrueColor), clock: time.Unix(1_700_000_000, 0)}
	r.dr.Back.Caps = Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 4, CellHeightPx: 8}
	r.dr.Now = func() time.Time { return r.clock }
	return r
}

func (r *rejectRig) frame(draw func(b *Buffer)) string {
	r.clock = r.clock.Add(20 * time.Millisecond)
	r.dr.Back.Clear(style.RGB(8, 8, 12))
	draw(r.dr.Back)
	r.out.Reset()
	_, _ = r.dr.DiffAndFlush(&r.out, false)
	return r.out.String()
}

// lastUploadID returns the terminal image id of the last a=t in raw.
func lastUploadID(t *testing.T, raw string) uint32 {
	t.Helper()
	i := strings.LastIndex(raw, "\x1b_Ga=t,")
	if i < 0 {
		t.Fatalf("no upload in %q", raw)
	}
	rest := raw[i:]
	j := strings.Index(rest, ",i=")
	end := j + 3
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	id, err := strconv.ParseUint(rest[j+3:end], 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	return uint32(id)
}

func TestKittyStoreStopsRetryingAnImageTheTerminalKeepsRejecting(t *testing.T) {
	r := newRejectRig()
	bad := NewPixelBuffer(8, 16) // 2x2 cells
	bad.Clear(style.RGB(200, 40, 40))
	good := NewPixelBuffer(8, 16)
	good.Clear(style.RGB(40, 200, 40))
	draw := func(b *Buffer) {
		b.DrawImageWithID(1, Rect{X: 1, Y: 1, W: 2, H: 2}, bad, GraphicsKitty)
		b.DrawImageWithID(2, Rect{X: 6, Y: 1, W: 2, H: 2}, good, GraphicsKitty)
	}

	raw := r.frame(draw)
	if strings.Count(raw, "a=t,") != 2 {
		t.Fatalf("mount must upload both images")
	}
	badID := lastUploadIDOf(t, raw, 0)

	// Strike 1: the terminal rejects the image right after its upload -> heal and retry.
	if !r.dr.ReportGraphicsError(badID) || !r.dr.GraphicsLossPending() {
		t.Fatalf("an error for a stored image must flag a loss")
	}
	// A second reply about the same upload (kitty reports the failed upload AND the failed put)
	// is not a second strike.
	if !r.dr.ReportGraphicsError(badID) {
		t.Fatalf("repeat replies for a still-believed image keep the loss pending")
	}
	r.dr.InvalidateGraphics()
	raw = r.frame(draw)
	if strings.Count(raw, "a=t,") != 2 || strings.Count(raw, "a=d,d=I,") != 2 {
		t.Fatalf("heal 1 must re-upload both images and free the old ones: %q", raw)
	}
	// The old id is quarantined: a late reply naming it cannot hit the new upload.
	if r.dr.ReportGraphicsError(badID) {
		t.Fatalf("the forgotten id must be ignored")
	}
	retryID := lastUploadIDOf(t, raw, 0)
	if retryID == badID {
		t.Fatalf("the retry must use an id that was not in use")
	}

	// Strike 2: rejected again right after the fresh upload -> the image is poisoned.
	if !r.dr.ReportGraphicsError(retryID) {
		t.Fatalf("second rejection must be accepted")
	}
	r.dr.InvalidateGraphics()
	raw = r.frame(draw)
	if strings.Count(raw, "a=t,") != 1 || strings.Count(raw, "a=p,") != 1 {
		t.Fatalf("after two rejections only the healthy image may be uploaded/placed natively: %q", raw)
	}
	if len(r.dr.Front.Images) != 1 || r.dr.Front.Images[0].Pixels != good {
		t.Fatalf("the rejected image must lose its native placement: %+v", r.dr.Front.Images)
	}
	// ...and is drawn with the HalfBlock text fallback instead of vanishing.
	if c := r.dr.Front.At(1, 1); c.BG != style.RGB(200, 40, 40) && c.FG != style.RGB(200, 40, 40) {
		t.Fatalf("rejected image must fall back to HalfBlock cells, got %+v", c)
	}
	// Steady frames stay quiet: no retry loop.
	for i := 0; i < 5; i++ {
		if raw = r.frame(draw); strings.Contains(raw, "\x1b_G") {
			t.Fatalf("frame %d retried the rejected image: %q", i, raw)
		}
	}
	// After the cool-down the image is given another chance natively.
	r.clock = r.clock.Add(kittyRejectTTL + time.Second)
	raw = r.frame(draw)
	if strings.Count(raw, "a=t,") != 1 || strings.Count(raw, "a=p,") != 1 || len(r.dr.Front.Images) != 2 {
		t.Fatalf("after the cool-down the image must be retried natively: %q", raw)
	}
}

// lastUploadIDOf returns the terminal image id of the n-th a=t in raw.
func lastUploadIDOf(t *testing.T, raw string, n int) uint32 {
	t.Helper()
	parts := strings.Split(raw, "\x1b_Ga=t,")
	if len(parts) < n+2 {
		t.Fatalf("no upload #%d in %q", n, raw)
	}
	return lastUploadID(t, "\x1b_Ga=t,"+parts[n+1])
}

// A source with native image placements cannot be copied cell by cell: the placements have to
// come along, clipped to the region.
func TestBlitRectCarriesImagePlacements(t *testing.T) {
	src := kittyBuffer(20, 6)
	src.Clear(style.RGB(0, 0, 0))
	pb := NewPixelBuffer(64, 64)
	fill(pb, 255)
	src.DrawImageWithID(9, Rect{X: 2, Y: 1, W: 8, H: 4}, pb, GraphicsKitty)

	dst := kittyBuffer(20, 6)
	dst.Clear(style.RGB(0, 0, 0))
	dst.BlitRect(src, Rect{X: 0, Y: 1, W: 20, H: 2})
	if len(dst.Images) != 1 {
		t.Fatalf("%d placements arrived, want 1", len(dst.Images))
	}
	if got, want := dst.Images[0].Rect, (Rect{X: 2, Y: 1, W: 8, H: 2}); got != want {
		t.Fatalf("placement arrived as %+v, want it clipped to the region: %+v", got, want)
	}
	if dst.Clip() != (Rect{X: 0, Y: 0, W: 20, H: 6}) {
		t.Fatalf("BlitRect left the clip at %+v", dst.Clip())
	}
}

// A translucent fill over a cell with the terminal's default background blends with what the
// terminal's background is known to be - light on a light terminal - not with a dark stand-in.
func TestTranslucentFillOverDefaultBackgroundUsesTerminalBackground(t *testing.T) {
	veil := style.RGBA(255, 255, 255, 128)
	for _, tc := range []struct {
		name string
		caps Capabilities
		want style.Color
	}{
		{"reported background", Capabilities{HasBackground: true, BackgroundColor: style.RGB(253, 246, 227)}, veil.BlendOver(style.RGB(253, 246, 227))},
		{"known to be light", Capabilities{HasBackground: true, BackgroundIsDark: false}, veil.BlendOver(style.AssumedLightBackdrop)},
		{"known to be dark", Capabilities{HasBackground: true, BackgroundIsDark: true}, veil.BlendOver(style.AssumedDarkBackdrop)},
		{"unknown", Capabilities{}, veil.BlendOver(style.AssumedDarkBackdrop)},
	} {
		b := NewBuffer(4, 1)
		b.Caps = tc.caps
		b.Clear(style.Default)
		b.FillRect(Rect{X: 0, Y: 0, W: 2, H: 1}, veil, 0)
		if got := b.At(0, 0).BG; got != tc.want {
			t.Errorf("%s: preserve-glyph fill gave %+v, want %+v", tc.name, got, tc.want)
		}
		b.FillRect(Rect{X: 2, Y: 0, W: 1, H: 1}, veil, ' ')
		if got := b.At(2, 0).BG; got != tc.want {
			t.Errorf("%s: fill gave %+v, want %+v", tc.name, got, tc.want)
		}
		b.SetCell(3, 0, Cell{Rune: 'x', Width: 1, FG: style.Default, BG: veil})
		if got := b.At(3, 0).BG; got != tc.want {
			t.Errorf("%s: SetCell gave %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func feedAll(data string) []Event {
	var p InputParser
	evs := p.Feed([]byte(data), false)
	return append(evs, p.Feed(nil, true)...)
}

// feedBytewise feeds data one byte per read, as a slow PTY or SSH link may deliver it.
func feedBytewise(data string) []Event {
	var p InputParser
	var evs []Event
	for i := 0; i < len(data); i++ {
		evs = append(evs, p.Feed([]byte{data[i]}, false)...)
	}
	return append(evs, p.Feed(nil, true)...)
}

func kittyBuffer(w, h int) *Buffer {
	b := NewBuffer(w, h)
	b.Caps = Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 8, CellHeightPx: 16}
	return b
}

func fill(pb *PixelBuffer, v byte) {
	for i := range pb.Pix {
		pb.Pix[i] = v
	}
}

func lineText(b *Buffer, y int) string {
	return strings.TrimRight(strings.Split(b.PlainText(), "\n")[y], " ")
}

func TestBeginRegionOutsideTheBufferDrawsNothing(t *testing.T) {
	b := NewBuffer(6, 2)
	b.DrawText(0, 0, 6, "abcdef", style.Default, style.NoColor, style.NoColor, 0, "")
	if got := b.BeginRegion(Rect{X: 10, Y: 5, W: 3, H: 3}, style.Default); !got.Empty() {
		t.Fatalf("BeginRegion outside the buffer returned %+v", got)
	}
	b.DrawText(0, 0, 6, "ZZZZZZ", style.Default, style.NoColor, style.NoColor, 0, "")
	if grow := b.EndRegion(); !grow.Empty() || lineText(b, 0) != "abcdef" {
		t.Fatalf("an empty region let drawing through (%q) or asked for %+v", lineText(b, 0), grow)
	}
}

// testVT is a deliberately small model of a modern terminal (xterm / kitty / ghostty / wezterm
// semantics) used to prove what a byte stream written by DiffRenderer actually puts on screen:
// cursor addressing, pending wrap, SGR state (including colon sub-parameters), wide glyphs that
// erase both halves when either is overwritten, OSC 8 hyperlinks, cursor visibility/shape, and a
// record of every control function a stream executes outside the sequences the model handles.
type testVT struct {
	w, h          int
	cells         []vtCell
	x, y          int
	wrapPending   bool
	pen           vtCell
	cursorVisible bool
	cursorShape   int // DECSCUSR Ps; -1 = never set
	marginTop     int // DECSTBM scroll margins, as row indexes; marginBottom 0 = the last row
	marginBottom  int
	controls      []rune
	oscs          []string
	title         string
}

type vtColor struct {
	kind    uint8 // 0 = terminal default, 1 = RGB, 2 = palette
	r, g, b uint8
	idx     uint8
}

type vtCell struct {
	s      string // Grapheme ("" for the right half of a wide glyph)
	w      int    // 1, 2, or 0 for the right half of a wide glyph
	fg, bg vtColor
	ul     vtColor
	attrs  style.TextAttr
	link   string
}

func newTestVT(w, h int) *testVT {
	vt := &testVT{w: w, h: h, cells: make([]vtCell, w*h), cursorVisible: true, cursorShape: -1}
	for i := range vt.cells {
		vt.cells[i] = vtCell{s: " ", w: 1}
	}
	return vt
}

func (vt *testVT) at(x, y int) vtCell { return vt.cells[y*vt.w+x] }

func (vt *testVT) blank(i int) {
	vt.cells[i] = vtCell{s: " ", w: 1}
}

func (vt *testVT) Write(p []byte) (int, error) {
	vt.feed(p)
	return len(p), nil
}

func (vt *testVT) feed(p []byte) {
	text := make([]byte, 0, 64)
	flush := func() {
		if len(text) == 0 {
			return
		}
		gr := uniseg.NewGraphemes(string(text))
		for gr.Next() {
			vt.print(gr.Str(), gr.Width())
		}
		text = text[:0]
	}
	for i := 0; i < len(p); {
		c := p[i]
		switch {
		case c == 0x1b:
			flush()
			i = vt.escape(p, i)
		case c < 0x20 || c == 0x7f:
			flush()
			switch c {
			case '\r':
				vt.x, vt.wrapPending = 0, false
			case '\n':
				vt.lineFeed()
			default:
				vt.controls = append(vt.controls, rune(c))
			}
			i++
		default:
			r, sz := utf8.DecodeRune(p[i:])
			if r >= 0x80 && r <= 0x9f {
				flush()
				vt.controls = append(vt.controls, r)
				i += sz
				continue
			}
			text = append(text, p[i:i+sz]...)
			i += sz
		}
	}
	flush()
}

func (vt *testVT) lineFeed() {
	vt.wrapPending = false
	if vt.y < vt.h-1 {
		vt.y++
		return
	}
	copy(vt.cells, vt.cells[vt.w:])
	for i := len(vt.cells) - vt.w; i < len(vt.cells); i++ {
		vt.blank(i)
	}
}

// eraseOverlap blanks every wide glyph that overlaps column x of the cursor row.
func (vt *testVT) eraseOverlap(x int) {
	row := vt.y * vt.w
	c := vt.cells[row+x]
	switch {
	case c.w == 0 && x > 0:
		vt.blank(row + x - 1)
		vt.blank(row + x)
	case c.w == 2 && x+1 < vt.w:
		vt.blank(row + x)
		vt.blank(row + x + 1)
	}
}

func (vt *testVT) print(cluster string, width int) {
	if width <= 0 {
		return
	}
	if vt.wrapPending {
		vt.x = 0
		vt.lineFeed()
	}
	if width == 2 && vt.x == vt.w-1 {
		vt.x = 0
		vt.lineFeed()
	}
	vt.eraseOverlap(vt.x)
	if width == 2 {
		vt.eraseOverlap(vt.x + 1)
	}
	row := vt.y * vt.w
	cell := vt.pen
	cell.s, cell.w = cluster, width
	vt.cells[row+vt.x] = cell
	if width == 2 {
		cont := vt.pen
		cont.s, cont.w = "", 0
		vt.cells[row+vt.x+1] = cont
	}
	vt.x += width
	if vt.x >= vt.w {
		vt.x = vt.w - 1
		vt.wrapPending = true
	}
}

// escape consumes one escape sequence starting at p[i] (ESC) and returns the next index.
func (vt *testVT) escape(p []byte, i int) int {
	if i+1 >= len(p) {
		return len(p)
	}
	switch p[i+1] {
	case '[':
		j := i + 2
		for j < len(p) && (p[j] < 0x40 || p[j] > 0x7e) {
			j++
		}
		if j >= len(p) {
			return len(p)
		}
		vt.csi(string(p[i+2:j]), p[j])
		return j + 1
	case ']', 'P', '_', '^', 'X':
		kind := p[i+1]
		j := i + 2
		for j < len(p) {
			if kind == ']' && p[j] == 0x07 {
				vt.osc(string(p[i+2 : j]))
				return j + 1
			}
			if p[j] == 0x1b && j+1 < len(p) && p[j+1] == '\\' {
				if kind == ']' {
					vt.osc(string(p[i+2 : j]))
				}
				return j + 2
			}
			j++
		}
		return len(p)
	default:
		return i + 2
	}
}

func (vt *testVT) osc(payload string) {
	vt.oscs = append(vt.oscs, payload)
	switch {
	case strings.HasPrefix(payload, "8;"):
		rest := payload[2:]
		if k := strings.IndexByte(rest, ';'); k >= 0 {
			vt.pen.link = rest[k+1:]
		}
	case strings.HasPrefix(payload, "0;"), strings.HasPrefix(payload, "2;"):
		vt.title = payload[2:]
	}
}

func (vt *testVT) csi(params string, final byte) {
	switch final {
	case 'H', 'f':
		row, col := 1, 1
		parts := strings.Split(params, ";")
		if len(parts) > 0 && parts[0] != "" {
			row, _ = strconv.Atoi(parts[0])
		}
		if len(parts) > 1 && parts[1] != "" {
			col, _ = strconv.Atoi(parts[1])
		}
		vt.y = min(max(row, 1), vt.h) - 1
		vt.x = min(max(col, 1), vt.w) - 1
		vt.wrapPending = false
	case 'C':
		n := 1
		if params != "" {
			n, _ = strconv.Atoi(params)
		}
		vt.x = min(vt.x+max(n, 1), vt.w-1)
		vt.wrapPending = false
	case 'r':
		// DECSTBM: set the scroll margins (none given: the whole screen) and home the cursor.
		top, bottom := 1, vt.h
		parts := strings.Split(params, ";")
		if len(parts) > 0 && parts[0] != "" {
			top, _ = strconv.Atoi(parts[0])
		}
		if len(parts) > 1 && parts[1] != "" {
			bottom, _ = strconv.Atoi(parts[1])
		}
		if top >= 1 && bottom <= vt.h && top < bottom {
			vt.marginTop, vt.marginBottom = top-1, bottom-1
			vt.x, vt.y, vt.wrapPending = 0, 0, false
		}
	case 'L', 'M':
		// IL / DL: insert or delete lines at the cursor row, moving the lines below it down or
		// up as far as the bottom margin. Outside the margins they do nothing. Lines that come
		// in are erased with the pen's background.
		n := 1
		if params != "" {
			n, _ = strconv.Atoi(params)
		}
		bottom := vt.marginBottom
		if bottom == 0 {
			bottom = vt.h - 1
		}
		if vt.y < vt.marginTop || vt.y > bottom {
			break
		}
		n = min(max(n, 1), bottom-vt.y+1)
		row := func(y int) []vtCell { return vt.cells[y*vt.w : (y+1)*vt.w] }
		erase := func(y int) {
			for x := range row(y) {
				row(y)[x] = vtCell{s: " ", w: 1, bg: vt.pen.bg}
			}
		}
		if final == 'M' {
			for y := vt.y; y+n <= bottom; y++ {
				copy(row(y), row(y+n))
			}
			for y := bottom - n + 1; y <= bottom; y++ {
				erase(y)
			}
		} else {
			for y := bottom; y-n >= vt.y; y-- {
				copy(row(y), row(y-n))
			}
			for y := vt.y; y < vt.y+n; y++ {
				erase(y)
			}
		}
		vt.x, vt.wrapPending = 0, false
	case 'm':
		vt.sgr(params)
	case 'h', 'l':
		if params == "?25" {
			vt.cursorVisible = final == 'h'
		}
	case 'q':
		if strings.HasSuffix(params, " ") {
			vt.cursorShape, _ = strconv.Atoi(strings.TrimSuffix(params, " "))
			if params == " " {
				vt.cursorShape = 0
			}
		}
	}
}

func vtParseColor(fields []string) (vtColor, int) {
	// fields[0] is the selector (2 or 5) and the rest are its arguments.
	if len(fields) == 0 {
		return vtColor{}, 0
	}
	switch fields[0] {
	case "5":
		if len(fields) < 2 {
			return vtColor{}, len(fields)
		}
		n, _ := strconv.Atoi(fields[1])
		return vtColor{kind: 2, idx: uint8(n)}, 2
	case "2":
		if len(fields) < 4 {
			return vtColor{}, len(fields)
		}
		r, _ := strconv.Atoi(fields[1])
		g, _ := strconv.Atoi(fields[2])
		b, _ := strconv.Atoi(fields[3])
		return vtColor{kind: 1, r: uint8(r), g: uint8(g), b: uint8(b)}, 4
	}
	return vtColor{}, 1
}

func (vt *testVT) sgr(params string) {
	if params == "" {
		params = "0"
	}
	parts := strings.Split(params, ";")
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		if strings.Contains(p, ":") {
			sub := strings.Split(p, ":")
			switch sub[0] {
			case "4":
				vt.pen.attrs &^= style.AttrUnderline | style.AttrCurlyUnderline | style.AttrDottedUnderline | style.AttrDashedUnderline
				switch sub[1] {
				case "1":
					vt.pen.attrs |= style.AttrUnderline
				case "3":
					vt.pen.attrs |= style.AttrCurlyUnderline
				case "4":
					vt.pen.attrs |= style.AttrDottedUnderline
				case "5":
					vt.pen.attrs |= style.AttrDashedUnderline
				}
			case "38", "48", "58":
				args := sub[1:]
				if len(args) > 0 && args[0] == "2" && len(args) == 5 {
					args = append([]string{"2"}, args[2:]...) // drop the colour-space id
				}
				c, _ := vtParseColor(args)
				switch sub[0] {
				case "38":
					vt.pen.fg = c
				case "48":
					vt.pen.bg = c
				default:
					vt.pen.ul = c
				}
			}
			continue
		}
		n, _ := strconv.Atoi(p)
		switch {
		case n == 0:
			link := vt.pen.link
			vt.pen = vtCell{link: link}
		case n == 1:
			vt.pen.attrs |= style.AttrBold
		case n == 2:
			vt.pen.attrs |= style.AttrDim
		case n == 3:
			vt.pen.attrs |= style.AttrItalic
		case n == 4:
			vt.pen.attrs |= style.AttrUnderline
		case n == 5:
			vt.pen.attrs |= style.AttrBlink
		case n == 7:
			vt.pen.attrs |= style.AttrReverse
		case n == 9:
			vt.pen.attrs |= style.AttrStrikethrough
		case n == 22:
			vt.pen.attrs &^= style.AttrBold | style.AttrDim
		case n == 23:
			vt.pen.attrs &^= style.AttrItalic
		case n == 24:
			vt.pen.attrs &^= style.AttrUnderline | style.AttrCurlyUnderline | style.AttrDottedUnderline | style.AttrDashedUnderline
		case n == 25:
			vt.pen.attrs &^= style.AttrBlink
		case n == 27:
			vt.pen.attrs &^= style.AttrReverse
		case n == 29:
			vt.pen.attrs &^= style.AttrStrikethrough
		case n == 39:
			vt.pen.fg = vtColor{}
		case n == 49:
			vt.pen.bg = vtColor{}
		case n == 59:
			vt.pen.ul = vtColor{}
		case n >= 30 && n <= 37:
			vt.pen.fg = vtColor{kind: 2, idx: uint8(n - 30)}
		case n >= 90 && n <= 97:
			vt.pen.fg = vtColor{kind: 2, idx: uint8(n - 90 + 8)}
		case n >= 40 && n <= 47:
			vt.pen.bg = vtColor{kind: 2, idx: uint8(n - 40)}
		case n >= 100 && n <= 107:
			vt.pen.bg = vtColor{kind: 2, idx: uint8(n - 100 + 8)}
		case n == 38 || n == 48 || n == 58:
			c, used := vtParseColor(parts[i+1:])
			i += used
			switch n {
			case 38:
				vt.pen.fg = c
			case 48:
				vt.pen.bg = c
			default:
				vt.pen.ul = c
			}
		}
	}
}

// vtExpectColor converts a buffer colour to what a TrueColor terminal shows for it.
func vtExpectColor(c style.Color) vtColor {
	switch c.Kind {
	case style.ColorRGB:
		return vtColor{kind: 1, r: c.R, g: c.G, b: c.B}
	case style.ColorANSI256, style.ColorANSI16:
		return vtColor{kind: 2, idx: c.Index}
	default:
		return vtColor{}
	}
}

func cellGlyph(c Cell) string {
	switch {
	case c.Grapheme != "":
		return c.Grapheme
	case c.Rune == 0:
		return " "
	default:
		return string(c.Rune)
	}
}

func (vt *testVT) text() string {
	var sb strings.Builder
	for y := 0; y < vt.h; y++ {
		for x := 0; x < vt.w; x++ {
			c := vt.at(x, y)
			if c.w == 0 {
				continue
			}
			sb.WriteString(c.s)
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

// flushTo encodes the next frame of dr and feeds it to vt.
func flushTo(t *testing.T, dr *DiffRenderer, vt *testVT, forceFull bool) []byte {
	t.Helper()
	out, _ := dr.DiffEncode(forceFull)
	cp := append([]byte(nil), out...)
	vt.feed(cp)
	return cp
}
