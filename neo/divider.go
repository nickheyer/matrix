package neo

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// DividerProps configures a recessed or raised morphonic [Divider].
type DividerProps struct {
	Elevation int
	Flat      bool
	Vertical  bool
	Label     string
	Glass     bool
	Skeleton  bool
	Margin    style.Edges
	Style     style.Style
	TestID    string
}

// Divider renders a morphonic separator, horizontally or vertically, with an optional
// centered label. The default (elevation 0, or Flat) is a flat hairline in the border
// colour, as the reference NeoDivider renders without an elevation; a negative elevation
// carves a recessed groove and a positive one raises a ridge.
func Divider(props DividerProps) matrix.Node {
	return matrix.FC(dividerComponent, props)
}

func dividerComponent(c *matrix.Ctx, p DividerProps) matrix.Node {
	th := UseTheme(c)
	pal := th.Palette
	src := th.Source

	elev := p.Elevation
	if p.Flat {
		elev = 0
	}
	elev = CoerceElevation(elev, MinElevation, MaxElevation)

	st := p.Style
	if p.Margin != (style.Edges{}) {
		st.Margin = p.Margin
	}
	if p.Vertical {
		if st.Width.IsAuto() {
			st.Width = style.Cells(1)
		}
		if st.Height.IsAuto() {
			st.Height = style.Pct(100)
		}
	} else {
		if st.Width.IsAuto() {
			st.Width = style.Pct(100)
		}
		if st.Height.IsAuto() {
			st.Height = style.Cells(1)
		}
		st.NoShrink = true
	}

	return matrix.Canvas(func(buf *term.Buffer, rect term.Rect) {
		paintMorphDivider(buf, rect, elev, p.Vertical, p.Glass, p.Skeleton, p.Label, &pal, src, th.RenderMode)
	}, matrix.HostProps{
		TestID: p.TestID,
		Style:  st,
	})
}
