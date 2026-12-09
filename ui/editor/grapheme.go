package editor

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// graphemeIter walks a single line of text one extended grapheme cluster (UAX #29) at a time,
// tracking rune indices and terminal cell columns (tabs expanded relative to the iteration origin).
// Pure-ASCII runs take a branch-free fast path; everything else defers to uniseg.
type graphemeIter struct {
	s       string
	tabSize int
	state   int

	// Current cluster, valid after next() returns true.
	start, end int // byte range in s
	runeIdx    int // rune index of the cluster start
	runes      int // runes in the cluster
	col        int // cell column of the cluster start
	width      int // cells occupied on screen (>= 1)

	nextRune, nextCol int
}

func newGraphemeIter(s string, tabSize int) graphemeIter {
	if tabSize <= 0 {
		tabSize = 4
	}
	return graphemeIter{s: s, tabSize: tabSize, state: -1}
}

func (it *graphemeIter) next() bool {
	it.start = it.end
	if it.start >= len(it.s) {
		return false
	}
	it.runeIdx = it.nextRune
	it.col = it.nextCol
	rest := it.s[it.start:]
	if b := rest[0]; b < utf8.RuneSelf && (len(rest) == 1 || rest[1] < utf8.RuneSelf) {
		// ASCII followed by ASCII is always a cluster boundary (no CR exists in documents).
		it.end = it.start + 1
		it.runes = 1
		it.state = -1
		if b == '\t' {
			it.width = tabCells(it.col, it.tabSize)
		} else {
			it.width = 1
		}
	} else {
		cl, _, w, st := uniseg.FirstGraphemeClusterInString(rest, it.state)
		it.state = st
		it.end = it.start + len(cl)
		if len(cl) == 1 {
			it.runes = 1
		} else {
			it.runes = utf8.RuneCountInString(cl)
		}
		if cl == "\t" {
			it.width = tabCells(it.col, it.tabSize) // a tab before non-ASCII text: not capped at 2
		} else {
			it.width = clampCells(w)
		}
	}
	it.nextRune = it.runeIdx + it.runes
	it.nextCol = it.col + it.width
	return true
}

func (it *graphemeIter) text() string { return it.s[it.start:it.end] }

func tabCells(col, tabSize int) int {
	if tabSize <= 0 {
		tabSize = 4
	}
	return tabSize - col%tabSize
}

// clampCells maps a uniseg cluster width to the cells the editor paints for it: zero-width clusters
// (controls, lone combining marks, format characters) get a visible 1-cell placeholder, and the rare
// 3/4-cell dashes are capped to the 2 cells a terminal grid cell pair can represent.
func clampCells(w int) int {
	switch {
	case w <= 0:
		return 1
	case w > 2:
		return 2
	}
	return w
}

// clusterGlyph returns what to paint for a grapheme cluster: a single rune for single-rune clusters,
// or a grapheme string. Control characters (C0, DEL, C1) and zero-width clusters are replaced by
// visible placeholders so raw control bytes from document text never reach the terminal.
func clusterGlyph(cl string) (rune, string) {
	if len(cl) == 1 && cl[0] >= 0x20 && cl[0] < 0x7f {
		return rune(cl[0]), "" // printable ASCII fast path
	}
	r, sz := utf8.DecodeRuneInString(cl)
	switch {
	case r < 0x20:
		return 0x2400 + r, "" // ␀ … ␟
	case r == 0x7f:
		return 0x2421, "" // ␡
	case r >= 0x80 && r <= 0x9f:
		return utf8.RuneError, ""
	}
	if sz == len(cl) {
		if r == utf8.RuneError || uniseg.StringWidth(cl) == 0 {
			return utf8.RuneError, ""
		}
		return r, ""
	}
	g := cl
	if !utf8.ValidString(g) {
		g = strings.ToValidUTF8(g, "�")
	}
	if uniseg.StringWidth(g) == 0 {
		if unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc) {
			g = "◌" + g // dotted circle carrier for a lone combining sequence
		} else {
			return utf8.RuneError, ""
		}
	}
	r, _ = utf8.DecodeRuneInString(g)
	return r, g
}

