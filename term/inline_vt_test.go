package term

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// scrollVT is a small model of a terminal's normal screen for inline-rendering tests: a grid
// with a scrollback, line feeds that scroll at the bottom row, relative and absolute cursor
// movement, erase functions, and save/restore cursor. It records whether a stream used absolute
// cursor addressing or entered the alternate screen, which an inline frame must never do.
type scrollVT struct {
	w, h        int
	rows        [][]rune
	scrollback  []string
	x, y        int
	savedX      int
	savedY      int
	cursorShown bool
	usedCUP     bool
	usedAlt     bool
	mouseOn     bool
}

func newScrollVT(w, h int) *scrollVT {
	vt := &scrollVT{w: w, h: h, cursorShown: true}
	for i := 0; i < h; i++ {
		vt.rows = append(vt.rows, vt.blankRow())
	}
	return vt
}

func (vt *scrollVT) blankRow() []rune {
	r := make([]rune, vt.w)
	for i := range r {
		r[i] = ' '
	}
	return r
}

// typeLine prints s at the cursor followed by CR LF, the way a shell's output arrives.
func (vt *scrollVT) typeLine(s string) {
	_, _ = vt.Write([]byte(s + "\r\n"))
}

func (vt *scrollVT) line(y int) string { return strings.TrimRight(string(vt.rows[y]), " ") }

func (vt *scrollVT) screen() []string {
	out := make([]string, vt.h)
	for y := range out {
		out[y] = vt.line(y)
	}
	return out
}

func (vt *scrollVT) lineFeed() {
	if vt.y < vt.h-1 {
		vt.y++
		return
	}
	vt.scrollback = append(vt.scrollback, vt.line(0))
	copy(vt.rows, vt.rows[1:])
	vt.rows[vt.h-1] = vt.blankRow()
}

func (vt *scrollVT) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		c := p[0]
		switch {
		case c == 0x1b:
			p = vt.escape(p)
		case c == '\r':
			vt.x = 0
			p = p[1:]
		case c == '\n':
			vt.lineFeed()
			p = p[1:]
		case c < 0x20:
			p = p[1:]
		default:
			r, sz := utf8.DecodeRune(p)
			if vt.x >= vt.w {
				vt.x = 0
				vt.lineFeed()
			}
			vt.rows[vt.y][vt.x] = r
			vt.x++
			p = p[sz:]
		}
	}
	return n, nil
}

func (vt *scrollVT) escape(p []byte) []byte {
	if len(p) < 2 {
		return nil
	}
	switch p[1] {
	case '7':
		vt.savedX, vt.savedY = vt.x, vt.y
		return p[2:]
	case '8':
		vt.x, vt.y = vt.savedX, vt.savedY
		return p[2:]
	case ']', 'P', '_':
		// String sequence: skip to BEL or ST.
		for i := 2; i < len(p); i++ {
			if p[i] == 0x07 {
				return p[i+1:]
			}
			if p[i] == 0x1b && i+1 < len(p) && p[i+1] == '\\' {
				return p[i+2:]
			}
		}
		return nil
	case '[':
	default:
		return p[2:]
	}
	i := 2
	for i < len(p) && (p[i] < 0x40 || p[i] > 0x7e) {
		i++
	}
	if i >= len(p) {
		return nil
	}
	params, final := string(p[2:i]), p[i]
	num := func(def int) int {
		if v, err := strconv.Atoi(strings.SplitN(params, ";", 2)[0]); err == nil {
			return v
		}
		return def
	}
	switch final {
	case 'A':
		vt.y = max(0, vt.y-num(1))
	case 'B':
		vt.y = min(vt.h-1, vt.y+num(1))
	case 'C':
		vt.x = min(vt.w-1, vt.x+max(1, num(1)))
	case 'G':
		vt.x = min(vt.w-1, max(0, num(1)-1))
	case 'H', 'f':
		vt.usedCUP = true
		parts := strings.SplitN(params, ";", 2)
		row, col := 1, 1
		if v, err := strconv.Atoi(parts[0]); err == nil {
			row = v
		}
		if len(parts) > 1 {
			if v, err := strconv.Atoi(parts[1]); err == nil {
				col = v
			}
		}
		vt.y, vt.x = min(vt.h-1, max(0, row-1)), min(vt.w-1, max(0, col-1))
	case 'J':
		if num(0) == 0 {
			for x := vt.x; x < vt.w; x++ {
				vt.rows[vt.y][x] = ' '
			}
			for y := vt.y + 1; y < vt.h; y++ {
				vt.rows[y] = vt.blankRow()
			}
		} else {
			for y := range vt.rows {
				vt.rows[y] = vt.blankRow()
			}
		}
	case 'K':
		from := vt.x
		if num(0) == 2 {
			from = 0
		}
		for x := from; x < vt.w; x++ {
			vt.rows[vt.y][x] = ' '
		}
	case 'h', 'l':
		on := final == 'h'
		switch params {
		case "?25":
			vt.cursorShown = on
		case "?1049", "?47", "?1047":
			vt.usedAlt = vt.usedAlt || on
		}
		if strings.HasPrefix(params, "?100") && params != "?1004" {
			vt.mouseOn = vt.mouseOn || on
		}
	}
	return p[i+1:]
}
