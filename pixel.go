package matrix

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"math/bits"
	"slices"
	"weak"
)

// GraphicsMode selects how a [PixelBuffer] or [PixelCanvas] is rasterized to the terminal.
type GraphicsMode uint8

// GraphicsMode constants choose native pixel protocols or Unicode subcell blitters.
const (
	// GraphicsAuto selects the highest fidelity protocol supported by the terminal:
	// Kitty Graphics -> DEC Sixel -> HalfBlock 1x2 RGBA.
	GraphicsAuto GraphicsMode = iota
	// GraphicsHalfBlock renders 1x2 RGBA subpixels per cell using U+2580 / U+2584 (universal).
	GraphicsHalfBlock
	// GraphicsQuadrant renders 2x2 subpixels per cell using Unicode block quadrants with 2-color clustering.
	GraphicsQuadrant
	// GraphicsSextant renders 2x3 subpixels per cell using Unicode 13.0 legacy computing sextants.
	GraphicsSextant
	// GraphicsBraille renders 2x4 subpixels per cell using Unicode Braille patterns (U+2800..U+28FF).
	GraphicsBraille
	// GraphicsASCII renders 1x1 cell luminance glyphs for plain ASCII fallbacks.
	GraphicsASCII
	// GraphicsSixel renders native DEC Sixel graphics (falls back to HalfBlock if unsupported).
	GraphicsSixel
	// GraphicsKitty renders native Kitty Graphics Protocol RGBA images (falls back to Sixel -> HalfBlock if unsupported).
	GraphicsKitty
)

// String returns the lowercase name of the graphics mode.
func (m GraphicsMode) String() string {
	switch m {
	case GraphicsAuto:
		return "auto"
	case GraphicsHalfBlock:
		return "halfblock"
	case GraphicsQuadrant:
		return "quadrant"
	case GraphicsSextant:
		return "sextant"
	case GraphicsBraille:
		return "braille"
	case GraphicsASCII:
		return "ascii"
	case GraphicsSixel:
		return "sixel"
	case GraphicsKitty:
		return "kitty"
	default:
		return "unknown"
	}
}

// BlitQuality controls how Unicode subcell blitters (HalfBlock, Quadrant, Sextant,
// Braille, ASCII) trade exact 24-bit per-subpixel color accuracy against wire bandwidth
// and terminal glyph-atlas working set.
type BlitQuality uint8

// BlitQuality constants select exact 24-bit output or uniform color coalescing/quantization.
const (
	// BlitDefault inherits the root's configured BlitQuality (defaulting to BlitExact).
	BlitDefault BlitQuality = iota
	// BlitExact preserves exact 24-bit sRGB pixel colors on every subpixel.
	BlitExact
	// BlitBalanced merges low-contrast subpixel pairs into solid RGB555 spaces and
	// quantizes high-contrast edge glyphs to uniform RGB444 (4,096 colors).
	BlitBalanced
	// BlitCompact merges smooth subpixel pairs into solid RGB555 spaces and quantizes
	// high-contrast edge glyphs to uniform RGB333 (512 colors), strictly bounding
	// glyph-atlas working sets during sustained 60+ FPS 3D animation.
	BlitCompact
	// BlitAuto dynamically scales between BlitExact, BlitBalanced, and BlitCompact
	// (plus temporal color deadband) using measured end-to-end TerminalRTT and write
	// latency to hold the target FPS without terminal-specific heuristics.
	BlitAuto
)

// String returns the lowercase name of the blit quality level.
func (q BlitQuality) String() string {
	switch q {
	case BlitDefault:
		return "default"
	case BlitExact:
		return "exact"
	case BlitBalanced:
		return "balanced"
	case BlitCompact:
		return "compact"
	case BlitAuto:
		return "auto"
	default:
		return "unknown"
	}
}

func resolveGraphicsMode(requested GraphicsMode, caps Capabilities) GraphicsMode {
	switch requested {
	case GraphicsAuto:
		if caps.KittyGraphics {
			return GraphicsKitty
		}
		if caps.Sixel {
			return GraphicsSixel
		}
		return GraphicsHalfBlock
	case GraphicsKitty:
		if caps.KittyGraphics {
			return GraphicsKitty
		}
		if caps.Sixel {
			return GraphicsSixel
		}
		return GraphicsHalfBlock
	case GraphicsSixel:
		if caps.Sixel {
			return GraphicsSixel
		}
		return GraphicsHalfBlock
	default:
		return requested
	}
}

