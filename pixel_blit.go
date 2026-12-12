package matrix

func samplePixelForBlit(pb *PixelBuffer, sx, sy, dstPixW, dstPixH int, exact bool) (uint8, uint8, uint8, uint8) {
	if exact {
		off := (sy*pb.Width + sx) * 4
		return pb.Pix[off+0], pb.Pix[off+1], pb.Pix[off+2], pb.Pix[off+3]
	}
	return pb.sampleAreaOrBilinear(sx, sy, float64(pb.Width)/float64(dstPixW), float64(pb.Height)/float64(dstPixH))
}

func blendRGBOverCellBG(r, g, b, a uint8, cellBG, backdrop Color) Color {
	if a == 0 {
		return cellBG
	}
	if a == 255 {
		return RGB(r, g, b)
	}
	return RGBA(r, g, b, a).BlendOverBackdrop(cellBG, backdrop)
}

// BlitHalfBlock renders pb into rect at 1x2 RGBA subpixel resolution using U+2580 / U+2584.
func (b *Buffer) BlitHalfBlock(rect Rect, pb *PixelBuffer) {
	if b == nil || pb == nil || pb.Width <= 0 || pb.Height <= 0 || rect.Empty() {
		return
	}
	vis := rect.Intersect(b.clip)
	if vis.Empty() {
		return
	}
	dstPixW := rect.W
	dstPixH := rect.H * 2
	exact := pb.Width == dstPixW && pb.Height == dstPixH
	backdrop := b.Caps.defaultBackdrop()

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
				topC := RGB(tr, tg, tb)
				if tr == br && tg == bg && tb == bb {
					b.setRune(cx, cy, ' ', topC, topC)
				} else {
					b.setRune(cx, cy, '▀', topC, RGB(br, bg, bb))
				}
				continue
			}
			existingBG := b.At(cx, cy).BG
			topC := blendRGBOverCellBG(tr, tg, tb, ta, existingBG, backdrop)
			botC := blendRGBOverCellBG(br, bg, bb, ba, existingBG, backdrop)
			switch {
			case ta == 0 && ba > 0:
				b.setRune(cx, cy, '▄', botC, existingBG)
			case ba == 0 && ta > 0:
				b.setRune(cx, cy, '▀', topC, existingBG)
			case topC == botC:
				b.setRune(cx, cy, ' ', topC, topC)
			default:
				b.setRune(cx, cy, '▀', topC, botC)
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
func (b *Buffer) BlitQuadrant(rect Rect, pb *PixelBuffer) {
	if b == nil || pb == nil || pb.Width <= 0 || pb.Height <= 0 || rect.Empty() {
		return
	}
	vis := rect.Intersect(b.clip)
	if vis.Empty() {
		return
	}
	dstPixW := rect.W * 2
	dstPixH := rect.H * 2
	exact := pb.Width == dstPixW && pb.Height == dstPixH
	backdrop := b.Caps.defaultBackdrop()

	var samples [4][3]uint8
	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		ly := cy - rect.Y
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			lx := cx - rect.X
			existingBG := b.At(cx, cy).BG
			var clear uint8
			for i := 0; i < 4; i++ {
				px := lx*2 + (i & 1)
				py := ly*2 + (i >> 1)
				r, g, bl, a := samplePixelForBlit(pb, px, py, dstPixW, dstPixH, exact)
				c := blendRGBOverCellBG(r, g, bl, a, existingBG, backdrop)
				if a == 0 {
					clear |= 1 << uint(i)
					if !c.IsSet() || c.IsDefault() {
						c = backdrop
					}
				}
				cr, cg, cb := c.ResolveRGB()
				samples[i] = [3]uint8{cr, cg, cb}
			}
			if clear == 1<<4-1 {
				continue
			}
			mask, fg, bg := subpixelColors(samples[:], clear, existingBG)
			r := quadrantGlyphs[mask&0x0F]
			switch r {
			case ' ':
				b.setRune(cx, cy, ' ', bg, bg)
			case '█':
				b.setRune(cx, cy, ' ', fg, fg)
			default:
				b.setRune(cx, cy, r, fg, bg)
			}
		}
	}
}

