package editor

import (
	"unicode"
	"unicode/utf8"

	"github.com/nickheyer/matrix/term"
)

// WrapSegment describes one visual row produced by soft-wrapping a single logical document line.
type WrapSegment struct {
	Line        int // 0-based logical document line
	SegIdx      int // 0-based segment index within Line
	StartRune   int // Inclusive rune column in logical line
	EndRune     int // Exclusive rune column in logical line
	StartByte   int // Inclusive byte offset in logical line
	EndByte     int // Exclusive byte offset in logical line
	VisualWidth int // Display width in terminal cells
}

// RuneVisualWidth returns the terminal cell width of the single rune r starting at visual column col
// (tabs expand to the next tab stop; zero-width runes occupy a 1-cell placeholder). Text containing
// multi-rune grapheme clusters must be measured with [VisualColOfRune] / [WrapLine] instead.
func RuneVisualWidth(r rune, col, tabSize int) int {
	if r == '\t' {
		if tabSize <= 0 {
			tabSize = 4
		}
		rem := tabSize - (col % tabSize)
		if rem <= 0 {
			rem = tabSize
		}
		return rem
	}
	if r < 0x7f {
		return 1
	}
	w := term.StringWidth(string(r))
	if w < 1 {
		return 1
	}
	return w
}

// VisualColOfRune maps a 0-based rune column in lineText to its terminal visual column, expanding
// tabs and measuring whole grapheme clusters (CJK, emoji ZWJ sequences, combining marks). A rune
// column inside a cluster maps to the column where that cluster starts.
func VisualColOfRune(lineText string, runeCol, tabSize int) int {
	if runeCol <= 0 {
		return 0
	}
	it := newGraphemeIter(lineText, tabSize)
	for it.next() {
		if it.runeIdx+it.runes > runeCol {
			return it.col
		}
	}
	return it.nextCol
}

// RuneColAtVisualCol maps a terminal visual column in lineText back to the rune column of the start
// of the grapheme cluster covering that cell (or the line's rune count past the end).
func RuneColAtVisualCol(lineText string, targetVisCol, tabSize int) int {
	if targetVisCol <= 0 {
		return 0
	}
	it := newGraphemeIter(lineText, tabSize)
	for it.next() {
		if it.col+it.width > targetVisCol {
			return it.runeIdx
		}
	}
	return it.nextRune
}

// WrapLine lazily splits a single logical line into visual segments fitting within maxWidth cells,
// preferring whitespace boundaries while gracefully breaking long tokens and expanding tabs.
// Segments always start and end on grapheme cluster boundaries.
func WrapLine(lineIdx int, text string, maxWidth, tabSize int) []WrapSegment {
	if maxWidth <= 0 || text == "" {
		return []WrapSegment{{Line: lineIdx}}
	}
	if tabSize <= 0 {
		tabSize = 4
	}

	var segs []WrapSegment
	emit := func(startByte, startRune, endByte, endRune, width int) {
		segs = append(segs, WrapSegment{
			Line:        lineIdx,
			SegIdx:      len(segs),
			StartRune:   startRune,
			EndRune:     endRune,
			StartByte:   startByte,
			EndByte:     endByte,
			VisualWidth: width,
		})
	}

	segStartByte, segStartRune := 0, 0
	curW := 0 // width of text[segStartByte:it.start] laid out from column 0
	lastSpaceEndByte, lastSpaceEndRune, lastSpaceWidth := -1, -1, 0

	it := newGraphemeIter(text, tabSize)
	for it.next() {
		// Column-relative width of this cluster inside the current segment (tabs depend on it).
		w := it.width
		if it.end-it.start == 1 && text[it.start] == '\t' {
			w = tabCells(curW, tabSize)
		}
		if curW > 0 && curW+w > maxWidth {
			if lastSpaceEndByte > segStartByte {
				emit(segStartByte, segStartRune, lastSpaceEndByte, lastSpaceEndRune, lastSpaceWidth)
				segStartByte, segStartRune = lastSpaceEndByte, lastSpaceEndRune
				// The carried-over tail contains no whitespace (so no tabs): re-measure it from column 0.
				curW = visualWidth(text[segStartByte:it.start], tabSize)
				lastSpaceEndByte, lastSpaceEndRune, lastSpaceWidth = -1, -1, 0
				if it.end-it.start == 1 && text[it.start] == '\t' {
					w = tabCells(curW, tabSize)
				}
				if curW > 0 && curW+w > maxWidth {
					emit(segStartByte, segStartRune, it.start, it.runeIdx, curW)
					segStartByte, segStartRune = it.start, it.runeIdx
					curW = 0
					if it.end-it.start == 1 && text[it.start] == '\t' {
						w = tabCells(0, tabSize)
					}
				}
			} else {
				emit(segStartByte, segStartRune, it.start, it.runeIdx, curW)
				segStartByte, segStartRune = it.start, it.runeIdx
				curW = 0
				lastSpaceEndByte, lastSpaceEndRune, lastSpaceWidth = -1, -1, 0
				if it.end-it.start == 1 && text[it.start] == '\t' {
					w = tabCells(0, tabSize)
				}
			}
		}
		curW += w
		if r, _ := utf8.DecodeRuneInString(text[it.start:]); unicode.IsSpace(r) {
			lastSpaceEndByte = it.end
			lastSpaceEndRune = it.nextRune
			lastSpaceWidth = curW
		}
	}
	emit(segStartByte, segStartRune, len(text), it.nextRune, curW)
	return segs
}

// SegmentForRuneCol returns the WrapSegment index and visual column within that segment for runeCol.
func SegmentForRuneCol(text string, segs []WrapSegment, runeCol, tabSize int) (segIdx, visCol int) {
	if len(segs) == 0 {
		return 0, 0
	}
	for i, seg := range segs {
		isLast := i == len(segs)-1
		if runeCol < seg.EndRune || (isLast && runeCol <= seg.EndRune) {
			localCol := max(0, runeCol-seg.StartRune)
			return i, VisualColOfRune(text[seg.StartByte:seg.EndByte], localCol, tabSize)
		}
	}
	last := segs[len(segs)-1]
	return len(segs) - 1, last.VisualWidth
}