func subcellDimensions(mode GraphicsMode, caps Capabilities) (int, int) {
	switch mode {
	case GraphicsHalfBlock:
		return 1, 2
	case GraphicsQuadrant:
		return 2, 2
	case GraphicsSextant:
		return 2, 3
	case GraphicsBraille:
		return 2, 4
	case GraphicsASCII:
		return 1, 1
	case GraphicsKitty, GraphicsSixel:
		cw, ch := caps.CellWidthPx, caps.CellHeightPx
		if cw <= 0 {
			cw = 8
		}
		if ch <= 0 {
			ch = 16
		}
		return cw, ch
	default:
		return 1, 2
	}
}

type pixelRect struct {
	X, Y, W, H int
}

func (p pixelRect) empty() bool { return p.W <= 0 || p.H <= 0 }

type placement struct {
	id       uint32
	rect     Rect
	protocol GraphicsMode
	pixels   *PixelBuffer
	hash     uint64
	zIndex   int32
	src      pixelRect
}

func (p placement) sourceRect() pixelRect {
	if p.src.W > 0 && p.src.H > 0 {
		return p.src
	}
	if p.pixels == nil {
		return pixelRect{}
	}
	return pixelRect{W: p.pixels.Width, H: p.pixels.Height}
}

func (p placement) resolvePixels(targetW, targetH int) *PixelBuffer {
	pb := p.pixels
	if pb == nil {
		return nil
	}
	src := p.sourceRect()
	if src.X != 0 || src.Y != 0 || src.W != pb.Width || src.H != pb.Height {
		pb = pb.SubImage(src.X, src.Y, src.W, src.H)
	}
	if targetW > 0 && targetH > 0 && pb.Width > 0 && pb.Height > 0 && (pb.Width != targetW || pb.Height != targetH) {
		pb = pb.ScaleTo(targetW, targetH)
	}
	return pb
}

