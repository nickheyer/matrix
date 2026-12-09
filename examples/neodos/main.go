package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"sync"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/anim"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

type charsetMode uint8

const (
	charsetKatakana charsetMode = iota
	charsetASCII
	charsetBinary
)

func (m charsetMode) Name() string {
	switch m {
	case charsetKatakana:
		return "KATAKANA"
	case charsetASCII:
		return "ASCII"
	case charsetBinary:
		return "BINARY"
	default:
		return "KATAKANA"
	}
}

func (m charsetMode) Runes() []rune {
	switch m {
	case charsetASCII:
		return asciiGlyphs
	case charsetBinary:
		return binaryGlyphs
	default:
		return katakanaGlyphs
	}
}

type densityMode uint8

const (
	densityLow densityMode = iota
	densityNormal
	densityDense
)

func (d densityMode) Name() string {
	switch d {
	case densityLow:
		return "LOW"
	case densityNormal:
		return "NORMAL"
	case densityDense:
		return "DENSE"
	default:
		return "NORMAL"
	}
}

func (d densityMode) FillProb() float64 {
	switch d {
	case densityLow:
		return 0.06
	case densityDense:
		return 0.28
	default:
		return 0.15
	}
}

func (d densityMode) BgFillProb() float64 {
	switch d {
	case densityLow:
		return 0.04
	case densityDense:
		return 0.18
	default:
		return 0.10
	}
}

var (
	// Strictly single-cell-width half-width katakana, digits, and ASCII symbols.
	katakanaGlyphs = []rune(
		"ｦｧｨｩｪｫｬｭｮｯｰｱｲｳｴｵｶｷｸｹｺｻｼｽｾｿﾀﾁﾂﾃﾄﾅﾆﾇﾈﾉﾊﾋﾌﾍﾎﾏﾐﾑﾒﾓﾔﾕﾖﾗﾘﾙﾚﾛﾜﾝ" +
			"0123456789:.*=+-<>|",
	)
	asciiGlyphs  = []rune("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ@#$%&*+-=<>:|/")
	binaryGlyphs = []rune("01")
)

var (
	colorCanvasBg   = style.Hex("#030805")
	colorHead       = style.Hex("#e8fff4")
	colorHeadGlowBg = style.Hex("#092415")
	colorNearHead   = style.Hex("#66ffaa")
	colorBodyBright = style.Hex("#00ff66")
	colorBodyMid    = style.Hex("#00d856")
	colorBodyDark   = style.Hex("#065c28")
	colorTailFade   = style.Hex("#041c0d")
	colorBgNear     = style.Hex("#0b4221")
	colorBgFar      = style.Hex("#041a0d")

	// Precomputed discrete truecolor ramps avoid thrashing terminal/xterm.js glyph caches
	// with hundreds of unique 24-bit (rune, RGB) combinations while preserving smooth fades.
	fgTailLUT = buildFGTailLUT(8)
	bgTailLUT = buildBGTailLUT(3)
)

func buildFGTailLUT(steps int) []style.Color {
	lut := make([]style.Color, steps)
	for i := range steps {
		frac := float64(i) / float64(max(1, steps-1))
		if frac < 0.55 {
			lut[i] = colorBodyMid.Lerp(colorBodyDark, frac/0.55)
		} else {
			lut[i] = colorBodyDark.Lerp(colorTailFade, (frac-0.55)/0.45)
		}
	}
	return lut
}

func buildBGTailLUT(steps int) []style.Color {
	lut := make([]style.Color, steps)
	for i := range steps {
		t := float64(i) / float64(max(1, steps-1))
		lut[i] = colorBgNear.Lerp(colorBgFar, t)
	}
	return lut
}

var promptScript = []string{
	"> Wake up, Neo...",
	"> The Matrix has you.",
	"> Follow the white rabbit.",
}

type rainDrop struct {
	active bool
	headY  float64
	speed  float64
	length int
	glint  int
}

