package ui

import (
	"fmt"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/interact"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// MenuItem defines one entry or divider inside a ContextMenu.
type MenuItem struct {
	ID        string
	Label     string
	Icon      string
	Shortcut  string
	Disabled  bool
	Danger    bool
	Separator bool
	OnSelect  func()
}

// ContextMenuProps configures a right-click (or controlled) floating action menu via Portal.
type ContextMenuProps struct {
	Items   []MenuItem
	Open    bool // Controlled open state (when wrapping children, right-click also opens automatically)
	X, Y    int  // Controlled anchor position (screen cells)
	OnClose func()
	TestID  string      // names the floating menu
	Style   style.Style // style of the box the menu puts around the children it wraps
}

type contextMenuComponentProps struct {
	props    ContextMenuProps
	children []matrix.Node
}

// ContextMenu wraps children so right-clicking anywhere inside opens a keyboard & mouse
// navigable floating menu at the cursor. Can also be used in controlled mode (Open: true, X, Y).
func ContextMenu(props ContextMenuProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(contextMenuComponent, contextMenuComponentProps{props: props, children: children})
}

func contextMenuComponent(c *matrix.Ctx, cp contextMenuComponentProps) matrix.Node {
	p := cp.props
	th := matrix.UseTheme(c)
	win := matrix.UseWindowSize(c)

	localOpen, setLocalOpen := matrix.UseState(c, false)
	localPos, setLocalPos := matrix.UseState(c, struct{ x, y int }{})
	sel, setSel := matrix.UseState(c, -1)

	isOpen := p.Open || localOpen
	menuX, menuY := p.X, p.Y
	if localOpen && !p.Open {
		menuX, menuY = localPos.x, localPos.y
	}

	// Move keyboard focus into the floating menu while open so focused background widgets
	// (e.g. VirtualList or CodeEditor) cannot swallow Up/Down/Enter/Escape before the menu sees
	// them, and hand it back to the previously focused widget once the menu closes.
	menuFocus := useOverlayFocus(c, isOpen, true, false)

	closeMenu := func() {
		if localOpen {
			setLocalOpen(false)
		}
		if p.OnClose != nil {
			p.OnClose()
		}
	}

	isSelectable := func(i int) bool {
		return i >= 0 && i < len(p.Items) && !p.Items[i].Separator && !p.Items[i].Disabled
	}

	findNext := func(from, dir int) int {
		n := len(p.Items)
		if n == 0 {
			return -1
		}
		for step := 1; step <= n; step++ {
			idx := (from + dir*step + n*2) % n
			if isSelectable(idx) {
				return idx
			}
		}
		return -1
	}

	if isOpen && !isSelectable(sel) {
		sel = findNext(-1, 1)
	}

	invoke := func(i int) {
		if !isSelectable(i) {
			return
		}
		item := p.Items[i]
		closeMenu()
		if item.OnSelect != nil {
			item.OnSelect()
		}
	}

	menuKeys := func(ev *matrix.SyntheticKeyEvent) {
		switch ev.Key {
		case term.KeyEscape:
			ev.StopPropagation()
			closeMenu()
		case term.KeyDown:
			ev.StopPropagation()
			setSel(findNext(sel, 1))
		case term.KeyUp:
			ev.StopPropagation()
			setSel(findNext(sel, -1))
		case term.KeyHome:
			ev.StopPropagation()
			setSel(findNext(-1, 1))
		case term.KeyEnd:
			ev.StopPropagation()
			setSel(findNext(len(p.Items), -1))
		case term.KeyEnter, term.KeySpace:
			ev.StopPropagation()
			invoke(sel)
		}
	}

	var trigger matrix.Node
	if len(cp.children) > 0 {
		trigger = matrix.Box(
			matrix.HostProps{
				Style: p.Style,
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
						if ev.Button == term.MouseRight {
							ev.StopPropagation()
							setLocalPos(struct{ x, y int }{x: ev.X, y: ev.Y})
							setSel(findNext(-1, 1))
							setLocalOpen(true)
						}
					},
				},
			},
			cp.children...,
		)
	}

	if !isOpen || len(p.Items) == 0 {
		return matrix.Fragment(trigger, nil)
	}

	// Compute menu dimensions based on widest label + shortcut.
	maxLeft := 8
	maxRight := 0
	for _, it := range p.Items {
		if it.Separator {
			continue
		}
		lw := term.StringWidth(it.Label)
		if it.Icon != "" {
			lw += term.StringWidth(it.Icon) + 1
		}
		if lw > maxLeft {
			maxLeft = lw
		}
		if sw := term.StringWidth(it.Shortcut); sw > maxRight {
			maxRight = sw
		}
	}
	menuW := maxLeft + 4
	if maxRight > 0 {
		menuW += maxRight + 3
	}
	menuW = min(max(16, menuW), max(16, win.W-2))
	menuH := min(len(p.Items)+2, max(3, win.H-2))

	x, y := interact.AnchorPosition(term.Rect{X: menuX, Y: menuY, W: 1, H: 1}, menuW, menuH, win.W, win.H, PlacementBottomStart, 0)

	rows := make([]matrix.Node, 0, len(p.Items))
	for i, it := range p.Items {
		idx := i
		item := it
		key := fmt.Sprintf("ctx-%d-%s", idx, item.ID)
		if item.Separator {
			rows = append(rows, matrix.Text(strings.Repeat("─", max(1, menuW-2)), style.Style{
				FG:       th.BorderSubtle,
				Height:   style.Cells(1),
				NoShrink: true,
			}).WithKey(key))
			continue
		}

		active := idx == sel
		bg := style.NoColor
		fg := th.TextPrimary
		shortcutFG := th.TextMuted
		attrs := style.AttrNone
		if item.Disabled {
			fg = th.TextMuted
			attrs = style.AttrDim
		} else if active {
			bg = th.SelectionBG
			fg = th.SelectionFG
			shortcutFG = th.SelectionFG
			attrs = style.AttrBold
			if item.Danger {
				bg = th.Danger
				fg = th.TextInverse
				shortcutFG = th.TextInverse
			}
		} else if item.Danger {
			fg = th.Danger
		}

		label := item.Label
		if item.Icon != "" {
			label = item.Icon + " " + label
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
					// Highlight follows real pointer motion only (see Select).
					OnMouseMove: func(_ *matrix.SyntheticMouseEvent) {
						if !item.Disabled && sel != idx {
							setSel(idx)
						}
					},
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if ev.Button == term.MouseLeft && !item.Disabled {
							invoke(idx)
						}
					},
				},
			},
			matrix.Text(label, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapTruncate}),
			func() matrix.Node {
				if item.Shortcut == "" {
					return nil
				}
				return matrix.Text(item.Shortcut, style.Style{FG: shortcutFG, TextWrap: style.WrapNone, NoShrink: true})
			}(),
		).WithKey(key))
	}

	portal := matrix.Portal(
		matrix.PortalProps{ZIndex: 850, FocusTrap: true},
		menuFocus.Tracker,
		overlayKeys(menuKeys),
		matrix.Box(
			matrix.HostProps{
				Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)},
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(_ *matrix.SyntheticMouseEvent) {
						closeMenu()
					},
				},
			},
			matrix.Box(
				matrix.HostProps{
					FocusID:   menuFocus.ID,
					Focusable: true,
					TestID:    p.TestID,
					Style: style.Style{
						Position:    style.PositionAbsolute,
						Left:        style.Int(x),
						Top:         style.Int(y),
						Width:       style.Cells(menuW),
						Height:      style.Cells(menuH),
						BG:          th.SurfaceOverlay,
						Border:      th.BorderPreset,
						BorderColor: th.BorderFocused,
						Shadow:      true,
						ShadowColor: th.Shadow,
						Overflow:    style.OverflowHidden,
						Layer:       true,
					},
					Handlers: matrix.EventHandlers{
						OnMouseDown: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					},
				},
				rows...,
			),
		),
	)

	return matrix.Fragment(trigger, portal)
}
