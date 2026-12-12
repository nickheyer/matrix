package utils

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/rivo/uniseg"
)

// VTColor is the resolved foreground, background, or underline color of a cell in a [VT].
type VTColor struct {
	Kind    uint8 // 0 = terminal default, 1 = RGB, 2 = palette
	R, G, B uint8
	Idx     uint8
}

// VTCell is one cell of a [VT] screen.
type VTCell struct {
	Str   string // Grapheme ("" for the right half of a wide glyph)
	W     int    // 1, 2, or 0 for the right half of a wide glyph
	FG    VTColor
	BG    VTColor
	UL    VTColor
	Attrs matrix.TextAttr
	Link  string
}

// VT is a terminal emulator that interprets the escape sequences a [matrix.Root] writes and keeps
// the resulting screen, so tests can assert what a user would actually see. It models both the
// alternate screen (absolute addressing, DECSTBM scroll margins, SGR, OSC 8 links, cursor shape)
// and a scrolling main screen for inline rendering (scrollback, relative motion, DECSC/DECRC).
type VT struct {
	W, H          int
	Cells         []VTCell
	X, Y          int
	WrapPending   bool
	Pen           VTCell
	CursorVisible bool
	CursorShape   int
	MarginTop     int
	MarginBottom  int
	Controls      []rune   // C0/C1 control characters the stream executed besides CR and LF
	OSCs          []string // payload of every OSC sequence received
	Title         string

	Scrolled   int      // rows scrolled off the top
	History    []string // text of the rows scrolled off the top
	UsedCUP    bool     // absolute cursor addressing was used
	UsedAlt    bool     // the alternate screen was entered
	KeepBottom bool     // Resize keeps the bottom rows in view (xterm) instead of the top (VTE)

	saved struct {
		x, y    int
		pending bool
		pen     VTCell
	}
}

// NewVT returns a blank w x h terminal with the cursor at the top-left corner.
func NewVT(w, h int) *VT {
	vt := &VT{W: w, H: h, Cells: make([]VTCell, w*h), CursorVisible: true, CursorShape: -1}
	for i := range vt.Cells {
		vt.Cells[i] = VTCell{Str: " ", W: 1}
	}
	return vt
}

// At returns the cell at column x, row y.
func (vt *VT) At(x, y int) VTCell { return vt.Cells[y*vt.W+x] }

func (vt *VT) blank(i int) {
	vt.Cells[i] = VTCell{Str: " ", W: 1}
}

// TypeLine prints s followed by a line break, the way a shell prints a line before the
// application starts.
func (vt *VT) TypeLine(s string) {
	vt.Feed(s + "\r\n")
}

// RowText returns the text of row y without trailing blanks.
func (vt *VT) RowText(y int) string {
	var sb strings.Builder
	for x := 0; x < vt.W; x++ {
		c := vt.At(x, y)
		if c.W == 0 {
			continue
		}
		sb.WriteString(c.Str)
	}
	return strings.TrimRight(sb.String(), " ")
}

