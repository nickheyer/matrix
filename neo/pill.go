package neo

import (
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// PillSize selects compact sizing for a [Pill].
type PillSize uint8

// PillSize constants select small, medium, or large [Pill] density.
const (
	PillMedium PillSize = iota
	PillSmall
	PillLarge
)

// PillProps configures a compact rounded morphonic capsule [Pill].
type PillProps struct {
	Label      string
	Icon       string
	Children   matrix.Node
	Size       PillSize
	Color      ColorRole
	Elevation  int
	Flat       bool
	Glass      bool
	Tinted     bool
	Filled     bool
	Pressed    bool
	Borderless bool
	Rounded    Radius
	Closable   bool
	Loading    bool
	Disabled   bool
	Skeleton   bool
	TestID     string
	OnClick    func()
	OnClose    func()
}

// Pill renders a compact capsule badge/tag with semantic coloring, optional close
// control, and loading indicator.
func Pill(props PillProps) matrix.Node {
	return matrix.FC(pillComponent, props)
}

func pillComponent(c *matrix.Ctx, p PillProps) matrix.Node {
	th := UseTheme(c)
	skeletonPhase := useSkeletonPulse(c, p.Skeleton)
	pal := th.Palette
	// Reference NeoPill: elevation text ? 0 : (pressed ? -1 : 1) for every size,
	// clamped to the shallow range.
	elev := CoerceElevation(p.Elevation, MinShallowElevation, MaxShallowElevation)
	if p.Elevation == 0 && !p.Flat {
		elev = 1
		if p.Pressed {
			elev = -1
		}
	}
	var palOverride *Palette
	if p.Disabled {
		// Reference .neo-disabled: flat shadow, disabled border colour.
		elev = 0
		palOverride = disabledBorderPalette(&pal)
	}
	pressed := p.Pressed && elev < 0
	rounded := p.Rounded
	if rounded == 0 {
		rounded = RadiusPill
	}
	h := style.Cells(3)
	pad := style.PadXY(1, 0)
	switch p.Size {
	case PillSmall:
		h = style.Cells(1)
		pad = style.PadXY(0, 0)
	case PillLarge:
		pad = style.PadXY(2, 0)
	}

	tick, setTick := matrix.UseState(c, 0)
	spinInterval := time.Duration(0)
	if p.Loading && !p.Disabled {
		spinInterval = 80 * time.Millisecond
	}
	matrix.UseInterval(c, spinInterval, func() { setTick(tick + 1) })

	fg := SurfaceTextColor(SurfaceVisual{
		Elevation:  elev,
		Pressed:    pressed,
		Glass:      p.Glass,
		Filled:     p.Filled,
		Tinted:     p.Tinted,
		Color:      p.Color,
		Skeleton:   p.Skeleton,
		PulsePhase: skeletonPhase,
	}, pal)
	if p.Disabled {
		fg = pal.FGDisabled.BlendOver(pal.BG).ToStyleColor()
	}

	var parts []matrix.Node
	if p.Loading {
		parts = append(parts, matrix.Text(SpinnerGlyph(tick), style.Style{FG: fg, TextWrap: style.WrapNone, NoShrink: true}))
	} else if p.Icon != "" {
		parts = append(parts, matrix.Text(p.Icon, style.Style{FG: fg, TextWrap: style.WrapNone, NoShrink: true}))
	}
	if p.Label != "" {
		parts = append(parts, matrix.Text(p.Label, style.Style{FG: fg, TextWrap: style.WrapNone, NoShrink: true}))
	}
	if p.Children != nil {
		parts = append(parts, p.Children)
	}
	if p.Closable && !p.Disabled {
		parts = append(parts, matrix.TextProps(IconGlyph(IconClose), matrix.HostProps{
			TestID: testIDWithSuffix(p.TestID, "close"),
			Style:  style.Style{FG: pal.Error.ToStyleColor(), Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					if p.OnClose != nil {
						p.OnClose()
					}
				},
			},
		}))
	}

	var handlers matrix.EventHandlers
	if p.OnClick != nil && !p.Disabled && !p.Skeleton {
		handlers.OnClick = func(ev *matrix.SyntheticMouseEvent) {
			ev.StopPropagation()
			p.OnClick()
		}
	}

	return Surface(
		SurfaceProps{
			Elevation:     elev,
			Pressed:       pressed,
			Glass:         p.Glass,
			Tinted:        p.Tinted,
			Filled:        p.Filled,
			Borderless:    p.Borderless,
			Rounded:       rounded,
			Color:         p.Color,
			Skeleton:      p.Skeleton,
			PulsePhase:    skeletonPhase,
			Palette:       palOverride,
			Height:        h,
			Padding:       pad,
			Gap:           1,
			FlexDirection: style.Row,
			AlignItems:    style.AlignCenter,
			NoShrink:      true,
			TestID:        p.TestID,
			Handlers:      handlers,
		},
		parts...,
	)
}
