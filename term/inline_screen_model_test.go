package term

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// inlineVT models a terminal's normal screen (xterm semantics: autowrap with a pending-wrap flag,
// line feeds that scroll at the bottom row, relative and absolute cursor movement, erase
// functions with background colour erase, DECSC/DECRC) on top of testVT's cell, SGR, and wide
// glyph model. It counts how many lines scrolled off the top, so a test knows where an inline
// block that started on a given line is now, and it records any absolute cursor addressing.
type inlineVT struct {
	*testVT
	scrolled int
	history  []string
	usedCUP  bool
	usedAlt  bool
	saved    struct {
		x, y    int
		pending bool
		pen     vtCell
	}
	// keepBottom selects xterm's default resize behaviour instead of Konsole's.
	keepBottom bool
}

func newRVVT(w, h int) *inlineVT {
	return &inlineVT{testVT: newTestVT(w, h)}
}

func (vt *inlineVT) Write(p []byte) (int, error) {
	vt.feed(p)
	return len(p), nil
}

func (vt *inlineVT) typeLine(s string) { _, _ = vt.Write([]byte(s + "\r\n")) }

func (vt *inlineVT) row(y int) string {
	var sb strings.Builder
	for x := 0; x < vt.w; x++ {
		c := vt.at(x, y)
		if c.w == 0 {
			continue
		}
		sb.WriteString(c.s)
	}
	return strings.TrimRight(sb.String(), " ")
}

func (vt *inlineVT) feed(p []byte) {
	text := make([]byte, 0, 64)
	flush := func() {
		if len(text) == 0 {
			return
		}
		gr := uniseg.NewGraphemes(string(text))
		for gr.Next() {
			vt.print(gr.Str(), gr.Width())
		}
		text = text[:0]
	}
	for i := 0; i < len(p); {
		c := p[i]
		switch {
		case c == 0x1b:
			flush()
			i = vt.escape(p, i)
		case c < 0x20 || c == 0x7f:
			flush()
			switch c {
			case '\r':
				vt.x, vt.wrapPending = 0, false
			case '\n':
				vt.lineFeed()
			default:
				vt.controls = append(vt.controls, rune(c))
			}
			i++
		default:
			r, sz := utf8.DecodeRune(p[i:])
			if r >= 0x80 && r <= 0x9f {
				flush()
				vt.controls = append(vt.controls, r)
				i += sz
				continue
			}
			text = append(text, p[i:i+sz]...)
			i += sz
		}
	}
	flush()
}

func (vt *inlineVT) lineFeed() {
	vt.wrapPending = false
	if vt.y < vt.h-1 {
		vt.y++
		return
	}
	vt.scrollUp()
}

// scrollUp moves the screen up one line into the history; the cursor stays on its screen row.
func (vt *inlineVT) scrollUp() {
	vt.history = append(vt.history, vt.row(0))
	vt.scrolled++
	copy(vt.cells, vt.cells[vt.w:])
	for i := len(vt.cells) - vt.w; i < len(vt.cells); i++ {
		vt.blank(i)
	}
}

// resize changes the screen size the way Konsole's Screen::resizeImage does (without reflow):
// when the window gets shorter, lines are scrolled into the history only as far as needed to
// keep the cursor on screen, and the lines below the new bottom are dropped; a narrower window
// truncates every line, a wider or taller one adds blank cells.
func (vt *inlineVT) resize(w, h int) {
	if vt.keepBottom {
		vt.resizeKeepBottom(w, h)
		return
	}
	if vt.y > h-1 {
		n := vt.y - (h - 1)
		for i := 0; i < n; i++ {
			vt.scrollUp()
		}
		vt.y -= n
	}
	cells := make([]vtCell, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := vtCell{s: " ", w: 1}
			if y < vt.h && x < vt.w {
				c = vt.cells[y*vt.w+x]
			}
			cells[y*w+x] = c
		}
		if last := cells[y*w+w-1]; last.w == 2 {
			cells[y*w+w-1] = vtCell{s: " ", w: 1}
		}
	}
	vt.cells, vt.w, vt.h = cells, w, h
	vt.x, vt.wrapPending = min(vt.x, w-1), false
}

