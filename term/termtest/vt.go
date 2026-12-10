package termtest

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/rivo/uniseg"
)

// VTColor models the resolved foreground, background, or underline color of a cell in [VT].
type VTColor struct {
	Kind    uint8 // 0 = terminal default, 1 = RGB, 2 = palette
	R, G, B uint8
	Idx     uint8
}

// VTCell represents one cell in a [VT] virtual terminal screen.
type VTCell struct {
	Str   string // Grapheme ("" for the right half of a wide glyph)
	W     int    // 1, 2, or 0 for the right half of a wide glyph
	FG    VTColor
	BG    VTColor
	UL    VTColor
	Attrs style.TextAttr
	Link  string
}

// HalfColor represents one top or bottom half of a half-block pixel cell for subcell assertions.
type HalfColor struct {
	Color     VTColor
	DefaultFG bool
	Dim       bool
}

// VT is a lightweight model of a modern terminal emulator screen (cursor addressing,
// pending wrap, SGR attributes/colors, wide glyph overlap, DECSTBM scroll margins, OSC 8 links,
// cursor visibility/shape, and unexpected control character capture).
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
	Controls      []rune
	OSCs          []string
	Title         string
}

// NewVT allocates a w x h virtual terminal screen filled with blank cells.
func NewVT(w, h int) *VT {
	vt := &VT{W: w, H: h, Cells: make([]VTCell, w*h), CursorVisible: true, CursorShape: -1}
	for i := range vt.Cells {
		vt.Cells[i] = VTCell{Str: " ", W: 1}
	}
	return vt
}

// At returns the screen cell at (x, y).
func (vt *VT) At(x, y int) VTCell { return vt.Cells[y*vt.W+x] }

func (vt *VT) blank(i int) {
	vt.Cells[i] = VTCell{Str: " ", W: 1}
}

// Write feeds raw ANSI bytes into the virtual screen, implementing [io.Writer].
func (vt *VT) Write(p []byte) (int, error) {
	vt.Feed(p)
	return len(p), nil
}

// Feed interprets ANSI output bytes onto the virtual screen.
func (vt *VT) Feed(p []byte) {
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
	if vt.Y < vt.H-1 {
		vt.Y++
		return
	}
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

func (vt *VT) escape(p []byte, i int) int {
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

func (vt *VT) csi(params string, final byte) {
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
		vt.Y = min(max(row, 1), vt.H) - 1
		vt.X = min(max(col, 1), vt.W) - 1
		vt.WrapPending = false
	case 'C':
		n := 1
		if params != "" {
			n, _ = strconv.Atoi(params)
		}
		vt.X = min(vt.X+max(n, 1), vt.W-1)
		vt.WrapPending = false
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
		if params == "?25" {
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
				vt.Pen.Attrs &^= style.AttrUnderline | style.AttrCurlyUnderline | style.AttrDottedUnderline | style.AttrDashedUnderline
				switch sub[1] {
				case "1":
					vt.Pen.Attrs |= style.AttrUnderline
				case "3":
					vt.Pen.Attrs |= style.AttrCurlyUnderline
				case "4":
					vt.Pen.Attrs |= style.AttrDottedUnderline
				case "5":
					vt.Pen.Attrs |= style.AttrDashedUnderline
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
			vt.Pen.Attrs |= style.AttrBold
		case n == 2:
			vt.Pen.Attrs |= style.AttrDim
		case n == 3:
			vt.Pen.Attrs |= style.AttrItalic
		case n == 4:
			vt.Pen.Attrs |= style.AttrUnderline
		case n == 5:
			vt.Pen.Attrs |= style.AttrBlink
		case n == 7:
			vt.Pen.Attrs |= style.AttrReverse
		case n == 9:
			vt.Pen.Attrs |= style.AttrStrikethrough
		case n == 22:
			vt.Pen.Attrs &^= style.AttrBold | style.AttrDim
		case n == 23:
			vt.Pen.Attrs &^= style.AttrItalic
		case n == 24:
			vt.Pen.Attrs &^= style.AttrUnderline | style.AttrCurlyUnderline | style.AttrDottedUnderline | style.AttrDashedUnderline
		case n == 25:
			vt.Pen.Attrs &^= style.AttrBlink
		case n == 27:
			vt.Pen.Attrs &^= style.AttrReverse
		case n == 29:
			vt.Pen.Attrs &^= style.AttrStrikethrough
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

// Text returns all rows of the virtual screen joined by newlines.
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

// ExpectColor converts a [style.Color] to the corresponding [VTColor].
func ExpectColor(c style.Color) VTColor {
	switch c.Kind {
	case style.ColorRGB:
		return VTColor{Kind: 1, R: c.R, G: c.G, B: c.B}
	case style.ColorANSI256, style.ColorANSI16:
		return VTColor{Kind: 2, Idx: c.Index}
	default:
		return VTColor{}
	}
}

// ExpectUnderlineColor converts a cell underline color to its expected [VTColor].
func ExpectUnderlineColor(c style.Color) VTColor {
	if c.Kind == style.ColorANSI16 || c.Kind == style.ColorANSI256 {
		r, g, b := c.ResolveRGB()
		return VTColor{Kind: 1, R: r, G: g, B: b}
	}
	return ExpectColor(c)
}

// CellGlyph returns the display string of c.
func CellGlyph(c term.Cell) string {
	switch {
	case c.Grapheme != "":
		return c.Grapheme
	case c.Rune == 0:
		return " "
	default:
		return string(c.Rune)
	}
}

// ScreenHalves extracts top and bottom pixel colors from a rendered half-block screen cell.
func ScreenHalves(c VTCell) (top, bottom HalfColor) {
	fg := HalfColor{Color: c.FG, DefaultFG: c.FG.Kind == 0, Dim: c.Attrs&style.AttrDim != 0}
	bg := HalfColor{Color: c.BG}
	switch c.Str {
	case "▀":
		return fg, bg
	case "▄":
		return bg, fg
	}
	return bg, bg
}

// BufferHalves extracts top and bottom pixel colors from a buffer half-block cell.
func BufferHalves(c term.Cell) (top, bottom HalfColor) {
	fg := HalfColor{Color: ExpectColor(c.FG), DefaultFG: !c.FG.IsSet() || c.FG.Kind == style.ColorDefault, Dim: c.Attrs&style.AttrDim != 0}
	bg := HalfColor{Color: ExpectColor(c.BG)}
	if c.Rune == '▀' {
		return fg, bg
	}
	return bg, fg
}

// FlushTo encodes the next frame of dr and feeds it into vt.
func FlushTo(t *testing.T, dr *term.DiffRenderer, vt *VT, forceFull bool) []byte {
	t.Helper()
	out, _ := dr.DiffEncode(forceFull)
	cp := append([]byte(nil), out...)
	vt.Feed(cp)
	return cp
}

// LineText extracts row y of b with trailing spaces trimmed.
func LineText(b *term.Buffer, y int) string {
	return strings.TrimRight(strings.Split(b.PlainText(), "\n")[y], " ")
}
