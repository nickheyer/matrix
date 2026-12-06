package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// ModalProps configures an overlay dialog rendered via Portal with translucent backdrop & focus trap.
type ModalProps struct {
	Open    bool
	Title   string
	Width   style.Dimension
	Height  style.Dimension
	OnClose func()
	Footer  matrix.Node
}

type modalComponentProps struct {
	props    ModalProps
	children []matrix.Node
}

// Modal renders a centered elevated dialog on top of an alpha-dimmed backdrop.
func Modal(props ModalProps, children ...matrix.Node) matrix.Node {
	if !props.Open {
		return nil
	}
	return matrix.FC(modalComponent, modalComponentProps{props: props, children: children})
}

func modalComponent(c *matrix.Ctx, mp modalComponentProps) matrix.Node {
	p := mp.props
	th := matrix.UseTheme(c)
	win := matrix.UseWindowSize(c)
	scrollY, setScrollY := matrix.UseState(c, 0)
	onBodyMeasure, bodyRect := matrix.UseMeasure(c)
	onContentMeasure, contentRect := matrix.UseMeasure(c)

	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		if ev.Key == term.KeyEscape {
			ev.StopPropagation()
			if p.OnClose != nil {
				p.OnClose()
			}
		}
	})

	w := p.Width
	if w.IsAuto() {
		w = style.Cells(56)
	}
	maxW := max(20, win.W-4)
	maxH := max(8, win.H-4)

	maxScroll := max(0, contentRect.H-max(1, bodyRect.H))
	if scrollY > maxScroll {
		scrollY = maxScroll
	}
	if scrollY < 0 {
		scrollY = 0
	}

	var body []matrix.Node
	body = append(body, matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				Height:         style.Cells(1),
				JustifyContent: style.JustifySpaceBetween,
				NoShrink:       true,
			},
		},
		matrix.Text(p.Title, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
		matrix.Text("[ESC]", style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}),
	))
	body = append(body, Divider(""))
	body = append(body, matrix.Box(
		matrix.HostProps{
			ScrollY:  scrollY,
			OnLayout: onBodyMeasure,
			Style:    style.Style{FlexGrow: 1, Overflow: style.OverflowScroll, Padding: style.PadXY(0, 1)},
			Handlers: matrix.EventHandlers{
				OnWheel: func(ev *matrix.SyntheticMouseEvent) {
					if maxScroll <= 0 {
						return
					}
					ev.StopPropagation()
					if ev.Action == term.MouseWheelUp {
						setScrollY(max(0, scrollY-2))
					} else if ev.Action == term.MouseWheelDown {
						setScrollY(min(maxScroll, scrollY+2))
					}
				},
			},
		},
		matrix.Col(
			matrix.HostProps{
				OnLayout: onContentMeasure,
				Style:    style.Style{NoShrink: true, Gap: 0},
			},
			mp.children...,
		),
	))
	if p.Footer != nil {
		body = append(body, Divider(""))
		body = append(body, matrix.Row(
			matrix.HostProps{Style: style.Style{JustifyContent: style.JustifyEnd, Gap: 1, NoShrink: true}},
			p.Footer,
		))
	}

	return matrix.Portal(
		matrix.PortalProps{ZIndex: 500, FocusTrap: true},
		matrix.Box(
			matrix.HostProps{
				Style: style.Style{
					Width:          style.Pct(100),
					Height:         style.Pct(100),
					BG:             th.Backdrop,
					JustifyContent: style.JustifyCenter,
					AlignItems:     style.AlignCenter,
				},
				Handlers: matrix.EventHandlers{
					OnClick: func(_ *matrix.SyntheticMouseEvent) {
						if p.OnClose != nil {
							p.OnClose()
						}
					},
				},
			},
			matrix.Box(
				matrix.HostProps{
					Style: style.Style{
						Width:       w,
						MaxWidth:    maxW,
						Height:      p.Height,
						MaxHeight:   maxH,
						BG:          th.SurfaceOverlay,
						Border:      th.BorderPreset,
						BorderColor: th.BorderFocused,
						Shadow:      true,
						ShadowColor: th.Shadow,
						Padding:     style.PadXY(2, 1),
						Gap:         1,
					},
					Handlers: matrix.EventHandlers{
						OnClick: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					},
				},
				body...,
			),
		),
	)
}