func subSourceRect(src pixelRect, full, sub Rect) pixelRect {
	if full.W <= 0 || full.H <= 0 || src.W <= 0 || src.H <= 0 {
		return src
	}
	x0 := clampInt(src.X+(sub.X-full.X)*src.W/full.W, src.X, src.X+src.W)
	x1 := clampInt(src.X+(sub.X+sub.W-full.X)*src.W/full.W, x0, src.X+src.W)
	y0 := clampInt(src.Y+(sub.Y-full.Y)*src.H/full.H, src.Y, src.Y+src.H)
	y1 := clampInt(src.Y+(sub.Y+sub.H-full.Y)*src.H/full.H, y0, src.Y+src.H)
	if x1 <= x0 {
		if x0 >= src.X+src.W {
			x0 = src.X + src.W - 1
		}
		x1 = x0 + 1
	}
	if y1 <= y0 {
		if y0 >= src.Y+src.H {
			y0 = src.Y + src.H - 1
		}
		y1 = y0 + 1
	}
	return pixelRect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func normalizeSourceRect(pb *PixelBuffer, src pixelRect) pixelRect {
	if pb == nil || src.empty() || (src.X == 0 && src.Y == 0 && src.W == pb.Width && src.H == pb.Height) {
		return pixelRect{}
	}
	return src
}

func sanitizePlacementID(id uint32) uint32 {
	id &= 0x7FFFFFFF
	if id == 0 {
		return 1
	}
	return id
}

// PixelBuffer is a compact straight-RGBA software framebuffer with 2D raster primitives,
// Porter-Duff alpha compositing, area/bilinear scaling, and stdlib [image.Image] interoperability.
type PixelBuffer struct {
	Width  int
	Height int
	Pix    []byte // Length = Width * Height * 4 (R, G, B, A)

	lease any
}

// NewPixelBuffer allocates a transparent Width x Height RGBA [PixelBuffer].
func NewPixelBuffer(w, h int) *PixelBuffer {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	return &PixelBuffer{
		Width:  w,
		Height: h,
		Pix:    make([]byte, w*h*4),
	}
}

// PixelBufferFromImage converts any Go [image.Image] into a [PixelBuffer].
func PixelBufferFromImage(img image.Image) *PixelBuffer {
	if img == nil {
		return NewPixelBuffer(0, 0)
	}
	if pb, ok := img.(*PixelBuffer); ok {
		cp := NewPixelBuffer(pb.Width, pb.Height)
		copy(cp.Pix, pb.Pix)
		return cp
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	pb := NewPixelBuffer(w, h)
	if w == 0 || h == 0 {
		return pb
	}

	switch src := img.(type) {
	case *image.NRGBA:
		for y := 0; y < h; y++ {
			sOff := src.PixOffset(b.Min.X, b.Min.Y+y)
			dOff := y * w * 4
			copy(pb.Pix[dOff:dOff+w*4], src.Pix[sOff:sOff+w*4])
		}
		return pb
	case *image.RGBA:
		for y := 0; y < h; y++ {
			sOff := src.PixOffset(b.Min.X, b.Min.Y+y)
			dOff := y * w * 4
			for x := 0; x < w; x++ {
				si := sOff + x*4
				di := dOff + x*4
				a := src.Pix[si+3]
				if a == 255 || a == 0 {
					pb.Pix[di+0] = src.Pix[si+0]
					pb.Pix[di+1] = src.Pix[si+1]
					pb.Pix[di+2] = src.Pix[si+2]
					pb.Pix[di+3] = a
				} else {
					r := (uint32(src.Pix[si+0]) * 255) / uint32(a)
					g := (uint32(src.Pix[si+1]) * 255) / uint32(a)
					bl := (uint32(src.Pix[si+2]) * 255) / uint32(a)
					pb.Pix[di+0] = uint8(min(r, 255))
					pb.Pix[di+1] = uint8(min(g, 255))
					pb.Pix[di+2] = uint8(min(bl, 255))
					pb.Pix[di+3] = a
				}
			}
		}
		return pb
	case *image.YCbCr:
		for y := range h {
			sy := b.Min.Y + y
			dOff := y * w * 4
			for x := range w {
				sx := b.Min.X + x
				yi := src.YOffset(sx, sy)
				ci := src.COffset(sx, sy)
				r, g, bl := color.YCbCrToRGB(src.Y[yi], src.Cb[ci], src.Cr[ci])
				di := dOff + x*4
				pb.Pix[di+0] = r
				pb.Pix[di+1] = g
				pb.Pix[di+2] = bl
				pb.Pix[di+3] = 255
			}
		}
		return pb
	}

	for y := range h {
		dOff := y * w * 4
		for x := range w {
			nc := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			di := dOff + x*4
			pb.Pix[di+0] = nc.R
			pb.Pix[di+1] = nc.G
			pb.Pix[di+2] = nc.B
			pb.Pix[di+3] = nc.A
		}
	}
	return pb
}

// ColorModel implements [image.Image], returning [color.NRGBAModel].
func (pb *PixelBuffer) ColorModel() color.Model { return color.NRGBAModel }

// Bounds implements [image.Image].
func (pb *PixelBuffer) Bounds() image.Rectangle {
	return image.Rect(0, 0, pb.Width, pb.Height)
}

// At implements [image.Image], returning the straight-alpha [color.NRGBA] pixel at (x, y).
func (pb *PixelBuffer) At(x, y int) color.Color {
	if x < 0 || y < 0 || x >= pb.Width || y >= pb.Height {
		return color.NRGBA{}
	}
	off := (y*pb.Width + x) * 4
	return color.NRGBA{
		R: pb.Pix[off+0],
		G: pb.Pix[off+1],
		B: pb.Pix[off+2],
		A: pb.Pix[off+3],
	}
}

// Resize resizes pb, reusing backing memory when possible, and clears to transparent.
func (pb *PixelBuffer) Resize(w, h int) {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	need := w * h * 4
	if cap(pb.Pix) >= need {
		pb.Pix = pb.Pix[:need]
		clear(pb.Pix)
	} else {
		pb.Pix = make([]byte, need)
	}
	pb.Width = w
	pb.Height = h
}

// Clear fills every pixel with c ([NoColor] clears to transparent black).
func (pb *PixelBuffer) Clear(c Color) {
	if !c.IsSet() {
		clear(pb.Pix)
		return
	}
	if len(pb.Pix) < 4 {
		return
	}
	r, g, b := c.ResolveRGB()
	a := uint8(255)
	if c.kind == colorRGB {
		a = c.A
	}
	if r == 0 && g == 0 && b == 0 && a == 0 {
		clear(pb.Pix)
		return
	}
	pb.Pix[0] = r
	pb.Pix[1] = g
	pb.Pix[2] = b
	pb.Pix[3] = a
	for filled := 4; filled < len(pb.Pix); filled *= 2 {
		copy(pb.Pix[filled:], pb.Pix[:filled])
	}
}

// Pixel returns the RGBA [Color] at (x, y), or [NoColor] if out of bounds or transparent.
func (pb *PixelBuffer) Pixel(x, y int) Color {
	if x < 0 || y < 0 || x >= pb.Width || y >= pb.Height {
		return NoColor
	}
	off := (y*pb.Width + x) * 4
	a := pb.Pix[off+3]
	if a == 0 {
		return NoColor
	}
	return RGBA(pb.Pix[off+0], pb.Pix[off+1], pb.Pix[off+2], a)
}

// SetPixel writes c at (x, y) using Porter-Duff source-over compositing for translucent colors.
func (pb *PixelBuffer) SetPixel(x, y int, c Color) {
	if x < 0 || y < 0 || x >= pb.Width || y >= pb.Height || !c.IsSet() {
		return
	}
	sr, sg, sb := c.ResolveRGB()
	sa := uint8(255)
	if c.kind == colorRGB {
		sa = c.A
	}
	if sa == 0 {
		return
	}
	off := (y*pb.Width + x) * 4
	if sa == 255 || pb.Pix[off+3] == 0 {
		pb.Pix[off+0] = sr
		pb.Pix[off+1] = sg
		pb.Pix[off+2] = sb
		pb.Pix[off+3] = sa
		return
	}

	da := uint32(pb.Pix[off+3])
	sAlpha := uint32(sa)
	invSA := 255 - sAlpha
	outA := sAlpha + (da*invSA+127)/255
	if outA == 0 {
		return
	}
	dr := uint32(pb.Pix[off+0])
	dg := uint32(pb.Pix[off+1])
	db := uint32(pb.Pix[off+2])

	r := (uint32(sr)*sAlpha*255 + dr*da*invSA + (outA*255)/2) / (outA * 255)
	g := (uint32(sg)*sAlpha*255 + dg*da*invSA + (outA*255)/2) / (outA * 255)
	b := (uint32(sb)*sAlpha*255 + db*da*invSA + (outA*255)/2) / (outA * 255)

	pb.Pix[off+0] = uint8(min(r, 255))
	pb.Pix[off+1] = uint8(min(g, 255))
	pb.Pix[off+2] = uint8(min(b, 255))
	pb.Pix[off+3] = uint8(min(outA, 255))
}

// FillRect fills an axis-aligned pixel rectangle (x, y, w, h) with c.
func (pb *PixelBuffer) FillRect(x, y, w, h int, c Color) {
	if w <= 0 || h <= 0 || !c.IsSet() {
		return
	}
	x0 := max(0, x)
	y0 := max(0, y)
	x1 := min(pb.Width, x+w)
	y1 := min(pb.Height, y+h)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	sa := uint8(255)
	if c.kind == colorRGB {
		sa = c.A
	}
	if sa == 0 {
		return
	}
	if sa == 255 {
		sr, sg, sb := c.ResolveRGB()
		rowBytes := (x1 - x0) * 4
		stride := pb.Width * 4
		firstOff := y0*stride + x0*4
		firstRow := pb.Pix[firstOff : firstOff+rowBytes]
		firstRow[0] = sr
		firstRow[1] = sg
		firstRow[2] = sb
		firstRow[3] = 255
		for filled := 4; filled < rowBytes; filled *= 2 {
			copy(firstRow[filled:], firstRow[:filled])
		}
		for py := y0 + 1; py < y1; py++ {
			off := py*stride + x0*4
			copy(pb.Pix[off:off+rowBytes], firstRow)
		}
		return
	}
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			pb.SetPixel(px, py, c)
		}
	}
}

