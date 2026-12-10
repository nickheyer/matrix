package main

import (
	"math"
	"math/rand/v2"
	"sync"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

var (
	// single-cell-width glyphs only
	katakana = []rune("ｦｧｨｩｪｫｬｭｮｯｰｱｲｳｴｵｶｷｸｹｺｻｼｽｾｿﾀﾁﾂﾃﾄﾅﾆﾇﾈﾉﾊﾋﾌﾍﾎﾏﾐﾑﾒﾓﾔﾕﾖﾗﾘﾙﾚﾛﾜﾝ0123456789:.*=+-<>|")
	ascii    = []rune("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ@#$%&*+-=<>:|/")
	binary   = []rune("01")
)

type glyphSet struct {
	id, label string
	runes     []rune
}

var glyphSets = []glyphSet{
	{"katakana", "ｶﾀｶﾅ", katakana},
	{"ascii", "ASCII", ascii},
	{"binary", "0 1", binary},
}

type density struct {
	label  string
	fg, bg float64 // spawn odds per idle column per tick
}

var densities = []density{
	{"sparse", 0.06, 0.04},
	{"steady", 0.15, 0.10},
	{"deluge", 0.28, 0.18},
}

const (
	minSpeed  = 0.25
	maxSpeed  = 2.5
	speedStep = 0.25
)

var bootLines = []string{
	"Wake up, Neo...",
	"The Matrix has you.",
	"Follow the white rabbit.",
}

const (
	redLine  = "Welcome to the real world."
	blueLine = "You wake up in your bed. The story ends."
)

// rain colors for one neo mode. glyphs carry no background: surfaces above sample it
type inks struct {
	canvas   style.Color
	head     style.Color
	nearHead style.Color
	bright   style.Color
	tail     []style.Color // few steps, terminals cache glyphs per color
	far      []style.Color
	dimTail  bool
}

func ramp(steps int, stops ...style.Color) []style.Color {
	out := make([]style.Color, steps)
	for i := range out {
		t := float64(i) / float64(max(1, steps-1)) * float64(len(stops)-1)
		k := min(int(t), len(stops)-2)
		out[i] = stops[k].Lerp(stops[k+1], t-float64(k))
	}
	return out
}

// green phosphor on black
var matrixInks = inks{
	canvas:   style.Hex("#030805"),
	head:     style.Hex("#e8fff4"),
	nearHead: style.Hex("#66ffaa"),
	bright:   style.Hex("#00ff66"),
	tail:     ramp(8, style.Hex("#00d856"), style.Hex("#065c28"), style.Hex("#041c0d")),
	far:      ramp(3, style.Hex("#0b4221"), style.Hex("#041a0d")),
	dimTail:  true,
}

// ink on the white loading program
var constructInks = inks{
	canvas:   style.Hex("#e6e7ee"),
	head:     style.Hex("#03140b"),
	nearHead: style.Hex("#0b5a30"),
	bright:   style.Hex("#0d7a40"),
	tail:     ramp(8, style.Hex("#2c9259"), style.Hex("#93c4a8"), style.Hex("#d2ddd8")),
	far:      ramp(3, style.Hex("#b4cfc0"), style.Hex("#d6dedb")),
}

// neo seeds per mode: deep green-black, and the soft white neo ships with
var (
	matrixBG      = neo.OKLCH(0.19, 0.03, 155)
	matrixText    = neo.OKLCH(0.90, 0.16, 152)
	constructText = neo.OKLCH(0.30, 0.06, 155)
)

func inksFor(m neo.Mode) *inks {
	if m == neo.ModeLight {
		return &constructInks
	}
	return &matrixInks
}

type drop struct {
	active bool
	headY  float64
	speed  float64
	length int
	glint  int
}

type sweep struct {
	active, hasPrev bool
	step            int
	prevX, prevY    int
	phase, tilt     float64
	skew, wob1      float64
	wob2, dx, dy    float64
}

// rain is the whole simulation. One per app, stepped by the canvas that draws it.
type rain struct {
	mu       sync.Mutex
	rng      *rand.Rand
	w, h     int
	fg, bg   []drop
	fgRunes  []rune
	bgRunes  []rune
	lastTick int
	ptrX     int
	ptrY     int
	ptrTTL   int
	sweep    sweep
}

func newRain() *rain {
	return &rain{rng: rand.New(rand.NewPCG(0x4E454F, 0x444F53))}
}

func (s *rain) glyph(set []rune) rune { return set[s.rng.IntN(len(set))] }

func (s *rain) spawnFG(col int, y float64, set []rune) {
	s.fg[col] = drop{active: true, headY: y, speed: 0.55 + s.rng.Float64()*0.80, length: 10 + s.rng.IntN(22), glint: 1 + s.rng.IntN(4)}
	if row := int(y); row >= 0 && row < s.h {
		s.fgRunes[row*s.w+col] = s.glyph(set)
	}
}

func (s *rain) spawnBG(col int, y float64, set []rune) {
	s.bg[col] = drop{active: true, headY: y, speed: 0.25 + s.rng.Float64()*0.30, length: 6 + s.rng.IntN(14)}
	if row := int(y); row >= 0 && row < s.h {
		s.bgRunes[row*s.w+col] = s.glyph(set)
	}
}

func (s *rain) resize(w, h int, d density, set []rune) {
	if w <= 0 || h <= 0 || (s.w == w && s.h == h) {
		return
	}
	s.w, s.h = w, h
	s.fg, s.bg = make([]drop, w), make([]drop, w)
	s.fgRunes, s.bgRunes = make([]rune, w*h), make([]rune, w*h)
	for i := range s.fgRunes {
		s.fgRunes[i], s.bgRunes[i] = s.glyph(set), s.glyph(set)
	}
	// warm up so frame 0 is already raining
	for range 60 {
		s.step(1, d, set)
	}
}

func (s *rain) fall(d *drop, runes []rune, x int, speed float64, set []rune) {
	prev := int(d.headY)
	d.headY += d.speed * speed
	cur := int(d.headY)
	for r := max(0, prev+1); r <= min(s.h-1, cur); r++ {
		runes[r*s.w+x] = s.glyph(set)
	}
	if cur-d.length > s.h {
		d.active = false
	}
}

func (s *rain) step(speed float64, d density, set []rune) {
	if s.w <= 0 || s.h <= 0 {
		return
	}
	for x := 0; x < s.w; x++ {
		f := &s.fg[x]
		switch {
		case f.active:
			s.fall(f, s.fgRunes, x, speed, set)
			// trail shimmer
			if y := int(f.headY) - 1 - s.rng.IntN(max(1, min(f.length, s.h))); s.rng.Float64() < 0.12 && y >= 0 && y < s.h {
				s.fgRunes[y*s.w+x] = s.glyph(set)
			}
		case s.rng.Float64() < d.fg:
			s.spawnFG(x, 0, set)
		}
		b := &s.bg[x]
		switch {
		case b.active:
			s.fall(b, s.bgRunes, x, speed, set)
		case s.rng.Float64() < d.bg:
			s.spawnBG(x, 0, set)
		}
	}
	if s.sweep.active {
		s.traceStep(set)
	} else if s.ptrTTL > 0 {
		s.ptrTTL--
	}
}

// burst drops a small cluster at a cell
func (s *rain) burst(col, row int, set []rune, speed float64, pointer bool) {
	if s.w <= 0 || s.h <= 0 {
		return
	}
	col, row = max(0, min(s.w-1, col)), max(0, min(s.h-1, row))
	s.spawnFG(col, float64(row), set)
	s.fg[col].speed, s.fg[col].length = speed, 18+s.rng.IntN(7)
	for _, n := range [2]struct {
		x    int
		odds float64
		len  int
	}{{col + 1, 0.70, 16}, {col - 1, 0.45, 15}} {
		if n.x < 0 || n.x >= s.w || s.rng.Float64() >= n.odds {
			continue
		}
		s.spawnFG(n.x, float64(max(0, row-1)), set)
		s.fg[n.x].speed = max(0.35, speed-0.06+s.rng.Float64()*0.10)
		s.fg[n.x].length = n.len + s.rng.IntN(7)
	}
	if pointer {
		s.ptrX, s.ptrY, s.ptrTTL = col, row, 6
	}
}

func (s *rain) click(col, row int, set []rune) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.burst(col, row, set, 0.85, false)
}

