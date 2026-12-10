package term

import (
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/style"
	"github.com/rivo/uniseg"
)

var inlinePalette = []style.Color{style.Default, style.RGB(200, 30, 30), style.RGB(30, 200, 30), style.ANSI256(33)}

func inlineScribble(rng *rand.Rand, d *DiffRenderer, n int) {
	b := d.Back
	if b.Width == 0 || b.Height == 0 {
		return
	}
	for range n {
		x, y := rng.Intn(b.Width), rng.Intn(b.Height)
		c := Cell{Rune: rune('a' + rng.Intn(26)), Width: 1, FG: inlinePalette[rng.Intn(len(inlinePalette))], BG: inlinePalette[rng.Intn(len(inlinePalette))]}
		switch rng.Intn(7) {
		case 0:
			c.Rune, c.FG, c.BG = ' ', style.Default, style.Default
		case 1:
			c.Rune, c.Width = '中', 2
		case 2:
			c.LinkID = b.InternLink(fmt.Sprintf("https://e.x/%d", rng.Intn(3)))
		}
		b.SetCell(x, y, c)
	}
}

func inlineImages(rng *rand.Rand, d *DiffRenderer) {
	b := d.Back
	clear(b.Images)
	b.Images = b.Images[:0]
	for i, n := 0, rng.Intn(3); i < n; i++ {
		pb := graphics.NewPixelBuffer(4, 4)
		for p := range pb.Pix {
			pb.Pix[p] = byte(rng.Intn(4) * 80)
		}
		rx := rng.Intn(b.Width)
		ry := rng.Intn(b.Height)
		r := Rect{X: rx, Y: ry, W: 1 + rng.Intn(b.Width-rx), H: 1 + rng.Intn(b.Height-ry)}
		proto := graphics.ModeKitty
		if rng.Intn(2) == 0 {
			proto = graphics.ModeSixel
		}
		b.Images = append(b.Images, graphics.Placement{ID: uint32(10 + i), Rect: r, Protocol: proto, Pixels: pb, Hash: pb.ContentHash()})
	}
	b.ExternalDirty = true
}

func TestInlineModelProperty(t *testing.T) {
	seeds := int64(250)
	if raceBuild {
		seeds = 30
	}
	for seed := int64(1); seed <= seeds; seed++ {
		runInlineSeed(t, seed, 200, false)
		runInlineSeed(t, seed, 200, true)
	}
}