// StrokeRect outlines a 1-pixel rectangle border at (x, y, w, h) in c.
func (pb *PixelBuffer) StrokeRect(x, y, w, h int, c Color) {
	if w <= 0 || h <= 0 || !c.IsSet() {
		return
	}
	pb.DrawLine(x, y, x+w-1, y, c)
	if h > 1 {
		pb.DrawLine(x, y+h-1, x+w-1, y+h-1, c)
	}
	if h > 2 {
		pb.DrawLine(x, y+1, x, y+h-2, c)
		if w > 1 {
			pb.DrawLine(x+w-1, y+1, x+w-1, y+h-2, c)
		}
	}
}

// DrawLine draws an integer Bresenham line from (x0, y0) to (x1, y1).
func (pb *PixelBuffer) DrawLine(x0, y0, x1, y1 int, c Color) {
	dx := x1 - x0
	if dx < 0 {
		dx = -dx
	}
	dy := y1 - y0
	if dy < 0 {
		dy = -dy
	}
	sx := -1
	if x0 < x1 {
		sx = 1
	}
	sy := -1
	if y0 < y1 {
		sy = 1
	}
	err := dx - dy
	for {
		pb.SetPixel(x0, y0, c)
		if x0 == x1 && y0 == y1 {
			break
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x0 += sx
		}
		if e2 < dx {
			err += dx
			y0 += sy
		}
	}
}

