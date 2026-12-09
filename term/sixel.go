package term

import (
	"slices"
	"strconv"
	"sync"
)

const sixelMaxColors = 256

// EncodeSixelImage encodes pb as a DEC Sixel DCS sequence with median-cut 256-color
// quantization (lossless when <=256 unique colors) and RLE band compression.
func EncodeSixelImage(pb *PixelBuffer) []byte {
	return AppendSixelImage(nil, pb)
}

// AppendSixelImage appends a DEC Sixel DCS sequence (\x1bP0;1;0q ... \x1b\\) onto dst.
// Pixels with alpha < 128 are left unset so P2=1 preserves the underlying terminal background.
func AppendSixelImage(dst []byte, pb *PixelBuffer) []byte {
	if pb == nil || pb.Width <= 0 || pb.Height <= 0 || len(pb.Pix) < pb.Width*pb.Height*4 {
		return dst
	}
	w, h := pb.Width, pb.Height
	palette, indices := quantizeSixel(pb)
	if len(palette) == 0 {
		return dst
	}

	// DCS P1=0 (default aspect), P2=1 (keep background transparent), P3=0; raster attributes "1;1;W;H.
	dst = append(dst, "\x1bP0;1;0q\"1;1;"...)
	dst = strconv.AppendInt(dst, int64(w), 10)
	dst = append(dst, ';')
	dst = strconv.AppendInt(dst, int64(h), 10)

	// Emit Sixel color register definitions (#idx;2;r%;g%;b%).
	for i, c := range palette {
		dst = append(dst, '#')
		dst = strconv.AppendInt(dst, int64(i), 10)
		dst = append(dst, ";2;"...)
		dst = strconv.AppendUint(dst, (uint64(c[0])*100+127)/255, 10)
		dst = append(dst, ';')
		dst = strconv.AppendUint(dst, (uint64(c[1])*100+127)/255, 10)
		dst = append(dst, ';')
		dst = strconv.AppendUint(dst, (uint64(c[2])*100+127)/255, 10)
	}

	// Emit 6-row Sixel bands.
	var seen [sixelMaxColors]bool
	bandColors := make([]uint8, 0, 32)
	rowMasks := make([]byte, w)

	for y0 := 0; y0 < h; y0 += 6 {
		bandH := min(6, h-y0)
		bandColors = bandColors[:0]

		// Identify only the palette indices actually used in this 6-row band.
		for dy := range bandH {
			rowOff := (y0 + dy) * w
			for x := range w {
				idx := indices[rowOff+x]
				if idx < 0 {
					continue
				}
				ci := uint8(idx)
				if !seen[ci] {
					seen[ci] = true
					bandColors = append(bandColors, ci)
				}
			}
		}

		for bi, ci := range bandColors {
			seen[ci] = false
			clear(rowMasks)
			lastCol := -1
			for dy := range bandH {
				bit := byte(1 << uint(dy))
				rowOff := (y0 + dy) * w
				for x := range w {
					if indices[rowOff+x] == int16(ci) {
						rowMasks[x] |= bit
						if x > lastCol {
							lastCol = x
						}
					}
				}
			}
			if lastCol < 0 {
				continue
			}

			dst = append(dst, '#')
			dst = strconv.AppendUint(dst, uint64(ci), 10)
			dst = appendSixelRLE(dst, rowMasks[:lastCol+1])
			if bi+1 < len(bandColors) {
				dst = append(dst, '$')
			}
		}

		if y0+6 < h {
			dst = append(dst, '-')
		}
	}

	dst = append(dst, "\x1b\\"...)
	return dst
}

func appendSixelRLE(dst []byte, masks []byte) []byte {
	n := len(masks)
	for i := 0; i < n; {
		m := masks[i]
		run := 1
		for i+run < n && masks[i+run] == m {
			run++
		}
		ch := byte('?' + m)
		if run >= 4 {
			dst = append(dst, '!')
			dst = strconv.AppendInt(dst, int64(run), 10)
			dst = append(dst, ch)
		} else {
			for k := 0; k < run; k++ {
				dst = append(dst, ch)
			}
		}
		i += run
	}
	return dst
}