type rainSim struct {
	mu             sync.Mutex
	rng            *rand.Rand
	w, h           int
	fg             []rainDrop
	bg             []rainDrop
	fgRunes        []rune
	bgRunes        []rune
	lastTick       int
	pointerX       int
	pointerY       int
	pointerTTL     int
	sweepActive    bool
	sweepStep      int
	sweepPrevX     int
	sweepPrevY     int
	sweepHasPrev   bool
	sweepSeedPhase float64
	sweepTilt      float64
	sweepLobeSkew  float64
	sweepWobblePh1 float64
	sweepWobblePh2 float64
	sweepDriftX    float64
	sweepDriftY    float64
}

func newRainSim() *rainSim {
	return &rainSim{
		rng: rand.New(rand.NewPCG(0x4E454F, 0x444F53)),
	}
}

func (s *rainSim) randGlyph(cs charsetMode) rune {
	glyphs := cs.Runes()
	return glyphs[s.rng.IntN(len(glyphs))]
}

func (s *rainSim) spawnFG(col int, initialY float64, cs charsetMode) {
	s.fg[col] = rainDrop{
		active: true,
		headY:  initialY,
		speed:  0.55 + s.rng.Float64()*0.80,
		length: 10 + s.rng.IntN(22),
		glint:  1 + s.rng.IntN(4),
	}
	row := int(initialY)
	if row >= 0 && row < s.h {
		s.fgRunes[row*s.w+col] = s.randGlyph(cs)
	}
}

func (s *rainSim) spawnBG(col int, initialY float64, cs charsetMode) {
	s.bg[col] = rainDrop{
		active: true,
		headY:  initialY,
		speed:  0.25 + s.rng.Float64()*0.30,
		length: 6 + s.rng.IntN(14),
	}
	row := int(initialY)
	if row >= 0 && row < s.h {
		s.bgRunes[row*s.w+col] = s.randGlyph(cs)
	}
}

func (s *rainSim) ensureSizeLocked(w, h int, density densityMode, cs charsetMode) {
	if w <= 0 || h <= 0 {
		return
	}
	if s.w == w && s.h == h {
		return
	}
	s.w = w
	s.h = h
	s.fg = make([]rainDrop, w)
	s.bg = make([]rainDrop, w)
	s.fgRunes = make([]rune, w*h)
	s.bgRunes = make([]rune, w*h)
	for i := range s.fgRunes {
		s.fgRunes[i] = s.randGlyph(cs)
		s.bgRunes[i] = s.randGlyph(cs)
	}
	// Pre-warm 60 ticks deterministically so frame 0 is lush and snapshot-stable.
	for range 60 {
		s.stepLocked(1.0, density, cs)
	}
}

func (s *rainSim) stepLocked(speed float64, density densityMode, cs charsetMode) {
	if s.w <= 0 || s.h <= 0 {
		return
	}
	fillFG := density.FillProb()
	fillBG := density.BgFillProb()

	for x := 0; x < s.w; x++ {
		d := &s.fg[x]
		if !d.active {
			if s.rng.Float64() < fillFG {
				s.spawnFG(x, 0, cs)
			}
		} else {
			prevRow := int(d.headY)
			d.headY += d.speed * speed
			curRow := int(d.headY)
			if curRow > prevRow {
				for r := max(0, prevRow+1); r <= min(s.h-1, curRow); r++ {
					s.fgRunes[r*s.w+x] = s.randGlyph(cs)
				}
			}
			// Subtle mid-trail glyph shimmer.
			if s.rng.Float64() < 0.12 && s.h > 0 {
				mutY := curRow - 1 - s.rng.IntN(max(1, min(d.length, s.h)))
				if mutY >= 0 && mutY < s.h {
					s.fgRunes[mutY*s.w+x] = s.randGlyph(cs)
				}
			}
			if curRow-d.length > s.h {
				d.active = false
			}
		}

		b := &s.bg[x]
		if !b.active {
			if s.rng.Float64() < fillBG {
				s.spawnBG(x, 0, cs)
			}
		} else {
			prevRow := int(b.headY)
			b.headY += b.speed * speed
			curRow := int(b.headY)
			if curRow > prevRow {
				for r := max(0, prevRow+1); r <= min(s.h-1, curRow); r++ {
					s.bgRunes[r*s.w+x] = s.randGlyph(cs)
				}
			}
			if curRow-b.length > s.h {
				b.active = false
			}
		}
	}

	if s.sweepActive {
		s.advanceSweepLocked(cs)
	} else if s.pointerTTL > 0 {
		s.pointerTTL--
	}
}

