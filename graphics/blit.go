package graphics

import "github.com/nickheyer/matrix/style"

// CellSink receives rasterized terminal cells from subcell blitters.
type CellSink interface {
	ClipRect() style.Rect
	DefaultBackdrop() style.Color
	CellBG(x, y int) style.Color
	SetCell(x, y int, ch rune, fg, bg style.Color)
}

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
// blockW-cell runs (1 sample per blockW x 1 cells).
func BlitBlockRuns(dst CellSink, rect style.Rect, pb *PixelBuffer, blockW int) {
	if dst == nil || pb == nil || pb.Width <= 0 || pb.Height <= 0 || rect.Empty() {
		return
	}
	if blockW < 1 {
		blockW = 1
	}
	vis := rect.Intersect(dst.ClipRect())
	if vis.Empty() {
		return
	}
	pix := pb.Pix
	pw := pb.Width
	ph := pb.Height
	backdrop := dst.DefaultBackdrop()
	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		sy := min(ph-1, cy-rect.Y)
		srcRow := sy * pw * 4
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			sx := min(pw-1, (cx-rect.X)/blockW)
			off := srcRow + sx*4
			r, g, bl, a := pix[off], pix[off+1], pix[off+2], pix[off+3]
			if a == 0 {
				continue
			}
			var c style.Color
			if a == 255 {
				c = style.RGB(r, g, bl)
			} else {
				c = blendRGBOverCellBG(r, g, bl, a, dst.CellBG(cx, cy), backdrop)
			}
			dst.SetCell(cx, cy, ' ', c, c)
		}
	}
}

// BlitHalfBlock renders pb into rect at 1x2 RGBA subpixel resolution using U+2580 / U+2584.
func BlitHalfBlock(dst CellSink, rect style.Rect, pb *PixelBuffer) {
	if dst == nil || pb == nil || pb.Width <= 0 || pb.Height <= 0 || rect.Empty() {
		return
	}
	vis := rect.Intersect(dst.ClipRect())
	if vis.Empty() {
		return
	}
	dstPixW := rect.W
	dstPixH := rect.H * 2
	exact := pb.Width == dstPixW && pb.Height == dstPixH
	backdrop := dst.DefaultBackdrop()

	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		ly := cy - rect.Y
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			lx := cx - rect.X
			tr, tg, tb, ta := samplePixelForBlit(pb, lx, ly*2, dstPixW, dstPixH, exact)
			br, bg, bb, ba := samplePixelForBlit(pb, lx, ly*2+1, dstPixW, dstPixH, exact)
			if ta == 0 && ba == 0 {
				continue
			}
			if ta == 255 && ba == 255 {
				topC := style.RGB(tr, tg, tb)
				if tr == br && tg == bg && tb == bb {
					dst.SetCell(cx, cy, ' ', topC, topC)
				} else {
					dst.SetCell(cx, cy, '▀', topC, style.RGB(br, bg, bb))
				}
				continue
			}
			existingBG := dst.CellBG(cx, cy)
			topC := blendRGBOverCellBG(tr, tg, tb, ta, existingBG, backdrop)
			botC := blendRGBOverCellBG(br, bg, bb, ba, existingBG, backdrop)
			switch {
			case ta == 0 && ba > 0:
				dst.SetCell(cx, cy, '▄', botC, existingBG)
			case ba == 0 && ta > 0:
				dst.SetCell(cx, cy, '▀', topC, existingBG)
			case topC == botC:
				dst.SetCell(cx, cy, ' ', topC, topC)
			default:
				dst.SetCell(cx, cy, '▀', topC, botC)
			}
		}
	}
}

var quadrantGlyphs = [16]rune{
	' ', '▘', '▝', '▀',
	'▖', '▌', '▞', '▛',
	'▗', '▚', '▐', '▜',
	'▄', '▙', '▟', '█',
}

// BlitQuadrant renders pb into rect at 2x2 resolution using Unicode quadrants with per-cell 2-color clustering.
func BlitQuadrant(dst CellSink, rect style.Rect, pb *PixelBuffer) {
	if dst == nil || pb == nil || pb.Width <= 0 || pb.Height <= 0 || rect.Empty() {
		return
	}
	vis := rect.Intersect(dst.ClipRect())
	if vis.Empty() {
		return
	}
	dstPixW := rect.W * 2
	dstPixH := rect.H * 2
	exact := pb.Width == dstPixW && pb.Height == dstPixH
	backdrop := dst.DefaultBackdrop()

	var samples [4][3]uint8
	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		ly := cy - rect.Y
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			lx := cx - rect.X
			existingBG := dst.CellBG(cx, cy)
			anyOpaque := false
			for i := 0; i < 4; i++ {
				px := lx*2 + (i & 1)
				py := ly*2 + (i >> 1)
				r, g, bl, a := samplePixelForBlit(pb, px, py, dstPixW, dstPixH, exact)
				if a > 0 {
					anyOpaque = true
				}
				c := blendRGBOverCellBG(r, g, bl, a, existingBG, backdrop)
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
				dst.SetCell(cx, cy, ' ', bg, bg)
			case '█':
				dst.SetCell(cx, cy, ' ', fg, fg)
			default:
				dst.SetCell(cx, cy, r, fg, bg)
			}
		}
	}
}

