package matrix

const (
	balancedSolidMergeThreshold = 24
	compactSolidMergeThreshold  = 30
)

// rgb555LUT maps each 8-bit sRGB channel to the nearest of 32 evenly spaced levels
// (0, 8, 16, 25, ..., 255) for smooth solid-cell interiors.
var rgb555LUT = func() [256]uint8 {
	var lut [256]uint8
	for i := range 256 {
		q := (i*31 + 127) / 255
		lut[i] = uint8((q*255 + 15) / 31)
	}
	return lut
}()

// rgb444LUT maps each 8-bit sRGB channel to the nearest of 16 evenly spaced levels
// (0, 17, 34, 51, ..., 255) for BlitBalanced contrast-edge subpixel glyphs.
var rgb444LUT = func() [256]uint8 {
	var lut [256]uint8
	for i := range 256 {
		q := (i*15 + 127) / 255
		lut[i] = uint8(q * 17)
	}
	return lut
}()

// rgb333LUT maps each 8-bit sRGB channel to the nearest of 8 evenly spaced levels
// (0, 36, 73, 109, 146, 182, 219, 255) for BlitCompact contrast-edge subpixel glyphs,
// strictly bounding unique (glyph, fg, bg) glyph-atlas keys during 60+ FPS animation.
var rgb333LUT = func() [256]uint8 {
	var lut [256]uint8
	for i := range 256 {
		q := (i*7 + 127) / 255
		lut[i] = uint8((q*255 + 3) / 7)
	}
	return lut
}()

func (b *Buffer) blitQuantParams() (active bool, mergeThresh int, edgeLUT *[256]uint8) {
	if b.Caps.ColorProfile != ProfileTrueColor {
		return false, 0, nil
	}
	q := b.BlitQuality
	if q == BlitAuto {
		b.usedBlitAuto = true
		q = b.autoBlitQuality
	}
	switch q {
	case BlitBalanced:
		return true, balancedSolidMergeThreshold, &rgb444LUT
	case BlitCompact:
		return true, compactSolidMergeThreshold, &rgb333LUT
	default:
		return false, 0, nil
	}
}

func absDiffByte(a, b uint8) int {
	if a >= b {
		return int(a - b)
	}
	return int(b - a)
}

func rgbManhattan(r1, g1, b1, r2, g2, b2 uint8) int {
	return absDiffByte(r1, r2) + absDiffByte(g1, g2) + absDiffByte(b1, b2)
}

func quantizeSolidRGB(r, g, b uint8) Color {
	return RGB(rgb555LUT[r], rgb555LUT[g], rgb555LUT[b])
}

func quantizeEdgeRGB(r, g, b uint8, lut *[256]uint8) Color {
	return RGB(lut[r], lut[g], lut[b])
}

func quantizeSolidColor(c Color) Color {
	if c.kind != colorRGB {
		return c
	}
	return quantizeSolidRGB(c.R, c.G, c.B)
}