// resizeKeepBottom resizes the way xterm does with its default resizeGravity (SouthWest): the
// bottom line stays fixed, so a shorter window scrolls lines off the top into the history (the
// cursor moves up with its line, and stops at the top row if its line went into the history),
// and a taller one brings lines back from the history above.
func (vt *inlineVT) resizeKeepBottom(w, h int) {
	old := make([][]vtCell, 0, len(vt.history)+vt.h)
	for _, s := range vt.history {
		row := make([]vtCell, 0, vt.w)
		for _, r := range s {
			if uniseg.StringWidth(string(r)) == 2 {
				row = append(row, vtCell{s: string(r), w: 2}, vtCell{w: 0})
			} else {
				row = append(row, vtCell{s: string(r), w: 1})
			}
		}
		old = append(old, row)
	}
	for y := 0; y < vt.h; y++ {
		old = append(old, append([]vtCell(nil), vt.cells[y*vt.w:(y+1)*vt.w]...))
	}
	// The screen is the last h lines; whatever is above is history.
	first := max(0, len(old)-h)
	cursorAbs := len(vt.history) + vt.y
	vt.history = vt.history[:0]
	for _, row := range old[:first] {
		// Lines are cut to the new width wherever they are, like the ones on screen.
		var sb strings.Builder
		for x, c := range row {
			if x >= w || (c.w == 2 && x+1 >= w) {
				break
			}
			if c.w != 0 {
				sb.WriteString(c.s)
			}
		}
		vt.history = append(vt.history, strings.TrimRight(sb.String(), " "))
	}
	vt.scrolled = first
	cells := make([]vtCell, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := vtCell{s: " ", w: 1}
			if src := first + y; src < len(old) && x < len(old[src]) {
				c = old[src][x]
			}
			cells[y*w+x] = c
		}
		if last := cells[y*w+w-1]; last.w == 2 {
			cells[y*w+w-1] = vtCell{s: " ", w: 1}
		}
	}
	vt.cells, vt.w, vt.h = cells, w, h
	vt.y = max(0, cursorAbs-first)
	if vt.y > h-1 {
		vt.y = h - 1
	}
	vt.x, vt.wrapPending = min(vt.x, w-1), false
}

func (vt *inlineVT) print(cluster string, width int) {
	if width <= 0 {
		return
	}
	if vt.wrapPending {
		vt.x = 0
		vt.lineFeed()
	}
	if width == 2 && vt.x == vt.w-1 {
		vt.x = 0
		vt.lineFeed()
	}
	vt.eraseOverlap(vt.x)
	if width == 2 {
		vt.eraseOverlap(vt.x + 1)
	}
	row := vt.y * vt.w
	cell := vt.pen
	cell.s, cell.w = cluster, width
	vt.cells[row+vt.x] = cell
	if width == 2 {
		cont := vt.pen
		cont.s, cont.w = "", 0
		vt.cells[row+vt.x+1] = cont
	}
	vt.x += width
	if vt.x >= vt.w {
		vt.x = vt.w - 1
		vt.wrapPending = true
	}
}

func (vt *inlineVT) escape(p []byte, i int) int {
	if i+1 >= len(p) {
		return len(p)
	}
	switch p[i+1] {
	case '7':
		vt.saved.x, vt.saved.y, vt.saved.pending, vt.saved.pen = vt.x, vt.y, vt.wrapPending, vt.pen
		return i + 2
	case '8':
		vt.x, vt.y, vt.wrapPending, vt.pen = vt.saved.x, vt.saved.y, vt.saved.pending, vt.saved.pen
		return i + 2
	case '[':
		j := i + 2
		for j < len(p) && (p[j] < 0x40 || p[j] > 0x7e) {
			j++
		}
		if j >= len(p) {
			return len(p)
		}
		vt.csi(string(p[i+2:j]), p[j])
		return j + 1
	case ']', 'P', '_', '^', 'X':
		kind := p[i+1]
		j := i + 2
		for j < len(p) {
			if kind == ']' && p[j] == 0x07 {
				vt.osc(string(p[i+2 : j]))
				return j + 1
			}
			if p[j] == 0x1b && j+1 < len(p) && p[j+1] == '\\' {
				if kind == ']' {
					vt.osc(string(p[i+2 : j]))
				}
				return j + 2
			}
			j++
		}
		return len(p)
	default:
		return i + 2
	}
}

