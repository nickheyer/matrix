package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/interact"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// CommandPaletteProps configures a Raycast/VSCode-style Ctrl+K fuzzy command launcher.
type CommandPaletteProps struct {
	Open        bool
	Commands    []Command
	OnClose     func()
	Placeholder string      // Hint in the empty query input; "" means "Type a command..."
	Empty       string      // Shown when no command matches; "" means "No matching commands"
	TestID      string      // names the palette card
	Style       style.Style // laid over the palette card's own style
}

// CommandPalette renders a fuzzy-searchable command overlay via Portal.
func CommandPalette(props CommandPaletteProps) matrix.Node {
	if !props.Open {
		return nil
	}
	return matrix.FC(commandPaletteComponent, props)
}

type scoredCmd struct {
	cmd   Command
	score int
}

func commandPaletteComponent(c *matrix.Ctx, p CommandPaletteProps) matrix.Node {
	th := matrix.UseTheme(c)
	screen := matrix.UseWindowSize(c)
	query, setQuery := matrix.UseState(c, "")
	win, setWin := matrix.UseStateFunc(c, interact.ListWindow{})
	sel, scrollTop := win.Sel, win.Top
	setSel := func(i int) { setWin(func(w interact.ListWindow) interact.ListWindow { w.Sel = i; return w }) }
	paletteFocus := useOverlayFocus(c, true, false, false) // the auto-focused query input takes focus

	// The palette fits the terminal. Around the list the card has its border and padding (two
	// rows each), the query input (three rows) and the gap below it; above the card are up to
	// three rows of backdrop, given up first when rows are short. The list gets what is left,
	// ten rows at most.
	const paletteChrome = 2 + 2 + 3 + 1
	maxVisible, topPad, paletteW := 10, 3, 66
	if screen.H > 0 {
		topPad = max(0, min(topPad, screen.H-paletteChrome-3))
		maxVisible = max(1, min(maxVisible, screen.H-paletteChrome-topPad))
	}
	if screen.W > 0 {
		paletteW = max(10, min(paletteW, screen.W-2))
	}
	cardStyle := style.Style{
		Width:       style.Cells(paletteW),
		MaxWidth:    paletteW,
		BG:          th.SurfaceOverlay,
		Border:      th.BorderPreset,
		BorderColor: th.BorderFocused,
		Shadow:      true,
		ShadowColor: th.Shadow,
		Padding:     style.PadXY(1, 1),
		Gap:         1,
	}.Merge(p.Style)
	if screen.W > 0 {
		cardStyle.MaxWidth = min(cardStyle.MaxWidth, max(10, screen.W-2))
	}

	filtered := matrix.UseMemo(c, func() []Command {
		q := strings.TrimSpace(strings.ToLower(query))
		if q == "" {
			return p.Commands
		}
		var scored []scoredCmd
		for _, cmd := range p.Commands {
			hay := strings.ToLower(cmd.Category + " " + cmd.Title)
			if sc, ok := fuzzyScore(hay, q); ok {
				scored = append(scored, scoredCmd{cmd: cmd, score: sc})
			}
		}
		slices.SortFunc(scored, func(a, b scoredCmd) int {
			return b.score - a.score
		})
		out := make([]Command, len(scored))
		for i, s := range scored {
			out[i] = s.cmd
		}
		return out
	}, query, sliceIdentity(p.Commands), len(p.Commands))

	visibleCount := min(maxVisible, len(filtered))
	maxScroll := max(0, len(filtered)-maxVisible)
	if sel >= len(filtered) {
		sel = max(0, len(filtered)-1)
	}
	if scrollTop > maxScroll {
		scrollTop = maxScroll
	}
	if scrollTop < 0 {
		scrollTop = 0
	}
	if sel < scrollTop {
		scrollTop = sel
	} else if visibleCount > 0 && sel >= scrollTop+visibleCount {
		scrollTop = sel - visibleCount + 1
	}

	// Selection and scroll live in one functional state value so relative moves (key repeats,
	// wheel notches) handled before the next render all apply.
	nCmds := len(filtered)
	moveBy := func(delta int) {
		setWin(func(w interact.ListWindow) interact.ListWindow { return w.MoveBy(delta, nCmds, maxVisible) })
	}
	moveTo := func(i int) {
		setWin(func(w interact.ListWindow) interact.ListWindow { return w.MoveTo(i, nCmds, maxVisible) })
	}
	// scrollBy scrolls the displayed window (which always contains the highlight) and keeps the
	// highlight bounded within it.
	scrollBy := func(delta int) {
		setWin(func(w interact.ListWindow) interact.ListWindow {
			shown := w.MoveTo(w.Clamp(nCmds, maxVisible).Sel, nCmds, maxVisible)
			return shown.ScrollTo(shown.Top+delta, nCmds, maxVisible)
		})
	}

	execute := func(idx int) {
		if idx >= 0 && idx < len(filtered) {
			cmd := filtered[idx]
			if cmd.Disabled {
				return
			}
			if p.OnClose != nil {
				p.OnClose()
			}
			if cmd.Action != nil {
				cmd.Action()
			}
		}
	}

	paletteKeys := func(ev *matrix.SyntheticKeyEvent) {
		switch ev.Key {
		case term.KeyEscape:
			ev.StopPropagation()
			if p.OnClose != nil {
				p.OnClose()
			}
		case term.KeyUp:
			ev.StopPropagation()
			moveBy(-1)
		case term.KeyDown:
			ev.StopPropagation()
			moveBy(1)
		case term.KeyPageUp:
			ev.StopPropagation()
			moveBy(-maxVisible)
		case term.KeyPageDown:
			ev.StopPropagation()
			moveBy(maxVisible)
		case term.KeyHome:
			ev.StopPropagation()
			moveTo(0)
		case term.KeyEnd:
			ev.StopPropagation()
			moveTo(nCmds - 1)
		case term.KeyEnter:
			ev.StopPropagation()
			execute(sel)
		}
	}

	endIdx := min(len(filtered), scrollTop+maxVisible)
	rows := make([]matrix.Node, 0, max(0, endIdx-scrollTop))
	for i := scrollTop; i < endIdx; i++ {
		idx := i
		cmd := filtered[idx]
		active := idx == sel
		bg := style.NoColor
		fg := th.TextPrimary
		if active {
			bg = th.SelectionBG
			fg = th.SelectionFG
		}
		rows = append(rows, matrix.Row(
			matrix.HostProps{
				Style: style.Style{
					BG:             bg,
					Height:         style.Cells(1),
					Padding:        style.PadXY(1, 0),
					JustifyContent: style.JustifySpaceBetween,
					NoShrink:       true,
				},
				Handlers: matrix.EventHandlers{
					// Highlight follows real pointer motion only: an enter caused by the list
					// scrolling under a still pointer (wheel) must not fight the wheel.
					OnMouseMove: func(_ *matrix.SyntheticMouseEvent) {
						if sel != idx {
							setSel(idx)
						}
					},
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						execute(idx)
					},
				},
			},
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1, FlexGrow: 1}},
				matrix.Text(cmd.Category, style.Style{FG: th.Accent, Attrs: style.AttrDim, NoShrink: true}),
				matrix.Text(cmd.Title, style.Style{
					FG:       fg,
					TextWrap: style.WrapTruncate,
					Attrs: func() style.TextAttr {
						if active {
							return style.AttrBold
						}
						return style.AttrNone
					}(),
				}),
			),
			matrix.Text(cmd.Shortcut, style.Style{FG: th.TextMuted, NoShrink: true}),
		).WithKey("cmd-"+cmd.ID))
	}
	if len(rows) == 0 {
		empty := p.Empty
		if empty == "" {
			empty = "No matching commands"
		}
		rows = append(rows, matrix.Text("  "+empty, style.Style{FG: th.TextMuted, TextWrap: style.WrapTruncate}))
	}

	var scrollbar matrix.Node
	if len(filtered) > maxVisible {
		scrollbar = Scrollbar(ScrollbarProps{
			Offset:  scrollTop,
			Visible: maxVisible,
			Total:   len(filtered),
			Focused: true,
			OnScroll: func(nextTop int) {
				setWin(func(w interact.ListWindow) interact.ListWindow { return w.ScrollTo(nextTop, nCmds, maxVisible) })
			},
		})
	}

	if cardStyle.BorderTitle == "" {
		cardStyle.BorderTitle = fmt.Sprintf("Command Palette (%d/%d)", min(len(filtered), sel+1), len(filtered))
	}
	placeholder := p.Placeholder
	if placeholder == "" {
		placeholder = "Type a command..."
	}

	return matrix.Portal(
		matrix.PortalProps{ZIndex: 800, FocusTrap: true},
		paletteFocus.Tracker,
		overlayKeys(paletteKeys),
		matrix.Box(
			matrix.HostProps{
				Style: style.Style{
					Width:          style.Pct(100),
					Height:         style.Pct(100),
					BG:             th.Backdrop,
					JustifyContent: style.JustifyStart,
					AlignItems:     style.AlignCenter,
					Padding:        style.PadTRBL(topPad, 0, 0, 0),
				},
				Handlers: matrix.EventHandlers{
					OnClick: func(_ *matrix.SyntheticMouseEvent) {
						if p.OnClose != nil {
							p.OnClose()
						}
					},
					OnMouseDown: paletteFocus.NotePress,
				},
			},
			matrix.Box(
				matrix.HostProps{
					TestID: p.TestID,
					Style:  cardStyle,
					Handlers: matrix.EventHandlers{
						OnClick: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
						OnWheel: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							switch ev.Action {
							case term.MouseWheelUp:
								scrollBy(-1)
							case term.MouseWheelDown:
								scrollBy(+1)
							}
						},
					},
				},
				TextInput(TextInputProps{
					Value:       query,
					Placeholder: placeholder,
					Prefix:      "⌘",
					FocusID:     "command-palette-input",
					AutoFocus:   true,
					OnChange: func(v string) {
						setQuery(v)
						setWin(func(interact.ListWindow) interact.ListWindow { return interact.ListWindow{} })
					},
					OnSubmit: func(_ string) { execute(sel) },
				}),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Height: style.Cells(max(1, visibleCount)), NoShrink: true}},
					matrix.Col(matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}}, rows...),
					scrollbar,
				),
			),
		),
	)
}