func runInlineSeed(t *testing.T, seed int64, steps int, keepBottom bool) {
	t.Helper()
	rng := rand.New(rand.NewSource(seed))
	W, H := 4+rng.Intn(9), 2+rng.Intn(8)
	vt := newInlineVT(W, H)
	vt.keepBottom = keepBottom
	for i, n := 0, rng.Intn(H+2); i < n; i++ {
		vt.typeLine(fmt.Sprintf("$ l%d", i))
	}
	d := NewDiffRenderer(W, H, style.ProfileTrueColor)
	d.Inline = true
	d.SyncOutput = rng.Intn(2) == 0
	d.SyncHold = d.SyncOutput && rng.Intn(3) == 0
	d.SetInlineHeight(1 + rng.Intn(H))
	blk := startInlineBlock(vt)
	inlineScribble(rng, d, W*d.Back.Height)

	for step := range steps {
		force := false
		switch op := rng.Intn(16); {
		case op == 0:
			d.SetInlineHeight(1 + rng.Intn(vt.h))
			inlineScribble(rng, d, rng.Intn(vt.w*d.Back.Height+1))
		case op == 1:
			force = true
		case op == 2:
			d.Resize(vt.w, d.Back.Height)
			inlineScribble(rng, d, rng.Intn(vt.w*d.Back.Height+1))
			force = true
		case op == 3:
			nw, nh := 4+rng.Intn(9), 2+rng.Intn(8)
			vt.resize(nw, nh)
			for k, s := range blk.shell {
				blk.shell[k] = inlineTruncate(s, nw)
			}
			blk.topAbs = inlineTopAfterResize(vt, d, blk)
			d.Resize(nw, d.Back.Height)
			d.SetInlineHeight(min(d.Back.Height+rng.Intn(3)-1, nh))
			inlineScribble(rng, d, rng.Intn(nw*d.Back.Height+1))
			force = true
		case op == 4:
			if err := d.ClearGraphics(vt); err != nil {
				t.Fatal(err)
			}
			for i, n := 0, rng.Intn(3); i < n; i++ {
				vt.typeLine(fmt.Sprintf("$ s%d", step))
			}
			d.ResetInline()
			d.Resize(vt.w, d.Back.Height)
			blk = startInlineBlock(vt)
			force = true
		case op == 5:
			d.Cursor = CursorState{X: rng.Intn(vt.w + 1), Y: rng.Intn(d.Back.Height + 1), Visible: rng.Intn(3) > 0, Shape: CursorShape(rng.Intn(3))}
		case op == 6:
			inlineImages(rng, d)
		case op == 7:
			if err := d.ClearGraphics(vt); err != nil {
				t.Fatal(err)
			}
			blk = startInlineBlock(vt)
		case op == 8:
			nw, nh := vt.w+rng.Intn(3), d.Back.Height+rng.Intn(4)
			vt.resize(nw, nh)
			for k := rng.Intn(3); k > 0; k-- {
				inlineScribble(rng, d, 1+rng.Intn(4))
				out, _ := d.DiffEncode(false)
				_, _ = vt.Write(out)
				if top := blk.topAbs - vt.scrolled; !keepBottom && vt.y != top+d.inlineRow {
					t.Fatalf("seed %d step %d: frame across a resize: terminal cursor on block row %d, renderer believes %d", seed, step, vt.y-top, d.inlineRow)
				}
			}
			blk.topAbs = inlineTopAfterResize(vt, d, blk)
			d.Resize(nw, d.Back.Height)
			d.SetInlineHeight(min(d.Back.Height+rng.Intn(3)-1, nh))
			inlineScribble(rng, d, rng.Intn(nw*d.Back.Height+1))
			force = true
		case op <= 10:
		default:
			inlineScribble(rng, d, 1+rng.Intn(4))
		}
		out, _ := d.DiffEncode(force)
		_, _ = vt.Write(out)
		inlineCheck(t, vt, d, blk, fmt.Sprintf("seed %d step %d (W=%d H=%d h=%d)", seed, step, vt.w, vt.h, d.Back.Height))
	}

	if err := d.ClearGraphics(vt); err != nil {
		t.Fatal(err)
	}
	top := blk.topAbs - vt.scrolled
	want := min(top+d.Front.Height, vt.h-1)
	if vt.y != want || vt.x != 0 {
		t.Fatalf("seed %d: cursor after exit at (%d,%d), want (0,%d) below the block", seed, vt.x, vt.y, want)
	}
	var again inlineSink
	if err := d.ClearGraphics(&again); err != nil || len(again) != 0 {
		t.Fatalf("seed %d: second ClearGraphics wrote %q (err %v)", seed, []byte(again), err)
	}
}

func inlineTopAfterResize(vt *inlineVT, d *DiffRenderer, blk *inlineBlock) int {
	if vt.keepBottom {
		return max(0, vt.y-d.inlineRow) + vt.scrolled
	}
	return max(blk.topAbs, vt.scrolled)
}

func inlineTruncate(s string, w int) string {
	out, used := "", 0
	for _, r := range s {
		rw := uniseg.StringWidth(string(r))
		if used+rw > w {
			break
		}
		out += string(r)
		used += rw
	}
	return strings.TrimRight(out, " ")
}

type inlineSink []byte

func (s *inlineSink) Write(p []byte) (int, error) { *s = append(*s, p...); return len(p), nil }

type inlineColor struct {
	kind    uint8
	r, g, b uint8
	idx     uint8
}

type inlineCell struct {
	s      string
	w      int
	fg, bg inlineColor
	attrs  style.TextAttr
	link   string
}

type inlineHalf struct {
	c         inlineColor
	defaultFG bool
	dim       bool
}

type inlineVT struct {
	w, h          int
	cells         []inlineCell
	x, y          int
	wrapPending   bool
	pen           inlineCell
	cursorVisible bool
	controls      []rune
	scrolled      int
	history       []string
	usedCUP       bool
	usedAlt       bool
	saved         struct {
		x, y    int
		pending bool
		pen     inlineCell
	}
	keepBottom bool
}

func newInlineVT(w, h int) *inlineVT {
	vt := &inlineVT{w: w, h: h, cells: make([]inlineCell, w*h), cursorVisible: true}
	for i := range vt.cells {
		vt.cells[i] = inlineCell{s: " ", w: 1}
	}
	return vt
}

func (vt *inlineVT) at(x, y int) inlineCell { return vt.cells[y*vt.w+x] }
func (vt *inlineVT) blank(i int)            { vt.cells[i] = inlineCell{s: " ", w: 1} }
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