// Command describes one searchable action in a CommandPalette.
type Command struct {
	ID       string
	Category string
	Title    string
	Shortcut string
	Run      func()
}

// CommandPaletteProps configures a Raycast/VSCode-style Ctrl+K fuzzy command launcher.
type CommandPaletteProps struct {
	Open     bool
	Commands []Command
	OnClose  func()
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
	query, setQuery := matrix.UseState(c, "")
	sel, setSel := matrix.UseState(c, 0)
	scrollTop, setScrollTop := matrix.UseState(c, 0)

	const maxVisible = 10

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
	}, query, len(p.Commands))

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

	moveSel := func(next int) {
		if len(filtered) == 0 {
			return
		}
		next = max(0, min(len(filtered)-1, next))
		setSel(next)
		if next < scrollTop {
			setScrollTop(next)
		} else if next >= scrollTop+maxVisible {
			setScrollTop(next - maxVisible + 1)
		}
	}

	scrollBy := func(delta int) {
		if len(filtered) == 0 {
			return
		}
		nextTop := max(0, min(maxScroll, scrollTop+delta))
		setScrollTop(nextTop)
		// Keep highlight bounded within the visible scrolled viewport.
		if sel < nextTop {
			setSel(nextTop)
		} else if sel >= nextTop+maxVisible {
			setSel(min(len(filtered)-1, nextTop+maxVisible-1))
		}
	}

	execute := func(idx int) {
		if idx >= 0 && idx < len(filtered) {
			cmd := filtered[idx]
			if p.OnClose != nil {
				p.OnClose()
			}
			if cmd.Run != nil {
				cmd.Run()
			}
		}
	}

	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		switch ev.Key {
		case term.KeyEscape:
			ev.StopPropagation()
			if p.OnClose != nil {
				p.OnClose()
			}
		case term.KeyUp:
			ev.StopPropagation()
			moveSel(sel - 1)
		case term.KeyDown:
			ev.StopPropagation()
			moveSel(sel + 1)
		case term.KeyPageUp:
			ev.StopPropagation()
			moveSel(sel - maxVisible)
		case term.KeyPageDown:
			ev.StopPropagation()
			moveSel(sel + maxVisible)
		case term.KeyHome:
			ev.StopPropagation()
			moveSel(0)
		case term.KeyEnd:
			ev.StopPropagation()
			moveSel(len(filtered) - 1)
		case term.KeyEnter:
			ev.StopPropagation()
			execute(sel)
		}
	})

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
					OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) {
						if sel != idx {
							setSel(idx)
						}
					},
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
		rows = append(rows, matrix.Text("  No matching commands", style.Style{FG: th.TextMuted}))
	}

	var scrollbar matrix.Node
	if len(filtered) > maxVisible {
		scrollbar = Scrollbar(ScrollbarProps{
			Offset:  scrollTop,
			Visible: maxVisible,
			Total:   len(filtered),
			Focused: true,
			OnScroll: func(nextTop int) {
				setScrollTop(nextTop)
				if sel < nextTop {
					setSel(nextTop)
				} else if sel >= nextTop+maxVisible {
					setSel(min(len(filtered)-1, nextTop+maxVisible-1))
				}
			},
		})
	}

	return matrix.Portal(
		matrix.PortalProps{ZIndex: 800, FocusTrap: true},
		matrix.Box(
			matrix.HostProps{
				Style: style.Style{
					Width:          style.Pct(100),
					Height:         style.Pct(100),
					BG:             th.Backdrop,
					JustifyContent: style.JustifyStart,
					AlignItems:     style.AlignCenter,
					Padding:        style.PadTRBL(3, 0, 0, 0),
				},
				Handlers: matrix.EventHandlers{
					OnClick: func(_ *matrix.SyntheticMouseEvent) {
						if p.OnClose != nil {
							p.OnClose()
						}
					},
				},
			},
			matrix.Box(
				matrix.HostProps{
					Style: style.Style{
						Width:       style.Cells(66),
						BG:          th.SurfaceOverlay,
						Border:      th.BorderPreset,
						BorderColor: th.BorderFocused,
						BorderTitle: fmt.Sprintf("Command Palette (%d/%d)", min(len(filtered), sel+1), len(filtered)),
						Shadow:      true,
						ShadowColor: th.Shadow,
						Padding:     style.PadXY(1, 1),
						Gap:         1,
					},
					Handlers: matrix.EventHandlers{
						OnClick: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
						OnWheel: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							if ev.Action == term.MouseWheelUp {
								scrollBy(-1)
							} else if ev.Action == term.MouseWheelDown {
								scrollBy(+1)
							}
						},
					},
				},
				TextInput(TextInputProps{
					Value:       query,
					Placeholder: "Type a command...",
					Prefix:      "⌘",
					FocusID:     "command-palette-input",
					AutoFocus:   true,
					OnChange: func(v string) {
						setQuery(v)
						setSel(0)
						setScrollTop(0)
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

func fuzzyScore(hay, needle string) (int, bool) {
	if strings.Contains(hay, needle) {
		return 1000 - len(hay) + len(needle)*10, true
	}
	hi := 0
	score := 0
	streak := 0
	for i := 0; i < len(needle); i++ {
		ch := needle[i]
		found := false
		for hi < len(hay) {
			if hay[hi] == ch {
				found = true
				streak++
				score += 10 + streak*5
				hi++
				break
			}
			streak = 0
			hi++
		}
		if !found {
			return 0, false
		}
	}
	return score, true
}

// Toast represents one floating notification banner.
type Toast struct {
	ID        string
	Title     string
	Message   string
	Variant   Variant
	OnDismiss func()
}

// ToastStack renders floating toast notifications in the top-right corner via a pass-through Portal.
func ToastStack(toasts []Toast) matrix.Node {
	if len(toasts) == 0 {
		return nil
	}
	return matrix.FC(toastStackComponent, toasts)
}

func toastStackComponent(c *matrix.Ctx, items []Toast) matrix.Node {
	th := matrix.UseTheme(c)
	cards := make([]matrix.Node, 0, len(items))
	for i, t := range items {
		toast := t
		accent := th.Info
		icon := "ℹ"
		switch toast.Variant {
		case VariantSuccess:
			accent, icon = th.Success, "✓"
		case VariantWarning:
			accent, icon = th.Warning, "▲"
		case VariantDanger:
			accent, icon = th.Danger, "✕"
		}
		cards = append(cards, matrix.Box(
			matrix.HostProps{
				Style: style.Style{
					Width:       style.Cells(38),
					BG:          th.SurfaceOverlay,
					Border:      th.BorderPreset,
					BorderColor: accent,
					Shadow:      true,
					ShadowColor: th.Shadow,
					Padding:     style.PadXY(1, 0),
					NoShrink:    true,
				},
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if toast.OnDismiss != nil {
							toast.OnDismiss()
						}
					},
				},
			},
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1, JustifyContent: style.JustifySpaceBetween}},
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1, FlexGrow: 1}},
					matrix.Text(icon, style.Style{FG: accent, Attrs: style.AttrBold, NoShrink: true}),
					matrix.Text(toast.Title, style.Style{FG: th.TextPrimary, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
				),
				matrix.Text("×", style.Style{FG: th.TextMuted, NoShrink: true}),
			),
			func() matrix.Node {
				if toast.Message == "" {
					return nil
				}
				return matrix.Text("  "+toast.Message, style.Style{FG: th.TextSecondary, TextWrap: style.WrapTruncate})
			}(),
		).WithKey(fmt.Sprintf("toast-%s-%d", toast.ID, i)))
	}
	return matrix.Portal(
		matrix.PortalProps{ZIndex: 900},
		matrix.Box(
			matrix.HostProps{
				Style: style.Style{
					Position:      style.PositionAbsolute,
					Top:           style.IntPtr(1),
					Right:         style.IntPtr(2),
					Gap:           1,
					PointerEvents: style.PointerNone,
				},
			},
			cards...,
		),
	)
}
