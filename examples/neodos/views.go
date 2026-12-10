package main

import (
	"fmt"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

const frame = 33 * time.Millisecond

type rainProps struct {
	sim     *rain
	running bool
	speed   float64
	dense   density
	set     []rune
	ink     *inks
}

// rainLayer owns the tick, so the console above it rerenders only when touched
func rainLayer(c *matrix.Ctx, p rainProps) matrix.Node {
	tick, setTick := matrix.UseStateFunc(c, 0)
	_, repaint := matrix.UseStateFunc(c, 0)
	every := frame
	if !p.running {
		every = 0
	}
	matrix.UseInterval(c, every, func() { setTick(func(n int) int { return n + 1 }) })

	hit := func(ev *matrix.SyntheticMouseEvent) {
		p.sim.click(ev.LocalX, ev.LocalY, p.set)
		repaint(func(n int) int { return n + 1 }) // shows while paused too
	}
	return matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		p.sim.draw(buf, r, tick, p.speed, p.dense, p.set, p.ink)
	}, matrix.HostProps{
		TestID: "rain",
		Style: style.Style{
			Position: style.PositionAbsolute,
			Top:      style.IntPtr(0),
			Left:     style.IntPtr(0),
			Width:    style.Pct(100),
			Height:   style.Pct(100),
			BG:       p.ink.canvas,
		},
		Handlers: matrix.EventHandlers{
			OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
				if ev.Button == term.MouseLeft {
					hit(ev)
				}
			},
			OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
				if ev.Action == term.MouseDrag {
					hit(ev)
				}
			},
		},
	})
}

type statusProps struct {
	glyphs, dense string
	speed         float64
}

func status(_ *matrix.Ctx, p statusProps) matrix.Node {
	return neo.Pill(neo.PillProps{
		Glass:  true,
		TestID: "status",
		Children: matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 2}},
			neo.Text(neo.TextProps{Content: "NEO-DOS", Bold: true, Color: neo.ColorSuccess}),
			neo.Text(neo.TextProps{Content: fmt.Sprintf("%s · %s · %.2f×", p.glyphs, p.dense, p.speed), Secondary: true}),
		),
	})
}

type readoutProps struct {
	sim     *rain
	running bool
}

// readout samples the stream count twice a second
func readout(c *matrix.Ctx, p readoutProps) matrix.Node {
	live := useStreams(c, p.sim, p.running)
	rate := "30Hz"
	if !p.running {
		rate = "PAUSED"
	}
	return neo.Pill(neo.PillProps{Label: fmt.Sprintf("%d streams · %s", live, rate), Glass: true, TestID: "readout"})
}

func useStreams(c *matrix.Ctx, sim *rain, on bool) int {
	_, bump := matrix.UseStateFunc(c, 0)
	every := 500 * time.Millisecond
	if !on {
		every = 0
	}
	matrix.UseInterval(c, every, func() { bump(func(n int) int { return n + 1 }) })
	live, _ := sim.streams()
	return live
}

type hintProps struct {
	hints []ui.KeyHint
}