func (vt *inlineVT) scrollUp() {
	vt.history = append(vt.history, vt.row(0))
	vt.scrolled++
	copy(vt.cells, vt.cells[vt.w:])
	for i := len(vt.cells) - vt.w; i < len(vt.cells); i++ {
		vt.blank(i)
	}
}

func (vt *inlineVT) eraseOverlap(x int) {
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

func (vt *inlineVT) resize(w, h int) {
	if vt.keepBottom {
		vt.resizeKeepBottom(w, h)
		return
	}
	if vt.y > h-1 {
		n := vt.y - (h - 1)
		for range n {
			vt.scrollUp()
		}
		vt.y -= n
	}
	cells := make([]inlineCell, w*h)
	for y := range h {
		for x := range w {
			c := inlineCell{s: " ", w: 1}
			if y < vt.h && x < vt.w {
				c = vt.cells[y*vt.w+x]
			}
			cells[y*w+x] = c
		}
		if last := cells[y*w+w-1]; last.w == 2 {
			cells[y*w+w-1] = inlineCell{s: " ", w: 1}
		}
	}
	vt.cells, vt.w, vt.h = cells, w, h
	vt.x, vt.wrapPending = min(vt.x, w-1), false
}

func (vt *inlineVT) resizeKeepBottom(w, h int) {
	old := make([][]inlineCell, 0, len(vt.history)+vt.h)
	for _, s := range vt.history {
		row := make([]inlineCell, 0, vt.w)
		for _, r := range s {
			if uniseg.StringWidth(string(r)) == 2 {
				row = append(row, inlineCell{s: string(r), w: 2}, inlineCell{w: 0})
			} else {
				row = append(row, inlineCell{s: string(r), w: 1})
			}
		}
		old = append(old, row)
	}
	for y := range vt.h {
		old = append(old, append([]inlineCell(nil), vt.cells[y*vt.w:(y+1)*vt.w]...))
	}
	first := max(0, len(old)-h)
	cursorAbs := len(vt.history) + vt.y
	vt.history = vt.history[:0]
	for _, row := range old[:first] {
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
	cells := make([]inlineCell, w*h)
	for y := range h {
		for x := range w {
			c := inlineCell{s: " ", w: 1}
			if src := first + y; src < len(old) && x < len(old[src]) {
				c = old[src][x]
			}
			cells[y*w+x] = c
		}
		if last := cells[y*w+w-1]; last.w == 2 {
			cells[y*w+w-1] = inlineCell{s: " ", w: 1}
		}
	}
	vt.cells, vt.w, vt.h = cells, w, h
	vt.y = max(0, cursorAbs-first)
	if vt.y > h-1 {
		vt.y = h - 1
	}
	vt.x, vt.wrapPending = min(vt.x, w-1), false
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

func (vt *inlineVT) osc(payload string) {
	if strings.HasPrefix(payload, "8;") {
		rest := payload[2:]
		if k := strings.IndexByte(rest, ';'); k >= 0 {
			vt.pen.link = rest[k+1:]
		}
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
	case 'm':
		vt.sgr(params)
	case 'h', 'l':
		switch params {
		case "?1049", "?47", "?1047":
			vt.usedAlt = vt.usedAlt || final == 'h'
		case "?25":
			vt.cursorVisible = final == 'h'
		}
	}
}

func inlineParseColor(fields []string) (inlineColor, int) {
	if len(fields) == 0 {
		return inlineColor{}, 0
	}
	switch fields[0] {
	case "5":
		if len(fields) < 2 {
			return inlineColor{}, len(fields)
		}
		n, _ := strconv.Atoi(fields[1])
		return inlineColor{kind: 2, idx: uint8(n)}, 2
	case "2":
		if len(fields) < 4 {
			return inlineColor{}, len(fields)
		}
		r, _ := strconv.Atoi(fields[1])
		g, _ := strconv.Atoi(fields[2])
		b, _ := strconv.Atoi(fields[3])
		return inlineColor{kind: 1, r: uint8(r), g: uint8(g), b: uint8(b)}, 4
	}
	return inlineColor{}, 1
}

func (vt *inlineVT) sgr(params string) {
	if params == "" {
		params = "0"
	}
	parts := strings.Split(params, ";")
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		if strings.Contains(p, ":") {
			sub := strings.Split(p, ":")
			if sub[0] == "38" || sub[0] == "48" {
				args := sub[1:]
				if len(args) > 0 && args[0] == "2" && len(args) == 5 {
					args = append([]string{"2"}, args[2:]...)
				}
				c, _ := inlineParseColor(args)
				if sub[0] == "38" {
					vt.pen.fg = c
				} else {
					vt.pen.bg = c
				}
			}
			continue
		}
		n, _ := strconv.Atoi(p)
		switch {
		case n == 0:
			link := vt.pen.link
			vt.pen = inlineCell{link: link}
		case n == 2:
			vt.pen.attrs |= style.AttrDim
		case n == 22:
			vt.pen.attrs &^= style.AttrBold | style.AttrDim
		case n == 39:
			vt.pen.fg = inlineColor{}
		case n == 49:
			vt.pen.bg = inlineColor{}
		case n >= 30 && n <= 37:
			vt.pen.fg = inlineColor{kind: 2, idx: uint8(n - 30)}
		case n >= 90 && n <= 97:
			vt.pen.fg = inlineColor{kind: 2, idx: uint8(n - 90 + 8)}
		case n >= 40 && n <= 47:
			vt.pen.bg = inlineColor{kind: 2, idx: uint8(n - 40)}
		case n >= 100 && n <= 107:
			vt.pen.bg = inlineColor{kind: 2, idx: uint8(n - 100 + 8)}
		case n == 38 || n == 48:
			c, used := inlineParseColor(parts[i+1:])
			i += used
			if n == 38 {
				vt.pen.fg = c
			} else {
				vt.pen.bg = c
			}
		}
	}
}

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
		vt.cells[row+x] = inlineCell{s: " ", w: 1, bg: vt.pen.bg}
	}
}

