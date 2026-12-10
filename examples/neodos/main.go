// Command neodos is NEO-DOS: digital rain behind a morphonic operator console.
package main

import (
	"fmt"
	"os"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/neo"
	"github.com/nickheyer/matrix/style"
)

func main() {
	if err := matrix.RunWith(root, matrix.WithTitle("NEO-DOS"), matrix.WithFPS(60), devtools.Option()); err != nil {
		fmt.Fprintln(os.Stderr, "neodos:", err)
		os.Exit(1)
	}
}

// the matrix is neo dark on green-black, the construct is neo light
func root(c *matrix.Ctx) matrix.Node {
	mode, setMode := matrix.UseState(c, neo.ModeDark)
	bg, text := &matrixBG, &matrixText
	if mode == neo.ModeLight {
		bg, text = nil, &constructText
	}
	return neo.ThemeProvider(
		neo.ThemeProviderProps{
			Mode:             &mode,
			OnModeChange:     setMode,
			Background:       bg,
			Text:             text,
			SyncRuntimeTheme: true,
		},
		matrix.FC0(console),
	)
}

type pill uint8

const (
	noPill pill = iota
	redPill
	bluePill
)

const (
	deckWide   = 46
	deckNarrow = 40
)

func console(c *matrix.Ctx) matrix.Node {
	app := matrix.UseApp(c)
	th := neo.UseTheme(c)
	win := matrix.UseWindowSize(c)

	running, setRunning := matrix.UseState(c, true)
	speed, setSpeed := matrix.UseState(c, 1.0)
	dense, setDense := matrix.UseState(c, 1)
	glyphs, setGlyphs := matrix.UseState(c, 0)
	prompt, setPrompt := matrix.UseState(c, true)
	deck, setDeck := matrix.UseState(c, false)
	typed, setTyped := matrix.UseState(c, false) // boot lines are out
	taken, setTaken := matrix.UseState(c, noPill)

	sim := matrix.UseRef(c, newRain()).Current
	set := glyphSets[glyphs].runes

	pickGlyphs := func(i int) {
		setGlyphs(i)
		sim.reseed(glyphSets[i].runes)
	}
	takeRed := func() {
		setTaken(redPill)
		sim.pulse(set)
		sim.trace()
		setDeck(true)
	}
	takeBlue := func() { setTaken(bluePill) }

	// the stage slides aside as the deck slides in
	deckW := deckWide
	if win.W < 110 {
		deckW = deckNarrow
	}
	aside := 0.0
	if deck {
		aside = float64(deckW)
	}
	shift := int(matrix.UseSpring(c, aside, matrix.SpringSmooth) + 0.5)
	stageW := win.W - shift

	showTTY := prompt && stageW >= 52 && win.H >= 14
	choosing := showTTY && typed && taken == noPill
	// esc belongs to the deck while it is open
	whenChoosing := func(keymap.EvalContext) bool { return choosing && !deck }

	km := keymap.UseKeymap(c, keymap.MustNewStrict(
		keymap.Binding{ID: "red", Keys: []string{"enter"}, Category: "Choice", Title: "Take the red pill", ShortLabel: "red pill", Priority: 100, When: whenChoosing, Run: takeRed},
		keymap.Binding{ID: "blue", Keys: []string{"escape"}, Category: "Choice", Title: "Take the blue pill", ShortLabel: "blue pill", Priority: 99, When: whenChoosing, Run: takeBlue},
		keymap.Binding{ID: "pause", Keys: []string{"space"}, Category: "Stream", Title: "Pause or resume the rain", ShortLabel: "pause", Priority: 90, Run: func() { setRunning(!running) }},
		keymap.Binding{ID: "deck", Keys: []string{"o"}, Category: "Console", Title: "Operator deck", ShortLabel: "operator", Priority: 85, Run: func() { setDeck(!deck) }},
		keymap.Binding{ID: "faster", Keys: []string{"+", "="}, Category: "Stream", Title: "Faster", ShortLabel: "faster", Priority: 80, Run: func() { setSpeed(min(maxSpeed, speed+speedStep)) }},
		keymap.Binding{ID: "slower", Keys: []string{"-"}, Category: "Stream", Title: "Slower", ShortLabel: "slower", Priority: 75, Run: func() { setSpeed(max(minSpeed, speed-speedStep)) }},
		keymap.Binding{ID: "glyphs", Keys: []string{"c"}, Category: "Stream", Title: "Next glyph set", ShortLabel: "glyphs", Priority: 70, Run: func() { pickGlyphs((glyphs + 1) % len(glyphSets)) }},
		keymap.Binding{ID: "density", Keys: []string{"d"}, Category: "Stream", Title: "Next density", ShortLabel: "density", Priority: 65, Run: func() { setDense((dense + 1) % len(densities)) }},
		keymap.Binding{ID: "pulse", Keys: []string{"r"}, Category: "Stream", Title: "Pulse", ShortLabel: "pulse", Priority: 60, Run: func() { sim.pulse(set) }},
		keymap.Binding{ID: "trace", Keys: []string{"x"}, Category: "Stream", Title: "Trace a figure 8", ShortLabel: "trace", Priority: 55, Run: sim.trace},
		keymap.Binding{ID: "prompt", Keys: []string{"m"}, Category: "Console", Title: "Show or hide tty0", ShortLabel: "tty0", Priority: 50, Run: func() { setPrompt(!prompt) }},
		keymap.Binding{ID: "mode", Keys: []string{"t"}, Category: "Console", Title: "Matrix or construct", ShortLabel: "construct", Priority: 45, Run: th.ToggleMode},
		keymap.Binding{ID: "light", Keys: []string{"l"}, Category: "Console", Title: "Move the light", ShortLabel: "light", Priority: 40, Run: th.CycleSource},
		keymap.Binding{ID: "quit", Keys: []string{"q", "ctrl+q"}, Category: "App", Title: "Quit", ShortLabel: "quit", Priority: 10, Run: app.Quit},
	))

	// short terms: no room for chrome around tty0
	var top, bottom, card matrix.Node
	if win.H >= 20 && stageW >= 64 {
		top = matrix.Row(
			matrix.HostProps{Style: style.Style{JustifyContent: style.JustifySpaceBetween, Padding: style.PadXY(2, 1), NoShrink: true, PointerEvents: style.PointerNone}},
			matrix.FC(status, statusProps{glyphs: glyphSets[glyphs].label, dense: densities[dense].label, speed: speed}),
			matrix.FC(readout, readoutProps{sim: sim, running: running}),
		)
		uiHints := km.Hints(max(2, min(10, (stageW-8)/13)))
		hints := make([]neo.KeyHint, len(uiHints))
		for i, h := range uiHints {
			hints[i] = neo.KeyHint{Key: h.Key, Label: h.Label}
		}
		bottom = neo.HintStrip(neo.HintStripProps{Hints: hints, TestID: "hints"})
	}
	if showTTY {
		card = matrix.FC(tty, ttyProps{
			running:  running,
			choosing: choosing,
			taken:    taken,
			onTyped:  setTyped,
			onRed:    takeRed,
			onBlue:   takeBlue,
			onEnd:    app.Quit,
		})
	}

	return matrix.Box(
		matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
		matrix.FC(rainLayer, rainProps{sim: sim, running: running, speed: speed, dense: densities[dense], set: set, ink: inksFor(th.Mode)}),
		matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.PadTRBL(0, shift, 0, 0), PointerEvents: style.PointerNone}},
			top,
			matrix.Box(
				matrix.HostProps{Style: style.Style{FlexGrow: 1, JustifyContent: style.JustifyCenter, AlignItems: style.AlignCenter, PointerEvents: style.PointerNone}},
				card,
			),
			bottom,
		),
		matrix.FC(operator, operatorProps{
			open:      deck,
			width:     deckW,
			rows:      win.H,
			sim:       sim,
			running:   running,
			speed:     speed,
			dense:     dense,
			glyphs:    glyphs,
			prompt:    prompt,
			onClose:   func() { setDeck(false) },
			onRunning: setRunning,
			onSpeed:   setSpeed,
			onDense:   setDense,
			onGlyphs:  pickGlyphs,
			onPrompt:  setPrompt,
			onPulse:   func() { sim.pulse(set) },
			onTrace:   sim.trace,
		}),
	)
}