func (s *rainSim) spawnBurstClusterLocked(col, row int, cs charsetMode, speed float64, showPointer bool) {
	if s.w <= 0 || s.h <= 0 {
		return
	}
	col = max(0, min(s.w-1, col))
	row = max(0, min(s.h-1, row))
	s.spawnFG(col, float64(row), cs)
	s.fg[col].speed = speed
	s.fg[col].length = 18 + s.rng.IntN(7)
	if col+1 < s.w && s.rng.Float64() < 0.70 {
		s.spawnFG(col+1, float64(max(0, row-1)), cs)
		s.fg[col+1].speed = max(0.35, speed-0.06+s.rng.Float64()*0.10)
		s.fg[col+1].length = 16 + s.rng.IntN(7)
	}
	if col-1 >= 0 && s.rng.Float64() < 0.45 {
		s.spawnFG(col-1, float64(max(0, row-1)), cs)
		s.fg[col-1].speed = max(0.35, speed-0.06+s.rng.Float64()*0.10)
		s.fg[col-1].length = 15 + s.rng.IntN(7)
	}
	if showPointer {
		s.pointerX = col
		s.pointerY = row
		s.pointerTTL = 6
	}
}

func (s *rainSim) startFigure8Sweep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepActive = true
	s.sweepStep = 0
	s.sweepHasPrev = false
	s.sweepSeedPhase = -0.35 + (s.rng.Float64()-0.5)*0.45
	s.sweepTilt = (s.rng.Float64() - 0.5) * 0.18
	s.sweepLobeSkew = (s.rng.Float64() - 0.5) * 0.24
	s.sweepWobblePh1 = s.rng.Float64() * 2 * math.Pi
	s.sweepWobblePh2 = s.rng.Float64() * 2 * math.Pi
	s.sweepDriftX = (s.rng.Float64() - 0.5) * 0.10
	s.sweepDriftY = (s.rng.Float64() - 0.5) * 0.12
}

func (s *rainSim) advanceSweepLocked(cs charsetMode) {
	const totalSteps = 145
	step := s.sweepStep
	s.sweepStep++

	if step > totalSteps {
		s.sweepActive = false
		s.sweepHasPrev = false
		return
	}

	u := float64(step) / float64(totalSteps)
	// Gentle non-uniform human tempo (slight wrist acceleration/lingering, strictly monotonic).
	tempoU := u + 0.04*math.Sin(2*math.Pi*u+0.4) - 0.02*math.Sin(4*math.Pi*u+s.sweepWobblePh1)
	theta := s.sweepSeedPhase + tempoU*(2*math.Pi*1.06)

	// Sideways figure-8 (Gerono lemniscate) with subtle lobe asymmetry and slow organic hand drift.
	bx := math.Sin(theta)
	by := math.Sin(2 * theta)
	bx *= 1.0 + 0.06*math.Cos(theta+s.sweepWobblePh2)
	by *= 1.0 + s.sweepLobeSkew*bx

	nx := bx + 0.055*math.Sin(3*theta+s.sweepWobblePh1) + 0.025*math.Cos(5*theta+s.sweepWobblePh2)
	ny := by + 0.065*math.Cos(3*theta+s.sweepWobblePh2) + 0.03*math.Sin(4*theta+s.sweepWobblePh1)

	cosT, sinT := math.Cos(s.sweepTilt), math.Sin(s.sweepTilt)
	rx := nx*cosT - ny*sinT
	ry := nx*sinT + ny*cosT

	xPos := float64(s.w) * (0.50 + s.sweepDriftX*(u-0.5) + 0.37*rx)
	yPos := float64(s.h) * (0.48 + s.sweepDriftY*(u-0.5) + 0.31*ry)
	cx := max(1, min(s.w-2, int(math.Round(xPos))))
	cy := max(1, min(s.h-2, int(math.Round(yPos))))

	if s.sweepHasPrev {
		dx := cx - s.sweepPrevX
		dy := cy - s.sweepPrevY
		steps := max(1, max(absInt(dx), absInt(dy)))
		for i := 1; i <= steps; i++ {
			t := float64(i) / float64(steps)
			ix := s.sweepPrevX + int(math.Round(float64(dx)*t))
			iy := s.sweepPrevY + int(math.Round(float64(dy)*t))
			s.spawnBurstClusterLocked(ix, iy, cs, 0.44, true)
		}
	} else {
		s.spawnBurstClusterLocked(cx, cy, cs, 0.44, true)
	}
	s.sweepPrevX = cx
	s.sweepPrevY = cy
	s.sweepHasPrev = true
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func (s *rainSim) reseedCharset(cs charsetMode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.fgRunes {
		s.fgRunes[i] = s.randGlyph(cs)
		s.bgRunes[i] = s.randGlyph(cs)
	}
}

func (s *rainSim) pulse(cs charsetMode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.w <= 0 || s.h <= 0 {
		return
	}
	for x := 0; x < s.w; x++ {
		if !s.fg[x].active && s.rng.Float64() < 0.35 {
			s.spawnFG(x, float64(s.rng.IntN(max(1, s.h/3))), cs)
			s.fg[x].speed = 0.95 + s.rng.Float64()*0.55
		}
	}
}

func (s *rainSim) spawnBurstAt(col, row int, cs charsetMode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.spawnBurstClusterLocked(col, row, cs, 0.85, false)
}

func (s *rainSim) activeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, d := range s.fg {
		if d.active {
			n++
		}
	}
	return n
}