// DrawLineAA draws an anti-aliased line using Xiaolin Wu's algorithm.
func (pb *PixelBuffer) DrawLineAA(x0, y0, x1, y1 float64, c Color) {
	if !c.IsSet() {
		return
	}
	r, g, b := c.ResolveRGB()
	baseA := 255.0
	if c.kind == colorRGB {
		baseA = float64(c.A)
	}
	plot := func(x, y int, cov float64) {
		if cov <= 0 {
			return
		}
		a := uint8(math.Round(baseA * min(1, cov)))
		if a > 0 {
			pb.SetPixel(x, y, RGBA(r, g, b, a))
		}
	}
	steep := math.Abs(y1-y0) > math.Abs(x1-x0)
	if steep {
		x0, y0 = y0, x0
		x1, y1 = y1, x1
	}
	if x0 > x1 {
		x0, x1 = x1, x0
		y0, y1 = y1, y0
	}
	dx := x1 - x0
	dy := y1 - y0
	grad := 1.0
	if dx != 0 {
		grad = dy / dx
	}
	fpart := func(v float64) float64 { return v - math.Floor(v) }
	rfpart := func(v float64) float64 { return 1 - fpart(v) }

	xend := math.Round(x0)
	yend := y0 + grad*(xend-x0)
	xgap := rfpart(x0 + 0.5)
	xpxl1 := int(xend)
	ypxl1 := int(math.Floor(yend))
	if steep {
		plot(ypxl1, xpxl1, rfpart(yend)*xgap)
		plot(ypxl1+1, xpxl1, fpart(yend)*xgap)
	} else {
		plot(xpxl1, ypxl1, rfpart(yend)*xgap)
		plot(xpxl1, ypxl1+1, fpart(yend)*xgap)
	}
	intery := yend + grad

	xend = math.Round(x1)
	yend = y1 + grad*(xend-x1)
	xgap = fpart(x1 + 0.5)
	xpxl2 := int(xend)
	ypxl2 := int(math.Floor(yend))
	if steep {
		plot(ypxl2, xpxl2, rfpart(yend)*xgap)
		plot(ypxl2+1, xpxl2, fpart(yend)*xgap)
	} else {
		plot(xpxl2, ypxl2, rfpart(yend)*xgap)
		plot(xpxl2, ypxl2+1, fpart(yend)*xgap)
	}

	if steep {
		for x := xpxl1 + 1; x < xpxl2; x++ {
			yi := int(math.Floor(intery))
			plot(yi, x, rfpart(intery))
			plot(yi+1, x, fpart(intery))
			intery += grad
		}
	} else {
		for x := xpxl1 + 1; x < xpxl2; x++ {
			yi := int(math.Floor(intery))
			plot(x, yi, rfpart(intery))
			plot(x, yi+1, fpart(intery))
			intery += grad
		}
	}
}

// DrawCircle draws a 1-pixel midpoint circle outline centered at (cx, cy).
func (pb *PixelBuffer) DrawCircle(cx, cy, r int, c Color) {
	if r < 0 || !c.IsSet() {
		return
	}
	if r == 0 {
		pb.SetPixel(cx, cy, c)
		return
	}
	x, y := r, 0
	err := 1 - r
	for x >= y {
		pb.SetPixel(cx+x, cy+y, c)
		pb.SetPixel(cx+y, cy+x, c)
		pb.SetPixel(cx-y, cy+x, c)
		pb.SetPixel(cx-x, cy+y, c)
		pb.SetPixel(cx-x, cy-y, c)
		pb.SetPixel(cx-y, cy-x, c)
		pb.SetPixel(cx+y, cy-x, c)
		pb.SetPixel(cx+x, cy-y, c)
		y++
		if err < 0 {
			err += 2*y + 1
		} else {
			x--
			err += 2*(y-x) + 1
		}
	}
}

// FillCircle draws a filled circle centered at (cx, cy) with radius r.
func (pb *PixelBuffer) FillCircle(cx, cy, r int, c Color) {
	if r < 0 || !c.IsSet() {
		return
	}
	r2 := r * r
	y0 := max(0, cy-r)
	y1 := min(pb.Height-1, cy+r)
	for py := y0; py <= y1; py++ {
		dy := py - cy
		dxMax := int(math.Floor(math.Sqrt(float64(r2 - dy*dy))))
		x0 := max(0, cx-dxMax)
		x1 := min(pb.Width-1, cx+dxMax)
		for px := x0; px <= x1; px++ {
			pb.SetPixel(px, py, c)
		}
	}
}

// FillTriangle rasterizes a filled triangle with vertices (x0, y0), (x1, y1), and (x2, y2).
func (pb *PixelBuffer) FillTriangle(x0, y0, x1, y1, x2, y2 int, c Color) {
	pb.FillPolygon([][2]int{{x0, y0}, {x1, y1}, {x2, y2}}, c)
}