// Text returns every row of the screen, each terminated by a newline.
func (vt *VT) Text() string {
	var sb strings.Builder
	for y := 0; y < vt.H; y++ {
		for x := 0; x < vt.W; x++ {
			c := vt.At(x, y)
			if c.W == 0 {
				continue
			}
			sb.WriteString(c.Str)
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

// Feed interprets terminal output.
func (vt *VT) Feed(raw string) {
	p := []byte(raw)
	text := make([]byte, 0, 64)
	flush := func() {
		if len(text) == 0 {
			return
		}
		gr := uniseg.NewGraphemes(string(text))
		for gr.Next() {
			vt.printCluster(gr.Str(), gr.Width())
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
				vt.X, vt.WrapPending = 0, false
			case '\n':
				vt.lineFeed()
			default:
				vt.Controls = append(vt.Controls, rune(c))
			}
			i++
		default:
			r, sz := utf8.DecodeRune(p[i:])
			if r >= 0x80 && r <= 0x9f {
				flush()
				vt.Controls = append(vt.Controls, r)
				i += sz
				continue
			}
			text = append(text, p[i:i+sz]...)
			i += sz
		}
	}
	flush()
}

func (vt *VT) lineFeed() {
	vt.WrapPending = false
	bottom := vt.H - 1
	hasMargins := vt.MarginBottom > 0 && vt.MarginBottom < vt.H
	if hasMargins {
		bottom = vt.MarginBottom
	}
	if vt.Y < bottom {
		vt.Y++
		return
	}
	if hasMargins && vt.MarginTop > 0 {
		for y := vt.MarginTop; y < bottom; y++ {
			copy(vt.Cells[y*vt.W:(y+1)*vt.W], vt.Cells[(y+1)*vt.W:(y+2)*vt.W])
		}
		for x := 0; x < vt.W; x++ {
			vt.blank(bottom*vt.W + x)
		}
		return
	}
	vt.scrollUp()
}

func (vt *VT) scrollUp() {
	vt.History = append(vt.History, vt.RowText(0))
	vt.Scrolled++
	copy(vt.Cells, vt.Cells[vt.W:])
	for i := len(vt.Cells) - vt.W; i < len(vt.Cells); i++ {
		vt.blank(i)
	}
}

func (vt *VT) eraseOverlap(x int) {
	row := vt.Y * vt.W
	c := vt.Cells[row+x]
	switch {
	case c.W == 0 && x > 0:
		vt.blank(row + x - 1)
		vt.blank(row + x)
	case c.W == 2 && x+1 < vt.W:
		vt.blank(row + x)
		vt.blank(row + x + 1)
	}
}

func (vt *VT) printCluster(cluster string, width int) {
	if width <= 0 {
		return
	}
	if vt.WrapPending {
		vt.X = 0
		vt.lineFeed()
	}
	if width == 2 && vt.X == vt.W-1 {
		vt.X = 0
		vt.lineFeed()
	}
	vt.eraseOverlap(vt.X)
	if width == 2 {
		vt.eraseOverlap(vt.X + 1)
	}
	row := vt.Y * vt.W
	cell := vt.Pen
	cell.Str, cell.W = cluster, width
	vt.Cells[row+vt.X] = cell
	if width == 2 {
		cont := vt.Pen
		cont.Str, cont.W = "", 0
		vt.Cells[row+vt.X+1] = cont
	}
	vt.X += width
	if vt.X >= vt.W {
		vt.X = vt.W - 1
		vt.WrapPending = true
	}
}

// Resize changes the screen size the way a terminal emulator does when its window is resized,
// keeping the top rows in view unless KeepBottom is set.
func (vt *VT) Resize(w, h int) {
	if vt.KeepBottom {
		vt.resizeKeepBottom(w, h)
		return
	}
	if vt.Y > h-1 {
		n := vt.Y - (h - 1)
		for range n {
			vt.scrollUp()
		}
		vt.Y -= n
	}
	cells := make([]VTCell, w*h)
	for y := range h {
		for x := range w {
			c := VTCell{Str: " ", W: 1}
			if y < vt.H && x < vt.W {
				c = vt.Cells[y*vt.W+x]
			}
			cells[y*w+x] = c
		}
		if last := cells[y*w+w-1]; last.W == 2 {
			cells[y*w+w-1] = VTCell{Str: " ", W: 1}
		}
	}
	vt.Cells, vt.W, vt.H = cells, w, h
	vt.X, vt.WrapPending = min(vt.X, w-1), false
}

func (vt *VT) resizeKeepBottom(w, h int) {
	old := make([][]VTCell, 0, len(vt.History)+vt.H)
	for _, s := range vt.History {
		row := make([]VTCell, 0, vt.W)
		for _, r := range s {
			if uniseg.StringWidth(string(r)) == 2 {
				row = append(row, VTCell{Str: string(r), W: 2}, VTCell{W: 0})
			} else {
				row = append(row, VTCell{Str: string(r), W: 1})
			}
		}
		old = append(old, row)
	}
	for y := range vt.H {
		old = append(old, append([]VTCell(nil), vt.Cells[y*vt.W:(y+1)*vt.W]...))
	}
	first := max(0, len(old)-h)
	cursorAbs := len(vt.History) + vt.Y
	vt.History = vt.History[:0]
	for _, row := range old[:first] {
		var sb strings.Builder
		for x, c := range row {
			if x >= w || (c.W == 2 && x+1 >= w) {
				break
			}
			if c.W != 0 {
				sb.WriteString(c.Str)
			}
		}
		vt.History = append(vt.History, strings.TrimRight(sb.String(), " "))
	}
	vt.Scrolled = first
	cells := make([]VTCell, w*h)
	for y := range h {
		for x := range w {
			c := VTCell{Str: " ", W: 1}
			if src := first + y; src < len(old) && x < len(old[src]) {
				c = old[src][x]
			}
			cells[y*w+x] = c
		}
		if last := cells[y*w+w-1]; last.W == 2 {
			cells[y*w+w-1] = VTCell{Str: " ", W: 1}
		}
	}
	vt.Cells, vt.W, vt.H = cells, w, h
	vt.Y = max(0, cursorAbs-first)
	if vt.Y > h-1 {
		vt.Y = h - 1
	}
	vt.X, vt.WrapPending = min(vt.X, w-1), false
}

func (vt *VT) escape(p []byte, i int) int {
	if i+1 >= len(p) {
		return len(p)
	}
	switch p[i+1] {
	case '7':
		vt.saved.x, vt.saved.y, vt.saved.pending, vt.saved.pen = vt.X, vt.Y, vt.WrapPending, vt.Pen
		return i + 2
	case '8':
		vt.X, vt.Y, vt.WrapPending, vt.Pen = vt.saved.x, vt.saved.y, vt.saved.pending, vt.saved.pen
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

func (vt *VT) osc(payload string) {
	vt.OSCs = append(vt.OSCs, payload)
	switch {
	case strings.HasPrefix(payload, "8;"):
		rest := payload[2:]
		if k := strings.IndexByte(rest, ';'); k >= 0 {
			vt.Pen.Link = rest[k+1:]
		}
	case strings.HasPrefix(payload, "0;"), strings.HasPrefix(payload, "2;"):
		vt.Title = payload[2:]
	}
}

func (vt *VT) eraseCells(y, from, to int) {
	from, to = max(0, from), min(vt.W, to)
	if from >= to {
		return
	}
	row := y * vt.W
	if from > 0 && vt.Cells[row+from].W == 0 {
		vt.blank(row + from - 1)
	}
	if to < vt.W && vt.Cells[row+to].W == 0 {
		vt.blank(row + to)
	}
	for x := from; x < to; x++ {
		vt.Cells[row+x] = VTCell{Str: " ", W: 1, BG: vt.Pen.BG}
	}
}

func (vt *VT) csi(params string, final byte) {
	num := func(def int) int {
		if v, err := strconv.Atoi(strings.SplitN(params, ";", 2)[0]); err == nil && v > 0 {
			return v
		}
		return def
	}
	switch final {
	case 'A':
		vt.Y = max(0, vt.Y-num(1))
		vt.WrapPending = false
	case 'B':
		vt.Y = min(vt.H-1, vt.Y+num(1))
		vt.WrapPending = false
	case 'C':
		vt.X = min(vt.W-1, vt.X+num(1))
		vt.WrapPending = false
	case 'D':
		vt.X = max(0, vt.X-num(1))
		vt.WrapPending = false
	case 'G':
		vt.X = min(vt.W-1, num(1)-1)
		vt.WrapPending = false
	case 'H', 'f', 'd':
		vt.UsedCUP = true
		row, col := 1, 1
		parts := strings.Split(params, ";")
		if len(parts) > 0 && parts[0] != "" {
			row, _ = strconv.Atoi(parts[0])
		}
		if len(parts) > 1 && parts[1] != "" {
			col, _ = strconv.Atoi(parts[1])
		}
		vt.Y = min(max(row, 1), vt.H) - 1
		vt.X = min(max(col, 1), vt.W) - 1
		vt.WrapPending = false
	case 'K':
		from, to := vt.X, vt.W
		switch params {
		case "1":
			from, to = 0, vt.X+1
		case "2":
			from = 0
		}
		vt.eraseCells(vt.Y, from, to)
	case 'J':
		switch params {
		case "", "0":
			vt.eraseCells(vt.Y, vt.X, vt.W)
			for y := vt.Y + 1; y < vt.H; y++ {
				vt.eraseCells(y, 0, vt.W)
			}
		case "1":
			for y := 0; y < vt.Y; y++ {
				vt.eraseCells(y, 0, vt.W)
			}
			vt.eraseCells(vt.Y, 0, vt.X+1)
		default:
			for y := 0; y < vt.H; y++ {
				vt.eraseCells(y, 0, vt.W)
			}
		}
	case 'r':
		top, bottom := 1, vt.H
		parts := strings.Split(params, ";")
		if len(parts) > 0 && parts[0] != "" {
			top, _ = strconv.Atoi(parts[0])
		}
		if len(parts) > 1 && parts[1] != "" {
			bottom, _ = strconv.Atoi(parts[1])
		}
		if top >= 1 && bottom <= vt.H && top < bottom {
			vt.MarginTop, vt.MarginBottom = top-1, bottom-1
			vt.X, vt.Y, vt.WrapPending = 0, 0, false
		}
	case 'L', 'M':
		n := 1
		if params != "" {
			n, _ = strconv.Atoi(params)
		}
		bottom := vt.MarginBottom
		if bottom == 0 {
			bottom = vt.H - 1
		}
		if vt.Y < vt.MarginTop || vt.Y > bottom {
			break
		}
		n = min(max(n, 1), bottom-vt.Y+1)
		row := func(y int) []VTCell { return vt.Cells[y*vt.W : (y+1)*vt.W] }
		erase := func(y int) {
			for x := range row(y) {
				row(y)[x] = VTCell{Str: " ", W: 1, BG: vt.Pen.BG}
			}
		}
		if final == 'M' {
			for y := vt.Y; y+n <= bottom; y++ {
				copy(row(y), row(y+n))
			}
			for y := bottom - n + 1; y <= bottom; y++ {
				erase(y)
			}
		} else {
			for y := bottom; y-n >= vt.Y; y-- {
				copy(row(y), row(y-n))
			}
			for y := vt.Y; y < vt.Y+n; y++ {
				erase(y)
			}
		}
		vt.X, vt.WrapPending = 0, false
	case 'm':
		vt.sgr(params)
	case 'h', 'l':
		switch params {
		case "?1049", "?47", "?1047":
			vt.UsedAlt = vt.UsedAlt || final == 'h'
		case "?25":
			vt.CursorVisible = final == 'h'
		}
	case 'q':
		if strings.HasSuffix(params, " ") {
			vt.CursorShape, _ = strconv.Atoi(strings.TrimSuffix(params, " "))
			if params == " " {
				vt.CursorShape = 0
			}
		}
	}
}

func vtParseColor(fields []string) (VTColor, int) {
	if len(fields) == 0 {
		return VTColor{}, 0
	}
	switch fields[0] {
	case "5":
		if len(fields) < 2 {
			return VTColor{}, len(fields)
		}
		n, _ := strconv.Atoi(fields[1])
		return VTColor{Kind: 2, Idx: uint8(n)}, 2
	case "2":
		if len(fields) < 4 {
			return VTColor{}, len(fields)
		}
		r, _ := strconv.Atoi(fields[1])
		g, _ := strconv.Atoi(fields[2])
		b, _ := strconv.Atoi(fields[3])
		return VTColor{Kind: 1, R: uint8(r), G: uint8(g), B: uint8(b)}, 4
	}
	return VTColor{}, 1
}

const underlineAttrs = matrix.AttrUnderline | matrix.AttrCurlyUnderline | matrix.AttrDottedUnderline | matrix.AttrDashedUnderline

func (vt *VT) sgr(params string) {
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
				vt.Pen.Attrs &^= underlineAttrs
				switch sub[1] {
				case "1":
					vt.Pen.Attrs |= matrix.AttrUnderline
				case "3":
					vt.Pen.Attrs |= matrix.AttrCurlyUnderline
				case "4":
					vt.Pen.Attrs |= matrix.AttrDottedUnderline
				case "5":
					vt.Pen.Attrs |= matrix.AttrDashedUnderline
				}
			case "38", "48", "58":
				args := sub[1:]
				if len(args) > 0 && args[0] == "2" && len(args) == 5 {
					args = append([]string{"2"}, args[2:]...)
				}
				c, _ := vtParseColor(args)
				switch sub[0] {
				case "38":
					vt.Pen.FG = c
				case "48":
					vt.Pen.BG = c
				default:
					vt.Pen.UL = c
				}
			}
			continue
		}
		n, _ := strconv.Atoi(p)
		switch {
		case n == 0:
			link := vt.Pen.Link
			vt.Pen = VTCell{Link: link}
		case n == 1:
			vt.Pen.Attrs |= matrix.AttrBold
		case n == 2:
			vt.Pen.Attrs |= matrix.AttrDim
		case n == 3:
			vt.Pen.Attrs |= matrix.AttrItalic
		case n == 4:
			vt.Pen.Attrs |= matrix.AttrUnderline
		case n == 5:
			vt.Pen.Attrs |= matrix.AttrBlink
		case n == 7:
			vt.Pen.Attrs |= matrix.AttrReverse
		case n == 9:
			vt.Pen.Attrs |= matrix.AttrStrikethrough
		case n == 22:
			vt.Pen.Attrs &^= matrix.AttrBold | matrix.AttrDim
		case n == 23:
			vt.Pen.Attrs &^= matrix.AttrItalic
		case n == 24:
			vt.Pen.Attrs &^= underlineAttrs
		case n == 25:
			vt.Pen.Attrs &^= matrix.AttrBlink
		case n == 27:
			vt.Pen.Attrs &^= matrix.AttrReverse
		case n == 29:
			vt.Pen.Attrs &^= matrix.AttrStrikethrough
		case n == 39:
			vt.Pen.FG = VTColor{}
		case n == 49:
			vt.Pen.BG = VTColor{}
		case n == 59:
			vt.Pen.UL = VTColor{}
		case n >= 30 && n <= 37:
			vt.Pen.FG = VTColor{Kind: 2, Idx: uint8(n - 30)}
		case n >= 90 && n <= 97:
			vt.Pen.FG = VTColor{Kind: 2, Idx: uint8(n - 90 + 8)}
		case n >= 40 && n <= 47:
			vt.Pen.BG = VTColor{Kind: 2, Idx: uint8(n - 40)}
		case n >= 100 && n <= 107:
			vt.Pen.BG = VTColor{Kind: 2, Idx: uint8(n - 100 + 8)}
		case n == 38 || n == 48 || n == 58:
			c, used := vtParseColor(parts[i+1:])
			i += used
			switch n {
			case 38:
				vt.Pen.FG = c
			case 48:
				vt.Pen.BG = c
			default:
				vt.Pen.UL = c
			}
		}
	}
}

// VTColorOf returns the color a truecolor terminal shows for c: its RGB value, its palette index,
// or the terminal default for [matrix.DefaultColor] and [matrix.NoColor].
func VTColorOf(c matrix.Color) VTColor {
	switch {
	case c == matrix.ANSI16(c.Index), c == matrix.ANSI256(c.Index):
		return VTColor{Kind: 2, Idx: c.Index}
	case c.IsSet() && !c.IsDefault():
		return VTColor{Kind: 1, R: c.R, G: c.G, B: c.B}
	default:
		return VTColor{}
	}
}

// vtUnderlineColorOf is [VTColorOf] for underline colors, which are always sent as RGB because
// SGR 58 has no 16-color form.
func vtUnderlineColorOf(c matrix.Color) VTColor {
	if c == matrix.ANSI16(c.Index) || c == matrix.ANSI256(c.Index) {
		r, g, b := c.ResolveRGB()
		return VTColor{Kind: 1, R: r, G: g, B: b}
	}
	return VTColorOf(c)
}

// CellGlyph returns the text a terminal shows for c.
func CellGlyph(c matrix.Cell) string {
	switch {
	case c.Grapheme != "":
		return c.Grapheme
	case c.Rune == 0:
		return " "
	default:
		return string(c.Rune)
	}
}

// halfColor is the color of the top or bottom half of a cell holding a half-block pixel pair.
type halfColor struct {
	color     VTColor
	defaultFG bool
	dim       bool
}

func screenHalves(c VTCell) (top, bottom halfColor) {
	fg := halfColor{color: c.FG, defaultFG: c.FG.Kind == 0, dim: c.Attrs&matrix.AttrDim != 0}
	bg := halfColor{color: c.BG}
	switch c.Str {
	case "▀":
		return fg, bg
	case "▄":
		return bg, fg
	}
	return bg, bg
}

func bufferHalves(c matrix.Cell) (top, bottom halfColor) {
	fg := halfColor{color: VTColorOf(c.FG), defaultFG: !c.FG.IsSet() || c.FG.IsDefault(), dim: c.Attrs&matrix.AttrDim != 0}
	return fg, halfColor{color: VTColorOf(c.BG)}
}

// fgVisibleOnBlank are the attributes that make a blank cell show its foreground color.
const fgVisibleOnBlank = underlineAttrs | matrix.AttrStrikethrough | matrix.AttrReverse

// Diff compares the screen against buf drawn with its top row on screen row top, and describes
// the first cell that would look different to a user ("" when the screen shows buf exactly).
// Upper-half-block cells are compared by the color of each half, because a renderer is free to
// draw the same two pixels with a lower half block or a blank.
func (vt *VT) Diff(buf *matrix.Buffer, top int) string {
	for y := 0; y < buf.Height; y++ {
		for x := 0; x < buf.Width; x++ {
			want := buf.At(x, y)
			if want.Width == 0 {
				if x == 0 || buf.At(x-1, y).Width != 2 {
					return fmt.Sprintf("buffer cell (%d,%d) is the right half of a wide glyph whose left half is gone", x, y)
				}
				continue
			}
			if want.Width == 2 && (x+1 >= buf.Width || buf.At(x+1, y).Width != 0) {
				return fmt.Sprintf("buffer cell (%d,%d) is the left half of a wide glyph whose right half is gone", x, y)
			}
			got := vt.At(x, top+y)
			if want.Rune == '▀' && want.Grapheme == "" {
				wt, wb := bufferHalves(want)
				gt, gb := screenHalves(got)
				if wt != gt || wb != gb {
					return fmt.Sprintf("half block (%d,%d): screen shows %q with halves %+v/%+v, buffer holds %+v/%+v", x, y, got.Str, gt, gb, wt, wb)
				}
				continue
			}
			if got.Str != CellGlyph(want) || got.W != int(want.Width) {
				return fmt.Sprintf("cell (%d,%d): screen shows %q (w=%d), buffer holds %q (w=%d)", x, y, got.Str, got.W, CellGlyph(want), want.Width)
			}
			if got.BG != VTColorOf(want.BG) {
				return fmt.Sprintf("cell (%d,%d) %q: screen background %+v, buffer background %v", x, y, got.Str, got.BG, want.BG)
			}
			if got.Str != " " {
				if got.FG != VTColorOf(want.FG) || got.Attrs != want.Attrs || got.UL != vtUnderlineColorOf(want.UnderlineColor) {
					return fmt.Sprintf("cell (%d,%d) %q: screen fg %+v attrs %b underline %+v; buffer fg %v attrs %b underline %v",
						x, y, got.Str, got.FG, got.Attrs, got.UL, want.FG, want.Attrs, want.UnderlineColor)
				}
				continue
			}
			visible := want.Attrs & fgVisibleOnBlank
			if (got.Attrs^want.Attrs)&fgVisibleOnBlank != 0 || (visible != 0 && got.FG != VTColorOf(want.FG)) {
				return fmt.Sprintf("blank (%d,%d): screen fg %+v attrs %b; buffer fg %v attrs %b", x, y, got.FG, got.Attrs, want.FG, want.Attrs)
			}
		}
	}
	return ""
}

// DiffBuffers describes the first cell of got that looks different from the same cell of want
// ("" when the two buffers show the same thing). Hyperlinks are not compared; the right half of a
// wide glyph is drawn with its left half's colors, so only its presence counts.
func DiffBuffers(got, want *matrix.Buffer) string {
	if got.Width != want.Width || got.Height != want.Height {
		return fmt.Sprintf("size %dx%d, want %dx%d", got.Width, got.Height, want.Width, want.Height)
	}
	for y := range want.Height {
		for x := range want.Width {
			a, b := got.At(x, y), want.At(x, y)
			if a.Width == 0 && b.Width == 0 {
				continue
			}
			if a.Rune != b.Rune || a.Grapheme != b.Grapheme || a.Width != b.Width || a.FG != b.FG || a.BG != b.BG ||
				a.UnderlineColor != b.UnderlineColor || a.Attrs != b.Attrs {
				return fmt.Sprintf("cell (%d,%d) is %q w=%d fg=%v bg=%v underline=%v attrs=%b, want %q w=%d fg=%v bg=%v underline=%v attrs=%b",
					x, y, CellGlyph(a), a.Width, a.FG, a.BG, a.UnderlineColor, a.Attrs,
					CellGlyph(b), b.Width, b.FG, b.BG, b.UnderlineColor, b.Attrs)
			}
		}
	}
	return ""
}
