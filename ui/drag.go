package ui

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// DragGhostProps configures a floating pointer-locked drag preview rendered inside a [matrix.Portal].
type DragGhostProps struct {
	Active bool
	X      int
	Y      int
	GrabX  int
	GrabY  int
	Width  int
	Height int
	ZIndex int // defaults to 600
	TestID string
	Style  style.Style
}

type dragGhostComponentProps struct {
	props    DragGhostProps
	children []matrix.Node
}

// DragGhost renders a floating drag preview clamped inside the terminal viewport with
// [style.PointerNone] so underlying drop targets continue receiving pointer events.
func DragGhost(props DragGhostProps, children ...matrix.Node) matrix.Node {
	if !props.Active {
		return nil
	}
	return matrix.FC(dragGhostComponent, dragGhostComponentProps{props: props, children: children})
}

func dragGhostComponent(c *matrix.Ctx, dp dragGhostComponentProps) matrix.Node {
	p := dp.props
	th := matrix.UseTheme(c)
	win := matrix.UseWindowSize(c)

	ghostW := p.Width
	if ghostW <= 0 {
		ghostW = 32
	}
	if win.W > 4 && ghostW > win.W-2 {
		ghostW = win.W - 2
	}
	ghostH := p.Height
	if ghostH <= 0 {
		ghostH = 4
	}
	if win.H > 2 && ghostH > win.H-1 {
		ghostH = win.H - 1
	}

	grabX := p.GrabX
	if p.Width > 0 && ghostW != p.Width {
		grabX = (p.GrabX * ghostW) / p.Width
	}
	grabX = max(0, min(ghostW-1, grabX))
	grabY := max(0, min(ghostH-1, p.GrabY))

	gx := max(0, min(max(0, win.W-ghostW), p.X-grabX))
	gy := max(0, min(max(0, win.H-ghostH), p.Y-grabY))
	z := p.ZIndex
	if z == 0 {
		z = 600
	}

	return matrix.Portal(
		matrix.PortalProps{ZIndex: z},
		matrix.Box(
			matrix.HostProps{
				TestID: p.TestID,
				Style: style.Style{
					Position:      style.PositionAbsolute,
					Left:          style.IntPtr(gx),
					Top:           style.IntPtr(gy),
					Width:         style.Cells(ghostW),
					Height:        style.Cells(ghostH),
					BG:            th.SurfaceOverlay,
					Border:        style.BorderRounded,
					BorderColor:   th.Accent,
					Shadow:        true,
					ShadowColor:   th.Shadow,
					Padding:       style.PadXY(1, 0),
					PointerEvents: style.PointerNone,
					Layer:         true,
				}.Merge(p.Style),
			},
			dp.children...,
		),
	)
}

// DropIndicator renders a themed horizontal drop-slot highlight bar. If label is empty, it
// defaults to "━━ Drop here ━━".
func DropIndicator(label string) matrix.Node {
	if label == "" {
		label = "━━ Drop here ━━"
	}
	return matrix.FC(dropIndicatorComponent, label)
}

func dropIndicatorComponent(c *matrix.Ctx, label string) matrix.Node {
	th := matrix.UseTheme(c)
	return matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				Height:         style.Cells(1),
				BG:             th.AccentSubtle,
				JustifyContent: style.JustifyCenter,
				NoShrink:       true,
			},
		},
		matrix.Text(label, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
	)
}