// SextantRune maps a 6-bit mask (bit0=TL, bit1=TR, bit2=ML, bit3=MR, bit4=BL, bit5=BR)
// to Unicode 13.0 Symbols for Legacy Computing (U+1FB00..U+1FB3B) plus standard block elements.
func SextantRune(mask uint8) rune {
	switch mask & 0x3F {
	case 0:
		return ' '
	case 0x15:
		return '▌'
	case 0x2A:
		return '▐'
	case 0x3F:
		return '█'
	default:
		m := int(mask & 0x3F)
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
func BlitSextant(dst CellSink, rect style.Rect, pb *PixelBuffer) {
	if dst == nil || pb == nil || pb.Width <= 0 || pb.Height <= 0 || rect.Empty() {
		return
	}
	vis := rect.Intersect(dst.ClipRect())
	if vis.Empty() {
		return
	}
	dstPixW := rect.W * 2
	dstPixH := rect.H * 3
	exact := pb.Width == dstPixW && pb.Height == dstPixH
	backdrop := dst.DefaultBackdrop()

	var samples [6][3]uint8
	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		ly := cy - rect.Y
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			lx := cx - rect.X
			existingBG := dst.CellBG(cx, cy)
			anyOpaque := false
			for i := 0; i < 6; i++ {
				px := lx*2 + (i & 1)
				py := ly*3 + (i >> 1)
				r, g, bl, a := samplePixelForBlit(pb, px, py, dstPixW, dstPixH, exact)
				if a > 0 {
					anyOpaque = true
				}
				c := blendRGBOverCellBG(r, g, bl, a, existingBG, backdrop)
				cr, cg, cb := c.ResolveRGB()
				samples[i] = [3]uint8{cr, cg, cb}
			}
			if !anyOpaque {
				continue
			}
			mask, fg, bg := partitionTwoColors(samples[:])
			r := SextantRune(mask)
			switch r {
			case ' ':
				dst.SetCell(cx, cy, ' ', bg, bg)
			case '█':
				dst.SetCell(cx, cy, ' ', fg, fg)
			default:
				dst.SetCell(cx, cy, r, fg, bg)
			}
		}
	}
}

var brailleBit = [4][2]uint8{
	{0x01, 0x08},
	{0x02, 0x10},
	{0x04, 0x20},
	{0x40, 0x80},
}

// BlitBraille renders pb into rect at 2x4 subpixel resolution using Unicode Braille dots.
func BlitBraille(dst CellSink, rect style.Rect, pb *PixelBuffer) {
	if dst == nil || pb == nil || pb.Width <= 0 || pb.Height <= 0 || rect.Empty() {
		return
	}
	vis := rect.Intersect(dst.ClipRect())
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
			existingBG := dst.CellBG(cx, cy)
			bgR, bgG, bgB := existingBG.ResolveRGB()

			var mask uint8
			var sumR, sumG, sumB, litCount uint32
			for sy := 0; sy < 4; sy++ {
				for sx := 0; sx < 2; sx++ {
					r, g, bl, a := samplePixelForBlit(pb, lx*2+sx, ly*4+sy, dstPixW, dstPixH, exact)
					if a < 64 {
						continue
					}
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
			dst.SetCell(cx, cy, rune(0x2800+int(mask)), fg, style.NoColor)
		}
	}
}

const asciiRamp = " .:-=+*#%@"

// BlitASCII renders pb into rect at 1x1 cell resolution using an ASCII luminance ramp.
func BlitASCII(dst CellSink, rect style.Rect, pb *PixelBuffer) {
	if dst == nil || pb == nil || pb.Width <= 0 || pb.Height <= 0 || rect.Empty() {
		return
	}
	vis := rect.Intersect(dst.ClipRect())
	if vis.Empty() {
		return
	}
	exact := pb.Width == rect.W && pb.Height == rect.H
	backdrop := dst.DefaultBackdrop()

	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		ly := cy - rect.Y
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			lx := cx - rect.X
			r, g, bl, a := samplePixelForBlit(pb, lx, ly, rect.W, rect.H, exact)
			if a < 64 {
				continue
			}
			c := blendRGBOverCellBG(r, g, bl, a, dst.CellBG(cx, cy), backdrop)
			cr, cg, cb := c.ResolveRGB()
			lum := (299*int(cr) + 587*int(cg) + 114*int(cb)) / 1000
			idx := lum * (len(asciiRamp) - 1) / 255
			dst.SetCell(cx, cy, rune(asciiRamp[idx]), c, style.NoColor)
		}
	}
}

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
