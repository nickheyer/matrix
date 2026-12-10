package neo

import (
	"math"
	"time"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func widgetStripID(tag uint32, rect term.Rect) uint32 {
	h := uint32(2166136261) ^ tag
	for _, v := range [4]uint32{uint32(rect.X), uint32(rect.Y), uint32(rect.W), uint32(rect.H)} {
		h ^= v
		h *= 16777619
	}
	h &= 0x7FFFFFFF
	if h == 0 {
		h = 1
	}
	return h
}

// paintMorphDivider renders a tactile carved (or raised) morphonic groove separator
// in both Native Pixel (Kitty/Sixel) and Unified Curved Text modes.
func paintMorphDivider(buf *term.Buffer, rect term.Rect, elev int, vertical, glass, skeleton bool, label string, pal *Palette, src LightSource, rm RenderMode) {
	if buf == nil || rect.Empty() {
		return
	}
	if skeleton {
		buf.FillRect(rect, pal.Skeleton.BlendOver(pal.BG).ToStyleColor(), ' ')
		return
	}

	proto, usePixel := isNativePixelProto(rm, buf.Caps)
	canvasCol := pal.BG.ToStyleColor()

	lblX, lblW := -1, 0
	var lbl string
	if !vertical && label != "" && rect.W > 4 {
		lbl = " " + label + " "
		lblW = term.StringWidth(lbl)
		if lblW > rect.W-2 {
			lbl = term.Truncate(lbl, rect.W-2, "…")
			lblW = term.StringWidth(lbl)
		}
		lblX = rect.X + (rect.W-lblW)/2
	}

	grooveEnds := func() (ml morphLighting, darkOK, litOK OKLCHColor) {
		ml = resolveMorphLighting(SurfaceVisual{Elevation: elev, Glass: glass}, pal.BG, pal, src)
		depth := float64(absInt(elev)) / float64(MaxElevation)
		darkOK = MixSRGB(pal.BG, ml.darkPeak, 0.55+0.40*depth)
		litOK = MixSRGB(pal.BG, ml.lightPeak, 0.55+0.40*depth)
		if elev == 0 {
			darkOK = pal.Border.BlendOver(pal.BG)
			litOK = pal.BG
		} else if elev > 0 {
			darkOK, litOK = litOK, darkOK
		}
		if glass {
			darkOK = pal.GlassBorder.BlendOver(pal.BG)
			litOK = pal.BG
		}
		return ml, darkOK, litOK
	}

	if !usePixel {
		ml, darkOK, _ := grooveEnds()
		depth := float64(absInt(elev)) / float64(MaxElevation)
		grooveFG := MixSRGB(pal.BG, ml.darkPeak, 0.68+0.32*depth).ToStyleColor()
		if elev == 0 || glass || elev > 0 {
			grooveFG = darkOK.ToStyleColor()
		}
		if vertical {
			for y := rect.Y; y < rect.Y+rect.H; y++ {
				ch := '│'
				if rect.H >= 3 {
					switch y {
					case rect.Y:
						ch = '╷'
					case rect.Y + rect.H - 1:
						ch = '╵'
					}
				}
				buf.SetCell(rect.X, y, term.Cell{Rune: ch, Width: 1, FG: grooveFG, BG: canvasCol})
			}
			return
		}
		drawSeg := func(x0, w int) {
			for i := 0; i < w; i++ {
				ch := '─'
				if w >= 3 {
					switch i {
					case 0:
						ch = '╶'
					case w - 1:
						ch = '╴'
					}
				}
				buf.SetCell(x0+i, rect.Y, term.Cell{Rune: ch, Width: 1, FG: grooveFG, BG: canvasCol})
			}
		}
		if lblW > 0 {
			leftW := lblX - rect.X
			rightX := lblX + lblW
			rightW := (rect.X + rect.W) - rightX
			if leftW > 0 {
				drawSeg(rect.X, leftW)
			}
			if rightW > 0 {
				drawSeg(rightX, rightW)
			}
			buf.DrawText(lblX, rect.Y, lblW, lbl, pal.FGSecondary.ToStyleColor(), canvasCol, style.NoColor, style.AttrNone, "")
		} else {
			drawSeg(rect.X, rect.W)
		}
		return
	}

	bufCW, bufCH := term.SubcellDimensions(proto, buf.Caps)
	physCW, physCH := physicalCellPixels(buf.Caps)
	palKey := paletteKeyOf(pal)

	if vertical {
		wk := widgetPixelCacheKey{
			tag: 0xD109, w: rect.W, h: rect.H, i0: elev, b0: glass,
			pal: palKey,
			src: src, proto: proto, bufCW: bufCW, bufCH: bufCH, physCW: physCW, physCH: physCH,
		}
		if cs, ok := getCachedWidgetStrip(wk); ok && cs.pb != nil {
			buf.DrawImagePrehashed(widgetStripID(0xD109, rect), rect, cs.pb, cs.hash, proto)
			return
		}
		ml, darkOK, litOK := grooveEnds()
		leftOK, rightOK := darkOK, litOK
		if ml.lx > 0 {
			leftOK, rightOK = rightOK, leftOK
		}
		cR, cG, cB, _ := pal.BG.ToSRGB()
		lR, lG, lB, _ := leftOK.ToSRGB()
		rR, rG, rB, _ := rightOK.ToSRGB()
		pb := term.NewPixelBuffer(rect.W*bufCW, rect.H*bufCH)
		physW := float64(rect.W * physCW)
		physH := float64(rect.H * physCH)
		cx := physW * 0.5
		halfW := max(1.2, float64(physCW)*0.16)
		for sy := 0; sy < pb.Height; sy++ {
			fy := ((float64(sy) + 0.5) / float64(pb.Height)) * physH
			ey := min(fy, physH-fy)
			taper := clamp01(ey / max(2.0, float64(physCH)*0.3))
			rowOff := sy * pb.Width * 4
			for sx := 0; sx < pb.Width; sx++ {
				fx := ((float64(sx) + 0.5) / float64(pb.Width)) * physW
				dx := fx - cx
				wL := math.Exp(-((dx + halfW*0.55) * (dx + halfW*0.55)) / (halfW * halfW * 0.7))
				wR := math.Exp(-((dx - halfW*0.65) * (dx - halfW*0.65)) / (halfW * halfW * 0.8))
				r := lerpF(lerpF(cR, lR, wL*taper), rR, wR*taper*0.85)
				g := lerpF(lerpF(cG, lG, wL*taper), rG, wR*taper*0.85)
				b := lerpF(lerpF(cB, lB, wL*taper), rB, wR*taper*0.85)
				off := rowOff + sx*4
				pb.Pix[off+0] = srgbFloatToByte(r)
				pb.Pix[off+1] = srgbFloatToByte(g)
				pb.Pix[off+2] = srgbFloatToByte(b)
				pb.Pix[off+3] = 255
			}
		}
		cs := newCachedPixelStrip(pb)
		putCachedWidgetStrip(wk, cs)
		buf.DrawImagePrehashed(widgetStripID(0xD109, rect), rect, cs.pb, cs.hash, proto)
		return
	}

	drawGrooveStrip := func(seg term.Rect, tag uint32) {
		if seg.Empty() {
			return
		}
		wk := widgetPixelCacheKey{
			tag: tag, w: seg.W, h: seg.H, i0: elev, b0: glass,
			pal: palKey,
			src: src, proto: proto, bufCW: bufCW, bufCH: bufCH, physCW: physCW, physCH: physCH,
		}
		if cs, ok := getCachedWidgetStrip(wk); ok && cs.pb != nil {
			buf.DrawImagePrehashed(widgetStripID(tag, seg), seg, cs.pb, cs.hash, proto)
			return
		}
		ml, darkOK, litOK := grooveEnds()
		topOK, botOK := darkOK, litOK
		if ml.ly > 0 {
			topOK, botOK = botOK, topOK
		}
		cR, cG, cB, _ := pal.BG.ToSRGB()
		tR, tG, tB, _ := topOK.ToSRGB()
		bR, bG, bB, _ := botOK.ToSRGB()
		pb := term.NewPixelBuffer(seg.W*bufCW, seg.H*bufCH)
		physW := float64(seg.W * physCW)
		physH := float64(seg.H * physCH)
		cy := physH * 0.5
		halfH := max(1.5, float64(physCH)*0.12)
		for sy := 0; sy < pb.Height; sy++ {
			fy := ((float64(sy) + 0.5) / float64(pb.Height)) * physH
			dy := fy - cy
			wTop := math.Exp(-((dy + halfH*0.55) * (dy + halfH*0.55)) / (halfH * halfH * 0.7))
			wBot := math.Exp(-((dy - halfH*0.65) * (dy - halfH*0.65)) / (halfH * halfH * 0.8))
			rowOff := sy * pb.Width * 4
			for sx := 0; sx < pb.Width; sx++ {
				fx := ((float64(sx) + 0.5) / float64(pb.Width)) * physW
				ex := min(fx, physW-fx)
				taper := clamp01(ex / max(2.0, float64(physCW)*0.4))
				r := lerpF(lerpF(cR, tR, wTop*taper), bR, wBot*taper*0.85)
				g := lerpF(lerpF(cG, tG, wTop*taper), bG, wBot*taper*0.85)
				b := lerpF(lerpF(cB, tB, wTop*taper), bB, wBot*taper*0.85)
				off := rowOff + sx*4
				pb.Pix[off+0] = srgbFloatToByte(r)
				pb.Pix[off+1] = srgbFloatToByte(g)
				pb.Pix[off+2] = srgbFloatToByte(b)
				pb.Pix[off+3] = 255
			}
		}
		cs := newCachedPixelStrip(pb)
		putCachedWidgetStrip(wk, cs)
		buf.DrawImagePrehashed(widgetStripID(tag, seg), seg, cs.pb, cs.hash, proto)
	}

	if lblW > 0 {
		leftW := lblX - rect.X
		rightX := lblX + lblW
		rightW := (rect.X + rect.W) - rightX
		if leftW > 0 {
			drawGrooveStrip(term.Rect{X: rect.X, Y: rect.Y, W: leftW, H: 1}, 0xD101)
		}
		if rightW > 0 {
			drawGrooveStrip(term.Rect{X: rightX, Y: rect.Y, W: rightW, H: 1}, 0xD102)
		}
		buf.DrawText(lblX, rect.Y, lblW, lbl, pal.FGSecondary.ToStyleColor(), canvasCol, style.NoColor, style.AttrNone, "")
	} else {
		drawGrooveStrip(term.Rect{X: rect.X, Y: rect.Y, W: rect.W, H: 1}, 0xD100)
	}
}

// Reference proportions for the rasterized form controls. Lengths are CSS px of the reference
// library at its 24px line height (1.5rem); a single-row control maps that line onto the cell
// row (the controls are taller than a 16px rem, so the rem-per-cell rule would overflow the
// row), widths keep the reference aspect ratios.
const (
	refLinePx = 24.0

	// controlRowFrac is how much of the row the largest control (the 22px checkbox) may fill.
	// The reference controls are 1.1-1.4em tall, taller than a terminal row, so every control
	// is scaled by the same factor, which keeps their reference size ratios.
	controlRowFrac = 0.92
	controlScale   = controlRowFrac / checkboxSidePx // row fraction per reference px

	// NeoSwitchButton: 24px button, 18px rail, 14px toggle (0.875rem), rail 37.2px wide.
	switchRailPx   = 18.0
	switchKnobPx   = 14.0
	switchRailAspc = 37.2 / 18.0

	// NeoCheckboxButton: 16px icon + 2x2px padding + 2x1px border = 22px square, radius xs 4px.
	// NeoIconCheckbox path "M8 12l3 3l5 -5", stroke 2, scale 1.6 in a 24-unit viewBox: one
	// viewBox unit is 16/24*1.6 = 1.067px, i.e. 0.097 of the 11px half side.
	checkboxSidePx   = 22.0
	checkboxRadiusPx = 4.0
	checkboxUnit     = (16.0 / 24.0 * 1.6) / (checkboxSidePx / 2)

	// NeoRadioButton: 16px icon + 2x1px border = 18px circle; NeoIconRadio dot r=9 units * 0.75.
	radioSidePx  = 18.0
	radioDotFrac = 0.5

	// NeoRange: 20px slider (line-height-sm), 14px fill (20 - 2*spacing - 2*border), 18px handle
	// scaled 0.9; rounded (pill) by default.
	rangeSliderPx = 20.0
	rangeFillFrac = 14.0 / 20.0
	rangeKnobFrac = 18.0 * 0.9 / 20.0
	rangeTickPx   = 4.0 // NeoRange tick mark: a 0.25rem dot

	// NeoProgressBar 0.5rem (8px) with a 1px border around the 0.375rem (6px) NeoProgress.
	progressBarPx  = 8.0
	progressFillPx = 6.0
)

// rasterWidget allocates a pixel buffer covering rect and fills it by evaluating shade at the
// centre of every buffer pixel, in physical-pixel coordinates.
func rasterWidget(rect term.Rect, bufCW, bufCH, physCW, physCH int, shade func(fx, fy float64) (float64, float64, float64)) *term.PixelBuffer {
	pb := term.NewPixelBuffer(rect.W*bufCW, rect.H*bufCH)
	physW := float64(rect.W * physCW)
	physH := float64(rect.H * physCH)
	for sy := 0; sy < pb.Height; sy++ {
		fy := ((float64(sy) + 0.5) / float64(pb.Height)) * physH
		rowOff := sy * pb.Width * 4
		for sx := 0; sx < pb.Width; sx++ {
			fx := ((float64(sx) + 0.5) / float64(pb.Width)) * physW
			r, g, b := shade(fx, fy)
			off := rowOff + sx*4
			pb.Pix[off+0] = srgbFloatToByte(r)
			pb.Pix[off+1] = srgbFloatToByte(g)
			pb.Pix[off+2] = srgbFloatToByte(b)
			pb.Pix[off+3] = 255
		}
	}
	return pb
}

type rgbF [3]float64

func okRGB(c OKLCHColor) rgbF {
	r, g, b, _ := c.ToSRGB()
	return rgbF{r, g, b}
}

func mixRGB(a, b rgbF, t float64) rgbF {
	return rgbF{lerpF(a[0], b[0], t), lerpF(a[1], b[1], t), lerpF(a[2], b[2], t)}
}

// insetWell returns the colour of a pixel inside a carved (inset) shape: body shaded toward the
// dark peak along the edges facing the light and toward the light peak along the opposite edges.
func insetWell(dDark, dLit, sigma float64, body, dark, lit rgbF, wd, wl float64) rgbF {
	wDark := gaussianShadowWeight(-dDark, sigma) * wd
	wLit := gaussianShadowWeight(-dLit, sigma) * wl
	return mixRGB(mixRGB(body, dark, wDark), lit, wLit)
}

// raisedKnob shades a convex circular knob of colour base (lit toward the light source).
func raisedKnob(nx, ny float64, ml morphLighting, base, dark, lit rgbF) rgbF {
	spec := clamp01(0.5 - 0.5*(nx*ml.lx+ny*ml.ly))
	return mixRGB(mixRGB(base, dark, 0.18*(1-spec)), lit, 0.30*spec)
}

// controlAccent resolves the reference currentcolor for a control: the role colour when one is
// set, otherwise the text colour.
func controlAccent(col ColorRole, pal *Palette) OKLCHColor {
	if col == ColorDefault {
		return pal.FG
	}
	return pal.RoleColor(col)
}

// Built-in depths of the carved controls: the well a zero Elevation prop draws.
const (
	// switchDefaultDepth and rangeDefaultDepth are the reference NeoSwitch and NeoRange default
	// elevation (DefaultShadowShallowElevation, 2).
	switchDefaultDepth = 2
	rangeDefaultDepth  = 2
	// progressDefaultDepth is the depth of the inset Progress track.
	progressDefaultDepth = 2
)

// controlDepth resolves the Elevation prop of a carved control to the depth of its well: the
// built-in depth def for 0, otherwise |elevation| clamped to the shallow range. The reference
// switch and range draw their rail at -|elevation|; a positive elevation is the pressed variant
// of the same carved rail.
func controlDepth(elev, def int) int {
	if elev == 0 {
		return def
	}
	return absInt(CoerceElevation(elev, MinShallowElevation, MaxShallowElevation))
}

// depthTone scales the well tone of a carved control (how far its body is mixed toward the
// shadow colour) with its depth the way a one-row inset Surface's tone scales with elevation
// (surfaceWellTone): linearly, the built-in depth def keeping tone exactly.
func depthTone(tone float64, depth, def int) float64 {
	if depth == def {
		return tone
	}
	return min(0.70, tone*float64(depth)/float64(def))
}

// controlWell resolves the lighting of a carved control drawn at depth over the material base.
// tone and lightElev are its built-in look at depth def: the body is base mixed toward the
// shadow colour by tone, lit as a well at lightElev. Another depth scales the tone (depthTone)
// and moves the lighting level for level, so depth def reproduces the built-in look exactly.
func controlWell(base OKLCHColor, tone float64, lightElev, depth, def int, pal *Palette, src LightSource) morphLighting {
	if depth != def {
		lightElev = CoerceElevation(lightElev-(depth-def), MinElevation, -1)
	}
	return resolveMorphLighting(SurfaceVisual{Elevation: lightElev}, MixSRGB(base, pal.ShadowDark, depthTone(tone, depth, def)), pal, src)
}

// tintedMaterial is the material of a tinted control (reference --neo-background-color-tinted,
// as a tinted Surface uses): the page colour mixed 2% toward the control's currentcolor.
func tintedMaterial(col ColorRole, pal *Palette) OKLCHColor {
	return MixSRGB(pal.BG, controlAccent(col, pal), 0.02)
}

// paintMorphProgress renders a progress bar on the default track, carved progressDefaultDepth
// deep (see paintMorphProgressTrack).
func paintMorphProgress(buf *term.Buffer, rect term.Rect, frac, bufFrac float64, indet bool, tick int, dir ProgressDirection, fillOK, bufOK OKLCHColor, pal *Palette, src LightSource, rm RenderMode) {
	paintMorphProgressTrack(buf, rect, frac, bufFrac, indet, tick, dir, -progressDefaultDepth, true, fillOK, bufOK, pal, src, rm)
}

// paintMorphProgressTrack renders the reference NeoProgressBar: a thin pill (8px of a 24px
// line) holding the fill and buffer bars, with the two-bar indeterminate animation, in Native
// Pixel and Unified Curved Text modes. elev is the track's elevation: below zero a well carved
// that deep (-progressDefaultDepth is the built-in look), above zero a track raised that high
// off the page. Without track only the bars are drawn, on the page.
func paintMorphProgressTrack(buf *term.Buffer, rect term.Rect, frac, bufFrac float64, indet bool, tick int, dir ProgressDirection, elev int, track bool, fillOK, bufOK OKLCHColor, pal *Palette, src LightSource, rm RenderMode) {
	if buf == nil || rect.Empty() {
		return
	}
	if elev == 0 || !track {
		elev = -progressDefaultDepth // without a track there is nothing to raise or carve
	}
	raised := elev > 0
	proto, usePixel := isNativePixelProto(rm, buf.Caps)
	isVert := dir == ProgressTop || dir == ProgressBottom
	phase := 0.0
	if indet {
		phase = float64(((tick%progressIndetPhases)+progressIndetPhases)%progressIndetPhases) / progressIndetPhases
	}
	segs := progressSegments(frac, bufFrac, indet, phase)

	if !usePixel {
		canvasCol := pal.BG.ToStyleColor()
		// Text has no shadows: the track's tone stands in for its relief, darker as it is
		// carved deeper and, raised, lighter by as much (toward the lit shadow colour).
		var trackOK OKLCHColor
		switch {
		case !track:
			trackOK = pal.BG
		case raised:
			trackOK = MixSRGB(pal.BG, pal.ShadowLight, depthTone(0.30, elev, progressDefaultDepth))
		default:
			trackOK = MixSRGB(pal.BG, pal.ShadowDark, depthTone(0.30, -elev, progressDefaultDepth))
		}
		cellColor := func(u0, u1 float64) OKLCHColor {
			col := trackOK
			span := max(1e-6, u1-u0)
			for _, s := range segs {
				ov := min(u1, s.hi) - max(u0, s.lo)
				if ov <= 0 {
					continue
				}
				c := fillOK
				if s.buffer {
					c = bufOK
				}
				col = MixSRGB(col, c, clamp01(ov/span))
			}
			return col
		}
		if isVert {
			for r := 0; r < rect.H; r++ {
				u0 := float64(r) / float64(max(1, rect.H))
				u1 := float64(r+1) / float64(max(1, rect.H))
				if dir == ProgressTop {
					u0, u1 = 1.0-u1, 1.0-u0
				}
				c := cellColor(u0, u1).ToStyleColor()
				for dx := 0; dx < rect.W; dx++ {
					buf.SetCell(rect.X+dx, rect.Y+r, term.Cell{Rune: ' ', Width: 1, FG: c, BG: c})
				}
			}
			return
		}
		leftEighths := [7]rune{'▏', '▎', '▍', '▌', '▋', '▊', '▉'}
		for r := 0; r < rect.H; r++ {
			for i := 0; i < rect.W; i++ {
				u0 := float64(i) / float64(max(1, rect.W))
				u1 := float64(i+1) / float64(max(1, rect.W))
				if dir == ProgressLeft {
					u0, u1 = 1.0-u1, 1.0-u0
				}
				if rect.W >= 2 && (i == 0 || i == rect.W-1) {
					ch := '\ue0b6'
					if i == rect.W-1 {
						ch = '\ue0b4'
					}
					buf.SetCell(rect.X+i, rect.Y+r, term.Cell{Rune: ch, Width: 1, FG: cellColor(u0, u1).ToStyleColor(), BG: canvasCol})
					continue
				}
				// Sub-cell split at the single edge (fill or buffer) crossing this cell, if any.
				edge, hasEdge := 0.0, false
				for _, s := range segs {
					for _, e := range [2]float64{s.lo, s.hi} {
						if e > u0+1e-6 && e < u1-1e-6 && e > 0 && e < 1 {
							edge, hasEdge = e, true
						}
					}
				}
				if !hasEdge {
					c := cellColor(u0, u1).ToStyleColor()
					buf.SetCell(rect.X+i, rect.Y+r, term.Cell{Rune: ' ', Width: 1, FG: c, BG: c})
					continue
				}
				leftC := cellColor(u0, edge)
				rightC := cellColor(edge, u1)
				split := (edge - u0) / max(1e-6, u1-u0)
				if dir == ProgressLeft {
					leftC, rightC = rightC, leftC
					split = 1 - split
				}
				e := int(math.Round(split * 8))
				switch {
				case e <= 0:
					c := rightC.ToStyleColor()
					buf.SetCell(rect.X+i, rect.Y+r, term.Cell{Rune: ' ', Width: 1, FG: c, BG: c})
				case e >= 8:
					c := leftC.ToStyleColor()
					buf.SetCell(rect.X+i, rect.Y+r, term.Cell{Rune: ' ', Width: 1, FG: c, BG: c})
				default:
					buf.SetCell(rect.X+i, rect.Y+r, term.Cell{Rune: leftEighths[e-1], Width: 1, FG: leftC.ToStyleColor(), BG: rightC.ToStyleColor()})
				}
			}
		}
		return
	}

	bufCW, bufCH := term.SubcellDimensions(proto, buf.Caps)
	physCW, physCH := physicalCellPixels(buf.Caps)
	if !indet {
		// Snap the fill and buffer ends to quarter pixels along the bar: finer positions are not
		// visible, and equal-looking frames (tween endpoints, repeated values) then share one
		// raster and one uploaded image instead of each minting a new one.
		axisPx := rect.W * physCW
		if isVert {
			axisPx = rect.H * physCH
		}
		q := float64(max(1, axisPx) * 4)
		frac = math.Round(clamp01(frac)*q) / q
		bufFrac = math.Round(clamp01(bufFrac)*q) / q
		segs = progressSegments(frac, bufFrac, indet, phase)
	}
	progKey := widgetPixelCacheKey{
		tag: 0x5053, w: rect.W, h: rect.H,
		i0: int(dir) | (elev+MaxElevation)<<4, i1: int(math.Round(phase * progressIndetPhases)),
		f0: frac, f1: bufFrac, b0: indet, b1: track,
		c0: fillOK, c1: bufOK,
		pal: paletteKeyOf(pal),
		src: src, proto: proto, bufCW: bufCW, bufCH: bufCH, physCW: physCW, physCH: physCH,
	}
	if cs, ok := getCachedWidgetStrip(progKey); ok && cs.pb != nil {
		buf.DrawImagePrehashed(widgetStripID(0x5052, rect), rect, cs.pb, cs.hash, proto)
		return
	}
	physW := float64(rect.W * physCW)
	physH := float64(rect.H * physCH)

	var ml morphLighting
	if raised {
		// Page material lifted off the page, as a raised Surface is.
		ml = resolveMorphLighting(SurfaceVisual{Elevation: elev}, pal.BG, pal, src)
	} else {
		ml = controlWell(pal.BG, 0.28, -3, -elev, progressDefaultDepth, pal, src)
	}
	canvas := okRGB(pal.BG)
	body := okRGB(ml.bodyOK)
	lit := okRGB(ml.lightPeak)
	dark := okRGB(ml.darkPeak)
	fill := okRGB(fillOK)
	fillLit := okRGB(fillOK.DeltaL(0.10))
	bufC := okRGB(bufOK)

	// Bar thickness: 8px of the 24px line around a 6px fill (the cross axis of a vertical bar
	// uses the cell width instead).
	cross := physH
	if isVert {
		cross = physW
	}
	thick := max(4.0, cross*progressBarPx/refLinePx)
	inner := max(2.0, thick*progressFillPx/progressBarPx)
	cx, cy := physW*0.5, physH*0.5
	// A raised track casts its halo and shadow (grown with the elevation, as the loading
	// matrix's raised tiles cast theirs) inside the strip: its ends step back to make room.
	var raiseOff, raiseSigma float64
	if raised {
		raiseOff = max(0.6, thick*0.5*0.12*float64(elev))
		raiseSigma = max(0.8, thick*0.5*0.16*float64(elev))
	}
	var hx, hy float64
	switch {
	case raised && isVert:
		hx, hy = thick*0.5, max(thick*0.5, physH*0.5-0.5-raiseOff-2*raiseSigma)
	case raised:
		hx, hy = max(thick*0.5, physW*0.5-0.5-raiseOff-2*raiseSigma), thick*0.5
	case isVert:
		hx, hy = thick*0.5, max(thick*0.5, physH*0.5-0.5)
	default:
		hx, hy = max(thick*0.5, physW*0.5-0.5), thick*0.5
	}
	rad := thick * 0.5
	sigma := max(0.8, thick*0.30)
	offX := ml.lx * max(0.6, thick*0.16)
	offY := ml.ly * max(0.6, thick*0.16)
	ir := inner * 0.5
	// along-axis extent of the inner (fill) track
	axisLo, axisLen := (cx-hx)+(thick-inner)*0.5, 2*hx-(thick-inner)
	if isVert {
		axisLo, axisLen = (cy-hy)+(thick-inner)*0.5, 2*hy-(thick-inner)
	}
	segBox := func(fx, fy, lo, hi float64) float64 {
		if dir == ProgressLeft || dir == ProgressTop {
			lo, hi = 1-hi, 1-lo
		}
		a := axisLo + lo*axisLen
		b := axisLo + hi*axisLen
		if b-a < 0.01 {
			return 1e9
		}
		half := (b - a) * 0.5
		r := min(ir, half)
		if isVert {
			return sdRoundedBox(fx, fy, cx, a+half, ir, half, r)
		}
		return sdRoundedBox(fx, fy, a+half, cy, half, ir, r)
	}

	// drawBars paints the buffer and value bars over in.
	drawBars := func(in rgbF, fx, fy float64) rgbF {
		for _, s := range segs {
			sc := clamp01(0.5 - segBox(fx, fy, s.lo, s.hi))
			if sc <= 0 {
				continue
			}
			c := bufC
			if !s.buffer {
				v := clamp01((fy - (cy - ir)) / max(1, 2*ir))
				if isVert {
					v = clamp01((fx - (cx - ir)) / max(1, 2*ir))
				}
				c = mixRGB(fillLit, fill, 0.35+0.65*v)
			}
			in = mixRGB(in, c, sc)
		}
		return in
	}

	pb := rasterWidget(rect, bufCW, bufCH, physCW, physCH, func(fx, fy float64) (float64, float64, float64) {
		if !track {
			out := drawBars(canvas, fx, fy)
			return out[0], out[1], out[2]
		}
		d := sdRoundedBox(fx, fy, cx, cy, hx, hy, rad)
		cov := clamp01(0.5 - d)
		if raised {
			out := canvas
			if cov < 1 {
				// Lit halo toward the light, shadow away from it.
				wL := gaussianShadowWeight(sdRoundedBox(fx-ml.lx*raiseOff, fy-ml.ly*raiseOff, cx, cy, hx, hy, rad), raiseSigma) * 0.55
				wD := gaussianShadowWeight(sdRoundedBox(fx+ml.lx*raiseOff, fy+ml.ly*raiseOff, cx, cy, hx, hy, rad), raiseSigma) * 0.60
				out = mixRGB(mixRGB(out, lit, wL), dark, wD)
			}
			if cov > 0 {
				out = mixRGB(out, drawBars(body, fx, fy), cov)
			}
			return out[0], out[1], out[2]
		}
		if cov <= 0 {
			return canvas[0], canvas[1], canvas[2]
		}
		in := insetWell(sdRoundedBox(fx+offX, fy+offY, cx, cy, hx, hy, rad), sdRoundedBox(fx-offX, fy-offY, cx, cy, hx, hy, rad), sigma, body, dark, lit, 0.72, 0.68)
		out := mixRGB(canvas, drawBars(in, fx, fy), cov)
		return out[0], out[1], out[2]
	})
	progCS := newCachedPixelStrip(pb)
	putCachedWidgetStrip(progKey, progCS)
	buf.DrawImagePrehashed(widgetStripID(0x5052, rect), rect, progCS.pb, progCS.hash, proto)
}

// progressIndetPhases quantizes the reference 3s indeterminate cycle (20 fps).
const progressIndetPhases = 60

type progressSeg struct {
	lo, hi float64
	buffer bool
}

// progressSegments returns the bars drawn inside the track, in track fractions [0,1]. The
// determinate state is the buffer bar (when ahead of the value) under the value bar; the
// indeterminate state follows the reference keyframes (styles/animation.scss
// indeterminate-slow/-fast, 3s linear): translateX(a) scaleX(b) with origin at the left edge,
// so a bar covers [a, a+b].
func progressSegments(frac, bufFrac float64, indet bool, t float64) []progressSeg {
	clip := func(lo, hi float64, buffer bool, out []progressSeg) []progressSeg {
		lo, hi = clamp01(lo), clamp01(hi)
		if hi-lo > 1e-4 {
			out = append(out, progressSeg{lo: lo, hi: hi, buffer: buffer})
		}
		return out
	}
	var out []progressSeg
	if indet {
		var a, b float64
		switch {
		case t < 0.1:
			a, b = 0, 0.4*t/0.1
		case t < 0.6:
			u := (t - 0.1) / 0.5
			a, b = 1.1*u, 0.4+0.2*u
		default:
			a, b = 1.1, 0.6
		}
		out = clip(a, a+b, false, out)
		switch {
		case t < 0.4:
			a, b = 0, 0
		case t < 0.6:
			a, b = 0, 0.6*(t-0.4)/0.2
		case t < 0.9:
			u := (t - 0.6) / 0.3
			a, b = 1.1*u, 0.6-0.5*u
		default:
			a, b = 1.1, 0.1
		}
		return clip(a, a+b, false, out)
	}
	if bufFrac > frac {
		out = clip(0, bufFrac, true, out)
	}
	return clip(0, frac, false, out)
}

// paintMorphSwitch renders the reference NeoSwitchButton: an inset pill rail (18px of the 24px
// line, 37.2:18 aspect) holding a background-coloured convex toggle (14px) that sits at the
// rail's left or right cap, in Native Pixel and Unified Curved Text modes. depth is the carved
// depth of the rail (switchDefaultDepth for the built-in look); tinted lays the rail on the
// tinted material (reference .neo-tinted).
func paintMorphSwitch(buf *term.Buffer, rect term.Rect, checked, focused, disabled bool, col ColorRole, depth int, tinted bool, pal *Palette, src LightSource, rm RenderMode) {
	if buf == nil || rect.Empty() {
		return
	}
	// Checked rail: the nebu app sets --neo-switch-checked-background to the primary colour;
	// an explicit role colour is honoured.
	accentOK := pal.Primary
	if col != ColorDefault {
		accentOK = pal.RoleColor(col)
	}
	material := pal.BG
	if tinted {
		material = tintedMaterial(col, pal)
	}
	lighting := func() (ml morphLighting, railOK, knobOK OKLCHColor) {
		ml = controlWell(material, 0.25, -2, depth, switchDefaultDepth, pal, src)
		railOK = ml.bodyOK
		if checked {
			railOK = accentOK
		}
		knobOK = pal.BG
		if disabled {
			// Reference .neo-disabled: flat, transparent rail over the button's material (10%
			// currentcolor when checked, which also covers the tint), toggle filled with the
			// disabled text colour, 1px border.
			railOK = material
			if checked {
				railOK = MixSRGB(pal.BG, pal.FG, 0.10)
			}
			knobOK = pal.FGDisabled.BlendOver(pal.BG)
		}
		return ml, railOK, knobOK
	}

	proto, usePixel := isNativePixelProto(rm, buf.Caps)
	if !usePixel {
		ml, railOK, knobOK := lighting()
		canvasCol := pal.BG.ToStyleColor()
		trCol := railOK.ToStyleColor()
		if focused {
			trCol = MixSRGB(railOK, pal.Primary, 0.25).ToStyleColor()
		}
		// The text-mode knob needs contrast against the carved rail: use the lit peak.
		thOK := knobOK
		if !disabled && !checked {
			thOK = ml.lightPeak
		}
		thCol := thOK.ToStyleColor()
		if rect.W >= 3 {
			buf.SetCell(rect.X, rect.Y, term.Cell{Rune: '\ue0b6', Width: 1, FG: trCol, BG: canvasCol})
			for i := 1; i < rect.W-1; i++ {
				buf.SetCell(rect.X+i, rect.Y, term.Cell{Rune: ' ', Width: 1, FG: thCol, BG: trCol})
			}
			buf.SetCell(rect.X+rect.W-1, rect.Y, term.Cell{Rune: '\ue0b4', Width: 1, FG: trCol, BG: canvasCol})
			knobX := rect.X + 1
			if checked {
				knobX = rect.X + rect.W - 2
			}
			buf.SetCell(knobX, rect.Y, term.Cell{Rune: '●', Width: 1, FG: thCol, BG: trCol, Attrs: style.AttrBold})
		} else {
			ch := '○'
			if checked {
				ch = '●'
			}
			buf.SetCell(rect.X, rect.Y, term.Cell{Rune: ch, Width: 1, FG: trCol, BG: canvasCol})
		}
		return
	}

	bufCW, bufCH := term.SubcellDimensions(proto, buf.Caps)
	physCW, physCH := physicalCellPixels(buf.Caps)
	swKey := widgetPixelCacheKey{
		tag: 0x5358, w: rect.W, h: rect.H,
		i0: int(col), i1: depth, b0: checked, b1: tinted, b2: focused, b3: disabled,
		pal: paletteKeyOf(pal),
		src: src, proto: proto, bufCW: bufCW, bufCH: bufCH, physCW: physCW, physCH: physCH,
	}
	if cs, ok := getCachedWidgetStrip(swKey); ok && cs.pb != nil {
		buf.DrawImagePrehashed(widgetStripID(0x5357, rect), rect, cs.pb, cs.hash, proto)
		return
	}
	ml, railOK, knobOK := lighting()
	physW := float64(rect.W * physCW)
	physH := float64(rect.H * physCH)

	canvas := okRGB(pal.BG)
	rail := okRGB(railOK)
	lit := okRGB(ml.lightPeak)
	dark := okRGB(ml.darkPeak)
	knob := okRGB(knobOK)
	prim := okRGB(pal.Primary)
	border := okRGB(pal.Border.BlendOver(pal.BG))

	line := min(physH, float64(physCH))
	cx, cy := physW*0.5, physH*0.5
	hy := max(3.0, line*0.5*switchRailPx*controlScale)
	hx := min(physW*0.5-0.5, hy*switchRailAspc)
	rad := hy
	sigma := max(1.0, hy*0.36)
	offX := ml.lx * max(0.8, hy*0.24)
	offY := ml.ly * max(0.8, hy*0.24)
	knobR := max(2.0, hy*switchKnobPx/switchRailPx)
	knobCX := (cx - hx) + hy
	if checked {
		knobCX = (cx + hx) - hy
	}

	pb := rasterWidget(rect, bufCW, bufCH, physCW, physCH, func(fx, fy float64) (float64, float64, float64) {
		d := sdRoundedBox(fx, fy, cx, cy, hx, hy, rad)
		cov := clamp01(0.5 - d)
		if cov <= 0 {
			return canvas[0], canvas[1], canvas[2]
		}
		var in rgbF
		if disabled {
			in = rail
			if d > -1.0 {
				in = mixRGB(in, border, clamp01(d+1.0))
			}
		} else {
			in = insetWell(sdRoundedBox(fx+offX, fy+offY, cx, cy, hx, hy, rad), sdRoundedBox(fx-offX, fy-offY, cx, cy, hx, hy, rad), sigma, rail, dark, lit, 0.70, 0.64)
			if focused && d > -1.6 {
				in = mixRGB(in, prim, clamp01(1.0-(-d)/1.6)*0.85)
			}
			// convex-2 toggle shadow cast away from the light
			dShd := math.Hypot(fx-(knobCX-ml.lx*1.2), fy-(cy-ml.ly*1.2)) - knobR
			in = mixRGB(in, dark, gaussianShadowWeight(dShd, max(1.0, knobR*0.40))*0.55)
		}
		dk := math.Hypot(fx-knobCX, fy-cy) - knobR
		if kc := clamp01(0.5 - dk); kc > 0 {
			kcol := knob
			if !disabled {
				kcol = raisedKnob((fx-knobCX)/max(1, knobR), (fy-cy)/max(1, knobR), ml, knob, dark, lit)
			}
			in = mixRGB(in, kcol, kc)
		}
		out := mixRGB(canvas, in, cov)
		return out[0], out[1], out[2]
	})
	swCS := newCachedPixelStrip(pb)
	putCachedWidgetStrip(swKey, swCS)
	buf.DrawImagePrehashed(widgetStripID(0x5357, rect), rect, swCS.pb, swCS.hash, proto)
}

// paintMorphRadio renders the reference NeoRadioButton: a carved 18px socket (of the 24px line)
// with a currentcolor dot of half its radius when checked, in Native Pixel and Text modes.
func paintMorphRadio(buf *term.Buffer, rect term.Rect, checked, focused, disabled bool, col ColorRole, pal *Palette, src LightSource, rm RenderMode) {
	if buf == nil || rect.Empty() {
		return
	}
	accentOK := controlAccent(col, pal)
	if disabled {
		accentOK = pal.FGDisabled.BlendOver(pal.BG)
	}
	proto, usePixel := isNativePixelProto(rm, buf.Caps)
	if !usePixel {
		canvasCol := pal.BG.ToStyleColor()
		buf.FillRect(rect, canvasCol, ' ')
		ch := '○'
		fg := MixSRGB(pal.BG, pal.FGSecondary, 0.62).ToStyleColor()
		attrs := style.AttrNone
		if checked {
			ch = '●'
			fg = accentOK.ToStyleColor()
			attrs = style.AttrBold
		} else if focused {
			fg = pal.Primary.ToStyleColor()
		}
		posX := rect.X + rect.W/2
		if rect.W == 2 {
			posX = rect.X + 1
		}
		buf.SetCell(posX, rect.Y, term.Cell{Rune: ch, Width: 1, FG: fg, BG: canvasCol, Attrs: attrs})
		return
	}

	bufCW, bufCH := term.SubcellDimensions(proto, buf.Caps)
	physCW, physCH := physicalCellPixels(buf.Caps)
	radKey := widgetPixelCacheKey{
		tag: 0x5242, w: rect.W, h: rect.H,
		i0: int(col), b0: checked, b1: focused, b2: disabled,
		pal: paletteKeyOf(pal),
		src: src, proto: proto, bufCW: bufCW, bufCH: bufCH, physCW: physCW, physCH: physCH,
	}
	if cs, ok := getCachedWidgetStrip(radKey); ok && cs.pb != nil {
		buf.DrawImagePrehashed(widgetStripID(0x5241, rect), rect, cs.pb, cs.hash, proto)
		return
	}
	ml := resolveMorphLighting(SurfaceVisual{Elevation: -2}, MixSRGB(pal.BG, pal.ShadowDark, 0.25), pal, src)
	physW := float64(rect.W * physCW)
	physH := float64(rect.H * physCH)

	canvas := okRGB(pal.BG)
	well := okRGB(ml.bodyOK)
	lit := okRGB(ml.lightPeak)
	dark := okRGB(ml.darkPeak)
	acc := okRGB(accentOK)
	accLit := okRGB(accentOK.DeltaL(0.12))
	prim := okRGB(pal.Primary)
	border := okRGB(pal.Border.BlendOver(pal.BG))

	line := min(physH, float64(physCH))
	cx, cy := physW*0.5, physH*0.5
	outerR := max(3.0, line*0.5*radioSidePx*controlScale)
	orbR := outerR * radioDotFrac
	sigma := max(1.0, outerR*0.35)
	offX := ml.lx * outerR * 0.25
	offY := ml.ly * outerR * 0.25

	pb := rasterWidget(rect, bufCW, bufCH, physCW, physCH, func(fx, fy float64) (float64, float64, float64) {
		dOuter := math.Hypot(fx-cx, fy-cy) - outerR
		cov := clamp01(0.5 - dOuter)
		if cov <= 0 {
			return canvas[0], canvas[1], canvas[2]
		}
		var in rgbF
		if disabled {
			in = canvas
			if dOuter > -1.0 {
				in = mixRGB(in, border, clamp01(dOuter+1.0))
			}
		} else {
			in = insetWell(math.Hypot(fx-(cx-offX), fy-(cy-offY))-outerR, math.Hypot(fx-(cx+offX), fy-(cy+offY))-outerR, sigma, well, dark, lit, 0.78, 0.74)
			if focused && dOuter > -1.6 {
				in = mixRGB(in, prim, clamp01(1.0-(-dOuter)/1.6)*0.85)
			}
		}
		if checked {
			if oc := clamp01(0.5 - (math.Hypot(fx-cx, fy-cy) - orbR)); oc > 0 {
				nx := (fx - cx) / max(1, orbR)
				ny := (fy - cy) / max(1, orbR)
				spec := clamp01(0.5 - 0.5*(nx*ml.lx+ny*ml.ly))
				in = mixRGB(in, mixRGB(acc, accLit, spec*0.5), oc)
			}
		}
		out := mixRGB(canvas, in, cov)
		return out[0], out[1], out[2]
	})
	radCS := newCachedPixelStrip(pb)
	putCachedWidgetStrip(radKey, radCS)
	buf.DrawImagePrehashed(widgetStripID(0x5241, rect), rect, radCS.pb, radCS.hash, proto)
}

// loadingMatrixPhases quantizes the reference 1.2s blocks-wave cycle into 50ms frames.
const loadingMatrixPhases = 24

// loadingMatrixScale returns the reference NeoIconLoadingMatrix size factor of tile (r, c) at
// the given phase: every tile rests at full size, and starting 0.1s per diagonal step after
// the cycle start it shrinks linearly to 1.33/7.33 of its size and back over 0.6s; the cycle
// restarts 0.2s after the last tile finishes (1.2s).
func loadingMatrixScale(phase, r, c int) float64 {
	t := phase - 2*(r+c) // 2 phases = 100ms per diagonal step
	if t < 0 || t >= 12 {
		return 1
	}
	minS := 1.33 / 7.33
	tri := 1 - math.Abs(float64(t)-6)/6
	return 1 - (1-minS)*tri
}

// paintMorphLoadingMatrix renders the reference blocks-wave loader: a 3x3 block of
// currentcolor squares that nearly touch at rest and collapse toward their centres in a
// diagonal wave, as softly raised tiles in Pixel mode and block glyphs in Text mode.
func paintMorphLoadingMatrix(buf *term.Buffer, rect term.Rect, dim, tick int, baseCol OKLCHColor, pal *Palette, src LightSource, rm RenderMode) {
	if buf == nil || rect.Empty() || dim <= 0 {
		return
	}
	phase := ((tick % loadingMatrixPhases) + loadingMatrixPhases) % loadingMatrixPhases
	// Diagonal index scaled so larger grids keep the same 1.2s period.
	diag := func(r, c int) (int, int) {
		if dim <= 3 {
			return r, c
		}
		return r * 2 / (dim - 1), c * 2 / (dim - 1)
	}

	proto, usePixel := isNativePixelProto(rm, buf.Caps)
	if !usePixel {
		canvasCol := pal.BG.ToStyleColor()
		buf.FillRect(rect, canvasCol, ' ')
		fg := baseCol.ToStyleColor()
		for tr := 0; tr < dim && tr < rect.H; tr++ {
			for tc := 0; tc < dim; tc++ {
				cx := rect.X + tc*2
				if cx >= rect.X+rect.W {
					continue
				}
				dr, dc := diag(tr, tc)
				s := loadingMatrixScale(phase, dr, dc)
				ch := '■'
				switch {
				case s < 0.45:
					ch = '·'
				case s < 0.75:
					ch = '▪'
				}
				buf.SetCell(cx, rect.Y+tr, term.Cell{Rune: ch, Width: 1, FG: fg, BG: canvasCol})
			}
		}
		return
	}

	bufCW, bufCH := term.SubcellDimensions(proto, buf.Caps)
	physCW, physCH := physicalCellPixels(buf.Caps)
	lmKey := widgetPixelCacheKey{
		tag: 0x4C4E, w: rect.W, h: rect.H,
		i0: dim, i1: phase, c0: baseCol,
		pal: paletteKeyOf(pal),
		src: src, proto: proto, bufCW: bufCW, bufCH: bufCH, physCW: physCW, physCH: physCH,
	}
	if cs, ok := getCachedWidgetStrip(lmKey); ok && cs.pb != nil {
		buf.DrawImagePrehashed(widgetStripID(0x4C4D, rect), rect, cs.pb, cs.hash, proto)
		return
	}
	ml := resolveMorphLighting(SurfaceVisual{Elevation: 1}, pal.BG, pal, src)
	physW := float64(rect.W * physCW)
	physH := float64(rect.H * physCH)

	canvas := okRGB(pal.BG)
	lit := okRGB(ml.lightPeak)
	dark := okRGB(ml.darkPeak)
	base := okRGB(baseCol)
	tileW := physW / float64(dim)
	tileH := physH / float64(dim)
	// The reference squares touch; a 1-2px seam keeps the raised tiles readable as a grid.
	halfMax := min(tileW, tileH)*0.5 - max(0.75, min(tileW, tileH)*0.05)
	scales := make([]float64, dim*dim)
	for r := 0; r < dim; r++ {
		for c := 0; c < dim; c++ {
			dr, dc := diag(r, c)
			scales[r*dim+c] = loadingMatrixScale(phase, dr, dc)
		}
	}

	pb := rasterWidget(rect, bufCW, bufCH, physCW, physCH, func(fx, fy float64) (float64, float64, float64) {
		col := canvas
		for tr := 0; tr < dim; tr++ {
			tcy := (float64(tr) + 0.5) * tileH
			if math.Abs(fy-tcy) > tileH*0.75 {
				continue
			}
			for tc := 0; tc < dim; tc++ {
				tcx := (float64(tc) + 0.5) * tileW
				if math.Abs(fx-tcx) > tileW*0.75 {
					continue
				}
				s := halfMax * scales[tr*dim+tc]
				rad := max(0.5, s*0.18)
				d := sdRoundedBox(fx, fy, tcx, tcy, s, s, rad)
				cov := clamp01(0.5 - d)
				if cov < 1.0 {
					off := max(0.6, s*0.12)
					sig := max(0.8, s*0.16)
					wL := gaussianShadowWeight(sdRoundedBox(fx-ml.lx*off, fy-ml.ly*off, tcx, tcy, s, s, rad), sig) * 0.55
					wD := gaussianShadowWeight(sdRoundedBox(fx+ml.lx*off, fy+ml.ly*off, tcx, tcy, s, s, rad), sig) * 0.60
					col = mixRGB(mixRGB(col, lit, wL), dark, wD)
				}
				if cov > 0 {
					nx := (fx - tcx) / max(1, s)
					ny := (fy - tcy) / max(1, s)
					spec := clamp01(0.5 - 0.5*(nx*ml.lx+ny*ml.ly))
					col = mixRGB(col, mixRGB(base, lit, 0.10*spec), cov)
				}
			}
		}
		return col[0], col[1], col[2]
	})
	lmCS := newCachedPixelStrip(pb)
	putCachedWidgetStrip(lmKey, lmCS)
	buf.DrawImagePrehashed(widgetStripID(0x4C4D, rect), rect, lmCS.pb, lmCS.hash, proto)
}

// paintMorphRange renders the reference NeoRange slider: a carved pill groove (20px of the 24px
// line) with a 30%-currentcolor fill bar (14px) up to a background-coloured convex handle
// (16.2px) that travels between the groove's cap centres, in Native Pixel and Text modes.
// depth is the carved depth of the groove (rangeDefaultDepth for the built-in look). steps > 1
// marks steps+1 evenly spaced ticks along the handle's travel (reference ticks: 4px dots of
// 15% currentcolor, full currentcolor up to the value), under the handle.
func paintMorphRange(buf *term.Buffer, rect term.Rect, ratio float64, focused bool, accentOK OKLCHColor, depth, steps int, pal *Palette, src LightSource, rm RenderMode) {
	if buf == nil || rect.Empty() {
		return
	}
	ratio = clamp01(ratio)
	if steps < 2 {
		steps = 0 // the reference draws ticks only for more than one step
	}
	fillOK := MixSRGB(pal.BG, accentOK, 0.30)
	proto, usePixel := isNativePixelProto(rm, buf.Caps)
	if !usePixel {
		canvasCol := pal.BG.ToStyleColor()
		trackCol := MixSRGB(pal.BG, pal.ShadowDark, depthTone(0.42, depth, rangeDefaultDepth)).ToStyleColor()
		fillCol := MixSRGB(pal.BG, accentOK, 0.55).ToStyleColor()
		thumbX := rect.X + int(math.Round(ratio*float64(max(0, rect.W-1))))
		// A tick mark takes the cell nearest its position, drawn only when every mark has a
		// cell to itself with a plain one between: denser marks would cover the whole track.
		var ticks []int8 // per cell: 0 none, 1 mark beyond the value, 2 mark up to the value
		if steps > 0 && rect.W-1 >= 2*steps {
			ticks = make([]int8, rect.W)
			for i := 0; i <= steps; i++ {
				mark := int8(1)
				if float64(i)/float64(steps) <= ratio+1e-9 {
					mark = 2
				}
				ticks[int(math.Round(float64(i)*float64(rect.W-1)/float64(steps)))] = mark
			}
		}
		for i := 0; i < rect.W; i++ {
			x := rect.X + i
			if x == thumbX {
				tFG := accentOK.ToStyleColor()
				if focused {
					tFG = pal.Primary.ToStyleColor()
				}
				buf.SetCell(x, rect.Y, term.Cell{Rune: '●', Width: 1, FG: tFG, BG: canvasCol, Attrs: style.AttrBold})
				continue
			}
			ch := '━'
			if i == 0 && rect.W > 2 {
				ch = '╺'
			} else if i == rect.W-1 && rect.W > 2 {
				ch = '╸'
			}
			fg := trackCol
			if x < thumbX {
				fg = fillCol
			}
			if ticks != nil && ticks[i] != 0 {
				switch i {
				case 0:
					ch = '┝'
				case rect.W - 1:
					ch = '┥'
				default:
					ch = '┿'
				}
				if ticks[i] == 2 {
					fg = accentOK.ToStyleColor()
				}
			}
			buf.SetCell(x, rect.Y, term.Cell{Rune: ch, Width: 1, FG: fg, BG: canvasCol})
		}
		return
	}

	bufCW, bufCH := term.SubcellDimensions(proto, buf.Caps)
	physCW, physCH := physicalCellPixels(buf.Caps)
	// Snap the knob to quarter pixels along the strip, as the progress bar does its ends:
	// finer positions are not visible, and a dragged slider then reuses one raster (and one
	// uploaded image) per visible position instead of minting one per float value.
	q := float64(max(1, rect.W*physCW) * 4)
	ratio = math.Round(ratio*q) / q
	rngKey := widgetPixelCacheKey{
		tag: 0x524F, w: rect.W, h: rect.H,
		i0: depth, i1: steps,
		f0: ratio, b0: focused, c0: accentOK,
		pal: paletteKeyOf(pal),
		src: src, proto: proto, bufCW: bufCW, bufCH: bufCH, physCW: physCW, physCH: physCH,
	}
	if cs, ok := getCachedWidgetStrip(rngKey); ok && cs.pb != nil {
		buf.DrawImagePrehashed(widgetStripID(0x524E, rect), rect, cs.pb, cs.hash, proto)
		return
	}
	physW := float64(rect.W * physCW)
	physH := float64(rect.H * physCH)

	ml := controlWell(pal.BG, 0.25, -2, depth, rangeDefaultDepth, pal, src)
	canvas := okRGB(pal.BG)
	body := okRGB(ml.bodyOK)
	lit := okRGB(ml.lightPeak)
	dark := okRGB(ml.darkPeak)
	fill := okRGB(fillOK)
	acc := okRGB(accentOK)
	knob := okRGB(pal.BG)
	prim := okRGB(pal.Primary)

	line := min(physH, float64(physCH))
	cy := physH * 0.5
	hy := max(3.0, line*0.5*rangeSliderPx*controlScale)
	cx := physW * 0.5
	hx := max(hy, physW*0.5-0.5)
	sigma := max(1.0, hy*0.32)
	offX := ml.lx * max(0.8, hy*0.22)
	offY := ml.ly * max(0.8, hy*0.22)
	knobR := max(2.0, hy*rangeKnobFrac)
	fillHY := hy * rangeFillFrac
	knobCX := (cx - hx + hy) + ratio*(2*(hx-hy))
	fillL := cx - hx + (hy - fillHY)
	fillR := max(fillL+2*fillHY, knobCX)
	fillHX := (fillR - fillL) * 0.5
	// Tick marks sit where the handle's centre stands at each step. A mark counts as reached
	// within half a quantum of the snapped ratio, so it depends only on the cache key.
	tickX0, tickPitch := cx-hx+hy, 0.0
	if steps > 0 {
		tickPitch = 2 * (hx - hy) / float64(steps)
	}
	tickR := max(1.0, hy*rangeTickPx/rangeSliderPx)
	reached := ratio + 0.5/q

	pb := rasterWidget(rect, bufCW, bufCH, physCW, physCH, func(fx, fy float64) (float64, float64, float64) {
		col := canvas
		d := sdRoundedBox(fx, fy, cx, cy, hx, hy, hy)
		if cov := clamp01(0.5 - d); cov > 0 {
			in := insetWell(sdRoundedBox(fx+offX, fy+offY, cx, cy, hx, hy, hy), sdRoundedBox(fx-offX, fy-offY, cx, cy, hx, hy, hy), sigma, body, dark, lit, 0.78, 0.72)
			if fc := clamp01(0.5 - sdRoundedBox(fx, fy, fillL+fillHX, cy, fillHX, fillHY, fillHY)); fc > 0 {
				in = mixRGB(in, fill, fc)
			}
			if tickPitch > 0 {
				// Only the marks nearest this pixel can cover it.
				j := int(math.Round((fx - tickX0) / tickPitch))
				for i := max(0, j-1); i <= min(steps, j+1); i++ {
					tc := clamp01(0.5 - (math.Hypot(fx-(tickX0+float64(i)*tickPitch), fy-cy) - tickR))
					if tc <= 0 {
						continue
					}
					if float64(i)/float64(steps) <= reached {
						in = mixRGB(in, acc, tc)
					} else {
						in = mixRGB(in, acc, tc*0.15)
					}
				}
			}
			col = mixRGB(col, in, cov)
		}
		// convex-2 handle: drop shadow away from the light, lit rim toward it
		dShd := math.Hypot(fx-(knobCX-ml.lx*1.2), fy-(cy-ml.ly*1.2)) - knobR
		col = mixRGB(col, dark, gaussianShadowWeight(dShd, max(1.0, knobR*0.40))*0.55)
		dk := math.Hypot(fx-knobCX, fy-cy) - knobR
		if kc := clamp01(0.5 - dk); kc > 0 {
			k := raisedKnob((fx-knobCX)/max(1, knobR), (fy-cy)/max(1, knobR), ml, knob, dark, lit)
			if focused && dk > -1.4 {
				k = mixRGB(k, prim, clamp01(1.0-(-dk)/1.4)*0.85)
			}
			col = mixRGB(col, k, kc)
		}
		return col[0], col[1], col[2]
	})
	rngCS := newCachedPixelStrip(pb)
	putCachedWidgetStrip(rngKey, rngCS)
	buf.DrawImagePrehashed(widgetStripID(0x524E, rect), rect, rngCS.pb, rngCS.hash, proto)
}

// paintMorphCheckbox renders the reference NeoCheckboxButton: a carved square (22px of the
// 24px line, 4px corners) holding the currentcolor tick or indeterminate bar of
// NeoIconCheckbox, in Native Pixel and Unified Curved Text modes.
func paintMorphCheckbox(buf *term.Buffer, rect term.Rect, checked, indeterminate, focused, disabled bool, col ColorRole, pal *Palette, src LightSource, rm RenderMode) {
	if buf == nil || rect.Empty() {
		return
	}
	accentOK := controlAccent(col, pal)
	if disabled {
		accentOK = pal.FGDisabled.BlendOver(pal.BG)
	}
	lighting := func() (ml morphLighting, tileOK OKLCHColor) {
		ml = resolveMorphLighting(SurfaceVisual{Elevation: -2}, MixSRGB(pal.BG, pal.ShadowDark, 0.25), pal, src)
		tileOK = ml.bodyOK
		if disabled {
			tileOK = pal.BG
		}
		return ml, tileOK
	}

	proto, usePixel := isNativePixelProto(rm, buf.Caps)
	if !usePixel {
		_, tileOK := lighting()
		canvasCol := pal.BG.ToStyleColor()
		tileCol := tileOK.ToStyleColor()
		if focused {
			tileCol = MixSRGB(tileOK, pal.Primary, 0.25).ToStyleColor()
		}
		glyph := ' '
		if indeterminate {
			glyph = '−'
		} else if checked {
			glyph = '✓'
		}
		glyphFG := accentOK.ToStyleColor()
		if rect.W >= 3 {
			buf.SetCell(rect.X, rect.Y, term.Cell{Rune: '\ue0b6', Width: 1, FG: tileCol, BG: canvasCol})
			buf.SetCell(rect.X+1, rect.Y, term.Cell{Rune: glyph, Width: 1, FG: glyphFG, BG: tileCol, Attrs: style.AttrBold})
			buf.SetCell(rect.X+2, rect.Y, term.Cell{Rune: '\ue0b4', Width: 1, FG: tileCol, BG: canvasCol})
		} else {
			buf.SetCell(rect.X, rect.Y, term.Cell{Rune: glyph, Width: 1, FG: glyphFG, BG: tileCol, Attrs: style.AttrBold})
		}
		return
	}

	bufCW, bufCH := term.SubcellDimensions(proto, buf.Caps)
	physCW, physCH := physicalCellPixels(buf.Caps)
	cbKey := widgetPixelCacheKey{
		tag: 0x4343, w: rect.W, h: rect.H,
		i0: int(col), b0: checked, b1: indeterminate, b2: focused, b3: disabled,
		pal: paletteKeyOf(pal),
		src: src, proto: proto, bufCW: bufCW, bufCH: bufCH, physCW: physCW, physCH: physCH,
	}
	if cs, ok := getCachedWidgetStrip(cbKey); ok && cs.pb != nil {
		buf.DrawImagePrehashed(widgetStripID(0x4342, rect), rect, cs.pb, cs.hash, proto)
		return
	}
	ml, tileOK := lighting()
	physW := float64(rect.W * physCW)
	physH := float64(rect.H * physCH)

	canvas := okRGB(pal.BG)
	tile := okRGB(tileOK)
	lit := okRGB(ml.lightPeak)
	dark := okRGB(ml.darkPeak)
	acc := okRGB(accentOK)
	prim := okRGB(pal.Primary)
	border := okRGB(pal.Border.BlendOver(pal.BG))

	line := min(physH, float64(physCH))
	cx, cy := physW*0.5, physH*0.5
	h := max(3.0, line*0.5*checkboxSidePx*controlScale)
	rad := h * checkboxRadiusPx / (checkboxSidePx / 2)
	sigma := max(1.0, h*0.28)
	offX := ml.lx * h * 0.22
	offY := ml.ly * h * 0.22
	u := h * checkboxUnit // one NeoIconCheckbox viewBox unit
	sdSeg := func(px, py, ax, ay, bx, by float64) float64 {
		pax, pay := px-ax, py-ay
		bax, bay := bx-ax, by-ay
		t := clamp01((pax*bax + pay*bay) / max(1e-6, bax*bax+bay*bay))
		return math.Hypot(pax-bax*t, pay-bay*t)
	}
	// Strokes keep at least ~1.4px so the glyph survives 8x15 cells.
	checkHW := max(0.8, u)     // stroke-width 2 units
	barHW := max(0.7, u*0.625) // stroke-width 1.25 units

	pb := rasterWidget(rect, bufCW, bufCH, physCW, physCH, func(fx, fy float64) (float64, float64, float64) {
		d := sdRoundedBox(fx, fy, cx, cy, h, h, rad)
		cov := clamp01(0.5 - d)
		if cov <= 0 {
			return canvas[0], canvas[1], canvas[2]
		}
		var in rgbF
		if disabled {
			in = tile
			if d > -1.0 {
				in = mixRGB(in, border, clamp01(d+1.0))
			}
		} else {
			in = insetWell(sdRoundedBox(fx+offX, fy+offY, cx, cy, h, h, rad), sdRoundedBox(fx-offX, fy-offY, cx, cy, h, h, rad), sigma, tile, dark, lit, 0.78, 0.72)
			if focused && d > -1.6 {
				in = mixRGB(in, prim, clamp01(1.0-(-d)/1.6)*0.85)
			}
		}
		// NeoIconCheckbox geometry relative to the viewBox centre (12,12).
		switch {
		case indeterminate:
			dm := sdSeg(fx, fy, cx-5*u, cy, cx+5*u, cy) - barHW
			in = mixRGB(in, acc, clamp01(0.5-dm))
		case checked:
			d1 := sdSeg(fx, fy, cx-4*u, cy, cx-1*u, cy+3*u)
			d2 := sdSeg(fx, fy, cx-1*u, cy+3*u, cx+4*u, cy-2*u)
			dc := min(d1, d2) - checkHW
			in = mixRGB(in, acc, clamp01(0.5-dc))
		}
		out := mixRGB(canvas, in, cov)
		return out[0], out[1], out[2]
	})
	cbCS := newCachedPixelStrip(pb)
	putCachedWidgetStrip(cbKey, cbCS)
	buf.DrawImagePrehashed(widgetStripID(0x4342, rect), rect, cbCS.pb, cbCS.hash, proto)
}

// paintSkeletonLines renders reference NeoSkeletonText rows: pills of the skeleton colour
// (lines 1rem tall in a 1.5rem line, the title a full line) whose opacity follows the pulse
// phase, as pixel pills or upper-half block bars in Text mode.
func paintSkeletonLines(buf *term.Buffer, rect term.Rect, rows []skeletonRow, phase int, sk OKLCHColor, pal *Palette, rm RenderMode) {
	if buf == nil || rect.Empty() {
		return
	}
	colFor := func(r skeletonRow) OKLCHColor {
		return sk.WithAlpha(sk.A * skeletonOpacity(phase, r.delay)).BlendOver(pal.BG)
	}
	proto, usePixel := isNativePixelProto(rm, buf.Caps)
	if !usePixel {
		canvas := pal.BG.ToStyleColor()
		buf.FillRect(rect, canvas, ' ')
		for i, r := range rows {
			if r.gap || i >= rect.H {
				continue
			}
			n := max(1, int(math.Round(r.width*float64(rect.W))))
			c := colFor(r).ToStyleColor()
			for x := 0; x < n && x < rect.W; x++ {
				ch, bg := '▀', canvas
				if r.title {
					ch, bg = ' ', c
				}
				buf.SetCell(rect.X+x, rect.Y+i, term.Cell{Rune: ch, Width: 1, FG: c, BG: bg})
			}
		}
		return
	}
	sig := uint32(2166136261)
	for _, r := range rows {
		for _, v := range [4]uint32{uint32(r.width * 1000), uint32(r.delay / time.Millisecond), b2u(r.title), b2u(r.gap)} {
			sig = (sig ^ v) * 16777619
		}
	}
	bufCW, bufCH := term.SubcellDimensions(proto, buf.Caps)
	physCW, physCH := physicalCellPixels(buf.Caps)
	key := widgetPixelCacheKey{
		tag: 0x534B, w: rect.W, h: rect.H, i0: phase, i1: int(sig), c0: sk, pal: paletteKeyOf(pal),
		proto: proto, bufCW: bufCW, bufCH: bufCH, physCW: physCW, physCH: physCH,
	}
	if cs, ok := getCachedWidgetStrip(key); ok && cs.pb != nil {
		buf.DrawImagePrehashed(widgetStripID(0x534B, rect), rect, cs.pb, cs.hash, proto)
		return
	}
	canvas := okRGB(pal.BG)
	cols := make([]rgbF, len(rows))
	for i, r := range rows {
		cols[i] = okRGB(colFor(r))
	}
	rowH := float64(physCH)
	physW := float64(rect.W * physCW)
	pb := rasterWidget(rect, bufCW, bufCH, physCW, physCH, func(fx, fy float64) (float64, float64, float64) {
		i := int(fy / rowH)
		if i < 0 || i >= len(rows) || rows[i].gap {
			return canvas[0], canvas[1], canvas[2]
		}
		r := rows[i]
		hh := rowH * 0.5 * 16.0 / refLinePx
		if r.title {
			hh = rowH * 0.5 * 0.9
		}
		w := max(2*hh, r.width*physW-1)
		cy := (float64(i) + 0.5) * rowH
		d := sdRoundedBox(fx, fy, w*0.5+0.5, cy, w*0.5, hh, hh)
		out := mixRGB(canvas, cols[i], clamp01(0.5-d))
		return out[0], out[1], out[2]
	})
	cs := newCachedPixelStrip(pb)
	putCachedWidgetStrip(key, cs)
	buf.DrawImagePrehashed(widgetStripID(0x534B, rect), rect, cs.pb, cs.hash, proto)
}

func b2u(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

// paintMorphBadge paints a tactile corner-mounted Badge in both Native Pixel (Kitty/Sixel)
// and crisp RenderText modes:
//   - Native Pixel (Option A): sculpted 3D orb/capsule perched on the child's corner with
//     soft directional Gaussian drop shadow (alpha-composited over the child's corner strip)
//     and crisp terminal text in its non-overlapping center cell(s).
//   - RenderText (Option A1): crisp bold role-colored border-notch counter (e.g. ╭──── 3╮)
//     on 3-row+ outlined children, or compact bold colored label in the padded slot on 1-row children.
func paintMorphBadge(buf *term.Buffer, rect term.Rect, wrapPad style.Edges, p BadgeProps, pal *Palette, src LightSource, rm RenderMode) {
	if buf == nil || rect.Empty() || p.Value == "" {
		return
	}

	// Reference NeoBadge = NeoPill{glass, tinted, elevation 2}: a translucent bubble
	// (--neo-glass-background-color-tinted, currentcolor at 5%) with the value in the
	// role colour. Filled is the opt-in solid orb.
	col := p.Color
	roleOK := pal.RoleColor(col)
	fillOK := roleOK
	tinted := !p.Filled
	if tinted {
		fillOK = roleOK.WithAlpha(0.05).BlendOver(pal.BG)
	}
	var fgOnFill style.Color
	if fillOK.L < 0.62 {
		fgOnFill = WhiteSoft.ToStyleColor()
	} else {
		fgOnFill = Grey.ToStyleColor()
	}
	if tinted {
		fgOnFill = roleOK.ToStyleColor()
	}

	valW := max(1, term.StringWidth(p.Value))
	cx0 := rect.X + wrapPad.Left
	cy0 := rect.Y + wrapPad.Top
	cx1 := rect.X + rect.W - 1 - wrapPad.Right
	cy1 := rect.Y + rect.H - 1 - wrapPad.Bottom
	cW := cx1 - cx0 + 1
	cH := cy1 - cy0 + 1

	proto, usePixel := isNativePixelProto(rm, buf.Caps)
	canvasCol := pal.BG.ToStyleColor()

	// 1. RenderText fallback (Option A1): clean bold border-notch counter (╭──── 3╮)
	//    when wrapping a 3-row+ morphonic surface; compact bold label when wrapping 1-row text.
	if !usePixel {
		notchFG := roleOK.ToStyleColor()
		if cH >= 3 && cW >= valW+4 {
			switch p.Placement {
			case BadgeTopRight:
				tx := cx1 - valW
				buf.SetCell(tx-1, cy0, term.Cell{Rune: ' ', Width: 1, FG: canvasCol, BG: canvasCol})
				buf.DrawText(tx, cy0, valW, p.Value, notchFG, canvasCol, style.NoColor, style.AttrBold, "")
				return
			case BadgeTopLeft:
				tx := cx0 + 1
				buf.DrawText(tx, cy0, valW, p.Value, notchFG, canvasCol, style.NoColor, style.AttrBold, "")
				buf.SetCell(tx+valW, cy0, term.Cell{Rune: ' ', Width: 1, FG: canvasCol, BG: canvasCol})
				return
			case BadgeBottomRight:
				tx := cx1 - valW
				buf.SetCell(tx-1, cy1, term.Cell{Rune: ' ', Width: 1, FG: canvasCol, BG: canvasCol})
				buf.DrawText(tx, cy1, valW, p.Value, notchFG, canvasCol, style.NoColor, style.AttrBold, "")
				return
			case BadgeBottomLeft:
				tx := cx0 + 1
				buf.DrawText(tx, cy1, valW, p.Value, notchFG, canvasCol, style.NoColor, style.AttrBold, "")
				buf.SetCell(tx+valW, cy1, term.Cell{Rune: ' ', Width: 1, FG: canvasCol, BG: canvasCol})
				return
			case BadgeTop:
				tx := cx0 + max(1, (cW-valW)/2)
				buf.SetCell(tx-1, cy0, term.Cell{Rune: ' ', Width: 1, FG: canvasCol, BG: canvasCol})
				buf.DrawText(tx, cy0, valW, p.Value, notchFG, canvasCol, style.NoColor, style.AttrBold, "")
				if tx+valW < cx1 {
					buf.SetCell(tx+valW, cy0, term.Cell{Rune: ' ', Width: 1, FG: canvasCol, BG: canvasCol})
				}
				return
			case BadgeBottom:
				tx := cx0 + max(1, (cW-valW)/2)
				buf.SetCell(tx-1, cy1, term.Cell{Rune: ' ', Width: 1, FG: canvasCol, BG: canvasCol})
				buf.DrawText(tx, cy1, valW, p.Value, notchFG, canvasCol, style.NoColor, style.AttrBold, "")
				if tx+valW < cx1 {
					buf.SetCell(tx+valW, cy1, term.Cell{Rune: ' ', Width: 1, FG: canvasCol, BG: canvasCol})
				}
				return
			}
		}

		// Compact fallback for 1-row plain text children or BadgeLeft/BadgeRight.
		var tx, ty int
		switch p.Placement {
		case BadgeTopLeft, BadgeBottomLeft, BadgeLeft:
			tx = rect.X + max(0, wrapPad.Left-valW-1)
			ty = cy0
			if p.Placement == BadgeBottomLeft {
				ty = cy1
			} else if p.Placement == BadgeLeft {
				ty = cy0 + max(0, cH/2)
			}
		case BadgeTop:
			tx = rect.X + max(0, (rect.W-valW)/2)
			ty = rect.Y
		case BadgeBottom:
			tx = rect.X + max(0, (rect.W-valW)/2)
			ty = rect.Y + rect.H - 1
		case BadgeBottomRight:
			tx = cx1 + 1
			ty = cy1
		case BadgeRight:
			tx = cx1 + 1
			ty = cy0 + max(0, cH/2)
		default: // BadgeTopRight
			tx = cx1 + 1
			ty = cy0
		}
		tx = max(rect.X, min(rect.X+rect.W-valW, tx+p.OffsetX))
		ty = max(rect.Y, min(rect.Y+rect.H-1, ty+p.OffsetY))
		buf.DrawText(tx, ty, valW, p.Value, notchFG, canvasCol, style.NoColor, style.AttrBold, "")
		return
	}

	// 2. Native Pixel mode (Kitty / Sixel): tactile 3D sculpted morphonic orb perched on the corner.
	//    Left cap overlaps child's corner strip cell (no text); center cell(s) hold sharp terminal text
	//    outside child's strip; right cap completes a ~21x20 circular orb with soft Gaussian shadow.
	var bx0, by int
	switch p.Placement {
	case BadgeTopLeft:
		by = cy0
		if cH >= 3 {
			bx0 = cx0 - valW - 1
		} else {
			bx0 = cx0 - valW - 2
		}
	case BadgeBottomLeft:
		by = cy1
		if cH >= 3 {
			bx0 = cx0 - valW - 1
		} else {
			bx0 = cx0 - valW - 2
		}
	case BadgeLeft:
		by = cy0 + max(0, cH/2)
		bx0 = cx0 - valW - 2
	case BadgeTop:
		by = rect.Y
		bx0 = rect.X + max(0, (rect.W-(valW+2))/2)
	case BadgeBottom:
		by = rect.Y + rect.H - 1
		bx0 = rect.X + max(0, (rect.W-(valW+2))/2)
	case BadgeBottomRight:
		by = cy1
		if cH >= 3 {
			bx0 = cx1
		} else {
			bx0 = cx1 + 1
		}
	case BadgeRight:
		by = cy0 + max(0, cH/2)
		bx0 = cx1 + 1
	default: // BadgeTopRight
		by = cy0
		if cH >= 3 {
			bx0 = cx1
		} else {
			bx0 = cx1 + 1
		}
	}
	bx0 = max(rect.X, min(rect.X+rect.W-(valW+2), bx0+p.OffsetX))
	by = max(rect.Y, min(rect.Y+rect.H-1, by+p.OffsetY))
	bx1 := bx0 + valW + 1

	// Middle crisp terminal text cell(s) on solid orb fill color (never overlapped by Kitty images).
	buf.DrawText(bx0+1, by, valW, p.Value, fgOnFill, fillOK.ToStyleColor(), style.NoColor, style.AttrBold, "")

	bufCW, bufCH := term.SubcellDimensions(proto, buf.Caps)
	physCW, physCH := physicalCellPixels(buf.Caps)
	palKey := paletteKeyOf(pal)
	// The default orb is the reference pill, a half ellipse in each cap. A smaller Rounded
	// preset squares it off: corners of the preset's radius as a Surface draws them
	// (radiusPixels), elliptical where the cap is narrower than that radius.
	cornerR := 0.0
	if p.Rounded != RadiusNM && p.Rounded != RadiusPill {
		cornerR = radiusPixels(p.Rounded, float64(physCH), float64(physCH))
	}

	renderOrbCap := func(cx int, isRight bool, tag uint32) {
		capRect := term.Rect{X: cx, Y: by, W: 1, H: 1}
		orbKey := widgetPixelCacheKey{
			tag: tag, w: 1, h: 1,
			i0: int(col), i1: p.Elevation, f0: cornerR, b0: isRight, b1: tinted, b2: p.Filled,
			pal: palKey,
			src: src, proto: proto, bufCW: bufCW, bufCH: bufCH, physCW: physCW, physCH: physCH,
		}
		if cs, ok := getCachedWidgetStrip(orbKey); ok && cs.pb != nil {
			buf.DrawImagePrehashed(widgetStripID(tag, capRect), capRect, cs.pb, cs.hash, proto)
			return
		}
		ml := resolveMorphLighting(SurfaceVisual{Elevation: max(2, p.Elevation), Filled: true, Color: col}, fillOK, pal, src)
		bR, bG, bB, _ := fillOK.ToSRGB()
		litOK := MixSRGB(fillOK, White, 0.36)
		shdOK := MixSRGB(fillOK, Black, 0.32)
		if pal.Mode == ModeDark {
			litOK = MixSRGB(fillOK, White, 0.42)
			shdOK = MixSRGB(fillOK, Black, 0.40)
		}
		shadowOK := ml.darkPeak
		shdShade := 0.65
		capRX := float64(physCW) * 0.56
		capRY := float64(physCH) * 0.50
		shdOffX := -ml.lx * float64(physCW) * 0.22
		shdOffY := -ml.ly * float64(physCH) * 0.14
		shdSig := float64(physCH) * 0.16
		shdStrength := 0.48
		if pal.Mode == ModeDark {
			shdStrength = 0.72
		}
		if tinted {
			// Glass bubble: lit glass border on the source side, a soft dark glass halo
			// all round (two 8%/18% black layers, nearly centred), no solid dome.
			litOK = MixSRGB(fillOK, pal.ShadowLight, 0.45)
			shdOK = MixSRGB(fillOK, pal.ShadowDark, 0.20)
			shadowOK = Black
			shdShade = 1.0
			shdOffX = -ml.lx * float64(physCW) * 0.06
			shdOffY = -ml.ly * float64(physCH) * 0.05
			shdSig = float64(physCH) * 0.13
			shdStrength = clamp01(3.5 * pal.GlassShadowDark.A)
		}
		lR, lG, lB, _ := litOK.ToSRGB()
		dR, dG, dB, _ := shdOK.ToSRGB()
		sR, sG, sB, _ := shadowOK.ToSRGB()
		cR, cG, cB, _ := pal.BG.ToSRGB()
		pb := term.NewPixelBuffer(bufCW, bufCH)
		capCX := float64(physCW)
		if isRight {
			capCX = 0
		}
		capCY := float64(physCH) * 0.5
		// cornerDist is the signed distance to the squared-off cap outline: the outer edge
		// capRX from the seam, the top and bottom capRY from the centre line, and the two
		// outer corners rounded with radii rx, ry.
		rx, ry := min(cornerR, capRX), min(cornerR, capRY)
		cornerDist := func(x, y float64) float64 {
			u, v := math.Abs(x-capCX), math.Abs(y-capCY)
			if eu, ev := u-(capRX-rx), v-(capRY-ry); eu > 0 && ev > 0 {
				return (math.Hypot(eu/rx, ev/ry) - 1.0) * min(rx, ry)
			}
			return max(u-capRX, v-capRY)
		}
		for sy := 0; sy < bufCH; sy++ {
			py := ((float64(sy) + 0.5) / float64(bufCH)) * float64(physCH)
			rowOff := sy * bufCW * 4
			for sx := 0; sx < bufCW; sx++ {
				px := ((float64(sx) + 0.5) / float64(bufCW)) * float64(physCW)
				dx := (px - capCX) / max(1.0, capRX)
				dy := (py - capCY) / max(1.0, capRY)
				d := (math.Hypot(dx, dy) - 1.0) * min(capRX, capRY)
				if cornerR > 0 {
					d = cornerDist(px, py)
				}
				cov := clamp01(0.5 - d)

				// Soft directional Gaussian drop shadow outside orb cap.
				sdx := (px - shdOffX - capCX) / max(1.0, capRX)
				sdy := (py - shdOffY - capCY) / max(1.0, capRY)
				ds := (math.Hypot(sdx, sdy) - 1.0) * min(capRX, capRY)
				if cornerR > 0 {
					ds = cornerDist(px-shdOffX, py-shdOffY)
				}
				ws := gaussianShadowWeight(ds, shdSig) * shdStrength

				// Tactile 3D dome shading that tapers smoothly to 0 at the seam px == capCX
				// so the cap meets the middle text cell BG with zero vertical seam!
				seamT := clamp01(math.Abs(px-capCX) / max(1.0, capRX))
				domeProj := -(dx*ml.lx + dy*ml.ly)
				inR, inG, inB := bR, bG, bB
				if domeProj > 0 {
					t := clamp01(domeProj) * 0.36 * seamT
					inR = lerpF(inR, lR, t)
					inG = lerpF(inG, lG, t)
					inB = lerpF(inB, lB, t)
				} else if domeProj < 0 {
					t := clamp01(-domeProj) * 0.34 * seamT
					inR = lerpF(inR, dR, t)
					inG = lerpF(inG, dG, t)
					inB = lerpF(inB, dB, t)
				}

				off := rowOff + sx*4
				if proto == term.GraphicsKitty {
					// Alpha-composite cleanly over Inbox's top-right corner strip without punching a hole!
					outA := clamp01(cov + ws*(1.0-cov))
					if outA <= 0.001 {
						pb.Pix[off+0] = 0
						pb.Pix[off+1] = 0
						pb.Pix[off+2] = 0
						pb.Pix[off+3] = 0
					} else {
						wOrb := cov / outA
						r := lerpF(sR*shdShade, inR, wOrb)
						g := lerpF(sG*shdShade, inG, wOrb)
						b := lerpF(sB*shdShade, inB, wOrb)
						pb.Pix[off+0] = srgbFloatToByte(r)
						pb.Pix[off+1] = srgbFloatToByte(g)
						pb.Pix[off+2] = srgbFloatToByte(b)
						pb.Pix[off+3] = byte(clamp01(outA)*255.0 + 0.5)
					}
				} else {
					outR := lerpF(cR, sR*0.70, ws)
					outG := lerpF(cG, sG*0.70, ws)
					outB := lerpF(cB, sB*0.70, ws)
					pb.Pix[off+0] = srgbFloatToByte(lerpF(outR, inR, cov))
					pb.Pix[off+1] = srgbFloatToByte(lerpF(outG, inG, cov))
					pb.Pix[off+2] = srgbFloatToByte(lerpF(outB, inB, cov))
					pb.Pix[off+3] = 255
				}
			}
		}
		orbCS := newCachedPixelStrip(pb)
		putCachedWidgetStrip(orbKey, orbCS)
		buf.DrawImagePrehashed(widgetStripID(tag, capRect), capRect, orbCS.pb, orbCS.hash, proto)
	}

	renderOrbCap(bx0, false, 0x4244)
	renderOrbCap(bx1, true, 0x4245)
}

// skeletonOpacity evaluates the reference keyframes at tick phase for a line with delay d.
func skeletonOpacity(phase int, d time.Duration) float64 {
	t := time.Duration(phase)*skeletonCycle/skeletonPhases - d%skeletonCycle
	if t < 0 {
		t += skeletonCycle
	}
	x := float64(t) / float64(skeletonCycle)
	ease := func(u float64) float64 { return cubicBezierY(u, 0.4, 0, 0.6, 1) }
	switch {
	case x < 0.4:
		return 1 - 0.5*ease(x/0.4)
	case x < 0.8:
		return 0.5 + 0.5*ease((x-0.4)/0.4)
	default:
		return 1
	}
}