func hintStrip(c *matrix.Ctx, p hintProps) matrix.Node {
	th := neo.UseTheme(c)
	keyFG := th.Palette.Success.ToStyleColor()
	items := make([]matrix.Node, 0, len(p.hints))
	for _, h := range p.hints {
		items = append(items, matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
			matrix.Text(h.Key, style.Style{FG: keyFG, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
			neo.Text(neo.TextProps{Content: h.Label, Secondary: true}),
		).WithKey(h.Key))
	}
	return matrix.Row(
		matrix.HostProps{Style: style.Style{JustifyContent: style.JustifyCenter, Padding: style.PadTRBL(0, 2, 1, 2), NoShrink: true, PointerEvents: style.PointerNone}},
		neo.Card(neo.CardProps{Glass: true, Horizontal: true, Rounded: neo.RadiusPill, Gap: 3, Padding: style.PadXY(2, 0), TestID: "hints"}, items...),
	)
}

type ttyProps struct {
	running  bool
	choosing bool
	taken    pill
	onTyped  func(bool)
	onRed    func()
	onBlue   func()
	onEnd    func()
}

// tty is the nested prompt: carrier light, transcript, then the choice
func tty(c *matrix.Ctx, p ttyProps) matrix.Node {
	// a tty0 that comes back types its lines again before it offers the choice
	matrix.UseEffect(c, func() matrix.Cleanup {
		p.onTyped(false)
		return nil
	}, matrix.OnMount)

	lines := bootLines
	done, linger := func() { p.onTyped(true) }, time.Duration(0)
	switch p.taken {
	case redPill:
		lines, done = append(lines[:len(lines):len(lines)], redLine), nil
	case bluePill:
		// let the last line be read
		lines, done, linger = append(lines[:len(lines):len(lines)], blueLine), p.onEnd, 1500*time.Millisecond
	}

	// same box paused, so the lines do not jump
	var carrier matrix.Node = matrix.Box(matrix.HostProps{Style: style.Style{Width: style.Cells(5), Height: style.Cells(3), NoShrink: true}})
	if p.running {
		carrier = neo.LoadingMatrix(neo.LoadingMatrixProps{Color: neo.ColorSuccess, TestID: "carrier"})
	}

	var choice matrix.Node
	if p.choosing {
		choice = matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 3, JustifyContent: style.JustifyCenter, Width: style.Pct(100)}},
			neo.Pill(neo.PillProps{Label: "red pill", Color: neo.ColorError, Filled: true, TestID: "red-pill", OnClick: p.onRed}),
			neo.Pill(neo.PillProps{Label: "blue pill", Color: neo.ColorPrimary, Filled: true, TestID: "blue-pill", OnClick: p.onBlue}),
		)
	}

	return neo.Card(
		neo.CardProps{
			Title:   "tty0",
			Glass:   true,
			Shadow:  true,
			Width:   style.Cells(48),
			Padding: style.PadXY(2, 1),
			Gap:     1,
			Footer:  choice,
			TestID:  "tty0",
		},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 3, AlignItems: style.AlignStart}},
			carrier,
			matrix.FC(transcript, transcriptProps{lines: lines, linger: linger, onDone: done}),
		),
	)
}

type transcriptProps struct {
	lines  []string
	linger time.Duration // rest after the last line
	onDone func()
}

// transcript types lines one after another and keeps the finished ones
func transcript(c *matrix.Ctx, p transcriptProps) matrix.Node {
	at, setAt := matrix.UseState(c, 0)
	resting, setResting := matrix.UseState(c, false)
	rest := time.Duration(0)
	switch {
	case resting && at == len(p.lines)-1 && p.linger > 0:
		rest = p.linger
	case resting:
		rest = 330 * time.Millisecond
	}
	matrix.UseInterval(c, rest, func() {
		setResting(false)
		setAt(at + 1)
	})
	finished := at >= len(p.lines)
	matrix.UseEffect(c, func() matrix.Cleanup {
		if finished && p.onDone != nil {
			p.onDone()
		}
		return nil
	}, finished, len(p.lines))

	rows := make([]matrix.Node, 0, len(p.lines))
	for i, line := range p.lines {
		var body matrix.Node
		switch {
		case i < at:
			body = neo.Text(neo.TextProps{Content: line, Bold: true, Color: neo.ColorSuccess})
		case i == at && !resting:
			body = neo.Typewriter(neo.TypewriterProps{
				Lines:      []string{line},
				Speed:      frame,
				CaretChar:  "█",
				Color:      neo.ColorSuccess,
				Style:      style.Style{Attrs: style.AttrBold},
				OnComplete: func() { setResting(true) },
			})
		case i == at:
			body = neo.Text(neo.TextProps{Content: line + "█", Bold: true, Color: neo.ColorSuccess})
		default:
			body = matrix.Text(" ")
		}
		rows = append(rows, matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, Height: style.Cells(1)}},
			neo.Text(neo.TextProps{Content: ">", Secondary: true}),
			body,
		).WithKey(fmt.Sprint("line-", i)))
	}
	return matrix.Col(matrix.HostProps{Style: style.Style{FlexGrow: 1}}, rows...)
}

type operatorProps struct {
	open      bool
	width     int
	rows      int
	sim       *rain
	running   bool
	speed     float64
	dense     int
	glyphs    int
	prompt    bool
	onClose   func()
	onRunning func(bool)
	onSpeed   func(float64)
	onDense   func(int)
	onGlyphs  func(int)
	onPrompt  func(bool)
	onPulse   func()
	onTrace   func()
}