func (s *rainSim) render(buf *term.Buffer, r term.Rect, tick int, speed float64, density densityMode, cs charsetMode) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	s.ensureSizeLocked(r.W, r.H, density, cs)
	if tick > s.lastTick {
		steps := min(6, tick-s.lastTick)
		for i := 0; i < steps; i++ {
			s.stepLocked(speed, density, cs)
		}
		s.lastTick = tick
	}

	for x := 0; x < r.W; x++ {
		// Background parallax layer first.
		bgDrop := s.bg[x]
		if bgDrop.active {
			head := int(bgDrop.headY)
			minY := max(0, head-bgDrop.length+1)
			maxY := min(r.H-1, head)
			for y := minY; y <= maxY; y++ {
				dist := head - y
				t := anim.Clamp(float64(dist)/float64(max(1, bgDrop.length)), 0, 1)
				idx := min(len(bgTailLUT)-1, int(t*float64(len(bgTailLUT))))
				buf.SetCell(r.X+x, r.Y+y, term.Cell{
					Rune:  s.bgRunes[y*s.w+x],
					Width: 1,
					FG:    bgTailLUT[idx],
					Attrs: style.AttrDim,
				})
			}
		}

		// Foreground primary rain layer on top.
		fgDrop := s.fg[x]
		if !fgDrop.active {
			continue
		}
		head := int(fgDrop.headY)
		minY := max(0, head-fgDrop.length+1)
		maxY := min(r.H-1, head)
		for y := minY; y <= maxY; y++ {
			dist := head - y
			ch := s.fgRunes[y*s.w+x]
			var fg style.Color
			var bg style.Color
			attrs := style.AttrNone

			switch {
			case dist == 0:
				fg = colorHead
				bg = colorHeadGlowBg
				attrs = style.AttrBold
			case dist == 1:
				fg = colorNearHead
				attrs = style.AttrBold
			case dist <= 3:
				fg = colorBodyBright
			default:
				frac := anim.Clamp(float64(dist-3)/float64(max(1, fgDrop.length-3)), 0, 1)
				idx := min(len(fgTailLUT)-1, int(frac*float64(len(fgTailLUT))))
				fg = fgTailLUT[idx]
				if dist == fgDrop.glint+3 {
					fg = colorNearHead
				}
				if idx >= len(fgTailLUT)-2 {
					attrs = style.AttrDim
				}
			}

			buf.SetCell(r.X+x, r.Y+y, term.Cell{
				Rune:  ch,
				Width: 1,
				FG:    fg,
				BG:    bg,
				Attrs: attrs,
			})
		}
	}

	if s.pointerTTL > 0 && s.pointerX >= 0 && s.pointerX < r.W && s.pointerY >= 0 && s.pointerY < r.H {
		buf.SetCell(r.X+s.pointerX, r.Y+s.pointerY, term.Cell{
			Rune:  '◈',
			Width: 1,
			FG:    colorHead,
			BG:    colorHeadGlowBg,
			Attrs: style.AttrBold,
		})
	}
}

