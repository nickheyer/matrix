package matrix

import (
	"os"
	"strconv"
)

var scrollRegionsOff = os.Getenv("MATRIX_SCROLL") == "off"

const (
	minScrollBand    = 4
	scrollProbes     = 4
	scrollProbeCells = 12
)

func (d *diffRenderer) appendScrolls(buf []byte) ([]byte, int) {
	dirty := d.Back.dirtyRows
	moved := 0
	for y := 0; y < len(dirty); {
		if !dirty[y] {
			y++
			continue
		}
		top := y
		for y < len(dirty) && dirty[y] {
			y++
		}
		if y-top >= minScrollBand {
			var n int
			buf, n = d.appendScrollBand(buf, top, y)
			moved += n
		}
	}
	return buf, moved
}

func (d *diffRenderer) scrollCandidate(top, bottom int) int {
	w, n := d.Back.Width, bottom-top
	maxK := n - 1
	if cap(d.scrollVotes) < 2*maxK+1 {
		d.scrollVotes = make([]uint8, 2*maxK+1)
	}
	votes := d.scrollVotes[:2*maxK+1]
	clear(votes)

	probes, differing := 0, 0
	var cols [scrollProbeCells]int
	for i := 0; i < scrollProbes; i++ {
		lo := top + i*n/scrollProbes
		p, m := -1, 0
		for y := lo; y < min(lo+2, bottom) && p < 0; y++ {
			back, front := d.Back.Cells[y*w:(y+1)*w], d.Front.Cells[y*w:(y+1)*w]
			for x := 0; x < w; x++ {
				if !sameCell(&back[x], &front[x]) {
					if m < scrollProbeCells {
						cols[m] = x
						m++
					}
					differing++
				}
			}
			if m > 0 {
				p = y
			}
		}
		if p < 0 {
			continue
		}
		probes++
		back := d.Back.Cells[p*w : (p+1)*w]
		for y := top; y < bottom; y++ {
			if y == p {
				continue
			}
			front := d.Front.Cells[y*w : (y+1)*w]
			found := true
			for _, x := range cols[:m] {
				if !sameCell(&back[x], &front[x]) {
					found = false
					break
				}
			}
			if found {
				votes[y-p+maxK]++
			}
		}
	}
	if probes < 2 || differing*n/probes < 2*w {
		return 0
	}
	best, bestVotes := 0, uint8(1)
	for i, v := range votes {
		k := i - maxK
		if v > bestVotes || (v == bestVotes && best != 0 && absInt(k) < absInt(best)) {
			best, bestVotes = k, v
		}
	}
	return best
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func cellsDiffering(a, b []Cell, stride int) int32 {
	n := int32(0)
	for x := 0; x < len(a); x += stride {
		if !sameCell(&a[x], &b[x]) {
			n++
		}
	}
	return n
}

func (d *diffRenderer) appendScrollBand(buf []byte, top, bottom int) ([]byte, int) {
	k := d.scrollCandidate(top, bottom)
	if k == 0 {
		return buf, 0
	}
	w, n := d.Back.Width, bottom-top
	if cap(d.scrollCost) < 2*n {
		d.scrollCost = make([]int32, 2*n)
	}
	inPlace, shifted := d.scrollCost[:n], d.scrollCost[n:2*n]
	stride := max(1, w/64)
	sampled := int32((w + stride - 1) / stride)

	first, last := -1, -1
	for y := top; y < bottom; y++ {
		back := d.Back.Cells[y*w : (y+1)*w]
		here := cellsDiffering(back, d.Front.Cells[y*w:(y+1)*w], stride)
		moved := sampled
		if src := y + k; src >= top && src < bottom {
			moved = cellsDiffering(back, d.Front.Cells[src*w:(src+1)*w], stride)
			if moved < here {
				if first < 0 {
					first = y
				}
				last = y
			}
		}
		inPlace[y-top], shifted[y-top] = here, moved
	}
	if first < 0 {
		return buf, 0
	}

	regionTop, regionBottom := first, last+k
	blankTop, blankBottom := last+1, last+k
	if k < 0 {
		regionTop, regionBottom = first+k, last
		blankTop, blankBottom = first+k, first-1
	}
	blank := Cell{Rune: ' ', Width: 1, FG: DefaultColor, BG: DefaultColor}
	before, after := int32(0), int32(0)
	for y := regionTop; y <= regionBottom; y++ {
		before += inPlace[y-top]
	}
	for y := first; y <= last; y++ {
		after += shifted[y-top]
	}
	for y := blankTop; y <= blankBottom; y++ {
		row := d.Back.Cells[y*w : (y+1)*w]
		for x := 0; x < w; x += stride {
			if !sameCell(&row[x], &blank) {
				after++
			}
		}
	}
	if before-after < sampled || after*4 > before*3 {
		return buf, 0
	}

	buf = append(buf, seqResetSGR...)
	buf = appendCSI(buf, regionTop+1, regionBottom+1, 'r')
	buf = d.appendMove(buf, regionTop+1, 1)
	if k > 0 {
		buf = appendCSI(buf, k, 0, 'M')
	} else {
		buf = appendCSI(buf, -k, 0, 'L')
	}
	buf = append(buf, "\x1b[r"...)

	front := d.Front.Cells
	if k > 0 {
		for y := first; y <= last; y++ {
			copy(front[y*w:(y+1)*w], front[(y+k)*w:(y+k+1)*w])
		}
	} else {
		for y := last; y >= first; y-- {
			copy(front[y*w:(y+1)*w], front[(y+k)*w:(y+k+1)*w])
		}
	}
	for y := blankTop; y <= blankBottom; y++ {
		row := front[y*w : (y+1)*w]
		for x := range row {
			row[x] = blank
		}
	}
	return buf, last - first + 1
}

func appendCSI(buf []byte, a, b int, final byte) []byte {
	buf = append(buf, 0x1b, '[')
	buf = strconv.AppendInt(buf, int64(a), 10)
	if b != 0 {
		buf = append(buf, ';')
		buf = strconv.AppendInt(buf, int64(b), 10)
	}
	return append(buf, final)
}
