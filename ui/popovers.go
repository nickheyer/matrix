package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Placement controls how a Popover or Tooltip aligns relative to its anchor Rect.
type Placement uint8

// Placement constants choose how a [Popover] or [Tooltip] aligns relative to its anchor.
const (
	// PlacementAuto, the zero value, leaves the choice to the widget: a Popover opens at
	// PlacementBottomStart, a Tooltip at PlacementTopCenter. Every other placement is taken
	// as asked for (and still flips to the opposite side where it would not fit).
	PlacementAuto Placement = iota
	PlacementBottomStart
	PlacementBottomCenter
	PlacementBottomEnd
	PlacementTopStart
	PlacementTopCenter
	PlacementTopEnd
	PlacementRight
	PlacementLeft
)

// computeAnchoredPosition calculates a viewport-clamped (x, y) for a floating overlay of size
// (popW, popH) anchored to anchor within viewport (winW, winH), flipping sides if clipped.
func computeAnchoredPosition(anchor term.Rect, popW, popH, winW, winH int, placement Placement, offset int) (int, int) {
	if winW <= 0 {
		winW = 80
	}
	if winH <= 0 {
		winH = 24
	}
	if popW <= 0 {
		popW = 1
	}
	if popH <= 0 {
		popH = 1
	}

	var x, y int
	switch placement {
	case PlacementAuto, PlacementBottomStart:
		x = anchor.X
		y = anchor.Y + anchor.H + offset
		if y+popH > winH && anchor.Y-popH-offset >= 0 {
			y = anchor.Y - popH - offset
		}
	case PlacementBottomCenter:
		x = anchor.X + (anchor.W-popW)/2
		y = anchor.Y + anchor.H + offset
		if y+popH > winH && anchor.Y-popH-offset >= 0 {
			y = anchor.Y - popH - offset
		}
	case PlacementBottomEnd:
		x = anchor.X + anchor.W - popW
		y = anchor.Y + anchor.H + offset
		if y+popH > winH && anchor.Y-popH-offset >= 0 {
			y = anchor.Y - popH - offset
		}
	case PlacementTopStart:
		x = anchor.X
		y = anchor.Y - popH - offset
		if y < 0 && anchor.Y+anchor.H+offset+popH <= winH {
			y = anchor.Y + anchor.H + offset
		}
	case PlacementTopCenter:
		x = anchor.X + (anchor.W-popW)/2
		y = anchor.Y - popH - offset
		if y < 0 && anchor.Y+anchor.H+offset+popH <= winH {
			y = anchor.Y + anchor.H + offset
		}
	case PlacementTopEnd:
		x = anchor.X + anchor.W - popW
		y = anchor.Y - popH - offset
		if y < 0 && anchor.Y+anchor.H+offset+popH <= winH {
			y = anchor.Y + anchor.H + offset
		}
	case PlacementRight:
		x = anchor.X + anchor.W + offset
		y = anchor.Y
		if x+popW > winW && anchor.X-popW-offset >= 0 {
			x = anchor.X - popW - offset
		}
	case PlacementLeft:
		x = anchor.X - popW - offset
		y = anchor.Y
		if x < 0 && anchor.X+anchor.W+offset+popW <= winW {
			x = anchor.X + anchor.W + offset
		}
	}

	if x+popW > winW {
		x = winW - popW
	}
	if x < 0 {
		x = 0
	}
	if y+popH > winH {
		y = winH - popH
	}
	if y < 0 {
		y = 0
	}
	return x, y
}

// PopoverProps configures an anchor-positioned floating surface rendered via Portal.
type PopoverProps struct {
	Open                   bool
	Anchor                 term.Rect // Optional explicit anchor; auto-measured from Trigger when empty
	Trigger                matrix.Node
	Placement              Placement // PlacementAuto (the default) is PlacementBottomStart
	Offset                 int
	Width                  style.Dimension
	Height                 style.Dimension
	Title                  string
	FocusTrap              bool
	KeepOpenOnOutsideClick bool
	ZIndex                 int    // Default 600
	TestID                 string // names the floating surface
	// Style is laid over the style of the box the popover puts around Trigger - the part of it
	// that takes part in the caller's layout (as ContextMenuProps.Style does for the content
	// a ContextMenu wraps). The floating surface is sized with Width and Height.
	Style   style.Style
	OnClose func()
}

type popoverComponentProps struct {
	props    PopoverProps
	children []matrix.Node
}

// Popover renders floating content anchored to Trigger (or Anchor), automatically clamped and
// flipped to remain inside the terminal viewport, with Escape & outside-click dismissal.
func Popover(props PopoverProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(popoverComponent, popoverComponentProps{props: props, children: children})
}

