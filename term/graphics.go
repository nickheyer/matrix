package term

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"math/bits"

	"github.com/nickheyer/matrix/style"
)

// GraphicsMode selects how a PixelBuffer or image is rasterized to the terminal.
type GraphicsMode uint8

const (
	// GraphicsAuto selects the highest fidelity protocol supported by the terminal:
	// Kitty Graphics -> DEC Sixel -> HalfBlock 1x2 RGBA.
	GraphicsAuto GraphicsMode = iota
	// GraphicsHalfBlock renders 1x2 RGBA subpixels per cell using U+2580 / U+2584 (universal).
	GraphicsHalfBlock
	// GraphicsQuadrant renders 2x2 subpixels per cell using Unicode block quadrants with optimal 2-color clustering.
	GraphicsQuadrant
	// GraphicsSextant renders 2x3 subpixels per cell using Unicode 13.0 legacy computing sextants.
	GraphicsSextant
	// GraphicsBraille renders 2x4 subpixels per cell using Unicode Braille patterns (U+2800..U+28FF).
	GraphicsBraille
	// GraphicsSixel renders native DEC Sixel graphics (falls back to HalfBlock if unsupported).
	GraphicsSixel
	// GraphicsKitty renders native Kitty Graphics Protocol RGBA images (falls back to Sixel -> HalfBlock if unsupported).
	GraphicsKitty
)

// String returns the human-readable name of the graphics mode.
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
	case GraphicsSixel:
		return "sixel"
	case GraphicsKitty:
		return "kitty"
	default:
		return "unknown"
	}
}

