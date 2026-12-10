package render3d

import (
	"errors"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Method selects how rendered pixels reach the terminal.
type Method uint8

const (
	// MethodAuto picks Kitty, then Sixel, then half blocks, by what the terminal supports.
	MethodAuto Method = iota
	// MethodKitty places true-color RGBA images with the Kitty graphics protocol.
	MethodKitty
	// MethodSixel emits DEC Sixel images.
	MethodSixel
	// MethodHalfBlock draws two pixels per cell with ▀ and ▄.
	MethodHalfBlock
	// MethodQuadrant draws 2x2 pixels per cell with quadrant block characters.
	MethodQuadrant
	// MethodSextant draws 2x3 pixels per cell with Unicode 13 sextant characters.
	MethodSextant
	// MethodBraille draws 2x4 one-bit dots per cell with Braille patterns, dithering surfaces.
	MethodBraille
	// MethodASCII draws one character per cell from a brightness ramp.
	MethodASCII
)

// ErrMethodUnavailable reports a native graphics method the terminal does not support.
var ErrMethodUnavailable = errors.New("matrix3d: graphics method unavailable")

const asciiRamp = ".:-=+*#%@"

// Methods returns every concrete method, native protocols first.
func Methods() []Method {
	return []Method{MethodKitty, MethodSixel, MethodHalfBlock, MethodQuadrant, MethodSextant, MethodBraille, MethodASCII}
}

// String returns the display name of the method.
func (m Method) String() string {
	switch m {
	case MethodKitty:
		return "Kitty"
	case MethodSixel:
		return "Sixel"
	case MethodHalfBlock:
		return "Half blocks"
	case MethodQuadrant:
		return "Quadrants"
	case MethodSextant:
		return "Sextants"
	case MethodBraille:
		return "Braille"
	case MethodASCII:
		return "ASCII"
	default:
		return "Auto"
	}
}

// Native reports whether the method sends real pixels (Kitty or Sixel).
func (m Method) Native() bool { return m == MethodKitty || m == MethodSixel }

// Resolve returns the method actually used on a terminal with caps: MethodAuto and native
// methods the terminal lacks fall back the way term.ResolveGraphicsMode does.
func (m Method) Resolve(caps term.Capabilities) Method {
	switch m {
	case MethodAuto, MethodKitty:
		if caps.KittyGraphics {
			return MethodKitty
		}
		if caps.Sixel {
			return MethodSixel
		}
		return MethodHalfBlock
	case MethodSixel:
		if caps.Sixel {
			return MethodSixel
		}
		return MethodHalfBlock
	case MethodQuadrant, MethodSextant, MethodBraille, MethodASCII, MethodHalfBlock:
		return m
	}
	return MethodHalfBlock
}

// Available returns nil if the terminal can show the method itself, or an error wrapping
// ErrMethodUnavailable that says why not.
func (m Method) Available(caps term.Capabilities) error {
	switch {
	case m == MethodKitty && !caps.KittyGraphics:
		return errors.Join(ErrMethodUnavailable, errors.New("the terminal does not support Kitty graphics"))
	case m == MethodSixel && !caps.Sixel:
		return errors.Join(ErrMethodUnavailable, errors.New("the terminal does not support Sixel graphics"))
	}
	return nil
}

// Subcells returns the pixels per cell the method renders at on a terminal with caps.
func (m Method) Subcells(caps term.Capabilities) (sx, sy int) {
	switch m.Resolve(caps) {
	case MethodASCII:
		return 1, 1
	case MethodKitty:
		return graphics.SubcellDimensions(graphics.ModeKitty, caps.GraphicsCaps())
	case MethodSixel:
		return graphics.SubcellDimensions(graphics.ModeSixel, caps.GraphicsCaps())
	}
	return graphics.SubcellDimensions(m.Resolve(caps).mode(), caps.GraphicsCaps())
}

// PixelAspect returns the width of one of the method's pixels divided by its height, taking
// the cell size from caps or assuming cells twice as tall as wide.
func (m Method) PixelAspect(caps term.Capabilities) float64 {
	r := m.Resolve(caps)
	if r.Native() {
		return 1
	}
	cell := 0.5
	if caps.CellWidthPx > 0 && caps.CellHeightPx > 0 {
		cell = float64(caps.CellWidthPx) / float64(caps.CellHeightPx)
	}
	sx, sy := r.Subcells(caps)
	return cell * float64(sy) / float64(sx)
}

func (m Method) mode() graphics.Mode {
	switch m {
	case MethodKitty:
		return graphics.ModeKitty
	case MethodSixel:
		return graphics.ModeSixel
	case MethodQuadrant:
		return graphics.ModeQuadrant
	case MethodSextant:
		return graphics.ModeSextant
	case MethodBraille:
		return graphics.ModeBraille
	}
	return graphics.ModeHalfBlock
}

// luma returns the perceived brightness of an sRGB pixel in [0, 1].
func luma(r, g, b uint8) float32 {
	return (0.2126*float32(r) + 0.7152*float32(g) + 0.0722*float32(b)) / 255
}

// lumaRange returns the 2nd and 98th percentile brightness of the covered pixels.
func lumaRange(pb *graphics.PixelBuffer) (lo, hi float32) {
	var hist [256]int
	n := 0
	for i := 0; i < len(pb.Pix); i += 4 {
		if pb.Pix[i+3] == 0 {
			continue
		}
		hist[int(luma(pb.Pix[i], pb.Pix[i+1], pb.Pix[i+2])*255)]++
		n++
	}
	if n == 0 {
		return 0, 1
	}
	lo, hi = -1, 1
	acc := 0
	for v, c := range hist {
		acc += c
		if lo < 0 && acc*50 >= n {
			lo = float32(v) / 255
		}
		if acc*50 >= n*49 {
			hi = float32(v) / 255
			break
		}
	}
	if hi-lo < 0.05 {
		return max(0, hi-0.5), hi
	}
	return lo, hi
}

// tone maps a pixel to ink density in [0, 1]: brightness on dark backgrounds, darkness on
// light ones, stretched over the image's range and scaled by coverage.
func tone(r, g, b, a uint8, lo, hi float32, dark bool) float32 {
	t := min(max((luma(r, g, b)-lo)/(hi-lo), 0), 1)
	if !dark {
		t = 1 - t
	}
	return (0.12 + 0.88*t) * float32(a) / 255
}

// ink returns a pixel's hue at the brightness that reads on the background.
func ink(r, g, b uint8, dark bool) style.Color {
	m := max(r, g, b)
	target := float32(255)
	if !dark {
		target = 110
	}
	if m == 0 {
		v := uint8(target)
		return style.RGB(v, v, v)
	}
	k := target / float32(m)
	return style.RGB(uint8(float32(r)*k+0.5), uint8(float32(g)*k+0.5), uint8(float32(b)*k+0.5))
}

var bayer4 = [4][4]float32{
	{0, 8, 2, 10},
	{12, 4, 14, 6},
	{3, 11, 1, 9},
	{15, 7, 13, 5},
}

// dither turns pb into one-bit dots for Braille: surfaces by ordered dithering of their ink
// density, wires and points by thresholding coverage. Lit dots are opaque in ink color, the
// rest transparent.
func dither(pb *graphics.PixelBuffer, surface, dark bool, mask []bool) []bool {
	lo, hi := lumaRange(pb)
	mask = grow(mask, pb.Width*pb.Height)
	for i := range mask {
		mask[i] = pb.Pix[i*4+3] >= 128
	}
	for y := range pb.Height {
		for x := range pb.Width {
			i := (y*pb.Width + x) * 4
			r, g, b, a := pb.Pix[i], pb.Pix[i+1], pb.Pix[i+2], pb.Pix[i+3]
			lit := a >= 128
			if surface {
				lit = tone(r, g, b, a, lo, hi, dark) > (bayer4[y&3][x&3]+0.5)/16 || outline(mask, x, y, pb.Width, pb.Height)
			}
			if !lit {
				pb.Pix[i], pb.Pix[i+1], pb.Pix[i+2], pb.Pix[i+3] = 0, 0, 0, 0
				continue
			}
			c := ink(r, g, b, dark)
			pb.Pix[i], pb.Pix[i+1], pb.Pix[i+2], pb.Pix[i+3] = c.R, c.G, c.B, 255
		}
	}
	return mask
}

// outline reports whether a covered pixel borders an uncovered one, so dithered surfaces keep
// a solid silhouette.
func outline(mask []bool, x, y, w, h int) bool {
	i := y*w + x
	if !mask[i] {
		return false
	}
	return x == 0 || y == 0 || x == w-1 || y == h-1 || !mask[i-1] || !mask[i+1] || !mask[i-w] || !mask[i+w]
}

// drawASCII writes one ramp character per cell of rect from a pixel per cell.
func drawASCII(buf *term.Buffer, rect term.Rect, pb *graphics.PixelBuffer, dark bool) {
	lo, hi := lumaRange(pb)
	clip := rect.Intersect(buf.Clip())
	for y := clip.Y; y < clip.Y+clip.H; y++ {
		for x := clip.X; x < clip.X+clip.W; x++ {
			px, py := x-rect.X, y-rect.Y
			if px >= pb.Width || py >= pb.Height {
				continue
			}
			i := (py*pb.Width + px) * 4
			r, g, b, a := pb.Pix[i], pb.Pix[i+1], pb.Pix[i+2], pb.Pix[i+3]
			if a < 16 {
				continue
			}
			t := tone(r, g, b, a, lo, hi, dark)
			ch := asciiRamp[min(int(t*float32(len(asciiRamp))), len(asciiRamp)-1)]
			buf.SetCell(x, y, term.Cell{Rune: rune(ch), Width: 1, FG: ink(r, g, b, dark), BG: style.NoColor})
		}
	}
}