// trace starts a hand-drawn figure-8 across the rain
func (s *rain) trace() {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.rng
	s.sweep = sweep{
		active: true,
		phase:  -0.35 + (r.Float64()-0.5)*0.45,
		tilt:   (r.Float64() - 0.5) * 0.18,
		skew:   (r.Float64() - 0.5) * 0.24,
		wob1:   r.Float64() * 2 * math.Pi,
		wob2:   r.Float64() * 2 * math.Pi,
		dx:     (r.Float64() - 0.5) * 0.10,
		dy:     (r.Float64() - 0.5) * 0.12,
	}
}

func (s *rain) traceStep(set []rune) {
	const total = 145
	sw := &s.sweep
	step := sw.step
	sw.step++
	if step > total {
		sw.active, sw.hasPrev = false, false
		return
	}
	u := float64(step) / total
	// uneven tempo, like a wrist
	tempo := u + 0.04*math.Sin(2*math.Pi*u+0.4) - 0.02*math.Sin(4*math.Pi*u+sw.wob1)
	th := sw.phase + tempo*(2*math.Pi*1.06)

	// sideways lemniscate, lobes a little lopsided
	bx := math.Sin(th) * (1.0 + 0.06*math.Cos(th+sw.wob2))
	by := math.Sin(2*th) * (1.0 + sw.skew*bx)
	nx := bx + 0.055*math.Sin(3*th+sw.wob1) + 0.025*math.Cos(5*th+sw.wob2)
	ny := by + 0.065*math.Cos(3*th+sw.wob2) + 0.03*math.Sin(4*th+sw.wob1)
	cosT, sinT := math.Cos(sw.tilt), math.Sin(sw.tilt)
	rx, ry := nx*cosT-ny*sinT, nx*sinT+ny*cosT

	cx := max(1, min(s.w-2, int(math.Round(float64(s.w)*(0.50+sw.dx*(u-0.5)+0.37*rx)))))
	cy := max(1, min(s.h-2, int(math.Round(float64(s.h)*(0.48+sw.dy*(u-0.5)+0.31*ry)))))
	if !sw.hasPrev {
		s.burst(cx, cy, set, 0.44, true)
	} else {
		// fill the gap since the last step
		dx, dy := cx-sw.prevX, cy-sw.prevY
		n := max(1, max(abs(dx), abs(dy)))
		for i := 1; i <= n; i++ {
			t := float64(i) / float64(n)
			s.burst(sw.prevX+int(math.Round(float64(dx)*t)), sw.prevY+int(math.Round(float64(dy)*t)), set, 0.44, true)
		}
	}
	sw.prevX, sw.prevY, sw.hasPrev = cx, cy, true
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func (s *rain) reseed(set []rune) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.fgRunes {
		s.fgRunes[i], s.bgRunes[i] = s.glyph(set), s.glyph(set)
	}
}