func popoverComponent(c *matrix.Ctx, pp popoverComponentProps) matrix.Node {
	p := pp.props
	th := matrix.UseTheme(c)
	win := matrix.UseWindowSize(c)
	onTriggerMeasure, triggerRect := matrix.UseMeasure(c)
	onPopMeasure, popRect := matrix.UseMeasure(c)
	// A trapping popover holds focus while open; any popover hands focus that was inside it
	// back to the widget that had it before, instead of an arbitrary one.
	popFocus := useOverlayFocus(c, p.Open, p.FocusTrap, true)

	var triggerNode matrix.Node
	if p.Trigger != nil {
		triggerNode = matrix.Box(
			matrix.HostProps{
				OnLayout: onTriggerMeasure,
				Style:    style.Style{AlignSelf: style.AlignStart, HasAlignSelf: true, NoShrink: true}.Merge(p.Style),
			},
			p.Trigger,
		)
	}

	if !p.Open {
		return matrix.Fragment(triggerNode, nil)
	}

	anchor := p.Anchor
	if anchor.Empty() {
		anchor = triggerRect
	}
	popW := popRect.W
	if popW <= 0 {
		if resolved, ok := p.Width.Resolve(win.W); ok && resolved > 0 {
			popW = resolved
		} else {
			popW = 32
		}
	}
	popH := popRect.H
	if popH <= 0 {
		if resolved, ok := p.Height.Resolve(win.H); ok && resolved > 0 {
			popH = resolved
		} else {
			popH = 6
		}
	}

	x, y := computeAnchoredPosition(anchor, popW, popH, win.W, win.H, p.Placement, p.Offset)
	z := p.ZIndex
	if z == 0 {
		z = 600
	}

	card := matrix.Box(
		matrix.HostProps{
			FocusID:   popFocus.ID,
			Focusable: popFocus.TabStop,
			TestID:    p.TestID,
			OnLayout:  onPopMeasure,
			Style: style.Style{
				Position:    style.PositionAbsolute,
				Left:        style.IntPtr(x),
				Top:         style.IntPtr(y),
				Width:       p.Width,
				Height:      p.Height,
				MaxWidth:    max(12, win.W-2),
				MaxHeight:   max(4, win.H-2),
				BG:          th.SurfaceOverlay,
				Border:      th.BorderPreset,
				BorderColor: th.BorderFocused,
				BorderTitle: p.Title,
				Shadow:      true,
				ShadowColor: th.Shadow,
				Padding:     style.PadXY(1, 0),
				Layer:       true,
			},
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
				OnClick:     func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
			},
		},
		pp.children...,
	)

	backdropStyle := style.Style{
		Width:         style.Pct(100),
		Height:        style.Pct(100),
		PointerEvents: style.PointerAuto,
	}
	if p.KeepOpenOnOutsideClick {
		backdropStyle.PointerEvents = style.PointerNone
	}

	portal := matrix.Portal(
		matrix.PortalProps{ZIndex: z, FocusTrap: p.FocusTrap},
		popFocus.Tracker,
		// Subscribed only while open so a popover inside another overlay gets Escape first.
		overlayKeys(func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyEscape {
				ev.StopPropagation()
				if p.OnClose != nil {
					p.OnClose()
				}
			}
		}),
		matrix.Box(
			matrix.HostProps{
				Style: backdropStyle,
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(_ *matrix.SyntheticMouseEvent) {
						if !p.KeepOpenOnOutsideClick && p.OnClose != nil {
							p.OnClose()
						}
					},
				},
			},
			card,
		),
	)

	return matrix.Fragment(triggerNode, portal)
}

// TooltipProps configures a hover-delayed floating tooltip rendered via Portal.
type TooltipProps struct {
	Text      string
	Content   matrix.Node // Optional rich content (overrides Text if non-nil)
	Placement Placement   // PlacementAuto (the default) is PlacementTopCenter
	Delay     time.Duration
	MaxWidth  int // Default 44
	Disabled  bool
	TestID    string // names the floating tip
	// Style is laid over the style of the box the tooltip puts around its child - the part of
	// it that takes part in the caller's layout (give it FlexGrow to let the child stretch).
	Style style.Style
}

type tooltipComponentProps struct {
	props TooltipProps
	child matrix.Node
}

// Tooltip wraps child with a hover-delayed floating tooltip anchored above/below it via Portal.
func Tooltip(props TooltipProps, child matrix.Node) matrix.Node {
	return matrix.FC(tooltipComponent, tooltipComponentProps{props: props, child: child})
}