// histBucket is one occupied cell of the 5-bit-per-channel color histogram.
type histBucket struct {
	key              uint16
	r5, g5, b5       uint8
	rSum, gSum, bSum uint64
	count            uint64
}

// sixelScratch is the working memory of the median-cut quantizer.
type sixelScratch struct {
	hist [32768]struct {
		rSum, gSum, bSum uint64
		count            uint64
	}
	bucketToPal [32768]int16
	touched     []uint16 // occupied histogram slots
	buckets     []histBucket
}

var sixelScratchPool = sync.Pool{New: func() any { return new(sixelScratch) }}

// release clears the histogram slots that were used and returns the scratch to the pool.
func (sc *sixelScratch) release() {
	for _, k := range sc.touched {
		sc.hist[k] = struct {
			rSum, gSum, bSum uint64
			count            uint64
		}{}
	}
	sc.touched = sc.touched[:0]
	sc.buckets = sc.buckets[:0]
	sixelScratchPool.Put(sc)
}

// quantizeSixel returns up to 256 RGB palette entries and per-pixel palette indices (-1 = transparent).
// Images with <=256 unique opaque colors preserve exact RGB values; larger palettes use median-cut.
func quantizeSixel(pb *PixelBuffer) ([][3]uint8, []int16) {
	total := pb.Width * pb.Height
	indices := make([]int16, total)

	// Fast exact-palette pass (lossless for UI charts, diagrams, icons, pixel art).
	exactMap := make(map[uint32]int16, 64)
	palette := make([][3]uint8, 0, 64)
	exactOK := true

	for i := range total {
		off := i * 4
		if pb.Pix[off+3] < 128 {
			indices[i] = -1
			continue
		}
		r, g, b := pb.Pix[off+0], pb.Pix[off+1], pb.Pix[off+2]
		key := uint32(r)<<16 | uint32(g)<<8 | uint32(b)
		if idx, ok := exactMap[key]; ok {
			indices[i] = idx
			continue
		}
		if len(palette) >= sixelMaxColors {
			exactOK = false
			break
		}
		idx := int16(len(palette))
		exactMap[key] = idx
		palette = append(palette, [3]uint8{r, g, b})
		indices[i] = idx
	}
	if exactOK {
		return palette, indices
	}

	// Median-cut quantization over 5-bit-per-channel histogram (32x32x32 buckets) for O(1) pixel mapping.
	// The histogram and the bucket lookup table (1.1 MiB together) come from a pool, and only
	// the slots an image actually touches are visited and reset: an image uses a few hundred
	// to a few thousand of the 32,768.
	sc := sixelScratchPool.Get().(*sixelScratch)
	defer sc.release()
	hist := &sc.hist
	for i := range total {
		off := i * 4
		if pb.Pix[off+3] < 128 {
			continue
		}
		r, g, b := pb.Pix[off+0], pb.Pix[off+1], pb.Pix[off+2]
		k := (uint16(r>>3) << 10) | (uint16(g>>3) << 5) | uint16(b>>3)
		if hist[k].count == 0 {
			sc.touched = append(sc.touched, k)
		}
		hist[k].rSum += uint64(r)
		hist[k].gSum += uint64(g)
		hist[k].bSum += uint64(b)
		hist[k].count++
	}

	// In ascending bucket order, as a scan of the whole histogram would find them: the
	// order is the input of the median cut, so it must not depend on the order of the pixels.
	slices.Sort(sc.touched)
	buckets := sc.buckets[:0]
	for _, k := range sc.touched {
		buckets = append(buckets, histBucket{
			key:   k,
			r5:    uint8((k >> 10) & 31),
			g5:    uint8((k >> 5) & 31),
			b5:    uint8(k & 31),
			rSum:  hist[k].rSum,
			gSum:  hist[k].gSum,
			bSum:  hist[k].bSum,
			count: hist[k].count,
		})
	}
	sc.buckets = buckets

	type colorBox struct {
		start, end int
		rMin, rMax uint8
		gMin, gMax uint8
		bMin, bMax uint8
		totalCount uint64
	}
	computeBox := func(start, end int) colorBox {
		bx := colorBox{
			start: start, end: end,
			rMin: 31, gMin: 31, bMin: 31,
		}
		for i := start; i < end; i++ {
			b := buckets[i]
			if b.r5 < bx.rMin {
				bx.rMin = b.r5
			}
			if b.r5 > bx.rMax {
				bx.rMax = b.r5
			}
			if b.g5 < bx.gMin {
				bx.gMin = b.g5
			}
			if b.g5 > bx.gMax {
				bx.gMax = b.g5
			}
			if b.b5 < bx.bMin {
				bx.bMin = b.b5
			}
			if b.b5 > bx.bMax {
				bx.bMax = b.b5
			}
			bx.totalCount += b.count
		}
		return bx
	}

	boxes := make([]colorBox, 1, sixelMaxColors)
	boxes[0] = computeBox(0, len(buckets))

	for len(boxes) < sixelMaxColors {
		// Pick splittable box with widest perceptual channel span (tie-broken by pixel count).
		bestIdx := -1
		bestSpan := 0
		var bestCount uint64
		for i, bx := range boxes {
			if bx.end-bx.start < 2 {
				continue
			}
			span := max(int(bx.rMax-bx.rMin), max(int(bx.gMax-bx.gMin), int(bx.bMax-bx.bMin)))
			if span > bestSpan || (span == bestSpan && bx.totalCount > bestCount) {
				bestSpan = span
				bestCount = bx.totalCount
				bestIdx = i
			}
		}
		if bestIdx < 0 || bestSpan == 0 {
			break
		}

		bx := boxes[bestIdx]
		rSpan := bx.rMax - bx.rMin
		gSpan := bx.gMax - bx.gMin
		bSpan := bx.bMax - bx.bMin
		sub := buckets[bx.start:bx.end]
		switch {
		case gSpan >= rSpan && gSpan >= bSpan:
			slices.SortFunc(sub, func(a, b histBucket) int { return int(a.g5) - int(b.g5) })
		case rSpan >= bSpan:
			slices.SortFunc(sub, func(a, b histBucket) int { return int(a.r5) - int(b.r5) })
		default:
			slices.SortFunc(sub, func(a, b histBucket) int { return int(a.b5) - int(b.b5) })
		}

		// Split at weighted median pixel count.
		half := bx.totalCount / 2
		var acc uint64
		mid := bx.start + 1
		for i := bx.start; i < bx.end-1; i++ {
			acc += buckets[i].count
			if acc >= half {
				mid = i + 1
				break
			}
		}
		boxes[bestIdx] = computeBox(bx.start, mid)
		boxes = append(boxes, computeBox(mid, bx.end))
	}

	// Build final palette and O(1) 5-bit bucket lookup table. Only the slots of buckets
	// that exist are written, and only those are read: every opaque pixel is in one of them.
	bucketToPal := &sc.bucketToPal
	palette = make([][3]uint8, len(boxes))
	for pi, bx := range boxes {
		var rSum, gSum, bSum, cnt uint64
		for i := bx.start; i < bx.end; i++ {
			b := buckets[i]
			rSum += b.rSum
			gSum += b.gSum
			bSum += b.bSum
			cnt += b.count
			bucketToPal[b.key] = int16(pi)
		}
		if cnt > 0 {
			palette[pi] = [3]uint8{
				uint8((rSum + cnt/2) / cnt),
				uint8((gSum + cnt/2) / cnt),
				uint8((bSum + cnt/2) / cnt),
			}
		}
	}

	for i := range total {
		off := i * 4
		if pb.Pix[off+3] < 128 {
			indices[i] = -1
			continue
		}
		k := (uint16(pb.Pix[off+0]>>3) << 10) | (uint16(pb.Pix[off+1]>>3) << 5) | uint16(pb.Pix[off+2]>>3)
		indices[i] = bucketToPal[k]
	}
	return palette, indices
}
