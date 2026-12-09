package term

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nickheyer/matrix/style"
	"github.com/rivo/uniseg"
)

// testVT is a deliberately small model of a modern terminal (xterm / kitty / ghostty / wezterm
// semantics) used to prove what a byte stream written by DiffRenderer actually puts on screen:
// cursor addressing, pending wrap, SGR state (including colon sub-parameters), wide glyphs that
// erase both halves when either is overwritten, OSC 8 hyperlinks, cursor visibility/shape, and a
// record of every control function a stream executes outside the sequences the model handles.
type testVT struct {
	w, h          int
	cells         []vtCell
	x, y          int
	wrapPending   bool
	pen           vtCell
	cursorVisible bool
	cursorShape   int // DECSCUSR Ps; -1 = never set
	marginTop     int // DECSTBM scroll margins, as row indexes; marginBottom 0 = the last row
	marginBottom  int
	controls      []rune
	oscs          []string
	title         string
}

type vtColor struct {
	kind    uint8 // 0 = terminal default, 1 = RGB, 2 = palette
	r, g, b uint8
	idx     uint8
}

type vtCell struct {
	s      string // Grapheme ("" for the right half of a wide glyph)
	w      int    // 1, 2, or 0 for the right half of a wide glyph
	fg, bg vtColor
	ul     vtColor
	attrs  style.TextAttr
	link   string
}

func newTestVT(w, h int) *testVT {
	vt := &testVT{w: w, h: h, cells: make([]vtCell, w*h), cursorVisible: true, cursorShape: -1}
	for i := range vt.cells {
		vt.cells[i] = vtCell{s: " ", w: 1}
	}
	return vt
}

func (vt *testVT) at(x, y int) vtCell { return vt.cells[y*vt.w+x] }

func (vt *testVT) blank(i int) {
	vt.cells[i] = vtCell{s: " ", w: 1}
}

func (vt *testVT) Write(p []byte) (int, error) {
	vt.feed(p)
	return len(p), nil
}

