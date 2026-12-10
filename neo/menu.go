package neo

import (
	"fmt"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// MenuItem defines one selectable entry or divider in a [Menu].
type MenuItem struct {
	ID       string
	Label    string
	Icon     string
	Shortcut string
	Color    ColorRole
	Disabled bool
	Divider  bool
	OnSelect func()
}

// MenuProps configures a trigger-anchored floating morphonic [Menu].
type MenuProps struct {
	Open          *bool
	Items         []MenuItem
	Trigger       matrix.Node
	Placement     Placement
	Width         style.Dimension
	CloseOnSelect *bool
	Elevation     int
	Glass         bool
	Rounded       Radius
	TestID        string
	OnOpenChange  func(bool)
	OnSelect      func(MenuItem)
}

// Menu renders Trigger paired with a Portal floating morphonic menu list supporting
// keyboard Up/Down/Enter/Escape and mouse hover/click selection.
func Menu(props MenuProps) matrix.Node {
	return matrix.FC(menuComponent, props)
}

func menuComponent(c *matrix.Ctx, p MenuProps) matrix.Node {
	th := UseTheme(c)
	win := matrix.UseWindowSize(c)
	openState, setOpenState := matrix.UseState(c, false)
	isOpen := openState
	if p.Open != nil {
		isOpen = *p.Open
	}
	hiIdx, setHiIdx := matrix.UseState(c, 0)
	listTop := matrix.UseRef(c, 0) // first item row the open menu shows
	onMeasure, anchor := matrix.UseMeasure(c)
	prevFocusRef := matrix.UseRef(c, "")
	wasOpenRef := matrix.UseRef(c, false)
	svc := c.Services()
	if isOpen && !wasOpenRef.Current {
		if svc != nil {
			prevFocusRef.Current = svc.ActiveFocusID()
		}
		wasOpenRef.Current = true
	}
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		if !isOpen && wasOpenRef.Current {
			wasOpenRef.Current = false
			prevID := prevFocusRef.Current
			prevFocusRef.Current = ""
			if prevID != "" && svc != nil {
				svc.SetFocus(prevID)
			}
		}
		return nil
	}, isOpen)

	setOpen := func(next bool) {
		if p.Open == nil {
			setOpenState(next)
		}
		if p.OnOpenChange != nil {
			p.OnOpenChange(next)
		}
	}

	closeOnSel := p.CloseOnSelect == nil || *p.CloseOnSelect
	selectItem := func(it MenuItem) {
		if it.Disabled || it.Divider {
			return
		}
		if closeOnSel {
			setOpen(false)
		}
		if it.OnSelect != nil {
			it.OnSelect()
		}
		if p.OnSelect != nil {
			p.OnSelect(it)
		}
	}

	moveHighlight := func(delta int) {
		if len(p.Items) == 0 {
			return
		}
		for step := 1; step <= len(p.Items); step++ {
			cand := (hiIdx + delta*step + len(p.Items)*len(p.Items)) % len(p.Items)
			if !p.Items[cand].Divider && !p.Items[cand].Disabled {
				setHiIdx(cand)
				return
			}
		}
	}

	var triggerNode matrix.Node
	if p.Trigger != nil {
		triggerNode = matrix.Box(
			matrix.HostProps{
				OnLayout: onMeasure,
				TestID:   testIDWithSuffix(p.TestID, "trigger"),
				Style:    style.Style{AlignSelf: style.AlignStart, HasAlignSelf: true, NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						setOpen(!isOpen)
					},
				},
			},
			p.Trigger,
		)
	}

	if !isOpen || (p.Trigger != nil && anchor.Empty()) {
		return matrix.Fragment(triggerNode, nil)
	}

	menuW := 26
	if w, ok := resolvedCells(p.Width); ok && w > 0 {
		menuW = w
	}
	// A menu taller than the window shows a slice of its items, scrolled so the highlighted
	// one stays in view.
	shown := len(p.Items)
	if win.H > 2 && shown > 0 {
		shown = max(1, min(shown, win.H-2))
	}
	top := listTop.Current
	switch {
	case hiIdx < top:
		top = hiIdx
	case hiIdx >= top+shown:
		top = hiIdx - shown + 1
	}
	top = max(0, min(top, len(p.Items)-shown))
	listTop.Current = top
	menuH := shown + 2
	place := p.Placement
	if place == PlacementCenter {
		place = PlacementBottomStart
	}
	x, y := computePopupPos(anchor, menuW, menuH, win.W, win.H, place)
	elev := p.Elevation
	if elev == 0 {
		elev = 3
	}

	portal := matrix.Portal(
		matrix.PortalProps{ZIndex: 650, FocusTrap: true},
		matrix.FC(menuOverlayComponent, menuOverlayProps{
			props:         p,
			th:            th,
			x:             x,
			y:             y,
			menuW:         menuW,
			elev:          elev,
			top:           top,
			shown:         shown,
			hiIdx:         hiIdx,
			setHiIdx:      setHiIdx,
			setOpen:       setOpen,
			selectItem:    selectItem,
			moveHighlight: moveHighlight,
		}),
	)

	return matrix.Fragment(triggerNode, portal)
}