func worldName(m neo.Mode) string {
	if m == neo.ModeLight {
		return "construct"
	}
	return "matrix"
}

func field(label, value string, control matrix.Node) matrix.Node {
	return matrix.Col(
		matrix.HostProps{Style: style.Style{Width: style.Pct(100), NoShrink: true}},
		matrix.Row(
			matrix.HostProps{Style: style.Style{JustifyContent: style.JustifySpaceBetween}},
			neo.Text(neo.TextProps{Content: label, Secondary: true}),
			neo.Text(neo.TextProps{Content: value, Bold: true}),
		),
		control,
	)
}

// operator is the deck: every control drives the rain, or the light on the deck itself
func operator(c *matrix.Ctx, p operatorProps) matrix.Node {
	th := neo.UseTheme(c)
	live := useStreams(c, p.sim, p.open && p.running)
	_, cols := p.sim.streams()

	sets := make([]neo.TabItem, len(glyphSets))
	for i, g := range glyphSets {
		sets[i] = neo.TabItem{ID: fmt.Sprint(i), Label: g.label}
	}
	rates := make([]neo.TabItem, len(densities))
	for i, d := range densities {
		rates[i] = neo.TabItem{ID: fmt.Sprint(i), Label: d.label}
	}
	pick := func(fn func(int)) func(string) {
		return func(id string) {
			var i int
			if _, err := fmt.Sscan(id, &i); err == nil {
				fn(i)
			}
		}
	}

	// short terms: tighter, then rain controls only
	no, gap := false, 1
	if p.rows < 42 {
		gap = 0
	}
	body := []matrix.Node{
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 3, AlignItems: style.AlignCenter}},
			neo.Switch(neo.SwitchProps{Label: "stream", Checked: p.running, Color: neo.ColorSuccess, TestID: "sw-stream", OnChange: p.onRunning}),
			neo.Switch(neo.SwitchProps{Label: "tty0", Checked: p.prompt, Color: neo.ColorSuccess, TestID: "sw-tty0", OnChange: p.onPrompt}),
		),
		field("velocity", fmt.Sprintf("%.2f×", p.speed), neo.Range(neo.RangeProps{
			Value: p.speed, Min: minSpeed, Max: maxSpeed, Step: speedStep, Width: style.Pct(100),
			ShowValue: &no, Color: neo.ColorSuccess, TestID: "velocity", OnChange: p.onSpeed,
		})),
		field("density", "", neo.Tabs(neo.TabsProps{Items: rates, ActiveID: fmt.Sprint(p.dense), ShowPanel: &no, TestID: "density", OnChange: pick(p.onDense)})),
		field("glyphs", "", neo.Tabs(neo.TabsProps{Items: sets, ActiveID: fmt.Sprint(p.glyphs), ShowPanel: &no, TestID: "glyphs", OnChange: pick(p.onGlyphs)})),
		field("signal", fmt.Sprintf("%d / %d", live, cols), neo.Progress(neo.ProgressProps{
			Value: float64(live), Max: float64(max(1, cols)), Color: neo.ColorSuccess, Width: style.Pct(100), TestID: "signal",
		})),
	}
	if p.rows >= 32 {
		body = append(body,
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 2}},
				neo.Button(neo.ButtonProps{Label: "pulse", Color: neo.ColorSuccess, Filled: true, TestID: "btn-pulse", OnClick: p.onPulse}),
				neo.Button(neo.ButtonProps{Label: "trace", TestID: "btn-trace", OnClick: p.onTrace}),
			),
			neo.Divider(neo.DividerProps{Label: "light"}),
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 2}},
				neo.ThemeSelector(neo.ThemeSelectorProps{Label: worldName(th.Mode), TestID: "mode"}),
				neo.SourceSelector(neo.SourceSelectorProps{TestID: "source"}),
			),
			neo.RenderModeSelector(neo.RenderModeSelectorProps{Label: "relief " + th.RenderMode.String(), TestID: "render"}),
		)
	}
	return neo.Drawer(
		neo.DrawerProps{
			Open:     p.open,
			Title:    "operator",
			Width:    style.Cells(p.width),
			Glass:    true,
			Backdrop: &no,
			TestID:   "operator",
			OnClose:  p.onClose,
		},
		matrix.Col(matrix.HostProps{Style: style.Style{Gap: gap, Width: style.Pct(100)}}, body...),
	)
}
