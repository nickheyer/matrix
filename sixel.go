package matrix

import (
	"slices"
	"strconv"
	"sync"
)

const (
	sixelMaxColors      = 256
	sixelExactTableSize = 1024
	sixelExactTableMask = sixelExactTableSize - 1
)

func sixelAppendImage(dst []byte, pb *PixelBuffer) []byte {
	if pb == nil || pb.Width <= 0 || pb.Height <= 0 || len(pb.Pix) < pb.Width*pb.Height*4 {
		return dst
	}
	sc := sixelScratchPool.Get().(*sixelQuantScratch)
	defer sc.release()

	w, h := pb.Width, pb.Height
	palette, indices := sc.quantize(pb)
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

	needMasks := len(palette) * w
	if cap(sc.bandMasks) < needMasks {
		sc.bandMasks = make([]byte, needMasks)
	} else {
		sc.bandMasks = sc.bandMasks[:needMasks]
	}
	bandMasks := sc.bandMasks

	for y0 := 0; y0 < h; y0 += 6 {
		bandH := min(6, h-y0)
		nBand := 0

		for dy := range bandH {
			bit := byte(1 << uint(dy))
			rowOff := (y0 + dy) * w
			for x := range w {
				idx := indices[rowOff+x]
				if idx < 0 {
					continue
				}
				ci := uint8(idx)
				slot := sc.colorToSlot[ci]
				if slot < 0 {
					slot = int16(nBand)
					sc.colorToSlot[ci] = slot
					sc.bandColors[nBand] = ci
					sc.bandLastCol[nBand] = x
					nBand++
				} else if x > sc.bandLastCol[slot] {
					sc.bandLastCol[slot] = x
				}
				bandMasks[int(slot)*w+x] |= bit
			}
		}

		for bi := range nBand {
			ci := sc.bandColors[bi]
			sc.colorToSlot[ci] = -1
			lastCol := sc.bandLastCol[bi]
			masks := bandMasks[bi*w : bi*w+lastCol+1]

			dst = append(dst, '#')
			dst = strconv.AppendUint(dst, uint64(ci), 10)
			dst = sixelAppendRLE(dst, masks)
			clear(masks)
			if bi+1 < nBand {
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

func sixelAppendRLE(dst []byte, masks []byte) []byte {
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

type sixelHistBucket struct {
	key              uint16
	r5, g5, b5       uint8
	rSum, gSum, bSum uint64
	count            uint64
}

type sixelColorBox struct {
	start, end int
	rMin, rMax uint8
	gMin, gMax uint8
	bMin, bMax uint8
	totalCount uint64
}

type sixelQuantScratch struct {
	hist [32768]struct {
		rSum, gSum, bSum uint64
		count            uint64
	}
	bucketToPal [32768]int16
	touched     []uint16
	buckets     []sixelHistBucket

	// Pooled exact-color open-addressing table and quantization output buffers.
	exactKeys  [sixelExactTableSize]uint32 // key+1; 0 means empty
	exactVals  [sixelExactTableSize]int16
	exactUsed  [sixelMaxColors]uint16
	exactCount int
	palette    [sixelMaxColors][3]uint8
	boxes      [sixelMaxColors]sixelColorBox
	indices    []int16

	// Pooled single-pass band encoding scratch.
	colorToSlot [sixelMaxColors]int16
	bandColors  [sixelMaxColors]uint8
	bandLastCol [sixelMaxColors]int
	bandMasks   []byte
}

var sixelScratchPool = sync.Pool{
	New: func() any {
		sc := new(sixelQuantScratch)
		for i := range sc.colorToSlot {
			sc.colorToSlot[i] = -1
		}
		return sc
	},
}

func (sc *sixelQuantScratch) release() {
	for _, k := range sc.touched {
		sc.hist[k] = struct {
			rSum, gSum, bSum uint64
			count            uint64
		}{}
	}
	sc.touched = sc.touched[:0]
	sc.buckets = sc.buckets[:0]
	for i := range sc.exactCount {
		sc.exactKeys[sc.exactUsed[i]] = 0
	}
	sc.exactCount = 0
	sixelScratchPool.Put(sc)
}

func (sc *sixelQuantScratch) quantize(pb *PixelBuffer) ([][3]uint8, []int16) {
	total := pb.Width * pb.Height
	if cap(sc.indices) < total {
		sc.indices = make([]int16, total)
	}
	indices := sc.indices[:total]
	pix := pb.Pix

	palette := sc.palette[:0]
	exactOK := true

	for i := range total {
		off := i * 4
		if pix[off+3] < 128 {
			indices[i] = -1
			continue
		}
		r, g, b := pix[off+0], pix[off+1], pix[off+2]
		key := uint32(r)<<16 | uint32(g)<<8 | uint32(b)
		keyPlus1 := key + 1
		slot := ((key * 2654435761) >> 22) & sixelExactTableMask
		for {
			k := sc.exactKeys[slot]
			if k == keyPlus1 {
				indices[i] = sc.exactVals[slot]
				break
			}
			if k == 0 {
				if len(palette) >= sixelMaxColors {
					exactOK = false
					break
				}
				idx := int16(len(palette))
				sc.exactKeys[slot] = keyPlus1
				sc.exactVals[slot] = idx
				sc.exactUsed[sc.exactCount] = uint16(slot)
				sc.exactCount++
				palette = append(palette, [3]uint8{r, g, b})
				indices[i] = idx
				break
			}
			slot = (slot + 1) & sixelExactTableMask
		}
		if !exactOK {
			break
		}
	}
	if exactOK {
		return palette, indices
	}

	hist := &sc.hist
	for i := range total {
		off := i * 4
		if pix[off+3] < 128 {
			continue
		}
		r, g, b := pix[off+0], pix[off+1], pix[off+2]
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
		buckets = append(buckets, sixelHistBucket{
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

	computeBox := func(start, end int) sixelColorBox {
		bx := sixelColorBox{start: start, end: end, rMin: 31, gMin: 31, bMin: 31}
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

	boxes := sc.boxes[:1]
	boxes[0] = computeBox(0, len(buckets))

	for len(boxes) < sixelMaxColors {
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
			slices.SortFunc(sub, func(a, b sixelHistBucket) int { return int(a.g5) - int(b.g5) })
		case rSpan >= bSpan:
			slices.SortFunc(sub, func(a, b sixelHistBucket) int { return int(a.r5) - int(b.r5) })
		default:
			slices.SortFunc(sub, func(a, b sixelHistBucket) int { return int(a.b5) - int(b.b5) })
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
	palette = sc.palette[:len(boxes)]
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
		if pix[off+3] < 128 {
			indices[i] = -1
			continue
		}
		k := (uint16(pix[off+0]>>3) << 10) | (uint16(pix[off+1]>>3) << 5) | uint16(pix[off+2]>>3)
		indices[i] = bucketToPal[k]
	}
	return palette, indices
}