type inlineBlock struct {
	topAbs int
	shell  map[int]string
}

func startInlineBlock(vt *inlineVT) *inlineBlock {
	b := &inlineBlock{topAbs: vt.y + vt.scrolled, shell: map[int]string{}}
	for y := 0; y < vt.y; y++ {
		b.shell[y+vt.scrolled] = vt.row(y)
	}
	return b
}

func inlineExpectColor(c style.Color) inlineColor {
	switch c.Kind {
	case style.ColorRGB:
		return inlineColor{kind: 1, r: c.R, g: c.G, b: c.B}
	case style.ColorANSI256, style.ColorANSI16:
		return inlineColor{kind: 2, idx: c.Index}
	default:
		return inlineColor{}
	}
}

func inlineCellGlyph(c Cell) string {
	switch {
	case c.Grapheme != "":
		return c.Grapheme
	case c.Rune == 0:
		return " "
	default:
		return string(c.Rune)
	}
}

func inlineScreenHalves(c inlineCell) (top, bottom inlineHalf) {
	fg := inlineHalf{c: c.fg, defaultFG: c.fg.kind == 0, dim: c.attrs&style.AttrDim != 0}
	bg := inlineHalf{c: c.bg}
	switch c.s {
	case "▀":
		return fg, bg
	case "▄":
		return bg, fg
	}
	return bg, bg
}

func inlineBufferHalves(c Cell) (top, bottom inlineHalf) {
	fg := inlineHalf{c: inlineExpectColor(c.FG), defaultFG: !c.FG.IsSet() || c.FG.Kind == style.ColorDefault, dim: c.Attrs&style.AttrDim != 0}
	bg := inlineHalf{c: inlineExpectColor(c.BG)}
	if c.Rune == '▀' {
		return fg, bg
	}
	return bg, fg
}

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
	for y := range top {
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
				wt, wb := inlineBufferHalves(want)
				gt, gb := inlineScreenHalves(got)
				if wt != gt || wb != gb {
					t.Fatalf("%s: block cell (%d,%d): screen shows %q with halves %+v/%+v, renderer believes %+v/%+v\n%s",
						step, x, y, got.s, gt, gb, wt, wb, dump())
				}
				continue
			}
			if got.s != inlineCellGlyph(want) || got.w != int(want.Width) {
				t.Fatalf("%s: block cell (%d,%d): screen shows %q (w=%d), renderer believes %q (w=%d)\n%s",
					step, x, y, got.s, got.w, inlineCellGlyph(want), want.Width, dump())
			}
			if got.bg != inlineExpectColor(want.BG) {
				t.Fatalf("%s: block cell (%d,%d) %q: screen BG %+v, renderer believes %+v\n%s", step, x, y, got.s, got.bg, want.BG, dump())
			}
			if got.s != " " && got.fg != inlineExpectColor(want.FG) {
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