func tooltipComponent(c *matrix.Ctx, tp tooltipComponentProps) matrix.Node {
	p := tp.props
	th := matrix.UseTheme(c)
	win := matrix.UseWindowSize(c)
	visible, setVisible := matrix.UseState(c, false)
	onMeasure, anchor := matrix.UseMeasure(c)
	onTipMeasure, tipRect := matrix.UseMeasure(c)
	timerStopRef := matrix.UseRef[matrix.Cleanup](c, nil)

	cancelTimer := func() {
		if timerStopRef.Current != nil {
			timerStopRef.Current()
			timerStopRef.Current = nil
		}
	}

	matrix.UseEffect(c, func() matrix.Cleanup {
		return cancelTimer
	}, matrix.OnMount)

	delay := p.Delay
	if delay == 0 {
		delay = 250 * time.Millisecond
	}

	onEnter := func(_ *matrix.SyntheticMouseEvent) {
		if p.Disabled || (p.Text == "" && p.Content == nil) {
			return
		}
		cancelTimer()
		if delay < 0 {
			setVisible(true)
			return
		}
		if svc := c.Services(); svc != nil && svc.Clock() != nil {
			timerStopRef.Current = svc.Clock().AfterFunc(delay, func() {
				setVisible(true)
			})
		} else {
			setVisible(true)
		}
	}
	onLeave := func(_ *matrix.SyntheticMouseEvent) {
		cancelTimer()
		// Unconditionally: the delay timer may already have shown the tooltip in an update
		// this render has not seen yet.
		setVisible(false)
	}

	wrapped := matrix.Box(
		matrix.HostProps{
			OnLayout: onMeasure,
			Style:    style.Style{AlignSelf: style.AlignStart, HasAlignSelf: true, NoShrink: true}.Merge(p.Style),
			Handlers: matrix.EventHandlers{
				OnMouseEnter: onEnter,
				OnMouseLeave: onLeave,
				OnMouseDown:  onLeave,
			},
		},
		tp.child,
	)

	if !visible || p.Disabled || (p.Text == "" && p.Content == nil) {
		return matrix.Fragment(wrapped, nil)
	}

	maxW := p.MaxWidth
	if maxW <= 0 {
		maxW = 44
	}
	maxW = min(maxW, max(10, win.W-4))

	var body matrix.Node
	popW, popH := 20, 3
	if p.Content != nil {
		body = p.Content
		popW = min(maxW, 36)
		popH = 4
	} else {
		lines := term.WrapText(p.Text, max(4, maxW-4), style.WrapWord)
		if len(lines) == 0 {
			lines = []string{p.Text}
		}
		contentW := 0
		for _, l := range lines {
			if w := term.StringWidth(l); w > contentW {
				contentW = w
			}
		}
		popW = min(maxW, contentW+4)
		popH = min(max(3, win.H-2), len(lines)+2)
		body = matrix.Text(p.Text, style.Style{FG: th.TextPrimary, TextWrap: style.WrapWord})
	}

	if tipRect.H > 0 {
		// Place by the rendered size (rich Content can be any height); the estimate above is
		// only used for the first layout pass of the frame.
		popH = tipRect.H
	}

	placement := p.Placement
	if placement == PlacementAuto {
		// Default tooltip placement: above target, flipping below if near top edge.
		placement = PlacementTopCenter
	}
	x, y := computeAnchoredPosition(anchor, popW, popH, win.W, win.H, placement, 0)

	tip := matrix.Portal(
		matrix.PortalProps{ZIndex: 950},
		matrix.Box(
			matrix.HostProps{
				TestID:   p.TestID,
				OnLayout: onTipMeasure,
				Style: style.Style{
					Position:      style.PositionAbsolute,
					Left:          style.IntPtr(x),
					Top:           style.IntPtr(y),
					Width:         style.Cells(popW),
					MaxHeight:     max(3, win.H-2),
					BG:            th.SurfaceOverlay,
					Border:        style.BorderRounded,
					BorderColor:   th.BorderFocused,
					Shadow:        true,
					ShadowColor:   th.Shadow,
					Padding:       style.PadXY(1, 0),
					PointerEvents: style.PointerNone,
					Layer:         true,
				},
			},
			body,
		),
	)

	return matrix.Fragment(wrapped, tip)
}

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

	x, y := computeAnchoredPosition(term.Rect{X: menuX, Y: menuY, W: 1, H: 1}, menuW, menuH, win.W, win.H, PlacementBottomStart, 0)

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
						Left:        style.IntPtr(x),
						Top:         style.IntPtr(y),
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
