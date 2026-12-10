package ui

import (
	"fmt"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/interact"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// SelectOption defines one choice in a Select dropdown.
type SelectOption struct {
	Value string
	Label string
}

// SelectProps configures a compact dropdown selector powered by a Portal.
type SelectProps struct {
	Options  []SelectOption
	Value    string
	FocusID  string
	TestID   string      // names the Select; its popup is "<TestID>-select-popup"
	Style    style.Style // laid over the style of the Select itself (not its popup)
	OnChange func(value string)
}

// Select renders a clean dropdown button that opens a floating Portal menu.
// Opening pre-highlights the current Value; supports Up/Down/Enter/Esc, mouse wheel
// scrolling to move selection, and pointer hover/click.
func Select(props SelectProps) matrix.Node {
	return matrix.FC(selectComponent, props)
}

func selectComponent(c *matrix.Ctx, p SelectProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	screen := matrix.UseWindowSize(c)
	open, setOpen := matrix.UseState(c, false)
	win, setWin := matrix.UseStateFunc(c, interact.ListWindow{})
	// The open popup takes keyboard focus while it is open and hands it back to the Select
	// when it closes. It does not hold focus captive (Tab moves on, see popupKeys; the
	// application may focus something else): focus found elsewhere when the popup closes
	// stays there, which is what the non-modal kind of overlay focus does.
	popFocus := useOverlayFocus(c, open, true, true)

	// Close the popup when keyboard focus is neither on the Select nor on its popup any more
	// (focus moved by the application, or by spatial navigation), like a native select.
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		if open && !focus.Focused && !popFocus.TabStop {
			setOpen(false)
		}
		return nil
	}, open, focus.Focused, popFocus.TabStop)
	idx, scrollTop := win.Sel, win.Top

	// The popup fits the terminal: no wider than it, and with no more rows than it has room
	// for beside the popup's border and padding (two rows each) and a row of margin above and
	// below.
	maxVisible := 10
	popupW := 40
	if screen.W > 0 {
		popupW = max(8, min(popupW, screen.W-2))
	}
	if screen.H > 0 {
		maxVisible = max(1, min(maxVisible, screen.H-6))
	}

	selectedOptionIdx := 0
	currentLabel := p.Value
	for i, opt := range p.Options {
		if opt.Value == p.Value {
			currentLabel = opt.Label
			selectedOptionIdx = i
			break
		}
	}

	visibleCount := min(maxVisible, len(p.Options))
	maxScroll := max(0, len(p.Options)-maxVisible)
	if idx >= len(p.Options) {
		idx = max(0, len(p.Options)-1)
	}
	if scrollTop > maxScroll {
		scrollTop = maxScroll
	}
	if scrollTop < 0 {
		scrollTop = 0
	}

	nOpts := len(p.Options)
	setIdx := func(i int) { setWin(func(w interact.ListWindow) interact.ListWindow { w.Sel = i; return w }) }
	setScrollTop := func(t int) { setWin(func(w interact.ListWindow) interact.ListWindow { w.Top = t; return w }) }
	moveBy := func(delta int) {
		setWin(func(w interact.ListWindow) interact.ListWindow { return w.MoveBy(delta, nOpts, maxVisible) })
	}
	moveTo := func(i int) {
		setWin(func(w interact.ListWindow) interact.ListWindow { return w.MoveTo(i, nOpts, maxVisible) })
	}

	openMenu := func() {
		startIdx := selectedOptionIdx
		top := 0
		if startIdx >= maxVisible {
			top = min(maxScroll, startIdx-maxVisible+1)
		}
		setWin(func(interact.ListWindow) interact.ListWindow { return interact.ListWindow{Sel: startIdx, Top: top} })
		// However it was opened, the Select is what focus returns to when the popup closes.
		focus.Focus()
		setOpen(true)
	}

	commitIdx := func(targetIdx int) {
		if targetIdx >= 0 && targetIdx < len(p.Options) && p.OnChange != nil {
			p.OnChange(p.Options[targetIdx].Value)
		}
		setOpen(false)
	}

	// Capture navigation keys globally while the dropdown Portal is open so keyboard + wheel
	// selection + Enter work seamlessly regardless of how the dropdown was opened. The handler
	// is subscribed only while open (see overlayKeys) so it takes precedence over enclosing
	// overlays such as a Modal.
	popupKeys := func(ev *matrix.SyntheticKeyEvent) {
		switch ev.Key {
		case term.KeyEscape:
			ev.StopPropagation()
			setOpen(false)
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
			moveTo(nOpts - 1)
		case term.KeyEnter, term.KeySpace:
			ev.StopPropagation()
			commitIdx(idx)
		case term.KeyTab, term.KeyBackTab:
			// Tab leaves an open select: the popup closes and focus moves on from the Select
			// (not from the popup, which has no place in the page's Tab order). The event is
			// left to the focus ring, which makes that move.
			focus.Focus()
			setOpen(false)
		}
	}

	var popup matrix.Node
	if open {
		endIdx := min(len(p.Options), scrollTop+maxVisible)
		items := make([]matrix.Node, 0, max(0, endIdx-scrollTop))
		for i := scrollTop; i < endIdx; i++ {
			optIdx := i
			o := p.Options[optIdx]
			isCurrent := o.Value == p.Value
			isHighlighted := optIdx == idx
			bg := style.NoColor
			fg := th.TextPrimary
			attrs := style.AttrNone
			if isHighlighted {
				bg = th.SelectionBG
				fg = th.SelectionFG
				attrs = style.AttrBold
			} else if isCurrent {
				fg = th.Accent
			}
			marker := "  "
			if isCurrent {
				marker = "✓ "
			}
			items = append(items, matrix.Row(
				matrix.HostProps{
					Style: style.Style{BG: bg, Height: style.Cells(1), Padding: style.PadXY(1, 0), NoShrink: true},
					Handlers: matrix.EventHandlers{
						// Highlight follows real pointer motion only: an enter caused by the list
						// scrolling under a still pointer (wheel) must not fight the wheel.
						OnMouseMove: func(_ *matrix.SyntheticMouseEvent) {
							if idx != optIdx {
								setIdx(optIdx)
							}
						},
						OnClick: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							commitIdx(optIdx)
						},
					},
				},
				matrix.Text(marker, style.Style{FG: func() style.Color {
					if isHighlighted {
						return th.SelectionFG
					}
					return th.Accent
				}(), TextWrap: style.WrapNone, NoShrink: true}),
				matrix.Text(o.Label, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapTruncate}),
			).WithKey(fmt.Sprintf("sel-%d", optIdx)))
		}
		var sb matrix.Node
		if len(p.Options) > maxVisible {
			sb = Scrollbar(ScrollbarProps{
				Offset:   scrollTop,
				Visible:  maxVisible,
				Total:    len(p.Options),
				Focused:  true,
				OnScroll: setScrollTop,
			})
		}
		popup = matrix.Portal(
			// Above Modal (500), Popover (600) and the Combobox dropdown (650), so a Select
			// inside any of them opens on top of it instead of underneath. The popup holds
			// focus while it is open (see popFocus) but is not a FocusTrap: Tab is meant to
			// move on to the field after the Select, which closes the popup (see popupKeys).
			matrix.PortalProps{ZIndex: 700},
			popFocus.Tracker,
			overlayKeys(popupKeys),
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
						OnMouseDown: popFocus.NotePress,
						OnClick:     func(_ *matrix.SyntheticMouseEvent) { setOpen(false) },
						OnWheel: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							switch ev.Action {
							case term.MouseWheelUp:
								moveBy(-1)
							case term.MouseWheelDown:
								moveBy(1)
							}
						},
					},
				},
				matrix.Box(
					matrix.HostProps{
						TestID:    subTestID(p.TestID, "select-popup"),
						FocusID:   popFocus.ID,
						Focusable: popFocus.TabStop,
						Style: style.Style{
							Width:       style.Cells(popupW),
							BG:          th.SurfaceOverlay,
							Border:      th.BorderPreset,
							BorderColor: th.BorderFocused,
							BorderTitle: "Select Option",
							Shadow:      true,
							ShadowColor: th.Shadow,
							Padding:     style.PadXY(1, 1),
						},
						Handlers: matrix.EventHandlers{
							OnClick: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
							OnWheel: func(ev *matrix.SyntheticMouseEvent) {
								ev.StopPropagation()
								switch ev.Action {
								case term.MouseWheelUp:
									moveBy(-1)
								case term.MouseWheelDown:
									moveBy(1)
								}
							},
						},
					},
					matrix.Row(
						matrix.HostProps{Style: style.Style{Height: style.Cells(max(1, visibleCount)), NoShrink: true}},
						matrix.Col(matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}}, items...),
						sb,
					),
				),
			),
		)
	}

	return matrix.Fragment(
		matrix.Row(
			matrix.HostProps{
				FocusID:   focus.ID,
				Focusable: true,
				TestID:    p.TestID,
				Style: style.Style{
					BG:     th.SurfaceElevated,
					Border: th.BorderPreset,
					BorderColor: func() style.Color {
						if focus.Focused {
							return th.BorderFocused
						}
						return th.Border
					}(),
					Padding:        style.PadXY(1, 0),
					Height:         style.Cells(3),
					JustifyContent: style.JustifySpaceBetween,
					NoShrink:       true,
				}.Merge(p.Style),
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if open {
							setOpen(false)
						} else {
							openMenu()
						}
					},
					OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
						if !open && (ev.Key == term.KeyEnter || ev.Key == term.KeySpace) {
							ev.StopPropagation()
							openMenu()
						}
					},
				},
			},
			matrix.Text(currentLabel, style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate}),
			matrix.Text("▾", style.Style{FG: th.Accent, TextWrap: style.WrapNone, NoShrink: true}),
		),
		popup,
	)
}
