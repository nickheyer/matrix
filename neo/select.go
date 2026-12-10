package neo

import (
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// SelectOption represents one selectable entry in a [Select] dropdown.
type SelectOption struct {
	Value    string
	Label    string
	Meta     string
	Disabled bool
}

// SelectProps configures a morphonic dropdown [Select] control.
type SelectProps struct {
	Options     []SelectOption
	Value       string
	Placeholder string
	Label       string
	Searchable  bool
	Clearable   bool
	Disabled    bool
	Elevation   int
	Glass       bool
	Color       ColorRole
	Rounded     Radius
	Width       style.Dimension
	FocusID     string
	TestID      string
	OnChange    func(string)
}

// Select renders a morphonic selector trigger that opens a Portal-backed option menu
// supporting keyboard Up/Down/Enter/Escape navigation, optional filtering, and mouse clicks.
func Select(props SelectProps) matrix.Node {
	return matrix.FC(selectComponent, props)
}

func selectComponent(c *matrix.Ctx, p SelectProps) matrix.Node {
	th := UseTheme(c)
	win := matrix.UseWindowSize(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	open, setOpen := matrix.UseState(c, false)
	query, setQuery := matrix.UseState(c, "")
	hiIdx, setHiIdx := matrix.UseState(c, 0)
	listTop := matrix.UseRef(c, 0) // first option row the open list shows
	onTriggerMeasure, triggerRect := matrix.UseMeasure(c)
	prevFocusRef := matrix.UseRef(c, "")
	wasOpenRef := matrix.UseRef(c, false)
	svc := c.Services()
	if open && !wasOpenRef.Current {
		if svc != nil {
			prevFocusRef.Current = svc.ActiveFocusID()
		}
		wasOpenRef.Current = true
	}
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		if !open && wasOpenRef.Current {
			wasOpenRef.Current = false
			prevID := prevFocusRef.Current
			prevFocusRef.Current = ""
			if prevID != "" && svc != nil {
				svc.SetFocus(prevID)
			}
		}
		return nil
	}, open)

	valState, setValState := matrix.UseState(c, p.Value)
	prevProp := matrix.UseRef(c, p.Value)
	if p.Value != prevProp.Current {
		prevProp.Current = p.Value
		valState = p.Value
		setValState(p.Value)
	}

	filtered := make([]SelectOption, 0, len(p.Options))
	q := strings.ToLower(strings.TrimSpace(query))
	for _, opt := range p.Options {
		if q == "" || strings.Contains(strings.ToLower(opt.Label+" "+opt.Value), q) {
			filtered = append(filtered, opt)
		}
	}
	if hiIdx >= len(filtered) {
		hiIdx = max(0, len(filtered)-1)
	}
	// The highlight rests on an option that can be chosen: a disabled one hands it to the
	// nearest enabled option after it, else before it; a list with none has no highlight.
	if hiIdx < len(filtered) && filtered[hiIdx].Disabled {
		if i := selectEnabledFrom(filtered, hiIdx, 1); i >= 0 {
			hiIdx = i
		} else {
			hiIdx = selectEnabledFrom(filtered, hiIdx, -1)
		}
	}
	// moveHi steps the highlight to the next enabled option in direction dir, staying put
	// when there is none.
	moveHi := func(dir int) {
		if i := selectEnabledFrom(filtered, hiIdx+dir, dir); i >= 0 {
			setHiIdx(i)
		}
	}

	// closeMenu closes the list without choosing. The filter goes with it, so the list opens
	// unfiltered the next time.
	closeMenu := func() {
		setOpen(false)
		setQuery("")
	}

	choose := func(opt SelectOption) {
		if opt.Disabled {
			return
		}
		setValState(opt.Value)
		closeMenu()
		if p.OnChange != nil {
			p.OnChange(opt.Value)
		}
	}

	clearSel := func() {
		if p.Disabled {
			return
		}
		setValState("")
		closeMenu()
		if p.OnChange != nil {
			p.OnChange("")
		}
	}

	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		if !open {
			return
		}
		switch ev.Key {
		case term.KeyEscape:
			ev.StopPropagation()
			closeMenu()
		case term.KeyUp:
			ev.StopPropagation()
			moveHi(-1)
		case term.KeyDown:
			ev.StopPropagation()
			moveHi(1)
		case term.KeyEnter:
			ev.StopPropagation()
			if hiIdx >= 0 && hiIdx < len(filtered) {
				choose(filtered[hiIdx])
			}
		}
	})

	disp := p.Placeholder
	if disp == "" {
		disp = "Select..."
	}
	dispFG := th.Palette.FGSecondary.ToStyleColor()
	for _, opt := range p.Options {
		if opt.Value == valState {
			disp = opt.Label
			if disp == "" {
				disp = opt.Value
			}
			dispFG = th.Palette.FG.ToStyleColor()
			break
		}
	}

	elev := p.Elevation
	if elev == 0 {
		elev = -2
	}
	wDim := p.Width
	if wDim.IsAuto() {
		wDim = style.Cells(24)
	}

	chevron := "↕" // reference NeoIconDoubleChevron (up/down), text colour

	var clearBtn matrix.Node
	if p.Clearable && valState != "" && !p.Disabled {
		clearBtn = matrix.TextProps(IconGlyph(IconClear), matrix.HostProps{
			TestID: testIDWithSuffix(p.TestID, "clear"),
			Style:  style.Style{FG: th.Palette.FGSecondary.ToStyleColor(), TextWrap: style.WrapNone, NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					clearSel()
				},
			},
		})
	}

	trigger := Surface(
		SurfaceProps{
			Elevation: elev,
			Glass:     p.Glass,
			Rounded:   p.Rounded,
			Color:     p.Color,
			// Reference select = NeoInput: focus and the open list deepen the well (hover -1)
			// instead of drawing a ring.
			Hover:          -1,
			Hovered:        focus.Focused || open,
			Width:          wDim,
			Padding:        style.PadXY(1, 0),
			Gap:            1,
			FlexDirection:  style.Row,
			JustifyContent: style.JustifySpaceBetween,
			AlignItems:     style.AlignCenter,
			NoShrink:       true,
			FocusID:        focus.ID,
			Focusable:      !p.Disabled,
			TestID:         p.TestID,
			OnLayout:       onTriggerMeasure,
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					switch {
					case p.Disabled:
					case open:
						closeMenu()
					default:
						setOpen(true)
					}
				},
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					if !p.Disabled && p.Clearable && valState != "" && (ev.Key == term.KeyBackspace || ev.Key == term.KeyDelete) {
						ev.StopPropagation()
						clearSel()
						return
					}
					if !p.Disabled && (ev.Key == term.KeyEnter || ev.Key == term.KeySpace || ev.Key == term.KeyDown) {
						ev.StopPropagation()
						setOpen(true)
					}
				},
			},
		},
		matrix.Text(disp, style.Style{FG: dispFG, TextWrap: style.WrapTruncate, FlexGrow: 1}),
		clearBtn,
		matrix.Text(chevron, style.Style{FG: th.Palette.FG.ToStyleColor(), NoShrink: true}),
	)

	var labelNode matrix.Node
	if p.Label != "" {
		labelNode = fieldLabel(th, p.Label, false, p.Disabled, ValidationNone, true)
	}

	base := matrix.Col(matrix.HostProps{Style: style.Style{NoShrink: true}}, labelNode, trigger)
	if !open || triggerRect.Empty() {
		return base
	}

	popW := max(20, triggerRect.W)
	if wDim.Unit == style.UnitCells {
		popW = max(popW, int(wDim.Value))
	}
	for _, opt := range filtered {
		lbl := opt.Label
		if lbl == "" {
			lbl = opt.Value
		}
		rowW := 2 + term.StringWidth(lbl) + 4 // prefix + label + row pad + border
		if opt.Meta != "" {
			rowW += 2 + term.StringWidth(opt.Meta)
		}
		if rowW > popW {
			popW = rowW
		}
	}
	if win.W > 2 {
		popW = min(popW, win.W-2)
	}
	// The list shows at most ten options, never more than the window holds, scrolled so the
	// highlighted one stays in view.
	frameH := 2
	if p.Searchable {
		frameH += 3
	}
	rows := min(10, len(filtered))
	if win.H > 0 && rows > 0 {
		rows = max(1, min(rows, win.H-frameH))
	}
	top := listTop.Current
	switch {
	case hiIdx < top:
		top = hiIdx
	case hiIdx >= top+rows:
		top = hiIdx - rows + 1
	}
	top = max(0, min(top, len(filtered)-rows))
	listTop.Current = top
	popH := rows + frameH
	px := triggerRect.X
	py := triggerRect.Y + triggerRect.H
	if py+popH > win.H && triggerRect.Y-popH >= 0 {
		py = triggerRect.Y - popH
	}
	if px+popW > win.W {
		px = max(0, win.W-popW)
	}

	var menuNodes []matrix.Node
	if p.Searchable {
		menuNodes = append(menuNodes, Input(InputProps{
			Value:       query,
			Placeholder: "Filter...",
			AutoFocus:   true,
			TestID:      testIDWithSuffix(p.TestID, "search"),
			OnChange:    func(s string) { setQuery(s); setHiIdx(0) },
			OnSubmit: func(_ string) {
				if hiIdx >= 0 && hiIdx < len(filtered) {
					choose(filtered[hiIdx])
				}
			},
		}))
	}
	for i, opt := range filtered[top : top+rows] {
		idx := top + i
		o := opt
		isSel := o.Value == valState
		isHi := idx == hiIdx
		rowBG := style.NoColor
		rowFG := th.Palette.FG.ToStyleColor()
		if isHi {
			// Reference list items: flat buttons pressed to inset-1 with highlight text.
			rowBG = th.Palette.BGInset.ToStyleColor()
			rowFG = th.Palette.FGHighlight.ToStyleColor()
		}
		if o.Disabled {
			rowFG = th.Palette.FGDisabled.BlendOver(th.Palette.BG).ToStyleColor()
		}
		// Reference select checkmark is an affix after the label.
		check := " "
		if isSel {
			check = IconGlyph(IconConfirm)
		}
		lbl := o.Label
		if lbl == "" {
			lbl = o.Value
		}
		menuNodes = append(menuNodes, matrix.Row(
			matrix.HostProps{
				TestID: testIDWithSuffix(p.TestID, "opt-"+o.Value),
				Style:  style.Style{BG: rowBG, Height: style.Cells(1), Padding: style.PadXY(1, 0), Gap: 2, JustifyContent: style.JustifySpaceBetween, NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) {
						if !o.Disabled {
							setHiIdx(idx)
						}
					},
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						choose(o)
					},
				},
			},
			matrix.Text(lbl, style.Style{FG: rowFG, TextWrap: style.WrapTruncate}),
			matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
				func() matrix.Node {
					if o.Meta == "" {
						return nil
					}
					return matrix.Text(o.Meta, style.Style{FG: th.Palette.FGSecondary.ToStyleColor(), NoShrink: true})
				}(),
				matrix.Text(check, style.Style{FG: rowFG, NoShrink: true}),
			),
		).WithKey("opt-"+o.Value))
	}

	portal := matrix.Portal(
		matrix.PortalProps{ZIndex: 620, FocusTrap: true},
		matrix.FC(selectOverlayComponent, selectOverlayProps{
			props:     p,
			th:        th,
			px:        px,
			py:        py,
			popW:      popW,
			menuNodes: menuNodes,
			filtered:  filtered,
			hiIdx:     hiIdx,
			close:     closeMenu,
			move:      moveHi,
			choose:    choose,
		}),
	)

	return matrix.Fragment(base, portal)
}