func sextantRune(mask uint8) rune {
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
func (b *Buffer) BlitSextant(rect Rect, pb *PixelBuffer) {
	if b == nil || pb == nil || pb.Width <= 0 || pb.Height <= 0 || rect.Empty() {
		return
	}
	vis := rect.Intersect(b.clip)
	if vis.Empty() {
		return
	}
	dstPixW := rect.W * 2
	dstPixH := rect.H * 3
	exact := pb.Width == dstPixW && pb.Height == dstPixH
	backdrop := b.Caps.defaultBackdrop()

	var samples [6][3]uint8
	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		ly := cy - rect.Y
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			lx := cx - rect.X
			existingBG := b.At(cx, cy).BG
			var clear uint8
			for i := 0; i < 6; i++ {
				px := lx*2 + (i & 1)
				py := ly*3 + (i >> 1)
				r, g, bl, a := samplePixelForBlit(pb, px, py, dstPixW, dstPixH, exact)
				c := blendRGBOverCellBG(r, g, bl, a, existingBG, backdrop)
				if a == 0 {
					clear |= 1 << uint(i)
					if !c.IsSet() || c.IsDefault() {
						c = backdrop
					}
				}
				cr, cg, cb := c.ResolveRGB()
				samples[i] = [3]uint8{cr, cg, cb}
			}
			if clear == 1<<6-1 {
				continue
			}
			mask, fg, bg := subpixelColors(samples[:], clear, existingBG)
			r := sextantRune(mask)
			switch r {
			case ' ':
				b.setRune(cx, cy, ' ', bg, bg)
			case '█':
				b.setRune(cx, cy, ' ', fg, fg)
			default:
				b.setRune(cx, cy, r, fg, bg)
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
func (b *Buffer) BlitBraille(rect Rect, pb *PixelBuffer) {
	if b == nil || pb == nil || pb.Width <= 0 || pb.Height <= 0 || rect.Empty() {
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
					dr := int(r) - int(bgR)
					dg := int(g) - int(bgG)
					db := int(bl) - int(bgB)
					if dr*dr+dg*dg+db*db >= 400 || existingBG.kind == colorDefault || existingBG.kind == colorNone {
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
			fg := RGB(
				uint8((sumR+litCount/2)/litCount),
				uint8((sumG+litCount/2)/litCount),
				uint8((sumB+litCount/2)/litCount),
			)
			b.setRune(cx, cy, rune(0x2800+int(mask)), fg, NoColor)
		}
	}
}

const asciiRamp = " .:-=+*#%@"

// BlitASCII renders pb into rect at 1x1 cell resolution using an ASCII luminance ramp.
func (b *Buffer) BlitASCII(rect Rect, pb *PixelBuffer) {
	if b == nil || pb == nil || pb.Width <= 0 || pb.Height <= 0 || rect.Empty() {
		return
	}
	vis := rect.Intersect(b.clip)
	if vis.Empty() {
		return
	}
	exact := pb.Width == rect.W && pb.Height == rect.H
	backdrop := b.Caps.defaultBackdrop()

	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		ly := cy - rect.Y
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			lx := cx - rect.X
			r, g, bl, a := samplePixelForBlit(pb, lx, ly, rect.W, rect.H, exact)
			if a < 64 {
				continue
			}
			c := blendRGBOverCellBG(r, g, bl, a, b.At(cx, cy).BG, backdrop)
			cr, cg, cb := c.ResolveRGB()
			lum := (299*int(cr) + 587*int(cg) + 114*int(cb)) / 1000
			idx := lum * (len(asciiRamp) - 1) / 255
			b.setRune(cx, cy, rune(asciiRamp[idx]), c, NoColor)
		}
	}
}

func partitionTwoColors(samples [][3]uint8) (mask uint8, fg, bg Color) {
	n := len(samples)
	if n == 0 {
		return 0, DefaultColor, DefaultColor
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
		c := RGB(samples[0][0], samples[0][1], samples[0][2])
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
		c := RGB(uint8(sumBR/cntB), uint8(sumBG/cntB), uint8(sumBB/cntB))
		return (1 << uint(n)) - 1, c, c
	}
	if cntB == 0 {
		c := RGB(uint8(sumAR/cntA), uint8(sumAG/cntA), uint8(sumAB/cntA))
		return 0, c, c
	}
	bg = RGB(uint8((sumAR+cntA/2)/cntA), uint8((sumAG+cntA/2)/cntA), uint8((sumAB+cntA/2)/cntA))
	fg = RGB(uint8((sumBR+cntB/2)/cntB), uint8((sumBG+cntB/2)/cntB), uint8((sumBB+cntB/2)/cntB))
	return mask, fg, bg
}

// subpixelColors reduces the subpixels sampled for one cell to a glyph mask and its two colors.
// Bit i of clear is set where subpixel i is fully transparent. Where every subpixel of one of
// the two colors is, that color becomes the background and is the cell's own background cellBG,
// so that a terminal's default background keeps showing through the image.
func subpixelColors(samples [][3]uint8, clear uint8, cellBG Color) (mask uint8, fg, bg Color) {
	mask, fg, bg = partitionTwoColors(samples)
	all := uint8(1)<<uint(len(samples)) - 1
	switch background := ^mask & all; {
	case clear == 0:
	case fg == bg:
		// The opaque subpixels have the color the background was assumed to have.
		mask, bg = all&^clear, cellBG
	case background&^clear == 0:
		bg = cellBG
	case mask&^clear == 0:
		mask, fg, bg = background, bg, cellBG
	}
	return mask, fg, bg
}

func rgbDistSq(a, b [3]uint8) int {
	dr := int(a[0]) - int(b[0])
	dg := int(a[1]) - int(b[1])
	db := int(a[2]) - int(b[2])
	return dr*dr + dg*dg + db*db
}