// visualWidth returns the painted cell width of s (tabs expanded from column 0).
func visualWidth(s string, tabSize int) int {
	it := newGraphemeIter(s, tabSize)
	for it.next() {
	}
	return it.nextCol
}

// visualColAtByte returns the cell column of the grapheme cluster containing byte offset b of s
// (or the full width when b >= len(s)).
func visualColAtByte(s string, b, tabSize int) int {
	it := newGraphemeIter(s, tabSize)
	for it.next() {
		if it.end > b {
			return it.col
		}
	}
	return it.nextCol
}

// byteAtVisualCol returns the byte offset of the start of the grapheme cluster that covers cell
// column col of s (len(s) when col is past the end).
func byteAtVisualCol(s string, col, tabSize int) int {
	if col <= 0 {
		return 0
	}
	it := newGraphemeIter(s, tabSize)
	for it.next() {
		if it.col+it.width > col {
			return it.start
		}
	}
	return len(s)
}

// lastClusterStart returns the byte offset where the final grapheme cluster of s begins.
func lastClusterStart(s string) int {
	it := newGraphemeIter(s, 4)
	last := 0
	for it.next() {
		last = it.start
	}
	return last
}

// --- PieceTable grapheme navigation -------------------------------------------------------------

// nextGraphemeOffset returns the offset just past the grapheme cluster that starts at off.
func (pt *PieceTable) nextGraphemeOffset(off int) int {
	if off < 0 {
		off = 0
	}
	if off >= pt.totalBytes {
		return pt.totalBytes
	}
	for win := 64; ; win *= 4 {
		end := min(pt.totalBytes, off+win)
		s := pt.Slice(off, end)
		it := newGraphemeIter(s, 4)
		it.next()
		// The boundary decision needs the complete rune after the cluster; if the cluster runs into
		// the last UTFMax bytes of the window (which may end mid-rune) widen the window and retry.
		if end == pt.totalBytes || it.end+utf8.UTFMax <= len(s) {
			return off + it.end
		}
	}
}

// prevGraphemeOffset returns the start of the grapheme cluster that ends at (or contains) off-1.
func (pt *PieceTable) prevGraphemeOffset(off int) int {
	if off <= 0 {
		return 0
	}
	if off > pt.totalBytes {
		off = pt.totalBytes
	}
	const maxWin = 1024
	for win := 64; ; win *= 4 {
		start := max(0, off-win)
		s := pt.Slice(start, off)
		// Anchor segmentation at an offset that is certainly a cluster boundary: the document start,
		// just after '\n', or an ASCII byte preceded by an ASCII byte (no Prepend/Extend context).
		anchor := -1
		if start == 0 {
			anchor = 0
		}
		for p := len(s) - 1; p >= 1; p-- {
			if s[p-1] == '\n' || (s[p] < utf8.RuneSelf && s[p-1] < utf8.RuneSelf) {
				anchor = p
				break
			}
		}
		if anchor < 0 && start > 0 && win < maxWin {
			continue
		}
		if anchor < 0 {
			// No provable boundary nearby (e.g. a very long run of CJK or emoji): segment from the
			// first rune start in the window, which is exact for every script except pathological
			// kilobyte-long clusters.
			anchor = 0
			for anchor < len(s) && !utf8.RuneStart(s[anchor]) {
				anchor++
			}
			// Regional indicators pair up from the start of their run, so a window that begins inside
			// a run cannot tell which ones form flags: keep widening until the run starts inside it.
			if r, _ := utf8.DecodeRuneInString(s[anchor:]); start > 0 && r >= 0x1F1E6 && r <= 0x1F1FF {
				continue
			}
		}
		it := newGraphemeIter(s[anchor:], 4)
		prev := anchor
		for it.next() {
			if anchor+it.end >= len(s) {
				return start + anchor + it.start
			}
			prev = anchor + it.end
		}
		return start + prev
	}
}
