package ui

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// ModalProps configures an overlay dialog rendered via Portal with translucent backdrop & focus trap.
type ModalProps struct {
	Open  bool
	Title string
	Width style.Dimension
	// Height fixes the card's height; its body then is that tall too, and a child with
	// FlexGrow fills it. Left auto, the card is as tall as its content.
	Height  style.Dimension
	OnClose func()
	Footer  matrix.Node
	TestID  string // names the dialog card
	// Style is laid over the dialog card's own style (see style.Style.Merge). The card stays
	// within the terminal whatever MaxWidth / MaxHeight ask for.
	Style style.Style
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
	scrollY, setScrollY := matrix.UseStateFunc(c, 0)
	onBodyMeasure, bodyRect := matrix.UseMeasure(c)
	onContentMeasure, contentRect := matrix.UseMeasure(c)
	dialogFocus := useOverlayFocus(c, true, true, false)

	w := p.Width
	if w.IsAuto() {
		w = style.Cells(56)
	}
	maxW := max(20, win.W-4)
	maxH := max(8, win.H-4)

	cardStyle := style.Style{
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
	}.Merge(p.Style)
	cardStyle.MaxWidth = min(cardStyle.MaxWidth, maxW)
	cardStyle.MaxHeight = min(cardStyle.MaxHeight, maxH)

	bodyPad := style.PadXY(0, 1)
	// The scrollable viewport is the body's inner height (its rect minus vertical padding).
	maxScroll := max(0, contentRect.H-max(1, bodyRect.H-bodyPad.Vertical()))
	// A card with a height of its own gives its body one too: the content is at least that
	// tall, so a growing child fills it. (Not for a card sized by its content, which would
	// then never shrink again.)
	contentMin := 0
	if !cardStyle.Height.IsAuto() {
		contentMin = max(0, bodyRect.H-bodyPad.Vertical())
	}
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
			Style:    style.Style{FlexGrow: 1, Overflow: style.OverflowScroll, Padding: bodyPad},
			Handlers: matrix.EventHandlers{
				OnWheel: func(ev *matrix.SyntheticMouseEvent) {
					if maxScroll <= 0 {
						return
					}
					ev.StopPropagation()
					step := 2
					if ev.Action == term.MouseWheelUp {
						step = -2
					} else if ev.Action != term.MouseWheelDown {
						return
					}
					setScrollY(func(prev int) int { return max(0, min(maxScroll, min(maxScroll, prev)+step)) })
				},
			},
		},
		matrix.Col(
			matrix.HostProps{
				OnLayout: onContentMeasure,
				Style:    style.Style{NoShrink: true, Gap: 0, MinHeight: contentMin},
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
		dialogFocus.Tracker,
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
					OnMouseDown: dialogFocus.NotePress,
				},
			},
			matrix.Box(
				matrix.HostProps{
					// The dialog itself takes focus when nothing inside does, so keys never
					// reach widgets behind the backdrop and Tab stays trapped even when the
					// content has no controls.
					FocusID:   dialogFocus.ID,
					Focusable: dialogFocus.TabStop,
					TestID:    p.TestID,
					Style:     cardStyle,
					Handlers: matrix.EventHandlers{
						OnClick: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					},
				},
				body...,
			),
		),
	)
}