// selectEnabledFrom returns the index of the first enabled option at or after i stepping by
// dir (+1 or -1), or -1 when there is none.
func selectEnabledFrom(opts []SelectOption, i, dir int) int {
	for ; i >= 0 && i < len(opts); i += dir {
		if !opts[i].Disabled {
			return i
		}
	}
	return -1
}

type selectOverlayProps struct {
	props     SelectProps
	th        ThemeHandle
	px, py    int
	popW      int
	menuNodes []matrix.Node
	filtered  []SelectOption
	hiIdx     int
	close     func()    // closes the list without choosing
	move      func(int) // steps the highlight to the next enabled option (+1) or the previous one (-1)
	choose    func(SelectOption)
}

func selectOverlayComponent(c *matrix.Ctx, sp selectOverlayProps) matrix.Node {
	p := sp.props
	focus := matrix.UseFocus(c, matrix.FocusOpts{AutoFocus: !p.Searchable})
	return matrix.Box(
		matrix.HostProps{
			Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(_ *matrix.SyntheticMouseEvent) { sp.close() },
			},
		},
		Surface(
			SurfaceProps{
				Elevation: 2, // reference popover: select elevation + hover (3 - 1)
				Shadow:    false,
				Glass:     p.Glass,
				Rounded:   p.Rounded,
				Position:  style.PositionAbsolute,
				Left:      style.IntPtr(sp.px),
				Top:       style.IntPtr(sp.py),
				Width:     style.Cells(sp.popW),
				Padding:   style.PadXY(0, 0),
				Gap:       0,
				FocusID:   focus.ID,
				Focusable: !p.Searchable,
				TestID:    testIDWithSuffix(p.TestID, "menu"),
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					OnClick:     func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					// The wheel walks the highlight, which scrolls a long list.
					OnWheel: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						switch ev.Action {
						case term.MouseWheelUp:
							sp.move(-1)
						case term.MouseWheelDown:
							sp.move(1)
						}
					},
					OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
						switch ev.Key {
						case term.KeyEscape:
							ev.StopPropagation()
							sp.close()
						case term.KeyUp:
							ev.StopPropagation()
							sp.move(-1)
						case term.KeyDown:
							ev.StopPropagation()
							sp.move(1)
						case term.KeyEnter:
							ev.StopPropagation()
							if sp.hiIdx >= 0 && sp.hiIdx < len(sp.filtered) {
								sp.choose(sp.filtered[sp.hiIdx])
							}
						}
					},
				},
			},
			sp.menuNodes...,
		),
	)
}
