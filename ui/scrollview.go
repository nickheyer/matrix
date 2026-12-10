package ui

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// ScrollViewProps configures a clipped, wheel- and keyboard-scrollable container.
type ScrollViewProps struct {
	FocusID string
	TestID  string
	Style   style.Style
}

type scrollViewComponentProps struct {
	props    ScrollViewProps
	children []matrix.Node
}

// ScrollView wraps arbitrary children in a clipped scrollable viewport with an interactive scrollbar.
func ScrollView(props ScrollViewProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(scrollViewComponent, scrollViewComponentProps{props: props, children: children})
}

func scrollViewComponent(c *matrix.Ctx, sp scrollViewComponentProps) matrix.Node {
	p := sp.props
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	scrollY, setScrollYFn := matrix.UseStateFunc(c, 0)
	onViewMeasure, viewRect := matrix.UseMeasure(c)
	onContentMeasure, contentRect := matrix.UseMeasure(c)

	insetH := p.Style.BorderInsets().Vertical() + p.Style.Padding.Vertical()
	viewH := max(1, viewRect.H-insetH)
	totalH := max(viewH, contentRect.H)
	maxScroll := max(0, totalH-viewH)
	if scrollY > maxScroll {
		scrollY = maxScroll
	}
	// Relative scrolls compose functionally so several wheel notches or key repeats handled
	// in one input burst all apply.
	scrollBy := func(delta int) {
		setScrollYFn(func(prev int) int { return max(0, min(maxScroll, min(maxScroll, prev)+delta)) })
	}
	setScrollY := func(v int) { setScrollYFn(func(int) int { return v }) }

	st := p.Style
	st.FlexDirection = style.Row
	st.Overflow = style.OverflowHidden
	if focus.Focused && st.Border != style.BorderNone {
		st.BorderColor = th.BorderFocused
	}

	var scrollbar matrix.Node
	if totalH > viewH {
		scrollbar = Scrollbar(ScrollbarProps{
			Offset:   scrollY,
			Visible:  viewH,
			Total:    totalH,
			Focused:  focus.Focused,
			OnScroll: setScrollY,
		})
	}

	return matrix.Box(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: true,
			TestID:    p.TestID,
			Style:     st,
			OnLayout:  onViewMeasure,
			Handlers: matrix.EventHandlers{
				OnWheel: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					switch ev.Action {
					case term.MouseWheelUp:
						scrollBy(-3)
					case term.MouseWheelDown:
						scrollBy(3)
					}
				},
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					switch ev.Key {
					case term.KeyUp:
						ev.StopPropagation()
						scrollBy(-1)
					case term.KeyDown:
						ev.StopPropagation()
						scrollBy(1)
					case term.KeyPageUp:
						ev.StopPropagation()
						scrollBy(-viewH)
					case term.KeyPageDown:
						ev.StopPropagation()
						scrollBy(viewH)
					case term.KeyHome:
						ev.StopPropagation()
						setScrollY(0)
					case term.KeyEnd:
						ev.StopPropagation()
						setScrollY(maxScroll)
					}
				},
			},
		},
		matrix.Box(
			matrix.HostProps{
				ScrollY: scrollY,
				Style:   style.Style{FlexGrow: 1, Overflow: style.OverflowScroll},
			},
			matrix.Col(
				matrix.HostProps{
					OnLayout: onContentMeasure,
					Style:    style.Style{NoShrink: true},
				},
				sp.children...,
			),
		),
		scrollbar,
	)
}