func (vt *inlineVT) csi(params string, final byte) {
	num := func(def int) int {
		if v, err := strconv.Atoi(strings.SplitN(params, ";", 2)[0]); err == nil && v > 0 {
			return v
		}
		return def
	}
	switch final {
	case 'A':
		vt.y = max(0, vt.y-num(1))
		vt.wrapPending = false
	case 'B':
		vt.y = min(vt.h-1, vt.y+num(1))
		vt.wrapPending = false
	case 'C':
		vt.x = min(vt.w-1, vt.x+num(1))
		vt.wrapPending = false
	case 'D':
		vt.x = max(0, vt.x-num(1))
		vt.wrapPending = false
	case 'G':
		vt.x = min(vt.w-1, num(1)-1)
		vt.wrapPending = false
	case 'H', 'f', 'd':
		vt.usedCUP = true
		vt.testVT.csi(params, 'H')
	case 'K':
		from, to := vt.x, vt.w
		switch params {
		case "1":
			from, to = 0, vt.x+1
		case "2":
			from = 0
		}
		vt.eraseCells(vt.y, from, to)
	case 'J':
		switch params {
		case "", "0":
			vt.eraseCells(vt.y, vt.x, vt.w)
			for y := vt.y + 1; y < vt.h; y++ {
				vt.eraseCells(y, 0, vt.w)
			}
		case "1":
			for y := 0; y < vt.y; y++ {
				vt.eraseCells(y, 0, vt.w)
			}
			vt.eraseCells(vt.y, 0, vt.x+1)
		default:
			for y := 0; y < vt.h; y++ {
				vt.eraseCells(y, 0, vt.w)
			}
		}
	case 'h', 'l':
		switch params {
		case "?1049", "?47", "?1047":
			vt.usedAlt = vt.usedAlt || final == 'h'
		}
		vt.testVT.csi(params, final)
	default:
		vt.testVT.csi(params, final)
	}
}

// eraseCells blanks cells [from, to) of row y with the current background (xterm's background
// colour erase), splitting any wide glyph cut by the range.
func (vt *inlineVT) eraseCells(y, from, to int) {
	from, to = max(0, from), min(vt.w, to)
	if from >= to {
		return
	}
	row := y * vt.w
	if from > 0 && vt.cells[row+from].w == 0 {
		vt.blank(row + from - 1)
	}
	if to < vt.w && vt.cells[row+to].w == 0 {
		vt.blank(row + to)
	}
	for x := from; x < to; x++ {
		vt.cells[row+x] = vtCell{s: " ", w: 1, bg: vt.pen.bg}
	}
}

// inlineBlock tracks where an inline block lives on an inlineVT: the absolute line (screen row plus
// lines scrolled off) its first row was started on, and the shell lines above it.
type inlineBlock struct {
	topAbs int
	shell  map[int]string
}

// startBlock records that the next inline frame starts a block on the cursor's line.
func startInlineBlock(vt *inlineVT) *inlineBlock {
	b := &inlineBlock{topAbs: vt.y + vt.scrolled, shell: map[int]string{}}
	for y := 0; y < vt.y; y++ {
		b.shell[y+vt.scrolled] = vt.row(y)
	}
	return b
}

