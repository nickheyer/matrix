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

// RuneVisualWidth returns the terminal cell width of r starting at visual column col.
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

// VisualColOfRune maps a 0-based rune column in lineText to its terminal visual column (expanding tabs & CJK).
func VisualColOfRune(lineText string, runeCol, tabSize int) int {
	col := 0
	rIdx := 0
	for _, r := range lineText {
		if rIdx >= runeCol {
			break
		}
		col += RuneVisualWidth(r, col, tabSize)
		rIdx++
	}
	return col
}

// RuneColAtVisualCol maps a terminal visual column in lineText back to the closest 0-based rune column.
func RuneColAtVisualCol(lineText string, targetVisCol, tabSize int) int {
	if targetVisCol <= 0 {
		return 0
	}
	col := 0
	rIdx := 0
	for _, r := range lineText {
		w := RuneVisualWidth(r, col, tabSize)
		if col+w > targetVisCol {
			return rIdx
		}
		col += w
		rIdx++
	}
	return rIdx
}

// WrapLine lazily splits a single logical line into visual segments fitting within maxWidth cells,
// preferring whitespace boundaries while gracefully breaking long tokens and expanding tabs.
func WrapLine(lineIdx int, text string, maxWidth, tabSize int) []WrapSegment {
	if maxWidth <= 0 || text == "" {
		return []WrapSegment{{Line: lineIdx}}
	}
	if tabSize <= 0 {
		tabSize = 4
	}

	var segs []WrapSegment
	segStartByte := 0
	segStartRune := 0
	curW := 0
	runeIdx := 0

	lastSpaceEndByte := -1
	lastSpaceEndRune := -1
	lastSpaceWidth := 0

	for byteIdx := 0; byteIdx < len(text); {
		r, sz := utf8.DecodeRuneInString(text[byteIdx:])
		w := RuneVisualWidth(r, curW, tabSize)

		if curW > 0 && curW+w > maxWidth {
			if lastSpaceEndByte > segStartByte {
				segs = append(segs, WrapSegment{
					Line:        lineIdx,
					SegIdx:      len(segs),
					StartRune:   segStartRune,
					EndRune:     lastSpaceEndRune,
					StartByte:   segStartByte,
					EndByte:     lastSpaceEndByte,
					VisualWidth: lastSpaceWidth,
				})
				segStartByte = lastSpaceEndByte
				segStartRune = lastSpaceEndRune
				// Recompute width from segStartByte to current byteIdx.
				curW = 0
				for b := segStartByte; b < byteIdx; {
					pr, psz := utf8.DecodeRuneInString(text[b:])
					curW += RuneVisualWidth(pr, curW, tabSize)
					b += psz
				}
				lastSpaceEndByte = -1
				lastSpaceEndRune = -1
				lastSpaceWidth = 0
				// Recompute width of current rune at the new column!
				w = RuneVisualWidth(r, curW, tabSize)
				if curW > 0 && curW+w > maxWidth {
					segs = append(segs, WrapSegment{
						Line:        lineIdx,
						SegIdx:      len(segs),
						StartRune:   segStartRune,
						EndRune:     runeIdx,
						StartByte:   segStartByte,
						EndByte:     byteIdx,
						VisualWidth: curW,
					})
					segStartByte = byteIdx
					segStartRune = runeIdx
					curW = 0
					w = RuneVisualWidth(r, 0, tabSize)
				}
			} else {
				segs = append(segs, WrapSegment{
					Line:        lineIdx,
					SegIdx:      len(segs),
					StartRune:   segStartRune,
					EndRune:     runeIdx,
					StartByte:   segStartByte,
					EndByte:     byteIdx,
					VisualWidth: curW,
				})
				segStartByte = byteIdx
				segStartRune = runeIdx
				curW = 0
				lastSpaceEndByte = -1
				lastSpaceEndRune = -1
				lastSpaceWidth = 0
				w = RuneVisualWidth(r, 0, tabSize)
			}
		}

		curW += w
		byteIdx += sz
		runeIdx++
		if unicode.IsSpace(r) {
			lastSpaceEndByte = byteIdx
			lastSpaceEndRune = runeIdx
			lastSpaceWidth = curW
		}
	}

	segs = append(segs, WrapSegment{
		Line:        lineIdx,
		SegIdx:      len(segs),
		StartRune:   segStartRune,
		EndRune:     runeIdx,
		StartByte:   segStartByte,
		EndByte:     len(text),
		VisualWidth: curW,
	})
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
