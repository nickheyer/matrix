package term

import (
	"os"
	"strconv"

	"github.com/nickheyer/matrix/style"
)

// Scrolling with the terminal.
//
// When a list, a log or an editor scrolls, most rows of the new frame are rows of the last one,
// a few lines further up or down. Writing them again costs every cell of the scrolled area. The
// terminal can move them itself: with its top and bottom margins set around the rows (DECSTBM),
// deleting lines at the top margin moves the rest up and inserting lines there moves it down
// (DL and IL; every VT102-compatible terminal has them, they are how vim and less scroll).
// After that only the lines that scrolled into view, and whatever else differs, are written.
//
// The terminal moves whole lines, so the renderer looks for a vertical shift after which the
// rows of the last frame need fewer cell writes than where they are now. Cell cost is estimated
// by sampling columns on wide screens (every max(1, w/64) columns) over the rows involved: what
// stands next to the scrolled area and did not move (a sidebar, a scrollbar) has to be written
// again after the shift and is part of the estimate.
//
// Nothing depends on the shift being a good guess: once the scroll is written, the model of the
// terminal's screen (Front) is shifted the same way and exact cell-by-cell diffing afterward
// guarantees visual correctness.

// MATRIX_SCROLL=off makes every renderer write scrolled rows in full: a switch for a terminal
// that turns out to mishandle scroll margins, without rebuilding the application.
var scrollRegionsOff = os.Getenv("MATRIX_SCROLL") == "off"

const (
	// minScrollBand is the fewest adjoining dirty rows in which a scroll is looked for.
	minScrollBand = 4
	// scrollProbes is the number of rows of such a band that are looked for elsewhere in the
	// last frame, and scrollProbeCells the number of their cells that are compared.
	scrollProbes     = 4
	scrollProbeCells = 12
)

// appendScrolls moves rows of the last frame to where the new frame has them, for every band
// of dirty rows in which that saves writing, and returns the number of rows that were moved.
func (d *DiffRenderer) appendScrolls(buf []byte) ([]byte, int) {
	dirty := d.Back.DirtyRows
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

// scrollCandidate proposes the shift k by which the rows top..bottom-1 seem to have moved: the
// new row y holds what row y+k held (k > 0: the content moved up). It returns 0 when nothing
// suggests a move.
//
// A few rows that changed are looked for in the last frame: of each, the first cells that
// differ from what the terminal shows on that row are compared with the same columns of every
// other row. A shift that two of them agree on is worth counting. When those rows differ from
// the terminal's in only a few cells (a counter ticking in every row), there is too little to
// save and nothing is proposed.
func (d *DiffRenderer) scrollCandidate(top, bottom int) int {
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
		// The probe of this quarter of the band is one of its first two rows, if it changed.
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
	// Going by the probes, are there two rows' worth of cells to write in the band at all?
	if probes < 2 || differing*n/probes < 2*w {
		return 0
	}
	best, bestVotes := 0, uint8(1)
	for i, v := range votes {
		k := i - maxK
		if v > bestVotes || (v == bestVotes && best != 0 && abs(k) < abs(best)) {
			best, bestVotes = k, v
		}
	}
	return best
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// cellsDiffering counts the cells in which two rows differ, looking at every stride-th column.
func cellsDiffering(a, b []Cell, stride int) int32 {
	n := int32(0)
	for x := 0; x < len(a); x += stride {
		if !sameCell(&a[x], &b[x]) {
			n++
		}
	}
	return n
}

// appendScrollBand scrolls part of the dirty rows top..bottom-1 when that saves writing cells,
// and returns the number of rows it moved.
func (d *DiffRenderer) appendScrollBand(buf []byte, top, bottom int) ([]byte, int) {
	k := d.scrollCandidate(top, bottom)
	if k == 0 {
		return buf, 0
	}
	w, n := d.Back.Width, bottom-top
	if cap(d.scrollCost) < 2*n {
		d.scrollCost = make([]int32, 2*n)
	}
	inPlace, shifted := d.scrollCost[:n], d.scrollCost[n:2*n]
	// The decision is an estimate, so on a wide screen it is made from a sample of the columns
	// (about 64 of them): cells are counted in units of one sampled column.
	stride := max(1, w/64)
	sampled := int32((w + stride - 1) / stride)

	// What every row costs where it is, and with the row k lines away moved under it. The rows
	// that get cheaper are the ones to move: first..last.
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

	// The terminal's margins go around the moved rows and the k rows they vacate, which come
	// back blank: below the moved rows when they move up, above them when they move down.
	regionTop, regionBottom := first, last+k
	blankTop, blankBottom := last+1, last+k
	if k < 0 {
		regionTop, regionBottom = first+k, last
		blankTop, blankBottom = first+k, first-1
	}
	blank := Cell{Rune: ' ', Width: 1, FG: style.Default, BG: style.Default}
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
	// Worth it when it saves a row's worth of cells and a quarter of the writing.
	if before-after < sampled || after*4 > before*3 {
		return buf, 0
	}

	// Lines that scroll in are erased with the current background: make that the default one.
	buf = append(buf, SeqResetSGR...)
	buf = appendCSI(buf, regionTop+1, regionBottom+1, 'r')
	buf = d.appendMove(buf, regionTop+1, 1)
	if k > 0 {
		buf = appendCSI(buf, k, 0, 'M')
	} else {
		buf = appendCSI(buf, -k, 0, 'L')
	}
	buf = append(buf, "\x1b[r"...)

	// The same on the model of the terminal's screen.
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

// appendCSI appends "CSI a ; b final", or "CSI a final" when b is 0.
func appendCSI(buf []byte, a, b int, final byte) []byte {
	buf = append(buf, 0x1b, '[')
	buf = strconv.AppendInt(buf, int64(a), 10)
	if b != 0 {
		buf = append(buf, ';')
		buf = strconv.AppendInt(buf, int64(b), 10)
	}
	return append(buf, final)
}