// FillPolygon rasterizes a filled simple polygon using scanline even-odd fill.
func (pb *PixelBuffer) FillPolygon(pts [][2]int, c Color) {
	n := len(pts)
	if n < 3 || !c.IsSet() {
		return
	}
	minY, maxY := pts[0][1], pts[0][1]
	for _, p := range pts[1:] {
		if p[1] < minY {
			minY = p[1]
		}
		if p[1] > maxY {
			maxY = p[1]
		}
	}
	minY = max(0, minY)
	maxY = min(pb.Height-1, maxY)
	if minY > maxY {
		return
	}

	var xs []int
	for y := minY; y <= maxY; y++ {
		xs = xs[:0]
		fy := float64(y) + 0.5
		j := n - 1
		for i := 0; i < n; i++ {
			yi := float64(pts[i][1])
			yj := float64(pts[j][1])
			if (yi <= fy && yj > fy) || (yj <= fy && yi > fy) {
				xi := float64(pts[i][0])
				xj := float64(pts[j][0])
				ix := xi + (fy-yi)*(xj-xi)/(yj-yi)
				xs = append(xs, int(math.Round(ix)))
			}
			j = i
		}
		for i := 1; i < len(xs); i++ {
			v := xs[i]
			k := i - 1
			for k >= 0 && xs[k] > v {
				xs[k+1] = xs[k]
				k--
			}
			xs[k+1] = v
		}
		for i := 0; i+1 < len(xs); i += 2 {
			xStart := max(0, xs[i])
			xEnd := min(pb.Width-1, xs[i+1])
			for px := xStart; px <= xEnd; px++ {
				pb.SetPixel(px, y, c)
			}
		}
	}
}

// SubImage returns a copied sub-rectangle of pb clamped to bounds.
func (pb *PixelBuffer) SubImage(x, y, w, h int) *PixelBuffer {
	x0 := max(0, x)
	y0 := max(0, y)
	x1 := min(pb.Width, x+w)
	y1 := min(pb.Height, y+h)
	if x1 <= x0 || y1 <= y0 {
		return NewPixelBuffer(0, 0)
	}
	outW, outH := x1-x0, y1-y0
	out := NewPixelBuffer(outW, outH)
	for row := range outH {
		sOff := ((y0+row)*pb.Width + x0) * 4
		dOff := row * outW * 4
		copy(out.Pix[dOff:dOff+outW*4], pb.Pix[sOff:sOff+outW*4])
	}
	return out
}

// ScaleTo resizes pb to dstW x dstH using area-averaging box filtering when shrinking
// and bilinear interpolation when enlarging.
func (pb *PixelBuffer) ScaleTo(dstW, dstH int) *PixelBuffer {
	out := NewPixelBuffer(max(0, dstW), max(0, dstH))
	pb.ScaleInto(out, dstW, dstH)
	return out
}

// ScaleInto resizes pb into dst at dstW x dstH, reusing dst's backing slice across frames.
func (pb *PixelBuffer) ScaleInto(dst *PixelBuffer, dstW, dstH int) {
	if dst == nil {
		return
	}
	if dstW <= 0 || dstH <= 0 || pb == nil || pb.Width <= 0 || pb.Height <= 0 || len(pb.Pix) < pb.Width*pb.Height*4 {
		dst.Resize(max(0, dstW), max(0, dstH))
		return
	}
	need := dstW * dstH * 4
	if cap(dst.Pix) >= need {
		dst.Pix = dst.Pix[:need]
	} else {
		dst.Pix = make([]byte, need)
	}
	dst.Width = dstW
	dst.Height = dstH

	if dstW == pb.Width && dstH == pb.Height {
		copy(dst.Pix, pb.Pix[:need])
		return
	}
	scaleX := float64(pb.Width) / float64(dstW)
	scaleY := float64(pb.Height) / float64(dstH)

	for dy := range dstH {
		rowOff := dy * dstW * 4
		for dx := range dstW {
			r, g, b, a := pb.sampleAreaOrBilinear(dx, dy, scaleX, scaleY)
			off := rowOff + dx*4
			dst.Pix[off+0] = r
			dst.Pix[off+1] = g
			dst.Pix[off+2] = b
			dst.Pix[off+3] = a
		}
	}
}