// ResolveGraphicsMode resolves GraphicsAuto (and unavailable native protocols) against caps.
func ResolveGraphicsMode(requested GraphicsMode, caps Capabilities) GraphicsMode {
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

// SubcellDimensions returns the pixel-per-cell resolution (sx, sy) for a resolved graphics mode.
// For native Kitty/Sixel modes it uses probed terminal cell pixel sizes, defaulting to 8x16.
func SubcellDimensions(mode GraphicsMode, caps Capabilities) (int, int) {
	switch mode {
	case GraphicsHalfBlock:
		return 1, 2
	case GraphicsQuadrant:
		return 2, 2
	case GraphicsSextant:
		return 2, 3
	case GraphicsBraille:
		return 2, 4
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

// PixelBuffer is a compact RGBA software framebuffer (straight/non-premultiplied RGBA bytes)
// with 2D raster primitives, alpha blending, high-quality scaling, and stdlib image.Image support.
type PixelBuffer struct {
	Width  int
	Height int
	Pix    []byte // Length = Width * Height * 4 (R, G, B, A)

	// lease is set while the buffer belongs to a Buffer's pixel pool (see Buffer.AcquirePixels).
	lease *pixelLease
}

// NewPixelBuffer allocates a transparent Width x Height RGBA framebuffer.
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

// PixelBufferFromImage converts any Go image.Image into a PixelBuffer.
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
					// Un-premultiply RGBA to straight alpha.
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
		// Zero-allocation fast path for decoded JPEGs (avoids per-pixel interface boxing).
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

// ColorModel implements image.Image.
func (pb *PixelBuffer) ColorModel() color.Model { return color.NRGBAModel }

// Bounds implements image.Image.
func (pb *PixelBuffer) Bounds() image.Rectangle {
	return image.Rect(0, 0, pb.Width, pb.Height)
}

// At implements image.Image.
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

// Clear fills every pixel with c (style.NoColor clears to transparent black).
func (pb *PixelBuffer) Clear(c style.Color) {
	if !c.IsSet() {
		clear(pb.Pix)
		return
	}
	r, g, b := c.ResolveRGB()
	a := uint8(255)
	if c.Kind == style.ColorRGB {
		a = c.A
	}
	for i := 0; i < len(pb.Pix); i += 4 {
		pb.Pix[i+0] = r
		pb.Pix[i+1] = g
		pb.Pix[i+2] = b
		pb.Pix[i+3] = a
	}
}

// Pixel returns the RGBA color at (x, y), or style.NoColor if out of bounds or transparent.
func (pb *PixelBuffer) Pixel(x, y int) style.Color {
	if x < 0 || y < 0 || x >= pb.Width || y >= pb.Height {
		return style.NoColor
	}
	off := (y*pb.Width + x) * 4
	a := pb.Pix[off+3]
	if a == 0 {
		return style.NoColor
	}
	return style.RGBA(pb.Pix[off+0], pb.Pix[off+1], pb.Pix[off+2], a)
}

// SetPixel writes c at (x, y) using Porter-Duff source-over compositing for translucent colors.
func (pb *PixelBuffer) SetPixel(x, y int, c style.Color) {
	if x < 0 || y < 0 || x >= pb.Width || y >= pb.Height || !c.IsSet() {
		return
	}
	sr, sg, sb := c.ResolveRGB()
	sa := uint8(255)
	if c.Kind == style.ColorRGB {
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

	// Straight-alpha Porter-Duff source-over blending.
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

// FillRect fills an axis-aligned rectangle with c.
func (pb *PixelBuffer) FillRect(x, y, w, h int, c style.Color) {
	if w <= 0 || h <= 0 || !c.IsSet() {
		return
	}
	x0 := max(0, x)
	y0 := max(0, y)
	x1 := min(pb.Width, x+w)
	y1 := min(pb.Height, y+h)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			pb.SetPixel(px, py, c)
		}
	}
}

// StrokeRect draws a 1-pixel rectangle outline.
func (pb *PixelBuffer) StrokeRect(x, y, w, h int, c style.Color) {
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

// DrawLine draws a crisp integer Bresenham line from (x0, y0) to (x1, y1).
func (pb *PixelBuffer) DrawLine(x0, y0, x1, y1 int, c style.Color) {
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
func (pb *PixelBuffer) DrawLineAA(x0, y0, x1, y1 float64, c style.Color) {
	if !c.IsSet() {
		return
	}
	r, g, b := c.ResolveRGB()
	baseA := 255.0
	if c.Kind == style.ColorRGB {
		baseA = float64(c.A)
	}
	plot := func(x, y int, cov float64) {
		if cov <= 0 {
			return
		}
		a := uint8(math.Round(baseA * min(1, cov)))
		if a > 0 {
			pb.SetPixel(x, y, style.RGBA(r, g, b, a))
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
func (pb *PixelBuffer) DrawCircle(cx, cy, r int, c style.Color) {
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
func (pb *PixelBuffer) FillCircle(cx, cy, r int, c style.Color) {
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

// FillTriangle rasterizes a filled triangle.
func (pb *PixelBuffer) FillTriangle(x0, y0, x1, y1, x2, y2 int, c style.Color) {
	pb.FillPolygon([][2]int{{x0, y0}, {x1, y1}, {x2, y2}}, c)
}

// FillPolygon rasterizes a filled simple polygon using scanline even-odd fill.
func (pb *PixelBuffer) FillPolygon(pts [][2]int, c style.Color) {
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
		// Insertion sort small intersection slice (zero allocs).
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
// (eliminates aliasing on photos/icons) and bilinear interpolation when enlarging.
func (pb *PixelBuffer) ScaleTo(dstW, dstH int) *PixelBuffer {
	out := NewPixelBuffer(max(0, dstW), max(0, dstH))
	pb.ScaleInto(out, dstW, dstH)
	return out
}

// ScaleInto resizes pb into dst at dstW x dstH, reusing dst's backing slice across frames
// so live panel resizing performs zero steady-state pixel buffer allocations.
func (pb *PixelBuffer) ScaleInto(dst *PixelBuffer, dstW, dstH int) {
	if dst == nil {
		return
	}
	if dstW <= 0 || dstH <= 0 || pb == nil || pb.Width <= 0 || pb.Height <= 0 {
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

// sampleAreaOrBilinear samples a destination pixel at (dx, dy) without allocating an intermediate buffer.
func (pb *PixelBuffer) sampleAreaOrBilinear(dx, dy int, scaleX, scaleY float64) (uint8, uint8, uint8, uint8) {
	if scaleX >= 1.0 && scaleY >= 1.0 {
		// Stratified area-averaging box filter over [sx0, sx1) x [sy0, sy1) with alpha-weighted RGB.
		// Stride caps taps to <= 4x4 per destination pixel so downscaling 4K photos stays O(dstPixels).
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

	// Bilinear interpolation when enlarging along either axis.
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

// ContentHash computes a fast 64-bit hash of pixel contents and dimensions for diff caching
// (XXH64 over Pix, seeded with Width and Height). It runs at memory speed because callers
// without a precomputed hash rehash a full-resolution source on every paint.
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

// xxh64 is the XXH64 hash function (xxHash, Yann Collet).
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

// --- Sub-cell Software Rasterizers ---

func samplePixelForBlit(pb *PixelBuffer, sx, sy, dstPixW, dstPixH int, exact bool) (uint8, uint8, uint8, uint8) {
	if exact {
		off := (sy*pb.Width + sx) * 4
		return pb.Pix[off+0], pb.Pix[off+1], pb.Pix[off+2], pb.Pix[off+3]
	}
	return pb.sampleAreaOrBilinear(sx, sy, float64(pb.Width)/float64(dstPixW), float64(pb.Height)/float64(dstPixH))
}

func blendRGBOverCellBG(r, g, b, a uint8, cellBG, backdrop style.Color) style.Color {
	if a == 0 {
		return cellBG
	}
	if a == 255 {
		return style.RGB(r, g, b)
	}
	return style.RGBA(r, g, b, a).BlendOverBackdrop(cellBG, backdrop)
}

// BlitBlockRuns renders pb into rect as solid-background space cells grouped into horizontal
// blockW-cell runs (1 sample per blockW x 1 cells). Used for ultra-low-bandwidth interactive
// HalfBlock previews during rapid resize drags (~7x smaller ANSI output, 0 FG escapes).
func (b *Buffer) BlitBlockRuns(rect Rect, pb *PixelBuffer, blockW int) {
	if pb == nil || pb.Width <= 0 || pb.Height <= 0 || rect.Empty() {
		return
	}
	if blockW < 1 {
		blockW = 1
	}
	vis := rect.Intersect(b.clip)
	if vis.Empty() {
		return
	}
	pix := pb.Pix
	pw := pb.Width
	ph := pb.Height
	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		sy := min(ph-1, cy-rect.Y)
		srcRow := sy * pw * 4
		dstRow := cy * b.Width
		dirty := false
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			sx := min(pw-1, (cx-rect.X)/blockW)
			off := srcRow + sx*4
			r, g, bl, a := pix[off], pix[off+1], pix[off+2], pix[off+3]
			if a == 0 {
				continue
			}
			idx := dstRow + cx
			if a == 255 && b.Cells[idx].Width == 1 {
				c := style.RGB(r, g, bl)
				b.Cells[idx] = Cell{Rune: ' ', Width: 1, FG: c, BG: c}
				dirty = true
			} else {
				existingBG := b.At(cx, cy).BG
				c := blendRGBOverCellBG(r, g, bl, a, existingBG, b.Caps.DefaultBackdrop())
				b.SetCell(cx, cy, Cell{Rune: ' ', Width: 1, FG: c, BG: c})
			}
		}
		if dirty {
			b.DirtyRows[cy] = true
		}
	}
}

// BlitHalfBlock renders pb into rect at 1x2 RGBA subpixel resolution using U+2580 / U+2584.
func (b *Buffer) BlitHalfBlock(rect Rect, pb *PixelBuffer) {
	if pb == nil || pb.Width <= 0 || pb.Height <= 0 || rect.Empty() {
		return
	}
	vis := rect.Intersect(b.clip)
	if vis.Empty() {
		return
	}
	dstPixW := rect.W
	dstPixH := rect.H * 2
	exact := pb.Width == dstPixW && pb.Height == dstPixH

	if exact {
		pix := pb.Pix
		pw := pb.Width
		for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
			ly := cy - rect.Y
			topRow := (ly * 2) * pw * 4
			botRow := (ly*2 + 1) * pw * 4
			rowBase := cy * b.Width
			dirty := false
			for cx := vis.X; cx < vis.X+vis.W; cx++ {
				lx := cx - rect.X
				to := topRow + lx*4
				bo := botRow + lx*4
				tr, tg, tb, ta := pix[to], pix[to+1], pix[to+2], pix[to+3]
				br, bg, bb, ba := pix[bo], pix[bo+1], pix[bo+2], pix[bo+3]
				if ta == 255 && ba == 255 {
					idx := rowBase + cx
					if b.Cells[idx].Width == 1 {
						topC := style.RGB(tr, tg, tb)
						if tr == br && tg == bg && tb == bb {
							b.Cells[idx] = Cell{Rune: ' ', Width: 1, FG: topC, BG: topC}
						} else {
							b.Cells[idx] = Cell{Rune: '▀', Width: 1, FG: topC, BG: style.RGB(br, bg, bb)}
						}
						dirty = true
						continue
					}
				}
				if ta == 0 && ba == 0 {
					continue
				}
				existingBG := b.At(cx, cy).BG
				topC := blendRGBOverCellBG(tr, tg, tb, ta, existingBG, b.Caps.DefaultBackdrop())
				botC := blendRGBOverCellBG(br, bg, bb, ba, existingBG, b.Caps.DefaultBackdrop())
				switch {
				case ta == 0 && ba > 0:
					b.SetCell(cx, cy, Cell{Rune: '▄', Width: 1, FG: botC, BG: existingBG})
				case ba == 0 && ta > 0:
					b.SetCell(cx, cy, Cell{Rune: '▀', Width: 1, FG: topC, BG: existingBG})
				case topC == botC:
					b.SetCell(cx, cy, Cell{Rune: ' ', Width: 1, FG: topC, BG: topC})
				default:
					b.SetCell(cx, cy, Cell{Rune: '▀', Width: 1, FG: topC, BG: botC})
				}
			}
			if dirty {
				b.DirtyRows[cy] = true
			}
		}
		return
	}

	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		ly := cy - rect.Y
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			lx := cx - rect.X
			tr, tg, tb, ta := samplePixelForBlit(pb, lx, ly*2, dstPixW, dstPixH, exact)
			br, bg, bb, ba := samplePixelForBlit(pb, lx, ly*2+1, dstPixW, dstPixH, exact)
			if ta == 0 && ba == 0 {
				continue
			}
			existingBG := b.At(cx, cy).BG
			topC := blendRGBOverCellBG(tr, tg, tb, ta, existingBG, b.Caps.DefaultBackdrop())
			botC := blendRGBOverCellBG(br, bg, bb, ba, existingBG, b.Caps.DefaultBackdrop())

			switch {
			case ta == 0 && ba > 0:
				b.SetCell(cx, cy, Cell{Rune: '▄', Width: 1, FG: botC, BG: existingBG})
			case ba == 0 && ta > 0:
				b.SetCell(cx, cy, Cell{Rune: '▀', Width: 1, FG: topC, BG: existingBG})
			case topC == botC:
				b.SetCell(cx, cy, Cell{Rune: ' ', Width: 1, FG: topC, BG: topC})
			default:
				b.SetCell(cx, cy, Cell{Rune: '▀', Width: 1, FG: topC, BG: botC})
			}
		}
	}
}

// quadrantGlyphs maps a 4-bit mask (bit0=TL, bit1=TR, bit2=BL, bit3=BR) to Unicode Block Elements.
var quadrantGlyphs = [16]rune{
	' ', '▘', '▝', '▀',
	'▖', '▌', '▞', '▛',
	'▗', '▚', '▐', '▜',
	'▄', '▙', '▟', '█',
}

// BlitQuadrant renders pb into rect at 2x2 resolution using Unicode quadrants with per-cell 2-color clustering.
func (b *Buffer) BlitQuadrant(rect Rect, pb *PixelBuffer) {
	if pb == nil || pb.Width <= 0 || pb.Height <= 0 || rect.Empty() {
		return
	}
	vis := rect.Intersect(b.clip)
	if vis.Empty() {
		return
	}
	dstPixW := rect.W * 2
	dstPixH := rect.H * 2
	exact := pb.Width == dstPixW && pb.Height == dstPixH

	var samples [4][3]uint8
	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		ly := cy - rect.Y
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			lx := cx - rect.X
			existingBG := b.At(cx, cy).BG
			anyOpaque := false
			for i := 0; i < 4; i++ {
				px := lx*2 + (i & 1)
				py := ly*2 + (i >> 1)
				r, g, bl, a := samplePixelForBlit(pb, px, py, dstPixW, dstPixH, exact)
				if a > 0 {
					anyOpaque = true
				}
				c := blendRGBOverCellBG(r, g, bl, a, existingBG, b.Caps.DefaultBackdrop())
				cr, cg, cb := c.ResolveRGB()
				samples[i] = [3]uint8{cr, cg, cb}
			}
			if !anyOpaque {
				continue
			}
			mask, fg, bg := partitionTwoColors(samples[:])
			r := quadrantGlyphs[mask&0x0F]
			switch r {
			case ' ':
				b.SetCell(cx, cy, Cell{Rune: ' ', Width: 1, FG: bg, BG: bg})
			case '█':
				b.SetCell(cx, cy, Cell{Rune: ' ', Width: 1, FG: fg, BG: fg})
			default:
				b.SetCell(cx, cy, Cell{Rune: r, Width: 1, FG: fg, BG: bg})
			}
		}
	}
}

// sextantRune maps a 6-bit mask (bit0=TL, bit1=TR, bit2=ML, bit3=MR, bit4=BL, bit5=BR)
// to Unicode 13.0 Symbols for Legacy Computing (U+1FB00..U+1FB3B) plus standard block elements.
func sextantRune(mask uint8) rune {
	switch mask & 0x3F {
	case 0:
		return ' '
	case 0x15: // 0b010101 (left half: bits 0, 2, 4)
		return '▌'
	case 0x2A: // 0b101010 (right half: bits 1, 3, 5)
		return '▐'
	case 0x3F:
		return '█'
	default:
		m := int(mask & 0x3F)
		// Unicode omits 0, 21 (0x15), 42 (0x2A), and 63 (0x3F) because they already exist in Block Elements.
		idx := m - 1
		if m > 0x15 {
			idx--
		}
		if m > 0x2A {
			idx--
		}
		return rune(0x1FB00 + idx)
	}
}

// BlitSextant renders pb into rect at 2x3 resolution using Unicode 13.0 sextant characters.
func (b *Buffer) BlitSextant(rect Rect, pb *PixelBuffer) {
	if pb == nil || pb.Width <= 0 || pb.Height <= 0 || rect.Empty() {
		return
	}
	vis := rect.Intersect(b.clip)
	if vis.Empty() {
		return
	}
	dstPixW := rect.W * 2
	dstPixH := rect.H * 3
	exact := pb.Width == dstPixW && pb.Height == dstPixH

	var samples [6][3]uint8
	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		ly := cy - rect.Y
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			lx := cx - rect.X
			existingBG := b.At(cx, cy).BG
			anyOpaque := false
			for i := 0; i < 6; i++ {
				px := lx*2 + (i & 1)
				py := ly*3 + (i >> 1)
				r, g, bl, a := samplePixelForBlit(pb, px, py, dstPixW, dstPixH, exact)
				if a > 0 {
					anyOpaque = true
				}
				c := blendRGBOverCellBG(r, g, bl, a, existingBG, b.Caps.DefaultBackdrop())
				cr, cg, cb := c.ResolveRGB()
				samples[i] = [3]uint8{cr, cg, cb}
			}
			if !anyOpaque {
				continue
			}
			mask, fg, bg := partitionTwoColors(samples[:])
			r := sextantRune(mask)
			switch r {
			case ' ':
				b.SetCell(cx, cy, Cell{Rune: ' ', Width: 1, FG: bg, BG: bg})
			case '█':
				b.SetCell(cx, cy, Cell{Rune: ' ', Width: 1, FG: fg, BG: fg})
			default:
				b.SetCell(cx, cy, Cell{Rune: r, Width: 1, FG: fg, BG: bg})
			}
		}
	}
}

// brailleBit maps (subX in 0..1, subY in 0..3) to Unicode Braille pattern bit mask.
var brailleBit = [4][2]uint8{
	{0x01, 0x08},
	{0x02, 0x10},
	{0x04, 0x20},
	{0x40, 0x80},
}

// BlitBraille renders pb into rect at 2x4 subpixel resolution using Unicode Braille dots.
// Transparent pixels (alpha < 64) stay unlit; opaque pixels are lit if bright or distinct from the cell background.
func (b *Buffer) BlitBraille(rect Rect, pb *PixelBuffer) {
	if pb == nil || pb.Width <= 0 || pb.Height <= 0 || rect.Empty() {
		return
	}
	vis := rect.Intersect(b.clip)
	if vis.Empty() {
		return
	}
	dstPixW := rect.W * 2
	dstPixH := rect.H * 4
	exact := pb.Width == dstPixW && pb.Height == dstPixH

	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		ly := cy - rect.Y
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			lx := cx - rect.X
			existingBG := b.At(cx, cy).BG
			bgR, bgG, bgB := existingBG.ResolveRGB()

			var mask uint8
			var sumR, sumG, sumB, litCount uint32
			for sy := 0; sy < 4; sy++ {
				for sx := 0; sx < 2; sx++ {
					r, g, bl, a := samplePixelForBlit(pb, lx*2+sx, ly*4+sy, dstPixW, dstPixH, exact)
					if a < 64 {
						continue
					}
					// Light dot if visually distinct from underlying background (or high alpha on transparent canvas).
					dr := int(r) - int(bgR)
					dg := int(g) - int(bgG)
					db := int(bl) - int(bgB)
					if dr*dr+dg*dg+db*db >= 400 || existingBG.Kind == style.ColorDefault || existingBG.Kind == style.ColorNone {
						mask |= brailleBit[sy][sx]
						sumR += uint32(r)
						sumG += uint32(g)
						sumB += uint32(bl)
						litCount++
					}
				}
			}
			if mask == 0 {
				continue
			}
			fg := style.RGB(
				uint8((sumR+litCount/2)/litCount),
				uint8((sumG+litCount/2)/litCount),
				uint8((sumB+litCount/2)/litCount),
			)
			b.SetCell(cx, cy, Cell{Rune: rune(0x2800 + int(mask)), Width: 1, FG: fg, BG: style.NoColor})
		}
	}
}

// partitionTwoColors finds the optimal 2-color FG/BG partition for a small pixel block (4 or 6 subpixels)
// by seeding centroids at the two most distant RGB endpoints and averaging each cluster.
func partitionTwoColors(samples [][3]uint8) (mask uint8, fg, bg style.Color) {
	n := len(samples)
	if n == 0 {
		return 0, style.Default, style.Default
	}
	bestDist := -1
	iA, iB := 0, 0
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			d := rgbDistSq(samples[i], samples[j])
			if d > bestDist {
				bestDist = d
				iA, iB = i, j
			}
		}
	}
	if bestDist <= 0 {
		c := style.RGB(samples[0][0], samples[0][1], samples[0][2])
		return 0, c, c
	}

	cA := samples[iA]
	cB := samples[iB]
	var sumAR, sumAG, sumAB, cntA uint32
	var sumBR, sumBG, sumBB, cntB uint32
	for i, s := range samples {
		if rgbDistSq(s, cB) < rgbDistSq(s, cA) {
			mask |= 1 << uint(i)
			sumBR += uint32(s[0])
			sumBG += uint32(s[1])
			sumBB += uint32(s[2])
			cntB++
		} else {
			sumAR += uint32(s[0])
			sumAG += uint32(s[1])
			sumAB += uint32(s[2])
			cntA++
		}
	}
	if cntA == 0 {
		c := style.RGB(uint8(sumBR/cntB), uint8(sumBG/cntB), uint8(sumBB/cntB))
		return (1 << uint(n)) - 1, c, c
	}
	if cntB == 0 {
		c := style.RGB(uint8(sumAR/cntA), uint8(sumAG/cntA), uint8(sumAB/cntA))
		return 0, c, c
	}
	bg = style.RGB(uint8((sumAR+cntA/2)/cntA), uint8((sumAG+cntA/2)/cntA), uint8((sumAB+cntA/2)/cntA))
	fg = style.RGB(uint8((sumBR+cntB/2)/cntB), uint8((sumBG+cntB/2)/cntB), uint8((sumBB+cntB/2)/cntB))
	return mask, fg, bg
}

func rgbDistSq(a, b [3]uint8) int {
	dr := int(a[0]) - int(b[0])
	dg := int(a[1]) - int(b[1])
	db := int(a[2]) - int(b[2])
	return dr*dr + dg*dg + db*db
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
