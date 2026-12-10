package neo

import (
	"math"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// DrawerProps configures an edge-docked Portal [Drawer].
type DrawerProps struct {
	Open                bool
	Title               string
	Placement           Placement // PlacementRight (default), PlacementLeft, PlacementTop, PlacementBottom
	Width               style.Dimension
	Height              style.Dimension
	Backdrop            *bool
	CloseOnOutsideClick *bool
	CloseOnEsc          *bool
	Elevation           int
	Glass               bool
	Tinted              bool
	Rounded             Radius
	Footer              matrix.Node
	TestID              string
	OnClose             func()
}

type drawerComponentProps struct {
	props    DrawerProps
	children []matrix.Node
}

// Drawer renders an edge-docked morphonic panel (Top, Right, Bottom, or Left) via Portal.
func Drawer(props DrawerProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(drawerComponent, drawerComponentProps{
		props:    props,
		children: children,
	})
}

func drawerComponent(c *matrix.Ctx, dp drawerComponentProps) matrix.Node {
	// Reference NeoDrawer (modal NeoDialog at an edge): the panel flies in from its edge over
	// defaultDuration (400ms) while the backdrop fades over quickDuration (200ms), and both
	// leave the same way over quickDuration. While leaving, the drawer is inert: it takes no
	// pointer events, releases its focus trap and ignores Escape, so the page underneath is
	// usable again the moment the drawer is closed.
	mounted, level := usePresence(c, dp.props.Open, slideMotion, quickMotion)
	if !mounted {
		return nil
	}
	return matrix.FC(drawerBodyComponent, overlayBodyProps[drawerComponentProps]{inner: dp, level: level, leaving: !dp.props.Open})
}

func drawerBodyComponent(c *matrix.Ctx, bp overlayBodyProps[drawerComponentProps]) matrix.Node {
	th := UseTheme(c)
	win := matrix.UseWindowSize(c)
	dp := bp.inner
	p := dp.props
	level := bp.level

	place := p.Placement
	if place == PlacementCenter {
		place = PlacementRight
	}
	closeEsc := p.CloseOnEsc == nil || *p.CloseOnEsc
	closeOutside := p.CloseOnOutsideClick == nil || *p.CloseOnOutsideClick
	showBackdrop := p.Backdrop == nil || *p.Backdrop

	leaving := bp.leaving
	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		if !leaving && closeEsc && ev.Key == term.KeyEscape {
			ev.StopPropagation()
			if p.OnClose != nil {
				p.OnClose()
			}
		}
	})

	w := p.Width
	h := p.Height
	jc := style.JustifyEnd
	ai := style.AlignStretch
	switch place {
	case PlacementLeft:
		jc = style.JustifyStart
		if w.IsAuto() {
			w = style.Cells(min(40, max(24, win.W/2)))
		}
		if h.IsAuto() {
			h = style.Pct(100)
		}
	case PlacementTop:
		jc = style.JustifyStart
		if w.IsAuto() {
			w = style.Pct(100)
		}
		if h.IsAuto() {
			h = style.Cells(min(12, max(6, win.H/2)))
		}
	case PlacementBottom:
		if w.IsAuto() {
			w = style.Pct(100)
		}
		if h.IsAuto() {
			h = style.Cells(min(12, max(6, win.H/2)))
		}
	default: // PlacementRight
		if w.IsAuto() {
			w = style.Cells(min(40, max(24, win.W/2)))
		}
		if h.IsAuto() {
			h = style.Pct(100)
		}
	}

	dir := style.Row
	if place == PlacementTop || place == PlacementBottom {
		dir = style.Column
	}
	elev := p.Elevation
	if elev == 0 {
		elev = 1 // reference NeoDrawer elevation = 1
	}
	bg := style.NoColor
	if showBackdrop {
		fade := min(1, level*float64(slideMotion)/float64(quickMotion))
		if leaving {
			fade = level // the exit runs over quickMotion already
		}
		bg = fadedBackdrop(th, fade)
	}
	pointer := style.PointerAuto
	if leaving {
		pointer = style.PointerNone
	}
	// Reference NeoDrawer is full-size, so every corner is square (border-radius: 0).
	rounded := p.Rounded
	if rounded == RadiusNM {
		rounded = RadiusNone
	}

	panel := Card(CardProps{
		Title:          p.Title,
		Closable:       true,
		AutoFocusClose: !leaving,
		OnClose:        p.OnClose,
		Footer:         p.Footer,
		Segmented:      true,
		Elevation:      elev,
		Shadow:         false,
		Glass:          p.Glass,
		Tinted:         p.Tinted,
		Rounded:        rounded,
		Width:          w,
		Height:         h,
		TestID:         p.TestID,
	}, dp.children...)

	// Slide offset in whole cells along the drawer's axis (ease-out, one step per frame). The
	// panel is placed absolutely while it moves; sizes that are not in cells skip the slide.
	panelStyle := drawerSlideStyle(place, w, h, win.W, win.H, 1-easeOutCubic(level))
	panelStyle.PointerEvents = pointer

	// Focus goes back to the page as soon as the drawer starts leaving.
	var focusReturn matrix.Node
	if !leaving {
		focusReturn = overlayFocusReturn()
	}
	return matrix.Portal(
		matrix.PortalProps{ZIndex: 510, FocusTrap: !leaving},
		focusReturn,
		matrix.Box(
			matrix.HostProps{
				TestID: testIDWithSuffix(p.TestID, "backdrop"),
				Style: style.Style{
					Width:          style.Pct(100),
					Height:         style.Pct(100),
					BG:             bg,
					FlexDirection:  dir,
					JustifyContent: jc,
					AlignItems:     ai,
					PointerEvents:  pointer,
				},
				Handlers: matrix.EventHandlers{
					OnClick: func(_ *matrix.SyntheticMouseEvent) {
						if !leaving && closeOutside && p.OnClose != nil {
							p.OnClose()
						}
					},
				},
			},
			matrix.Box(
				matrix.HostProps{
					Style: panelStyle,
					Handlers: matrix.EventHandlers{
						OnClick:     func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
						OnMouseDown: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					},
				},
				panel,
			),
		),
	)
}

// drawerSlideStyle positions a drawer panel absolutely along its edge, pushed out by frac of
// its size (in whole cells). Sizes that do not resolve to cells keep flex placement.
func drawerSlideStyle(place Placement, w, h style.Dimension, winW, winH int, frac float64) style.Style {
	var st style.Style
	cw, okW := resolvedCells(w)
	ch, okH := resolvedCells(h)
	switch place {
	case PlacementLeft, PlacementRight:
		if !okW {
			return st
		}
		off := int(math.Round(frac * float64(cw)))
		x := -off
		if place == PlacementRight {
			x = winW - cw + off
		}
		st.Position, st.Left, st.Top = style.PositionAbsolute, style.IntPtr(x), style.IntPtr(0)
		st.Width, st.Height = style.Cells(cw), style.Cells(max(1, winH))
	default:
		if !okH {
			return st
		}
		off := int(math.Round(frac * float64(ch)))
		y := -off
		if place == PlacementBottom {
			y = winH - ch + off
		}
		st.Position, st.Left, st.Top = style.PositionAbsolute, style.IntPtr(0), style.IntPtr(y)
		st.Width, st.Height = style.Cells(max(1, winW)), style.Cells(ch)
	}
	return st
}