type menuOverlayProps struct {
	props         MenuProps
	th            ThemeHandle
	x, y          int
	menuW, elev   int
	top, shown    int // the slice of items on screen
	hiIdx         int
	setHiIdx      func(int)
	setOpen       func(bool)
	selectItem    func(MenuItem)
	moveHighlight func(int)
}

func menuOverlayComponent(c *matrix.Ctx, mp menuOverlayProps) matrix.Node {
	p := mp.props
	th := mp.th
	focus := matrix.UseFocus(c, matrix.FocusOpts{AutoFocus: true})

	rows := make([]matrix.Node, 0, mp.shown)
	for i, it := range p.Items[mp.top : mp.top+mp.shown] {
		idx := mp.top + i
		item := it
		if item.Divider {
			rows = append(rows, Divider(DividerProps{Elevation: -2}).(*matrix.Element).WithKey(fmt.Sprintf("div-%d", idx)))
			continue
		}
		// A disabled item is never drawn highlighted: the arrow keys and the pointer pass it by,
		// though the menu may open with the highlight on it.
		isHi := idx == mp.hiIdx && !item.Disabled
		bg := style.NoColor
		fg := th.Palette.FG.ToStyleColor()
		if item.Color != ColorDefault {
			fg = th.Palette.RoleColor(item.Color).ToStyleColor()
		}
		if isHi {
			// Reference list items are flat buttons pressed to inset-1 on hover/focus with the
			// highlight text colour (NeoListBaseItem elevation 0, hover -1).
			bg = th.Palette.BGInset.ToStyleColor()
			if item.Color == ColorDefault {
				fg = th.Palette.FGHighlight.ToStyleColor()
			}
		}
		if item.Disabled {
			fg = th.Palette.FGDisabled.BlendOver(th.Palette.BG).ToStyleColor()
		}
		lbl := item.Label
		if item.Icon != "" {
			lbl = item.Icon + " " + lbl
		}
		rows = append(rows, matrix.Row(
			matrix.HostProps{
				TestID: testIDWithSuffix(p.TestID, "item-"+item.ID),
				Style: style.Style{
					BG:             bg,
					Height:         style.Cells(1),
					Padding:        style.PadXY(1, 0),
					JustifyContent: style.JustifySpaceBetween,
					NoShrink:       true,
				},
				Handlers: matrix.EventHandlers{
					OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) {
						if !item.Disabled {
							mp.setHiIdx(idx)
						}
					},
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						mp.selectItem(item)
					},
				},
			},
			matrix.Text(lbl, style.Style{FG: fg, TextWrap: style.WrapTruncate}),
			func() matrix.Node {
				if item.Shortcut == "" {
					return nil
				}
				return matrix.Text(item.Shortcut, style.Style{FG: th.Palette.FGSecondary.ToStyleColor(), NoShrink: true})
			}(),
		).WithKey("item-"+item.ID))
	}

	return matrix.Box(
		matrix.HostProps{
			Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(_ *matrix.SyntheticMouseEvent) { mp.setOpen(false) },
			},
		},
		Surface(
			SurfaceProps{
				Elevation: mp.elev,
				Shadow:    false,
				Glass:     p.Glass,
				Rounded:   p.Rounded,
				Position:  style.PositionAbsolute,
				Left:      style.IntPtr(mp.x),
				Top:       style.IntPtr(mp.y),
				Width:     style.Cells(mp.menuW),
				FocusID:   focus.ID,
				Focusable: true,
				TestID:    testIDWithSuffix(p.TestID, "list"),
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					OnClick:     func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					// The wheel walks the highlight, which scrolls a long menu.
					OnWheel: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						switch ev.Action {
						case term.MouseWheelUp:
							mp.moveHighlight(-1)
						case term.MouseWheelDown:
							mp.moveHighlight(1)
						}
					},
					OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
						switch ev.Key {
						case term.KeyEscape:
							ev.StopPropagation()
							mp.setOpen(false)
						case term.KeyUp:
							ev.StopPropagation()
							mp.moveHighlight(-1)
						case term.KeyDown:
							ev.StopPropagation()
							mp.moveHighlight(1)
						case term.KeyEnter:
							ev.StopPropagation()
							if mp.hiIdx >= 0 && mp.hiIdx < len(p.Items) {
								mp.selectItem(p.Items[mp.hiIdx])
							}
						}
					},
				},
			},
			rows...,
		),
	)
}
