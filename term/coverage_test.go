package term

import (
	"bytes"
	"image"
	"image/color"
	"io"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func TestMemoryTerminalComprehensive(t *testing.T) {
	mt := NewMemoryTerminal(80, 24)
	if err := mt.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw: %v", err)
	}
	if err := mt.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	w, h, err := mt.Size()
	if err != nil || w != 80 || h != 24 {
		t.Fatalf("Size = (%d,%d,%v), want (80,24,nil)", w, h, err)
	}

	mt.SetSize(120, 40)
	select {
	case ev := <-mt.ResizeCh():
		if ev.Width != 120 || ev.Height != 40 {
			t.Fatalf("unexpected ResizeEvent: %+v", ev)
		}
	default:
		t.Fatal("expected ResizeEvent on ResizeCh")
	}
	// Overflow resizeCh silently drops via default branch without blocking.
	for i := 0; i < 20; i++ {
		mt.SetSize(100+i, 30)
	}

	mt.PushInput([]byte("abc"))
	var buf [8]byte
	n, err := mt.Read(buf[:])
	if err != nil || string(buf[:n]) != "abc" {
		t.Fatalf("Read = (%q,%v), want ('abc',nil)", buf[:n], err)
	}

	if _, err := mt.Write([]byte("hello")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if got := mt.Output(); got != "hello" {
		t.Fatalf("Output = %q, want 'hello'", got)
	}
	mt.ResetOutput()
	if got := mt.Output(); got != "" {
		t.Fatalf("Output after ResetOutput = %q, want empty", got)
	}

	caps := mt.Capabilities()
	if !caps.SyncOutput || mt.ColorProfile() != style.ProfileTrueColor {
		t.Fatalf("unexpected initial capabilities: %+v", caps)
	}
	caps.ColorProfile = style.ProfileANSI256
	caps.KittyGraphics = true
	mt.ApplyCapabilities(caps)
	if mt.ColorProfile() != style.ProfileANSI256 || !mt.Capabilities().KittyGraphics {
		t.Fatalf("ApplyCapabilities did not update state: %+v", mt.Capabilities())
	}

	if err := mt.SetTitle("Matrix"); err != nil || mt.Title() != "Matrix" {
		t.Fatalf("SetTitle/Title failed: %q, %v", mt.Title(), err)
	}
	if err := mt.CopyClipboard("copied"); err != nil || mt.Clipboard() != "copied" {
		t.Fatalf("CopyClipboard/Clipboard failed: %q, %v", mt.Clipboard(), err)
	}

	if err := mt.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := mt.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := mt.Read(buf[:]); err != io.EOF {
		t.Fatalf("Read after Close = %v, want io.EOF", err)
	}
}

func TestEnvDetectionAndSequences(t *testing.T) {
	// DetectColorProfile wrappers (just ensure callable without panic)
	_ = DetectColorProfile()
	_ = DetectCapabilities()

	if got := DetectColorProfileFromEnv(nil); got != style.ProfileANSI16 {
		t.Fatalf("nil getenv profile = %v, want ANSI16", got)
	}
	envCases := []struct {
		env  map[string]string
		want style.ColorProfile
	}{
		{map[string]string{"NO_COLOR": "1", "COLORTERM": "truecolor"}, style.ProfileNone},
		{map[string]string{"COLORTERM": "24bit"}, style.ProfileTrueColor},
		{map[string]string{"TERM": "xterm-kitty"}, style.ProfileTrueColor},
		{map[string]string{"TERM": "xterm-256color"}, style.ProfileANSI256},
		{map[string]string{"TERM": "dumb"}, style.ProfileANSI16},
		{map[string]string{"TERM": "xterm"}, style.ProfileANSI256},
	}
	for _, tc := range envCases {
		getenv := func(k string) string { return tc.env[k] }
		if got := DetectColorProfileFromEnv(getenv); got != tc.want {
			t.Fatalf("DetectColorProfileFromEnv(%v) = %v, want %v", tc.env, got, tc.want)
		}
	}

	_ = DetectCapabilitiesFromEnv(nil)
	capsDark := DetectCapabilitiesFromEnv(func(k string) string {
		switch k {
		case "TERM":
			return "foot"
		case "COLORFGBG":
			return "15;0"
		case "SSH_TTY":
			return "/dev/pts/0"
		}
		return ""
	})
	if !capsDark.Sixel || !capsDark.KittyKeyboard || !capsDark.InSSH || !capsDark.HasBackground || !capsDark.BackgroundIsDark {
		t.Fatalf("unexpected foot+COLORFGBG caps: %+v", capsDark)
	}

	capsLight := DetectCapabilitiesFromEnv(func(k string) string {
		switch k {
		case "TERM_PROGRAM":
			return "Apple_Terminal"
		case "COLORFGBG":
			return "0;15"
		case "STY":
			return "1234.pts"
		case "TMUX":
			return "/tmp/tmux"
		}
		return ""
	})
	if capsLight.SyncOutput || capsLight.OSC8 || !capsLight.InScreen || !capsLight.InTmux || !capsLight.HasBackground || capsLight.BackgroundIsDark {
		t.Fatalf("unexpected legacy+screen+light caps: %+v", capsLight)
	}

	for _, bad := range []string{"", "15", "x;y", "0;99"} {
		if _, ok := detectColorFGBGDark(bad); ok {
			t.Fatalf("detectColorFGBGDark(%q) should be ok=false", bad)
		}
	}

	osc := FormatOSC52Clipboard("hi")
	if !strings.HasPrefix(osc, "\x1b]52;c;") || !strings.HasSuffix(osc, "\x07") {
		t.Fatalf("unexpected OSC52 sequence: %q", osc)
	}
	title := FormatWindowTitle("a\x1bb\x07c\nd\re")
	if title != "\x1b]2;abc de\x07" {
		t.Fatalf("unexpected FormatWindowTitle: %q", title)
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

func TestGraphicsModesBlockRunsSixelMedianCutAndDemote(t *testing.T) {
	// GraphicsMode.String and SubcellDimensions
	modes := []GraphicsMode{GraphicsAuto, GraphicsHalfBlock, GraphicsQuadrant, GraphicsSextant, GraphicsBraille, GraphicsSixel, GraphicsKitty, GraphicsMode(99)}
	for _, m := range modes {
		if m.String() == "" {
			t.Fatalf("empty String for GraphicsMode(%d)", m)
		}
		sx, sy := SubcellDimensions(m, Capabilities{CellWidthPx: 10, CellHeightPx: 20})
		if sx <= 0 || sy <= 0 {
			t.Fatalf("invalid SubcellDimensions for %v: %dx%d", m, sx, sy)
		}
	}
	if ResolveGraphicsMode(GraphicsKitty, Capabilities{Sixel: true}) != GraphicsSixel {
		t.Fatal("expected Kitty->Sixel fallback")
	}
	if ResolveGraphicsMode(GraphicsKitty, Capabilities{}) != GraphicsHalfBlock {
		t.Fatal("expected Kitty->HalfBlock fallback")
	}
	if ResolveGraphicsMode(GraphicsSixel, Capabilities{}) != GraphicsHalfBlock {
		t.Fatal("expected Sixel->HalfBlock fallback")
	}

	// PixelBufferFromImage variants & PixelBuffer image.Image interface
	if pb := PixelBufferFromImage(nil); pb.Width != 0 || pb.Height != 0 {
		t.Fatalf("nil image -> %dx%d", pb.Width, pb.Height)
	}
	pbSrc := NewPixelBuffer(4, 4)
	pbSrc.Clear(style.NoColor)
	pbSrc.SetPixel(1, 1, style.RGB(11, 22, 33))
	if pbSrc.ColorModel() != color.NRGBAModel {
		t.Fatal("unexpected ColorModel")
	}
	if pbSrc.At(-1, 0) != (color.NRGBA{}) {
		t.Fatal("expected zero color out of bounds")
	}
	if pbSrc.At(1, 1) != (color.NRGBA{11, 22, 33, 255}) {
		t.Fatalf("unexpected At(1,1): %+v", pbSrc.At(1, 1))
	}
	if cp := PixelBufferFromImage(pbSrc); cp.Pixel(1, 1) != style.RGB(11, 22, 33) {
		t.Fatalf("PixelBuffer copy failed: %+v", cp.Pixel(1, 1))
	}

	nrgba := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	nrgba.SetNRGBA(0, 0, color.NRGBA{40, 50, 60, 200})
	if conv := PixelBufferFromImage(nrgba); conv.Pixel(0, 0) != style.RGBA(40, 50, 60, 200) {
		t.Fatalf("NRGBA conversion failed: %+v", conv.Pixel(0, 0))
	}

	ycbcr := image.NewYCbCr(image.Rect(0, 0, 2, 2), image.YCbCrSubsampleRatio444)
	ycbcr.Y[0], ycbcr.Cb[0], ycbcr.Cr[0] = 128, 128, 128
	if conv := PixelBufferFromImage(ycbcr); conv.Pixel(0, 0).A != 255 {
		t.Fatalf("YCbCr conversion failed: %+v", conv.Pixel(0, 0))
	}

	gray := image.NewGray(image.Rect(0, 0, 2, 2))
	gray.SetGray(1, 1, color.Gray{Y: 180})
	if conv := PixelBufferFromImage(gray); conv.Pixel(1, 1).R != 180 {
		t.Fatalf("Gray conversion failed: %+v", conv.Pixel(1, 1))
	}

	if sub := pbSrc.SubImage(10, 10, 2, 2); sub.Width != 0 || sub.Height != 0 {
		t.Fatalf("out-of-bounds SubImage should be empty, got %dx%d", sub.Width, sub.Height)
	}
	pbSrc.ScaleInto(nil, 2, 2)
	same := NewPixelBuffer(4, 4)
	pbSrc.ScaleInto(same, 4, 4)
	pbSrc.ScaleInto(same, 0, 0)

	// BlitBlockRuns, DrawImage across all modes, partial clip cropping, DemoteImagesInRect
	buf := NewBuffer(12, 8)
	buf.Clear(style.RGB(10, 10, 10))
	img := NewPixelBuffer(8, 8)
	img.FillRect(0, 0, 8, 8, style.RGB(200, 100, 50))
	img.SetPixel(0, 0, style.RGBA(10, 20, 30, 128))
	img.SetPixel(1, 0, style.RGBA(0, 0, 0, 0))
	buf.BlitBlockRuns(Rect{0, 0, 6, 3}, img, 0)
	buf.BlitBlockRuns(Rect{0, 0, 6, 3}, nil, 2)

	buf.DrawImage(Rect{0, 0, 4, 2}, img, GraphicsQuadrant)
	buf.DrawImage(Rect{4, 0, 4, 2}, img, GraphicsSextant)
	buf.DrawImage(Rect{8, 0, 4, 2}, img, GraphicsBraille)
	buf.DrawImage(Rect{0, 2, 4, 2}, img, GraphicsHalfBlock)

	// Native Kitty + Sixel with partial clip + DemoteImagesInRect
	buf.Caps = Capabilities{KittyGraphics: true, Sixel: true, CellWidthPx: 4, CellHeightPx: 8}
	buf.PushClip(Rect{1, 1, 6, 6})
	buf.DrawImageWithID(0, Rect{0, 0, 4, 4}, img, GraphicsKitty)
	buf.DrawImageWithID(42, Rect{3, 3, 4, 4}, img, GraphicsSixel)
	buf.PopClip()
	if len(buf.Images) != 2 {
		t.Fatalf("expected 2 native placements, got %d", len(buf.Images))
	}
	buf.DemoteImagesInRect(Rect{1, 1, 2, 2}) // demotes Kitty placement, keeps Sixel placement
	if len(buf.Images) != 1 || buf.Images[0].ID != 42 {
		t.Fatalf("expected only Sixel placement ID=42 to remain after demote, got %+v", buf.Images)
	}

	// Sixel >256 unique colors triggers median-cut quantization + multiple 6px bands + transparency
	big := NewPixelBuffer(32, 16)
	for y := 0; y < 16; y++ {
		for x := 0; x < 32; x++ {
			if x == 0 && y == 0 {
				continue // transparent
			}
			big.SetPixel(x, y, style.RGB(uint8(x*8), uint8(y*16), uint8((x+y)*5)))
		}
	}
	sixel := EncodeSixelImage(big)
	if !bytes.HasPrefix(sixel, []byte("\x1bP0;1;0q")) || !bytes.HasSuffix(sixel, []byte("\x1b\\")) {
		t.Fatalf("unexpected Sixel framing")
	}

	// Kitty compression + >4096 byte chunking + Quiet=0
	large := NewPixelBuffer(64, 64)
	for i := 0; i < len(large.Pix); i += 4 {
		large.Pix[i] = uint8(i)
		large.Pix[i+1] = uint8(i >> 3)
		large.Pix[i+2] = uint8(i >> 5)
		large.Pix[i+3] = 255
	}
	kittyRaw := EncodeKittyImage(large, KittyEncodeOptions{ID: 5, Cols: 8, Rows: 4, Quiet: 0})
	if bytes.Count(kittyRaw, []byte("\x1b_G")) < 2 {
		t.Fatalf("expected multi-chunk Kitty transmission")
	}
	kittyZ := EncodeKittyImage(img, KittyEncodeOptions{ID: 6, Compress: true, Quiet: 2})
	if len(kittyZ) == 0 {
		t.Fatal("expected non-empty compressed Kitty output")
	}
	if len(AppendKittyDelete(nil, 0)) != 0 {
		t.Fatal("AppendKittyDelete id=0 should be a no-op")
	}
	if !bytes.Contains(AppendKittyDeleteAll(nil), []byte("d=A")) {
		t.Fatal("expected AppendKittyDeleteAll command")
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

func TestInputParserAllKeyProtocolsAndProbeHelpers(t *testing.T) {
	var p InputParser

	// Lone ESC flush & nil feed
	if evs := p.Feed([]byte{0x1b}, false); len(evs) != 0 || !p.HasPendingEscape() {
		t.Fatal("expected pending escape after lone ESC")
	}
	if evs := p.Feed(nil, true); len(evs) != 1 || evs[0].(KeyEvent).Key != KeyEscape || p.HasPendingEscape() {
		t.Fatalf("expected KeyEscape on flush, got %#v", evs)
	}

	// Control bytes, double ESC, Alt+ctrl, Alt+space, Alt+UTF8, partial UTF-8
	ctrlStream := []byte{0x00, '\r', '\t', 0x7f, 0x01, 0x1c, 0x1b, 0x1b, 0x1b, 0x01, 0x1b, ' ', 0x1b, 0xc3, 0xa9}
	evs := p.Feed(ctrlStream, true)
	if len(evs) < 9 {
		t.Fatalf("expected control/alt events, got %#v", evs)
	}

	// Incomplete UTF-8 waits then recovers cleanly
	if evs := p.Feed([]byte{0xc3}, false); len(evs) != 0 {
		t.Fatalf("expected incomplete utf8 prefix to wait, got %#v", evs)
	}
	evs = p.Feed([]byte{'a', 'b', 'c', 'd'}, false)
	if len(evs) != 5 {
		t.Fatalf("expected invalid utf8 recovery yielding RuneError+'a','b','c','d', got %#v", evs)
	}

	// SS3 keys
	for _, b := range []byte{'A', 'B', 'C', 'D', 'H', 'F', 'P', 'Q', 'R', 'S', 'X'} {
		evs = p.Feed([]byte{'\x1b', 'O', b}, false)
		if len(evs) != 1 {
			t.Fatalf("SS3 %c failed: %#v", b, evs)
		}
	}

	// CSI keys + modifiers + tilde codes
	csiSeqs := []string{
		"\x1b[A", "\x1b[B", "\x1b[C", "\x1b[D", "\x1b[H", "\x1b[F", "\x1b[Z",
		"\x1b[P", "\x1b[Q", "\x1b[R", "\x1b[S", "\x1b[1;9A", "\x1b[1;3B",
		"\x1b[1~", "\x1b[2~", "\x1b[3~", "\x1b[4~", "\x1b[5~", "\x1b[6~", "\x1b[7~", "\x1b[8~",
		"\x1b[11~", "\x1b[12~", "\x1b[13~", "\x1b[14~", "\x1b[15~", "\x1b[17~", "\x1b[18~",
		"\x1b[19~", "\x1b[20~", "\x1b[21~", "\x1b[23~", "\x1b[24~", "\x1b[99~",
		"\x1b[O", // FocusOut
	}
	for _, seq := range csiSeqs {
		if got := p.Feed([]byte(seq), false); len(got) != 1 {
			t.Fatalf("CSI %q returned %#v", seq, got)
		}
	}

	// Kitty special keys, repeat, release (ignored), invalid
	kittySeqs := []string{
		"\x1b[9;2u", "\x1b[9;1u", "\x1b[13;1:2u", "\x1b[27u", "\x1b[32u", "\x1b[127u", "\x1b[97;1:3u", "\x1b[;u",
	}
	var kCount int
	for _, seq := range kittySeqs {
		kCount += len(p.Feed([]byte(seq), false))
	}
	if kCount != 6 {
		t.Fatalf("expected 6 kitty events (1 release ignored, 1 bad ignored), got %d", kCount)
	}

	// SGR mouse press/release/drag/move/wheel/mods/invalid
	mouseSeqs := []string{
		"\x1b[<0;1;1M", "\x1b[<1;2;2M", "\x1b[<2;3;3M", "\x1b[<3;4;4m",
		"\x1b[<32;5;5M", "\x1b[<35;6;6M", "\x1b[<64;1;1M", "\x1b[<65;1;1M",
		"\x1b[<66;1;1M", "\x1b[<67;1;1M", "\x1b[<28;1;1M", "\x1b[<;1;1M",
	}
	var mCount int
	for _, seq := range mouseSeqs {
		mCount += len(p.Feed([]byte(seq), false))
	}
	if mCount != 11 {
		t.Fatalf("expected 11 mouse events, got %d", mCount)
	}

	// Malformed CSI / OSC / DCS / APC recovery
	_ = p.Feed([]byte("\x1b["+strings.Repeat("1;", 70)+"m"), false)
	_ = p.Feed([]byte("\x1b]11;"+strings.Repeat("a", 4100)+"\x07"), false)
	_ = p.Feed([]byte("\x1bP"+strings.Repeat("a", 4100)+"\x1b\\"), false)
	_ = p.Feed([]byte("\x1b]11;abc\x1bX"), false)
	_ = p.Feed([]byte("\x1bPabc\x1bX"), false)
	_ = p.Feed([]byte("\x1b[?;u\x1b[?c\x1b[?1;$y\x1b[?997;9n\x1b[6;0;0t"), false)

	// KeyEvent.String all remaining key constants + ModSuper + isEvent markers
	allKeys := []Key{
		KeyUnknown, KeyEnter, KeyTab, KeyBackTab, KeyBackspace, KeyEscape, KeySpace,
		KeyUp, KeyDown, KeyLeft, KeyRight, KeyHome, KeyEnd, KeyPageUp, KeyPageDown,
		KeyInsert, KeyDelete, KeyF1, KeyF2, KeyF3, KeyF4, KeyF5, KeyF6,
		KeyF7, KeyF8, KeyF9, KeyF10, KeyF11, KeyF12,
	}
	for _, k := range allKeys {
		ke := KeyEvent{Key: k, Mod: ModCtrl | ModAlt | ModSuper | ModShift}
		if ke.String() == "" {
			t.Fatalf("empty String for key %d", k)
		}
		ke.isEvent()
	}
	MouseEvent{}.isEvent()
	PasteEvent{}.isEvent()
	ResizeEvent{}.isEvent()
	FocusEvent{}.isEvent()

	// Probe helpers & XTVERSION hints
	if seq := ProbeSequence(Capabilities{MouseSGR: false}); seq != "" {
		t.Fatalf("expected empty ProbeSequence for dumb terminal, got %q", seq)
	}
	fullSeq := ProbeSequence(Capabilities{MouseSGR: true, OSC8: true})
	if !strings.Contains(fullSeq, SeqQueryXTVersion) || !strings.Contains(fullSeq, SeqQueryKittyGraphics) {
		t.Fatalf("expected full ProbeSequence, got %q", fullSeq)
	}
	respEvents := []Event{
		DA1Event{}, DECRPMEvent{}, KittyKeyboardEvent{}, KittyGraphicsEvent{},
		XTVersionEvent{}, BackgroundColorEvent{}, CellSizeEvent{}, ColorSchemeEvent{},
	}
	for _, ev := range respEvents {
		ev.isEvent()
		if !IsTerminalResponseEvent(ev) {
			t.Fatalf("IsTerminalResponseEvent(%T) = false", ev)
		}
	}
	if IsTerminalResponseEvent(KeyEvent{}) || IsTerminalResponseEvent(nil) {
		t.Fatal("KeyEvent/nil should not be terminal response events")
	}

	ps := NewProbeState(Capabilities{OSC8: true, KittyKeyboard: true, KittyGraphics: true, Sixel: true})
	ps.ApplyEvent(XTVersionEvent{Name: "tmux 3.4 kitty"})
	ps.ApplyEvent(ColorSchemeEvent{Dark: true})
	ps.ApplyEvent(BackgroundColorEvent{Color: style.RGB(250, 250, 250)})
	ps.ApplyEvent(CellSizeEvent{WidthPx: 9, HeightPx: 18})
	ps.ApplyEvent(DECRPMEvent{Mode: 2026, Status: 1})
	ps.ApplyEvent(DECRPMEvent{Mode: 2031, Status: 3})
	ps.ApplyEvent(DA1Event{DeviceClass: 62, Params: []int{1, 2}}) // no 4 -> clears Sixel
	ps.ApplyEvent(ColorSchemeEvent{Dark: true})                   // post-DA1 theme change overrides OSC11!
	if consumed, _ := ps.ApplyEvent(KeyEvent{Key: KeyEnter}); consumed {
		t.Fatal("user KeyEvent should not be consumed by ProbeState")
	}
	final := ps.Finalize()
	if !final.InTmux || final.KittyKeyboard || final.KittyGraphics || final.Sixel || !final.BackgroundIsDark {
		t.Fatalf("unexpected finalized ProbeState caps: %+v", final)
	}
}