// inlineCheck fails t unless the screen shows exactly what the renderer believes: the block's rows
// equal d.Front, the terminal cursor is on the block row d tracks, the lines above the block are
// the untouched shell output, the lines below it are blank, and no absolute addressing was used.
func inlineCheck(t *testing.T, vt *inlineVT, d *DiffRenderer, b *inlineBlock, step string) {
	t.Helper()
	top := b.topAbs - vt.scrolled
	dump := func() string {
		var sb strings.Builder
		for y := 0; y < vt.h; y++ {
			mark := "  "
			if y == vt.y {
				mark = "> "
			}
			sb.WriteString(mark)
			sb.WriteString(strconv.Itoa(y))
			sb.WriteString(" |")
			sb.WriteString(vt.row(y))
			sb.WriteString("|\n")
		}
		return sb.String()
	}
	if vt.usedCUP {
		t.Fatalf("%s: an inline frame used absolute cursor addressing", step)
	}
	if vt.usedAlt {
		t.Fatalf("%s: an inline frame entered the alternate screen", step)
	}
	if len(vt.controls) > 0 {
		t.Fatalf("%s: stray control characters %q", step, vt.controls)
	}
	if d.inlineRows != d.Front.Height {
		t.Fatalf("%s: renderer reserved %d rows for a %d-row frame", step, d.inlineRows, d.Front.Height)
	}
	if top < 0 || top+d.inlineRows > vt.h {
		t.Fatalf("%s: block rows [%d,%d) are not on a %d-row screen\n%s", step, top, top+d.inlineRows, vt.h, dump())
	}
	if want := top + d.inlineRow; vt.y != want {
		t.Fatalf("%s: terminal cursor on screen row %d (block row %d), renderer believes block row %d (screen row %d)\n%s",
			step, vt.y, vt.y-top, d.inlineRow, want, dump())
	}
	for y := 0; y < top; y++ {
		if want, ok := b.shell[y+vt.scrolled]; ok && vt.row(y) != want {
			t.Fatalf("%s: shell line on screen row %d changed: %q, want %q\n%s", step, y, vt.row(y), want, dump())
		}
	}
	for y := top + d.inlineRows; y < vt.h; y++ {
		if r := vt.row(y); r != "" {
			t.Fatalf("%s: screen row %d below the %d-row block is not blank: %q\n%s", step, y, d.inlineRows, r, dump())
		}
	}
	buf := d.Front
	for y := 0; y < buf.Height; y++ {
		for x := 0; x < buf.Width; x++ {
			want := buf.Cells[y*buf.Width+x]
			if want.Width == 0 {
				continue
			}
			got := vt.at(x, top+y)
			if want.Rune == '▀' && want.Grapheme == "" {
				// The renderer may send the lower half block with the colours swapped: what counts
				// is the colour of each half.
				wt, wb := bufferHalves(want)
				gt, gb := screenHalves(got)
				if wt != gt || wb != gb {
					t.Fatalf("%s: block cell (%d,%d): screen shows %q with halves %+v/%+v, renderer believes %+v/%+v\n%s",
						step, x, y, got.s, gt, gb, wt, wb, dump())
				}
				continue
			}
			if got.s != cellGlyph(want) || got.w != int(want.Width) {
				t.Fatalf("%s: block cell (%d,%d): screen shows %q (w=%d), renderer believes %q (w=%d)\n%s",
					step, x, y, got.s, got.w, cellGlyph(want), want.Width, dump())
			}
			if got.bg != vtExpectColor(want.BG) {
				t.Fatalf("%s: block cell (%d,%d) %q: screen BG %+v, renderer believes %+v\n%s", step, x, y, got.s, got.bg, want.BG, dump())
			}
			if got.s != " " && got.fg != vtExpectColor(want.FG) {
				t.Fatalf("%s: block cell (%d,%d) %q: screen FG %+v, renderer believes %+v\n%s", step, x, y, got.s, got.fg, want.FG, dump())
			}
		}
	}
	wantCursor := d.Cursor.Visible && d.Cursor.X >= 0 && d.Cursor.Y >= 0 && d.Cursor.X < buf.Width && d.Cursor.Y < buf.Height
	if wantCursor {
		if !vt.cursorVisible || vt.y != top+d.Cursor.Y || vt.x != d.Cursor.X {
			t.Fatalf("%s: hardware cursor shown=%v at screen (%d,%d), want shown at (%d,%d)\n%s",
				step, vt.cursorVisible, vt.x, vt.y, d.Cursor.X, top+d.Cursor.Y, dump())
		}
	} else if vt.cursorVisible {
		t.Fatalf("%s: hardware cursor visible although the frame hides it", step)
	}
}