func (pb *PixelBuffer) sampleAreaOrBilinear(dx, dy int, scaleX, scaleY float64) (uint8, uint8, uint8, uint8) {
	if scaleX >= 1.0 && scaleY >= 1.0 {
		sx0 := int(float64(dx) * scaleX)
		sy0 := int(float64(dy) * scaleY)
		sx1 := int(math.Ceil(float64(dx+1) * scaleX))
		sy1 := int(math.Ceil(float64(dy+1) * scaleY))
		if sx1 <= sx0 {
			sx1 = sx0 + 1
		}
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		sx0 = clampInt(sx0, 0, pb.Width-1)
		sy0 = clampInt(sy0, 0, pb.Height-1)
		sx1 = clampInt(sx1, sx0+1, pb.Width)
		sy1 = clampInt(sy1, sy0+1, pb.Height)

		stepX := max(1, (sx1-sx0)/4)
		stepY := max(1, (sy1-sy0)/4)

		var sumR, sumG, sumB, sumA, count uint64
		for sy := sy0; sy < sy1; sy += stepY {
			rowBase := sy * pb.Width * 4
			for sx := sx0; sx < sx1; sx += stepX {
				off := rowBase + sx*4
				a := uint64(pb.Pix[off+3])
				sumR += uint64(pb.Pix[off+0]) * a
				sumG += uint64(pb.Pix[off+1]) * a
				sumB += uint64(pb.Pix[off+2]) * a
				sumA += a
				count++
			}
		}
		if count == 0 || sumA == 0 {
			return 0, 0, 0, 0
		}
		avgA := uint8((sumA + count/2) / count)
		avgR := uint8((sumR + sumA/2) / sumA)
		avgG := uint8((sumG + sumA/2) / sumA)
		avgB := uint8((sumB + sumA/2) / sumA)
		return avgR, avgG, avgB, avgA
	}

	fx := (float64(dx)+0.5)*scaleX - 0.5
	fy := (float64(dy)+0.5)*scaleY - 0.5
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	wx := fx - float64(x0)
	wy := fy - float64(y0)
	x1 := clampInt(x0+1, 0, pb.Width-1)
	y1 := clampInt(y0+1, 0, pb.Height-1)
	x0 = clampInt(x0, 0, pb.Width-1)
	y0 = clampInt(y0, 0, pb.Height-1)

	get := func(px, py int) (float64, float64, float64, float64) {
		off := (py*pb.Width + px) * 4
		a := float64(pb.Pix[off+3])
		return float64(pb.Pix[off+0]) * a, float64(pb.Pix[off+1]) * a, float64(pb.Pix[off+2]) * a, a
	}
	r00, g00, b00, a00 := get(x0, y0)
	r10, g10, b10, a10 := get(x1, y0)
	r01, g01, b01, a01 := get(x0, y1)
	r11, g11, b11, a11 := get(x1, y1)

	w00 := (1 - wx) * (1 - wy)
	w10 := wx * (1 - wy)
	w01 := (1 - wx) * wy
	w11 := wx * wy

	a := a00*w00 + a10*w10 + a01*w01 + a11*w11
	if a < 0.5 {
		return 0, 0, 0, 0
	}
	r := (r00*w00 + r10*w10 + r01*w01 + r11*w11) / a
	g := (g00*w00 + g10*w10 + g01*w01 + g11*w11) / a
	b := (b00*w00 + b10*w10 + b01*w01 + b11*w11) / a
	return clampByte(r), clampByte(g), clampByte(b), clampByte(a)
}

// ContentHash computes a 64-bit XXH64 digest of pb's pixels and dimensions for upload caching.
func (pb *PixelBuffer) ContentHash() uint64 {
	if pb == nil {
		return 0
	}
	return xxh64(pb.Pix, uint64(uint32(pb.Width))<<32|uint64(uint32(pb.Height)))
}

const (
	xxPrime1 uint64 = 11400714785074694791
	xxPrime2 uint64 = 14029467366897019727
	xxPrime3 uint64 = 1609587929392839161
	xxPrime4 uint64 = 9650029242287828579
	xxPrime5 uint64 = 2870177450012600261
)

func xxRound(acc, input uint64) uint64 {
	acc += input * xxPrime2
	acc = bits.RotateLeft64(acc, 31)
	return acc * xxPrime1
}

func xxMerge(acc, val uint64) uint64 {
	acc ^= xxRound(0, val)
	return acc*xxPrime1 + xxPrime4
}

