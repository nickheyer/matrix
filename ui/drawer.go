package ui

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// DrawerSide selects which viewport edge an open [Drawer] docks against.
type DrawerSide uint8

// DrawerSide constants anchor a [Drawer] to the right, left, top, or bottom edge.
const (
	DrawerRight DrawerSide = iota
	DrawerLeft
	DrawerTop
	DrawerBottom
)

// DrawerProps configures an edge-docked Portal [Drawer].
type DrawerProps struct {
	Open                bool
	Title               string
	Side                DrawerSide
	Width               style.Dimension
	Height              style.Dimension
	Backdrop            *bool
	CloseOnOutsideClick *bool
	CloseOnEsc          *bool
	Footer              matrix.Node
	ZIndex              int // defaults to 750
	TestID              string
	Style               style.Style
	OnClose             func()
}

type drawerComponentProps struct {
	props    DrawerProps
	children []matrix.Node
}

// Drawer renders an edge-docked Portal panel (Top, Right, Bottom, or Left) with
// optional backdrop click and Escape dismissal.
func Drawer(props DrawerProps, children ...matrix.Node) matrix.Node {
	if !props.Open {
		return nil
	}
	return matrix.FC(drawerComponent, drawerComponentProps{props: props, children: children})
}

func drawerComponent(c *matrix.Ctx, dp drawerComponentProps) matrix.Node {
	p := dp.props
	th := matrix.UseTheme(c)
	win := matrix.UseWindowSize(c)

	closeEsc := p.CloseOnEsc == nil || *p.CloseOnEsc
	closeOutside := p.CloseOnOutsideClick == nil || *p.CloseOnOutsideClick
	showBackdrop := p.Backdrop == nil || *p.Backdrop

	drawerFocus := useOverlayFocus(c, true, true, false)

	w, h := p.Width, p.Height
	jc := style.JustifyEnd
	dir := style.Row
	switch p.Side {
	case DrawerLeft:
		jc = style.JustifyStart
		if w.IsAuto() {
			w = style.Cells(min(40, max(24, win.W/2)))
		}
		if h.IsAuto() {
			h = style.Pct(100)
		}
	case DrawerTop:
		dir = style.Column
		jc = style.JustifyStart
		if w.IsAuto() {
			w = style.Pct(100)
		}
		if h.IsAuto() {
			h = style.Cells(min(12, max(6, win.H/2)))
		}
	case DrawerBottom:
		dir = style.Column
		jc = style.JustifyEnd
		if w.IsAuto() {
			w = style.Pct(100)
		}
		if h.IsAuto() {
			h = style.Cells(min(12, max(6, win.H/2)))
		}
	default: // DrawerRight
		if w.IsAuto() {
			w = style.Cells(min(40, max(24, win.W/2)))
		}
		if h.IsAuto() {
			h = style.Pct(100)
		}
	}

	var rows []matrix.Node
	if p.Title != "" {
		rows = append(rows, matrix.Row(
			matrix.HostProps{Style: style.Style{JustifyContent: style.JustifySpaceBetween, Height: style.Cells(1), NoShrink: true}},
			matrix.Text(p.Title, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
			matrix.Text("ESC ✕", style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}),
		))
		rows = append(rows, Divider(""))
	}
	rows = append(rows, matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1, Overflow: style.OverflowHidden}},
		dp.children...,
	))
	if p.Footer != nil {
		rows = append(rows, Divider(""))
		rows = append(rows, p.Footer)
	}

	card := matrix.Box(
		matrix.HostProps{
			FocusID:   drawerFocus.ID,
			Focusable: drawerFocus.TabStop,
			TestID:    p.TestID,
			Style: style.Style{
				Width:         w,
				Height:        h,
				BG:            th.SurfaceOverlay,
				Border:        th.BorderPreset,
				BorderColor:   th.BorderFocused,
				Shadow:        true,
				ShadowColor:   th.Shadow,
				FlexDirection: style.Column,
				Padding:       style.PadXY(1, 1),
				Gap:           1,
			}.Merge(p.Style),
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
			},
		},
		rows...,
	)

	z := p.ZIndex
	if z == 0 {
		z = 750
	}
	backdropBG := style.NoColor
	if showBackdrop {
		backdropBG = th.Backdrop
	}

	return matrix.Portal(
		matrix.PortalProps{ZIndex: z, FocusTrap: true},
		drawerFocus.Tracker,
		overlayKeys(func(ev *matrix.SyntheticKeyEvent) {
			if closeEsc && ev.Key == term.KeyEscape {
				ev.StopPropagation()
				if p.OnClose != nil {
					p.OnClose()
				}
			}
		}),
		matrix.Box(
			matrix.HostProps{
				Style: style.Style{
					Width:          style.Pct(100),
					Height:         style.Pct(100),
					BG:             backdropBG,
					FlexDirection:  dir,
					JustifyContent: jc,
					AlignItems:     style.AlignStretch,
				},
				Handlers: matrix.EventHandlers{
					OnClick: func(_ *matrix.SyntheticMouseEvent) {
						if closeOutside && p.OnClose != nil {
							p.OnClose()
						}
					},
					OnMouseDown: drawerFocus.NotePress,
				},
			},
			card,
		),
	)
}