func quantizeEdgeColor(c Color, lut *[256]uint8) Color {
	if c.kind != colorRGB {
		return c
	}
	return quantizeEdgeRGB(c.R, c.G, c.B, lut)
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

func (b *Buffer) writeBlitCell(cellRow []Cell, cx, cy int, ch rune, fg, bg Color) {
	if dst := &cellRow[cx]; dst.Width == 1 && fg.IsOpaque() && (bg.IsOpaque() || !bg.IsSet()) {
		if !bg.IsSet() {
			bg = dst.BG
		}
		*dst = Cell{Rune: ch, Width: 1, FG: fg, BG: bg}
		return
	}
	b.setRune(cx, cy, ch, fg, bg)
}

func (b *Buffer) writeQuantizedSubcell(cellRow []Cell, cx, cy int, r rune, fg, bg Color, mergeThresh int, edgeLUT *[256]uint8) {
	switch r {
	case ' ':
		bg = quantizeSolidColor(bg)
		b.writeBlitCell(cellRow, cx, cy, ' ', bg, bg)
	case '█':
		fg = quantizeSolidColor(fg)
		b.writeBlitCell(cellRow, cx, cy, ' ', fg, fg)
	default:
		if fg.kind == colorRGB && bg.kind == colorRGB &&
			rgbManhattan(fg.R, fg.G, fg.B, bg.R, bg.G, bg.B) <= mergeThresh {
			c := quantizeSolidRGB(
				uint8((int(fg.R)+int(bg.R)+1)>>1),
				uint8((int(fg.G)+int(bg.G)+1)>>1),
				uint8((int(fg.B)+int(bg.B)+1)>>1),
			)
			b.writeBlitCell(cellRow, cx, cy, ' ', c, c)
			return
		}
		fg = quantizeEdgeColor(fg, edgeLUT)
		bg = quantizeEdgeColor(bg, edgeLUT)
		if fg == bg && fg.IsSet() {
			b.writeBlitCell(cellRow, cx, cy, ' ', fg, fg)
		} else {
			b.writeBlitCell(cellRow, cx, cy, r, fg, bg)
		}
	}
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
	pix := pb.Pix
	exact := pb.Width == dstPixW && pb.Height == dstPixH && len(pix) >= pb.Width*pb.Height*4
	pixStride := pb.Width * 4
	scaleX := float64(pb.Width) / float64(dstPixW)
	scaleY := float64(pb.Height) / float64(dstPixH)
	backdrop := b.Caps.defaultBackdrop()
	quantize, mergeThresh, edgeLUT := b.blitQuantParams()

	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		ly := cy - rect.Y
		cellRow := b.Cells[cy*b.Width : (cy+1)*b.Width]
		rowDirty := false
		topRowOff := (ly * 2) * pixStride
		botRowOff := topRowOff + pixStride
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			lx := cx - rect.X
			var tr, tg, tb, ta, br, bg, bb, ba uint8
			if exact {
				lx4 := lx * 4
				tOff := topRowOff + lx4
				bOff := botRowOff + lx4
				tr, tg, tb, ta = pix[tOff], pix[tOff+1], pix[tOff+2], pix[tOff+3]
				br, bg, bb, ba = pix[bOff], pix[bOff+1], pix[bOff+2], pix[bOff+3]
			} else {
				tr, tg, tb, ta = pb.sampleAreaOrBilinear(lx, ly*2, scaleX, scaleY)
				br, bg, bb, ba = pb.sampleAreaOrBilinear(lx, ly*2+1, scaleX, scaleY)
			}
			if (ta | ba) == 0 {
				continue
			}
			if (ta & ba) == 255 {
				if quantize {
					if rgbManhattan(tr, tg, tb, br, bg, bb) <= mergeThresh {
						c := quantizeSolidRGB(
							uint8((int(tr)+int(br)+1)>>1),
							uint8((int(tg)+int(bg)+1)>>1),
							uint8((int(tb)+int(bb)+1)>>1),
						)
						b.writeBlitCell(cellRow, cx, cy, ' ', c, c)
					} else {
						topC := quantizeEdgeRGB(tr, tg, tb, edgeLUT)
						botC := quantizeEdgeRGB(br, bg, bb, edgeLUT)
						if topC == botC {
							b.writeBlitCell(cellRow, cx, cy, ' ', topC, topC)
						} else {
							b.writeBlitCell(cellRow, cx, cy, '▀', topC, botC)
						}
					}
					rowDirty = true
					continue
				}
				topC := RGB(tr, tg, tb)
				botC := RGB(br, bg, bb)
				if topC == botC {
					b.writeBlitCell(cellRow, cx, cy, ' ', topC, topC)
				} else {
					b.writeBlitCell(cellRow, cx, cy, '▀', topC, botC)
				}
				rowDirty = true
				continue
			}
			existingBG := cellRow[cx].BG
			topC := blendRGBOverCellBG(tr, tg, tb, ta, existingBG, backdrop)
			botC := blendRGBOverCellBG(br, bg, bb, ba, existingBG, backdrop)
			if quantize {
				if ta > 0 && ba > 0 && topC.kind == colorRGB && botC.kind == colorRGB &&
					rgbManhattan(topC.R, topC.G, topC.B, botC.R, botC.G, botC.B) <= mergeThresh {
					c := quantizeSolidRGB(
						uint8((int(topC.R)+int(botC.R)+1)>>1),
						uint8((int(topC.G)+int(botC.G)+1)>>1),
						uint8((int(topC.B)+int(botC.B)+1)>>1),
					)
					b.writeBlitCell(cellRow, cx, cy, ' ', c, c)
					rowDirty = true
					continue
				}
				if ta > 0 {
					topC = quantizeEdgeColor(topC, edgeLUT)
				}
				if ba > 0 {
					botC = quantizeEdgeColor(botC, edgeLUT)
				}
			}
			switch {
			case ta == 0 && ba > 0:
				b.writeBlitCell(cellRow, cx, cy, '▄', botC, existingBG)
			case ba == 0 && ta > 0:
				b.writeBlitCell(cellRow, cx, cy, '▀', topC, existingBG)
			case topC == botC:
				b.writeBlitCell(cellRow, cx, cy, ' ', topC, topC)
			default:
				b.writeBlitCell(cellRow, cx, cy, '▀', topC, botC)
			}
			rowDirty = true
		}
		if rowDirty {
			b.dirtyRows[cy] = true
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
	pix := pb.Pix
	exact := pb.Width == dstPixW && pb.Height == dstPixH && len(pix) >= pb.Width*pb.Height*4
	pixStride := pb.Width * 4
	scaleX := float64(pb.Width) / float64(dstPixW)
	scaleY := float64(pb.Height) / float64(dstPixH)
	backdrop := b.Caps.defaultBackdrop()
	quantize, mergeThresh, edgeLUT := b.blitQuantParams()

	var samples [4][3]uint8
	var raw [4][4]uint8
	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		ly := cy - rect.Y
		cellRow := b.Cells[cy*b.Width : (cy+1)*b.Width]
		rowDirty := false
		r0Base := (ly * 2) * pixStride
		r1Base := r0Base + pixStride
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			lx := cx - rect.X
			var allOpaque, anyOpaque uint8
			if exact {
				lx8 := lx * 8
				o0 := r0Base + lx8
				o1 := r1Base + lx8
				raw[0] = [4]uint8{pix[o0], pix[o0+1], pix[o0+2], pix[o0+3]}
				raw[1] = [4]uint8{pix[o0+4], pix[o0+5], pix[o0+6], pix[o0+7]}
				raw[2] = [4]uint8{pix[o1], pix[o1+1], pix[o1+2], pix[o1+3]}
				raw[3] = [4]uint8{pix[o1+4], pix[o1+5], pix[o1+6], pix[o1+7]}
			} else {
				px0, py0 := lx*2, ly*2
				raw[0][0], raw[0][1], raw[0][2], raw[0][3] = pb.sampleAreaOrBilinear(px0, py0, scaleX, scaleY)
				raw[1][0], raw[1][1], raw[1][2], raw[1][3] = pb.sampleAreaOrBilinear(px0+1, py0, scaleX, scaleY)
				raw[2][0], raw[2][1], raw[2][2], raw[2][3] = pb.sampleAreaOrBilinear(px0, py0+1, scaleX, scaleY)
				raw[3][0], raw[3][1], raw[3][2], raw[3][3] = pb.sampleAreaOrBilinear(px0+1, py0+1, scaleX, scaleY)
			}
			allOpaque = raw[0][3] & raw[1][3] & raw[2][3] & raw[3][3]
			anyOpaque = raw[0][3] | raw[1][3] | raw[2][3] | raw[3][3]
			if anyOpaque == 0 {
				continue
			}

			var mask uint8
			var fg, bg Color
			if allOpaque == 255 {
				samples[0] = [3]uint8{raw[0][0], raw[0][1], raw[0][2]}
				samples[1] = [3]uint8{raw[1][0], raw[1][1], raw[1][2]}
				samples[2] = [3]uint8{raw[2][0], raw[2][1], raw[2][2]}
				samples[3] = [3]uint8{raw[3][0], raw[3][1], raw[3][2]}
				mask, fg, bg = partitionTwoColors(samples[:])
			} else {
				existingBG := cellRow[cx].BG
				var clear uint8
				for i := range 4 {
					p := raw[i]
					c := blendRGBOverCellBG(p[0], p[1], p[2], p[3], existingBG, backdrop)
					if p[3] == 0 {
						clear |= 1 << uint(i)
						if !c.IsSet() || c.IsDefault() {
							c = backdrop
						}
					}
					cr, cg, cb := c.ResolveRGB()
					samples[i] = [3]uint8{cr, cg, cb}
				}
				mask, fg, bg = subpixelColors(samples[:], clear, existingBG)
			}
			r := quadrantGlyphs[mask&0x0F]
			if quantize {
				b.writeQuantizedSubcell(cellRow, cx, cy, r, fg, bg, mergeThresh, edgeLUT)
				rowDirty = true
				continue
			}
			switch r {
			case ' ':
				b.writeBlitCell(cellRow, cx, cy, ' ', bg, bg)
			case '█':
				b.writeBlitCell(cellRow, cx, cy, ' ', fg, fg)
			default:
				b.writeBlitCell(cellRow, cx, cy, r, fg, bg)
			}
			rowDirty = true
		}
		if rowDirty {
			b.dirtyRows[cy] = true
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
	pix := pb.Pix
	exact := pb.Width == dstPixW && pb.Height == dstPixH && len(pix) >= pb.Width*pb.Height*4
	pixStride := pb.Width * 4
	scaleX := float64(pb.Width) / float64(dstPixW)
	scaleY := float64(pb.Height) / float64(dstPixH)
	backdrop := b.Caps.defaultBackdrop()
	quantize, mergeThresh, edgeLUT := b.blitQuantParams()

	var samples [6][3]uint8
	var raw [6][4]uint8
	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		ly := cy - rect.Y
		cellRow := b.Cells[cy*b.Width : (cy+1)*b.Width]
		rowDirty := false
		r0Base := (ly * 3) * pixStride
		r1Base := r0Base + pixStride
		r2Base := r1Base + pixStride
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			lx := cx - rect.X
			if exact {
				lx8 := lx * 8
				o0 := r0Base + lx8
				o1 := r1Base + lx8
				o2 := r2Base + lx8
				raw[0] = [4]uint8{pix[o0], pix[o0+1], pix[o0+2], pix[o0+3]}
				raw[1] = [4]uint8{pix[o0+4], pix[o0+5], pix[o0+6], pix[o0+7]}
				raw[2] = [4]uint8{pix[o1], pix[o1+1], pix[o1+2], pix[o1+3]}
				raw[3] = [4]uint8{pix[o1+4], pix[o1+5], pix[o1+6], pix[o1+7]}
				raw[4] = [4]uint8{pix[o2], pix[o2+1], pix[o2+2], pix[o2+3]}
				raw[5] = [4]uint8{pix[o2+4], pix[o2+5], pix[o2+6], pix[o2+7]}
			} else {
				px0, py0 := lx*2, ly*3
				raw[0][0], raw[0][1], raw[0][2], raw[0][3] = pb.sampleAreaOrBilinear(px0, py0, scaleX, scaleY)
				raw[1][0], raw[1][1], raw[1][2], raw[1][3] = pb.sampleAreaOrBilinear(px0+1, py0, scaleX, scaleY)
				raw[2][0], raw[2][1], raw[2][2], raw[2][3] = pb.sampleAreaOrBilinear(px0, py0+1, scaleX, scaleY)
				raw[3][0], raw[3][1], raw[3][2], raw[3][3] = pb.sampleAreaOrBilinear(px0+1, py0+1, scaleX, scaleY)
				raw[4][0], raw[4][1], raw[4][2], raw[4][3] = pb.sampleAreaOrBilinear(px0, py0+2, scaleX, scaleY)
				raw[5][0], raw[5][1], raw[5][2], raw[5][3] = pb.sampleAreaOrBilinear(px0+1, py0+2, scaleX, scaleY)
			}
			allOpaque := raw[0][3] & raw[1][3] & raw[2][3] & raw[3][3] & raw[4][3] & raw[5][3]
			anyOpaque := raw[0][3] | raw[1][3] | raw[2][3] | raw[3][3] | raw[4][3] | raw[5][3]
			if anyOpaque == 0 {
				continue
			}

			var mask uint8
			var fg, bg Color
			if allOpaque == 255 {
				samples[0] = [3]uint8{raw[0][0], raw[0][1], raw[0][2]}
				samples[1] = [3]uint8{raw[1][0], raw[1][1], raw[1][2]}
				samples[2] = [3]uint8{raw[2][0], raw[2][1], raw[2][2]}
				samples[3] = [3]uint8{raw[3][0], raw[3][1], raw[3][2]}
				samples[4] = [3]uint8{raw[4][0], raw[4][1], raw[4][2]}
				samples[5] = [3]uint8{raw[5][0], raw[5][1], raw[5][2]}
				mask, fg, bg = partitionTwoColors(samples[:])
			} else {
				existingBG := cellRow[cx].BG
				var clear uint8
				for i := range 6 {
					p := raw[i]
					c := blendRGBOverCellBG(p[0], p[1], p[2], p[3], existingBG, backdrop)
					if p[3] == 0 {
						clear |= 1 << uint(i)
						if !c.IsSet() || c.IsDefault() {
							c = backdrop
						}
					}
					cr, cg, cb := c.ResolveRGB()
					samples[i] = [3]uint8{cr, cg, cb}
				}
				mask, fg, bg = subpixelColors(samples[:], clear, existingBG)
			}
			r := sextantRune(mask)
			if quantize {
				b.writeQuantizedSubcell(cellRow, cx, cy, r, fg, bg, mergeThresh, edgeLUT)
				rowDirty = true
				continue
			}
			switch r {
			case ' ':
				b.writeBlitCell(cellRow, cx, cy, ' ', bg, bg)
			case '█':
				b.writeBlitCell(cellRow, cx, cy, ' ', fg, fg)
			default:
				b.writeBlitCell(cellRow, cx, cy, r, fg, bg)
			}
			rowDirty = true
		}
		if rowDirty {
			b.dirtyRows[cy] = true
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
	pix := pb.Pix
	exact := pb.Width == dstPixW && pb.Height == dstPixH && len(pix) >= pb.Width*pb.Height*4
	pixStride := pb.Width * 4
	scaleX := float64(pb.Width) / float64(dstPixW)
	scaleY := float64(pb.Height) / float64(dstPixH)
	quantize, _, edgeLUT := b.blitQuantParams()

	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		ly := cy - rect.Y
		cellRow := b.Cells[cy*b.Width : (cy+1)*b.Width]
		rowDirty := false
		rowBase := (ly * 4) * pixStride
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			lx := cx - rect.X
			existingBG := cellRow[cx].BG
			bgR, bgG, bgB := existingBG.ResolveRGB()
			bgUnset := existingBG.kind == colorDefault || existingBG.kind == colorNone

			var mask uint8
			var sumR, sumG, sumB, litCount uint32
			for sy := range 4 {
				syOff := rowBase + sy*pixStride + lx*8
				for sx := range 2 {
					var r, g, bl, a uint8
					if exact {
						off := syOff + sx*4
						r, g, bl, a = pix[off], pix[off+1], pix[off+2], pix[off+3]
					} else {
						r, g, bl, a = pb.sampleAreaOrBilinear(lx*2+sx, ly*4+sy, scaleX, scaleY)
					}
					if a < 64 {
						continue
					}
					dr := int(r) - int(bgR)
					dg := int(g) - int(bgG)
					db := int(bl) - int(bgB)
					if dr*dr+dg*dg+db*db >= 400 || bgUnset {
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
			fr := uint8((sumR + litCount/2) / litCount)
			fgC := uint8((sumG + litCount/2) / litCount)
			fb := uint8((sumB + litCount/2) / litCount)
			var fg Color
			if quantize {
				fg = quantizeEdgeRGB(fr, fgC, fb, edgeLUT)
			} else {
				fg = RGB(fr, fgC, fb)
			}
			b.writeBlitCell(cellRow, cx, cy, rune(0x2800+int(mask)), fg, NoColor)
			rowDirty = true
		}
		if rowDirty {
			b.dirtyRows[cy] = true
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
	pix := pb.Pix
	exact := pb.Width == rect.W && pb.Height == rect.H && len(pix) >= pb.Width*pb.Height*4
	pixStride := pb.Width * 4
	scaleX := float64(pb.Width) / float64(rect.W)
	scaleY := float64(pb.Height) / float64(rect.H)
	backdrop := b.Caps.defaultBackdrop()
	quantize, _, edgeLUT := b.blitQuantParams()

	for cy := vis.Y; cy < vis.Y+vis.H; cy++ {
		ly := cy - rect.Y
		cellRow := b.Cells[cy*b.Width : (cy+1)*b.Width]
		rowDirty := false
		rowOff := ly * pixStride
		for cx := vis.X; cx < vis.X+vis.W; cx++ {
			lx := cx - rect.X
			var r, g, bl, a uint8
			if exact {
				off := rowOff + lx*4
				r, g, bl, a = pix[off], pix[off+1], pix[off+2], pix[off+3]
			} else {
				r, g, bl, a = pb.sampleAreaOrBilinear(lx, ly, scaleX, scaleY)
			}
			if a < 64 {
				continue
			}
			c := blendRGBOverCellBG(r, g, bl, a, cellRow[cx].BG, backdrop)
			cr, cg, cb := c.ResolveRGB()
			lum := (299*int(cr) + 587*int(cg) + 114*int(cb)) / 1000
			idx := lum * (len(asciiRamp) - 1) / 255
			if quantize {
				c = quantizeEdgeRGB(cr, cg, cb, edgeLUT)
			}
			b.writeBlitCell(cellRow, cx, cy, rune(asciiRamp[idx]), c, NoColor)
			rowDirty = true
		}
		if rowDirty {
			b.dirtyRows[cy] = true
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