func computeTypewriterLines(tick int) ([]string, int) {
	const pauseTicks = 10
	out := make([]string, len(promptScript))
	rem := max(0, tick)
	activeLine := len(promptScript) - 1

	for i, line := range promptScript {
		runes := []rune(line)
		if rem <= len(runes) {
			out[i] = string(runes[:rem])
			activeLine = i
			return out, activeLine
		}
		out[i] = line
		rem -= len(runes)
		if i < len(promptScript)-1 {
			if rem < pauseTicks {
				activeLine = i
				return out, activeLine
			}
			rem -= pauseTicks
		}
	}
	return out, activeLine
}

func main() {
	if err := matrix.RunWith(App,
		matrix.WithTitle("NEO-DOS // Matrix"),
		matrix.WithTheme(&style.MatrixNeon),
		devtools.Option(),
	); err != nil {
		fmt.Fprintf(os.Stderr, "matrix error: %v\n", err)
		os.Exit(1)
	}
}

// App renders the NEODOS Matrix digital rain visualizer with a nested DOS prompt overlay.
func App(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	win := matrix.UseWindowSize(c)

	running, setRunning := matrix.UseState(c, true)
	speed, setSpeed := matrix.UseState(c, 1.0)
	density, setDensity := matrix.UseState(c, densityNormal)
	charset, setCharset := matrix.UseState(c, charsetKatakana)
	showPrompt, setShowPrompt := matrix.UseState(c, true)
	tick, setTick := matrix.UseStateFunc(c, 0)
	_, setBurstSeq := matrix.UseStateFunc(c, 0)

	simRef := matrix.UseRef(c, newRainSim())
	sim := simRef.Current

	interval := 33 * time.Millisecond
	if !running {
		interval = 0
	}
	matrix.UseInterval(c, interval, func() {
		setTick(func(n int) int { return n + 1 })
	})

	reg := keymap.MustNewStrict(
		keymap.Binding{
			ID:         "pause",
			Keys:       []string{"space"},
			Category:   "Stream",
			Title:      "Pause / Resume Rain",
			ShortLabel: "Pause",
			Priority:   90,
			Run:        func() { setRunning(!running) },
		},
		keymap.Binding{
			ID:         "faster",
			Keys:       []string{"+", "="},
			Category:   "Stream",
			Title:      "Speed Up",
			ShortLabel: "Faster",
			Priority:   80,
			Run:        func() { setSpeed(min(2.5, speed+0.25)) },
		},
		keymap.Binding{
			ID:         "slower",
			Keys:       []string{"-"},
			Category:   "Stream",
			Title:      "Slow Down",
			ShortLabel: "Slower",
			Priority:   75,
			Run:        func() { setSpeed(max(0.25, speed-0.25)) },
		},
		keymap.Binding{
			ID:         "density",
			Keys:       []string{"d"},
			Category:   "Visual",
			Title:      "Cycle Density",
			ShortLabel: "Density",
			Priority:   70,
			Run:        func() { setDensity((density + 1) % 3) },
		},
		keymap.Binding{
			ID:         "charset",
			Keys:       []string{"c"},
			Category:   "Visual",
			Title:      "Cycle Charset",
			ShortLabel: "Charset",
			Priority:   65,
			Run: func() {
				next := (charset + 1) % 3
				setCharset(next)
				sim.reseedCharset(next)
			},
		},
		keymap.Binding{
			ID:         "message",
			Keys:       []string{"m"},
			Category:   "Overlay",
			Title:      "Toggle Nested DOS Prompt",
			ShortLabel: "Prompt",
			Priority:   60,
			Run:        func() { setShowPrompt(!showPrompt) },
		},
		keymap.Binding{
			ID:         "pulse",
			Keys:       []string{"r"},
			Category:   "Visual",
			Title:      "Glitch Pulse Surge",
			ShortLabel: "Pulse",
			Priority:   55,
			Run: func() {
				sim.pulse(charset)
				setBurstSeq(func(n int) int { return n + 1 })
			},
		},
		keymap.Binding{
			ID:            "sweep",
			Keys:          []string{"x"},
			Category:      "Visual",
			Title:         "Sweep Figure-8 Pattern",
			HideFromHints: true,
			Priority:      50,
			Run: func() {
				sim.startFigure8Sweep()
				setBurstSeq(func(n int) int { return n + 1 })
			},
		},
		keymap.Binding{
			ID:         "quit",
			Keys:       []string{"q", "ctrl+q"},
			Category:   "App",
			Title:      "Quit",
			ShortLabel: "Quit",
			Priority:   10,
			Run:        app.Quit,
		},
	)
	km := keymap.UseKeymap(c, reg)

	rateLabel := "30Hz"
	if !running {
		rateLabel = "PAUSED"
	}
	activeStreams := sim.activeCount()
	rightStats := rateLabel
	if activeStreams > 0 {
		rightStats = fmt.Sprintf("%d streams • %s", activeStreams, rateLabel)
	}

	header := matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				Height:         style.Cells(1),
				BG:             th.SurfaceElevated,
				Padding:        style.PadXY(1, 0),
				JustifyContent: style.JustifySpaceBetween,
				NoShrink:       true,
			},
		},
		matrix.Text("◆ NEO-DOS", style.Style{
			GradientFrom: th.GradientStart,
			GradientTo:   th.GradientEnd,
			Attrs:        style.AttrBold,
			TextWrap:     style.WrapNone,
			NoShrink:     true,
		}),
		matrix.Text(rightStats, style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}),
	)

	viewport := matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		sim.render(buf, r, tick, speed, density, charset)
	}, matrix.HostProps{
		TestID: "viewport-neodos",
		Style: style.Style{
			FlexGrow:    1,
			Border:      th.BorderPreset,
			BorderColor: th.Border,
			BorderTitle: "neodos — /dev/construct",
			BG:          colorCanvasBg,
		},
		Handlers: matrix.EventHandlers{
			OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
				if ev.Button == term.MouseLeft {
					sim.spawnBurstAt(ev.LocalX, ev.LocalY, charset)
					setBurstSeq(func(n int) int { return n + 1 })
				}
			},
			OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
				if ev.Action == term.MouseDrag {
					sim.spawnBurstAt(ev.LocalX, ev.LocalY, charset)
					setBurstSeq(func(n int) int { return n + 1 })
				}
			},
		},
	})

	var promptOverlay matrix.Node
	if showPrompt && win.W >= 46 && win.H >= 14 {
		lines, activeLine := computeTypewriterLines(tick)
		cursorVisible := (tick/12)%2 == 0
		lineNodes := make([]matrix.Node, 0, len(lines))
		for i, text := range lines {
			display := text
			if i == activeLine && cursorVisible {
				display += "█"
			}
			if display == "" {
				display = " "
			}
			fg := colorBodyBright
			if i == activeLine {
				fg = colorHead
			}
			lineNodes = append(lineNodes, matrix.Text(display, style.Style{
				FG:            fg,
				Attrs:         style.AttrBold,
				TextWrap:      style.WrapNone,
				PointerEvents: style.PointerNone,
			}))
		}

		promptOverlay = matrix.Portal(
			matrix.PortalProps{ZIndex: 100},
			matrix.Box(
				matrix.HostProps{
					Style: style.Style{
						Width:          style.Pct(100),
						Height:         style.Pct(100),
						JustifyContent: style.JustifyCenter,
						AlignItems:     style.AlignCenter,
						PointerEvents:  style.PointerNone,
					},
				},
				matrix.Col(
					matrix.HostProps{
						TestID: "neodos-prompt",
						Style: style.Style{
							Width:         style.Cells(40),
							BG:            style.RGBA(4, 14, 9, 222),
							Border:        style.BorderRounded,
							BorderColor:   style.Hex("#00f5a0"),
							BorderTitle:   "NEO-DOS // tty0",
							Shadow:        true,
							ShadowColor:   style.RGBA(0, 0, 0, 180),
							Padding:       style.PadXY(2, 1),
							PointerEvents: style.PointerNone,
						},
					},
					lineNodes...,
				),
			),
		)
	}

	return matrix.Col(
		matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas}},
		header,
		matrix.Box(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden}},
			viewport,
		),
		ui.StatusBar(ui.StatusBarProps{
			Hints: km.Hints(7),
		}),
		promptOverlay,
	)
}
