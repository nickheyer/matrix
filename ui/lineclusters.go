package ui

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// lineClusters is the grapheme-cluster segmentation of a single line of text: cluster i spans
// bytes [off[i], off[i+1]) and display columns [col[i], col[i+1]).
type lineClusters struct {
	off []int
	col []int
}

func segmentClusters(s string) lineClusters {
	if isPrintableASCII(s) {
		idx := make([]int, len(s)+1)
		for i := range idx {
			idx[i] = i
		}
		return lineClusters{off: idx, col: idx}
	}
	lc := lineClusters{off: make([]int, 1, len(s)+1), col: make([]int, 1, len(s)+1)}
	gr := uniseg.NewGraphemes(s)
	w := 0
	for gr.Next() {
		_, to := gr.Positions()
		w += gr.Width()
		lc.off = append(lc.off, to)
		lc.col = append(lc.col, w)
	}
	return lc
}

func isPrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func (lc lineClusters) count() int { return len(lc.off) - 1 }

// boundaryAtOrAfter returns the index of the first cluster boundary at or after byte b.
func (lc lineClusters) boundaryAtOrAfter(b int) int {
	return min(lc.count(), sort.SearchInts(lc.off, b))
}

// indexAtCol maps a display column to the nearest caret position (clusters split at their
// midpoint), never left of minIdx.
func (lc lineClusters) indexAtCol(col, minIdx int) int {
	n := lc.count()
	if col <= lc.col[minIdx] {
		return minIdx
	}
	if col >= lc.col[n] {
		return n
	}
	i := sort.SearchInts(lc.col, col+1) - 1
	if w := lc.col[i+1] - lc.col[i]; col-lc.col[i] >= (w+1)/2 {
		return i + 1
	}
	return i
}

func (lc lineClusters) isSpace(s string, i int) bool {
	r, _ := utf8.DecodeRuneInString(s[lc.off[i]:])
	return unicode.IsSpace(r)
}

func (lc lineClusters) prevWord(s string, pos int) int {
	for pos > 0 && lc.isSpace(s, pos-1) {
		pos--
	}
	for pos > 0 && !lc.isSpace(s, pos-1) {
		pos--
	}
	return pos
}

func (lc lineClusters) nextWord(s string, pos int) int {
	n := lc.count()
	for pos < n && !lc.isSpace(s, pos) {
		pos++
	}
	for pos < n && lc.isSpace(s, pos) {
		pos++
	}
	return pos
}

// sanitizeSingleLine prepares text for a single-line field: line breaks and tabs become
// spaces and all other C0/C1 control characters (ESC, NUL, ...) are dropped.
func sanitizeSingleLine(s string) string {
	clean := true
	for _, r := range s {
		if unicode.IsControl(r) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			sb.WriteByte(' ')
		case unicode.IsControl(r):
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}