func xxh64(b []byte, seed uint64) uint64 {
	n := len(b)
	var h uint64
	if n >= 32 {
		v1 := seed + xxPrime1 + xxPrime2
		v2 := seed + xxPrime2
		v3 := seed
		v4 := seed - xxPrime1
		for len(b) >= 32 {
			v1 = xxRound(v1, binary.LittleEndian.Uint64(b[0:8]))
			v2 = xxRound(v2, binary.LittleEndian.Uint64(b[8:16]))
			v3 = xxRound(v3, binary.LittleEndian.Uint64(b[16:24]))
			v4 = xxRound(v4, binary.LittleEndian.Uint64(b[24:32]))
			b = b[32:]
		}
		h = bits.RotateLeft64(v1, 1) + bits.RotateLeft64(v2, 7) + bits.RotateLeft64(v3, 12) + bits.RotateLeft64(v4, 18)
		h = xxMerge(h, v1)
		h = xxMerge(h, v2)
		h = xxMerge(h, v3)
		h = xxMerge(h, v4)
	} else {
		h = seed + xxPrime5
	}
	h += uint64(n)
	for ; len(b) >= 8; b = b[8:] {
		h ^= xxRound(0, binary.LittleEndian.Uint64(b[:8]))
		h = bits.RotateLeft64(h, 27)*xxPrime1 + xxPrime4
	}
	if len(b) >= 4 {
		h ^= uint64(binary.LittleEndian.Uint32(b[:4])) * xxPrime1
		h = bits.RotateLeft64(h, 23)*xxPrime2 + xxPrime3
		b = b[4:]
	}
	for _, c := range b {
		h ^= uint64(c) * xxPrime5
		h = bits.RotateLeft64(h, 11) * xxPrime1
	}
	h ^= h >> 33
	h *= xxPrime2
	h ^= h >> 29
	h *= xxPrime3
	h ^= h >> 32
	return h
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

const (
	maxPoolLeases    = 16
	idlePoolAcquires = 64
)

type pixelLease[T any] struct {
	pb      *PixelBuffer
	inUse   bool
	holders []weak.Pointer[T]
	stamp   uint64
}

func (l *pixelLease[T]) referenced(holds func(*T, *PixelBuffer) bool) bool {
	kept := l.holders[:0]
	for _, wp := range l.holders {
		h := wp.Value()
		if h == nil {
			continue
		}
		if holds(h, l.pb) {
			kept = append(kept, wp)
		}
	}
	clear(l.holders[len(kept):])
	l.holders = kept
	return len(kept) > 0
}

func noteHolder[T any](pb *PixelBuffer, wp weak.Pointer[T]) {
	if pb == nil || pb.lease == nil {
		return
	}
	l, ok := pb.lease.(*pixelLease[T])
	if !ok {
		return
	}
	if !slices.Contains(l.holders, wp) {
		l.holders = append(l.holders, wp)
	}
}

type pixelPool[T any] struct {
	leases []*pixelLease[T]
	clock  uint64
}

func (p *pixelPool[T]) acquire(w, h int, holds func(*T, *PixelBuffer) bool) *PixelBuffer {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	p.clock++

	var found *pixelLease[T]
	kept := p.leases[:0]
	for _, l := range p.leases {
		if found == nil && !l.inUse && l.pb.Width == w && l.pb.Height == h && !l.referenced(holds) {
			found = l
			kept = append(kept, l)
			continue
		}
		if !l.inUse && p.clock-l.stamp > idlePoolAcquires && !l.referenced(holds) {
			l.pb.lease = nil
			continue
		}
		kept = append(kept, l)
	}
	clear(p.leases[len(kept):])
	p.leases = kept

	if found != nil {
		clear(found.pb.Pix)
		found.inUse = true
		found.stamp = p.clock
		return found.pb
	}

	pb := NewPixelBuffer(w, h)
	if len(p.leases) >= maxPoolLeases {
		oldest := 0
		for i, l := range p.leases {
			if l.stamp < p.leases[oldest].stamp {
				oldest = i
			}
		}
		p.leases[oldest].pb.lease = nil
		p.leases = slices.Delete(p.leases, oldest, oldest+1)
	}
	l := &pixelLease[T]{pb: pb, inUse: true, stamp: p.clock}
	pb.lease = l
	p.leases = append(p.leases, l)
	return pb
}

func (p *pixelPool[T]) release(pb *PixelBuffer) {
	if pb == nil || pb.lease == nil {
		return
	}
	if l, ok := pb.lease.(*pixelLease[T]); ok {
		l.inUse = false
	}
}

func bufferHoldsPixels(b *Buffer, pb *PixelBuffer) bool {
	return slices.ContainsFunc(b.images, func(p placement) bool { return p.pixels == pb })
}

func notePixelHolder(pb *PixelBuffer, b *Buffer) {
	if pb == nil || b == nil {
		return
	}
	noteHolder(pb, b.weakSelf())
}

func (b *Buffer) acquirePixels(w, h int) *PixelBuffer {
	return b.pixels.acquire(w, h, bufferHoldsPixels)
}

func (b *Buffer) releasePixels(pb *PixelBuffer) {
	b.pixels.release(pb)
}