func (vt *testVT) feed(p []byte) {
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

func (vt *testVT) lineFeed() {
	vt.wrapPending = false
	if vt.y < vt.h-1 {
		vt.y++
		return
	}
	copy(vt.cells, vt.cells[vt.w:])
	for i := len(vt.cells) - vt.w; i < len(vt.cells); i++ {
		vt.blank(i)
	}
}

// eraseOverlap blanks every wide glyph that overlaps column x of the cursor row.
func (vt *testVT) eraseOverlap(x int) {
	row := vt.y * vt.w
	c := vt.cells[row+x]
	switch {
	case c.w == 0 && x > 0:
		vt.blank(row + x - 1)
		vt.blank(row + x)
	case c.w == 2 && x+1 < vt.w:
		vt.blank(row + x)
		vt.blank(row + x + 1)
	}
}

func (vt *testVT) print(cluster string, width int) {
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

// escape consumes one escape sequence starting at p[i] (ESC) and returns the next index.
func (vt *testVT) escape(p []byte, i int) int {
	if i+1 >= len(p) {
		return len(p)
	}
	switch p[i+1] {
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

func (vt *testVT) osc(payload string) {
	vt.oscs = append(vt.oscs, payload)
	switch {
	case strings.HasPrefix(payload, "8;"):
		rest := payload[2:]
		if k := strings.IndexByte(rest, ';'); k >= 0 {
			vt.pen.link = rest[k+1:]
		}
	case strings.HasPrefix(payload, "0;"), strings.HasPrefix(payload, "2;"):
		vt.title = payload[2:]
	}
}

func (vt *testVT) csi(params string, final byte) {
	switch final {
	case 'H', 'f':
		row, col := 1, 1
		parts := strings.Split(params, ";")
		if len(parts) > 0 && parts[0] != "" {
			row, _ = strconv.Atoi(parts[0])
		}
		if len(parts) > 1 && parts[1] != "" {
			col, _ = strconv.Atoi(parts[1])
		}
		vt.y = min(max(row, 1), vt.h) - 1
		vt.x = min(max(col, 1), vt.w) - 1
		vt.wrapPending = false
	case 'C':
		n := 1
		if params != "" {
			n, _ = strconv.Atoi(params)
		}
		vt.x = min(vt.x+max(n, 1), vt.w-1)
		vt.wrapPending = false
	case 'r':
		// DECSTBM: set the scroll margins (none given: the whole screen) and home the cursor.
		top, bottom := 1, vt.h
		parts := strings.Split(params, ";")
		if len(parts) > 0 && parts[0] != "" {
			top, _ = strconv.Atoi(parts[0])
		}
		if len(parts) > 1 && parts[1] != "" {
			bottom, _ = strconv.Atoi(parts[1])
		}
		if top >= 1 && bottom <= vt.h && top < bottom {
			vt.marginTop, vt.marginBottom = top-1, bottom-1
			vt.x, vt.y, vt.wrapPending = 0, 0, false
		}
	case 'L', 'M':
		// IL / DL: insert or delete lines at the cursor row, moving the lines below it down or
		// up as far as the bottom margin. Outside the margins they do nothing. Lines that come
		// in are erased with the pen's background.
		n := 1
		if params != "" {
			n, _ = strconv.Atoi(params)
		}
		bottom := vt.marginBottom
		if bottom == 0 {
			bottom = vt.h - 1
		}
		if vt.y < vt.marginTop || vt.y > bottom {
			break
		}
		n = min(max(n, 1), bottom-vt.y+1)
		row := func(y int) []vtCell { return vt.cells[y*vt.w : (y+1)*vt.w] }
		erase := func(y int) {
			for x := range row(y) {
				row(y)[x] = vtCell{s: " ", w: 1, bg: vt.pen.bg}
			}
		}
		if final == 'M' {
			for y := vt.y; y+n <= bottom; y++ {
				copy(row(y), row(y+n))
			}
			for y := bottom - n + 1; y <= bottom; y++ {
				erase(y)
			}
		} else {
			for y := bottom; y-n >= vt.y; y-- {
				copy(row(y), row(y-n))
			}
			for y := vt.y; y < vt.y+n; y++ {
				erase(y)
			}
		}
		vt.x, vt.wrapPending = 0, false
	case 'm':
		vt.sgr(params)
	case 'h', 'l':
		if params == "?25" {
			vt.cursorVisible = final == 'h'
		}
	case 'q':
		if strings.HasSuffix(params, " ") {
			vt.cursorShape, _ = strconv.Atoi(strings.TrimSuffix(params, " "))
			if params == " " {
				vt.cursorShape = 0
			}
		}
	}
}

func vtParseColor(fields []string) (vtColor, int) {
	// fields[0] is the selector (2 or 5) and the rest are its arguments.
	if len(fields) == 0 {
		return vtColor{}, 0
	}
	switch fields[0] {
	case "5":
		if len(fields) < 2 {
			return vtColor{}, len(fields)
		}
		n, _ := strconv.Atoi(fields[1])
		return vtColor{kind: 2, idx: uint8(n)}, 2
	case "2":
		if len(fields) < 4 {
			return vtColor{}, len(fields)
		}
		r, _ := strconv.Atoi(fields[1])
		g, _ := strconv.Atoi(fields[2])
		b, _ := strconv.Atoi(fields[3])
		return vtColor{kind: 1, r: uint8(r), g: uint8(g), b: uint8(b)}, 4
	}
	return vtColor{}, 1
}

func (vt *testVT) sgr(params string) {
	if params == "" {
		params = "0"
	}
	parts := strings.Split(params, ";")
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		if strings.Contains(p, ":") {
			sub := strings.Split(p, ":")
			switch sub[0] {
			case "4":
				vt.pen.attrs &^= style.AttrUnderline | style.AttrCurlyUnderline | style.AttrDottedUnderline | style.AttrDashedUnderline
				switch sub[1] {
				case "1":
					vt.pen.attrs |= style.AttrUnderline
				case "3":
					vt.pen.attrs |= style.AttrCurlyUnderline
				case "4":
					vt.pen.attrs |= style.AttrDottedUnderline
				case "5":
					vt.pen.attrs |= style.AttrDashedUnderline
				}
			case "38", "48", "58":
				args := sub[1:]
				if len(args) > 0 && args[0] == "2" && len(args) == 5 {
					args = append([]string{"2"}, args[2:]...) // drop the colour-space id
				}
				c, _ := vtParseColor(args)
				switch sub[0] {
				case "38":
					vt.pen.fg = c
				case "48":
					vt.pen.bg = c
				default:
					vt.pen.ul = c
				}
			}
			continue
		}
		n, _ := strconv.Atoi(p)
		switch {
		case n == 0:
			link := vt.pen.link
			vt.pen = vtCell{link: link}
		case n == 1:
			vt.pen.attrs |= style.AttrBold
		case n == 2:
			vt.pen.attrs |= style.AttrDim
		case n == 3:
			vt.pen.attrs |= style.AttrItalic
		case n == 4:
			vt.pen.attrs |= style.AttrUnderline
		case n == 5:
			vt.pen.attrs |= style.AttrBlink
		case n == 7:
			vt.pen.attrs |= style.AttrReverse
		case n == 9:
			vt.pen.attrs |= style.AttrStrikethrough
		case n == 22:
			vt.pen.attrs &^= style.AttrBold | style.AttrDim
		case n == 23:
			vt.pen.attrs &^= style.AttrItalic
		case n == 24:
			vt.pen.attrs &^= style.AttrUnderline | style.AttrCurlyUnderline | style.AttrDottedUnderline | style.AttrDashedUnderline
		case n == 25:
			vt.pen.attrs &^= style.AttrBlink
		case n == 27:
			vt.pen.attrs &^= style.AttrReverse
		case n == 29:
			vt.pen.attrs &^= style.AttrStrikethrough
		case n == 39:
			vt.pen.fg = vtColor{}
		case n == 49:
			vt.pen.bg = vtColor{}
		case n == 59:
			vt.pen.ul = vtColor{}
		case n >= 30 && n <= 37:
			vt.pen.fg = vtColor{kind: 2, idx: uint8(n - 30)}
		case n >= 90 && n <= 97:
			vt.pen.fg = vtColor{kind: 2, idx: uint8(n - 90 + 8)}
		case n >= 40 && n <= 47:
			vt.pen.bg = vtColor{kind: 2, idx: uint8(n - 40)}
		case n >= 100 && n <= 107:
			vt.pen.bg = vtColor{kind: 2, idx: uint8(n - 100 + 8)}
		case n == 38 || n == 48 || n == 58:
			c, used := vtParseColor(parts[i+1:])
			i += used
			switch n {
			case 38:
				vt.pen.fg = c
			case 48:
				vt.pen.bg = c
			default:
				vt.pen.ul = c
			}
		}
	}
}

// vtExpectColor converts a buffer colour to what a TrueColor terminal shows for it.
func vtExpectColor(c style.Color) vtColor {
	switch c.Kind {
	case style.ColorRGB:
		return vtColor{kind: 1, r: c.R, g: c.G, b: c.B}
	case style.ColorANSI256, style.ColorANSI16:
		return vtColor{kind: 2, idx: c.Index}
	default:
		return vtColor{}
	}
}

func cellGlyph(c Cell) string {
	switch {
	case c.Grapheme != "":
		return c.Grapheme
	case c.Rune == 0:
		return " "
	default:
		return string(c.Rune)
	}
}

// requireScreenMatches fails t unless every glyph cell of buf is shown by vt with the same text,
// width, background, and (wherever the foreground is visible) foreground and attributes.
func requireScreenMatches(t *testing.T, vt *testVT, buf *Buffer) {
	t.Helper()
	for y := 0; y < buf.Height; y++ {
		for x := 0; x < buf.Width; x++ {
			want := buf.Cells[y*buf.Width+x]
			if want.Width == 0 {
				if x == 0 || buf.Cells[y*buf.Width+x-1].Width != 2 {
					t.Fatalf("cell (%d,%d) is the right half of a wide glyph whose left half is gone", x, y)
				}
				continue
			}
			if want.Width == 2 && (x+1 >= buf.Width || buf.Cells[y*buf.Width+x+1].Width != 0) {
				t.Fatalf("cell (%d,%d) is the left half of a wide glyph whose right half is gone", x, y)
			}
			got := vt.at(x, y)
			if got.s != cellGlyph(want) || got.w != int(want.Width) {
				t.Fatalf("cell (%d,%d): screen shows %q (w=%d), buffer holds %q (w=%d)\nscreen:\n%s",
					x, y, got.s, got.w, cellGlyph(want), want.Width, vt.text())
			}
			if got.bg != vtExpectColor(want.BG) {
				t.Fatalf("cell (%d,%d) %q: screen BG %+v, buffer BG %+v", x, y, got.s, got.bg, want.BG)
			}
			if got.s != " " && (got.fg != vtExpectColor(want.FG) || got.attrs != want.Attrs) {
				t.Fatalf("cell (%d,%d) %q: screen FG %+v attrs %b, buffer FG %+v attrs %b", x, y, got.s, got.fg, got.attrs, want.FG, want.Attrs)
			}
		}
	}
}

func (vt *testVT) text() string {
	var sb strings.Builder
	for y := 0; y < vt.h; y++ {
		for x := 0; x < vt.w; x++ {
			c := vt.at(x, y)
			if c.w == 0 {
				continue
			}
			sb.WriteString(c.s)
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

// flushTo encodes the next frame of dr and feeds it to vt.
func flushTo(t *testing.T, dr *DiffRenderer, vt *testVT, forceFull bool) []byte {
	t.Helper()
	out, _ := dr.DiffEncode(forceFull)
	cp := append([]byte(nil), out...)
	vt.feed(cp)
	return cp
}
