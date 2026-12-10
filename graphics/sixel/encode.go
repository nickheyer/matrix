package sixel

import (
	"slices"
	"strconv"
	"sync"

	"github.com/nickheyer/matrix/graphics"
)

const maxColors = 256

// EncodeImage encodes pb as a DEC Sixel DCS sequence with median-cut 256-color
// quantization (lossless when <=256 unique colors) and RLE band compression.
func EncodeImage(pb *graphics.PixelBuffer) []byte {
	return AppendImage(nil, pb)
}

// AppendImage appends a DEC Sixel DCS sequence (\x1bP0;1;0q ... \x1b\\) onto dst.
// Pixels with alpha < 128 are left unset so P2=1 preserves the underlying terminal background.
func AppendImage(dst []byte, pb *graphics.PixelBuffer) []byte {
	if pb == nil || pb.Width <= 0 || pb.Height <= 0 || len(pb.Pix) < pb.Width*pb.Height*4 {
		return dst
	}
	w, h := pb.Width, pb.Height
	palette, indices := quantize(pb)
	if len(palette) == 0 {
		return dst
	}

	dst = append(dst, "\x1bP0;1;0q\"1;1;"...)
	dst = strconv.AppendInt(dst, int64(w), 10)
	dst = append(dst, ';')
	dst = strconv.AppendInt(dst, int64(h), 10)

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

	var seen [maxColors]bool
	bandColors := make([]uint8, 0, 32)
	rowMasks := make([]byte, w)

	for y0 := 0; y0 < h; y0 += 6 {
		bandH := min(6, h-y0)
		bandColors = bandColors[:0]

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
			dst = appendRLE(dst, rowMasks[:lastCol+1])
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

func appendRLE(dst []byte, masks []byte) []byte {
	n := len(masks)
	for i := 0; i < n; {
		m := masks[i]
		run := 1
		for i+run < n && masks[i+run] == m {
			run++
		}
		ch := '?' + m
		if run >= 4 {
			dst = append(dst, '!')
			dst = strconv.AppendInt(dst, int64(run), 10)
			dst = append(dst, ch)
		} else {
			for range run {
				dst = append(dst, ch)
			}
		}
		i += run
	}
	return dst
}

type histBucket struct {
	key              uint16
	r5, g5, b5       uint8
	rSum, gSum, bSum uint64
	count            uint64
}

type quantScratch struct {
	hist [32768]struct {
		rSum, gSum, bSum uint64
		count            uint64
	}
	bucketToPal [32768]int16
	touched     []uint16
	buckets     []histBucket
}

var scratchPool = sync.Pool{New: func() any { return new(quantScratch) }}

func (sc *quantScratch) release() {
	for _, k := range sc.touched {
		sc.hist[k] = struct {
			rSum, gSum, bSum uint64
			count            uint64
		}{}
	}
	sc.touched = sc.touched[:0]
	sc.buckets = sc.buckets[:0]
	scratchPool.Put(sc)
}

func quantize(pb *graphics.PixelBuffer) ([][3]uint8, []int16) {
	total := pb.Width * pb.Height
	indices := make([]int16, total)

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
		if len(palette) >= maxColors {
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

	sc := scratchPool.Get().(*quantScratch)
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
		bx := colorBox{start: start, end: end, rMin: 31, gMin: 31, bMin: 31}
		for i := start; i < end; i++ {
			b := buckets[i]
			bx.rMin = min(bx.rMin, b.r5)
			bx.rMax = max(bx.rMax, b.r5)
			bx.gMin = min(bx.gMin, b.g5)
			bx.gMax = max(bx.gMax, b.g5)
			bx.bMin = min(bx.bMin, b.b5)
			bx.bMax = max(bx.bMax, b.b5)
			bx.totalCount += b.count
		}
		return bx
	}

	boxes := make([]colorBox, 1, maxColors)
	boxes[0] = computeBox(0, len(buckets))

	for len(boxes) < maxColors {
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