// pulse starts a surge of fast streams
func (s *rain) pulse(set []rune) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for x := 0; x < s.w; x++ {
		if s.fg[x].active || s.rng.Float64() >= 0.35 {
			continue
		}
		s.spawnFG(x, float64(s.rng.IntN(max(1, s.h/3))), set)
		s.fg[x].speed = 0.95 + s.rng.Float64()*0.55
	}
}

// streams counts falling columns and the columns there are
func (s *rain) streams() (live, cols int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.fg {
		if d.active {
			live++
		}
	}
	return live, s.w
}

func (s *rain) draw(buf *term.Buffer, r term.Rect, tick int, speed float64, d density, set []rune, ink *inks) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resize(r.W, r.H, d, set)
	if tick > s.lastTick {
		for range min(6, tick-s.lastTick) {
			s.step(speed, d, set)
		}
		s.lastTick = tick
	}

	for x := 0; x < r.W; x++ {
		// far layer first
		if b := s.bg[x]; b.active {
			head := int(b.headY)
			for y := max(0, head-b.length+1); y <= min(r.H-1, head); y++ {
				t := matrix.Clamp(float64(head-y)/float64(max(1, b.length)), 0, 1)
				cell := term.Cell{Rune: s.bgRunes[y*s.w+x], Width: 1, FG: ink.far[min(len(ink.far)-1, int(t*float64(len(ink.far))))]}
				if ink.dimTail {
					cell.Attrs = style.AttrDim
				}
				buf.SetCell(r.X+x, r.Y+y, cell)
			}
		}
		f := s.fg[x]
		if !f.active {
			continue
		}
		head := int(f.headY)
		for y := max(0, head-f.length+1); y <= min(r.H-1, head); y++ {
			cell := term.Cell{Rune: s.fgRunes[y*s.w+x], Width: 1}
			switch dist := head - y; {
			case dist == 0:
				cell.FG, cell.Attrs = ink.head, style.AttrBold
			case dist == 1:
				cell.FG, cell.Attrs = ink.nearHead, style.AttrBold
			case dist <= 3:
				cell.FG = ink.bright
			case dist == f.glint+3:
				cell.FG = ink.nearHead
			default:
				t := matrix.Clamp(float64(dist-3)/float64(max(1, f.length-3)), 0, 1)
				i := min(len(ink.tail)-1, int(t*float64(len(ink.tail))))
				cell.FG = ink.tail[i]
				if ink.dimTail && i >= len(ink.tail)-2 {
					cell.Attrs = style.AttrDim
				}
			}
			buf.SetCell(r.X+x, r.Y+y, cell)
		}
	}

	if s.ptrTTL > 0 && s.ptrX < r.W && s.ptrY < r.H {
		buf.SetCell(r.X+s.ptrX, r.Y+s.ptrY, term.Cell{Rune: '◈', Width: 1, FG: ink.head, Attrs: style.AttrBold})
	}
}
