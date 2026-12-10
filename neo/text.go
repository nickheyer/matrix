package neo

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// TextProps configures a theme-aware [Text] node whose foreground automatically
// adapts to the active Neo OKLCH Light/Dark palette.
type TextProps struct {
	Content   string
	Color     ColorRole
	Secondary bool
	Highlight bool
	Bold      bool
	Dim       bool
	Style     style.Style
	TestID    string
}

// Text renders theme-aware text styled with the active Neo OKLCH palette so
// light and dark mode contrast stays crisp without manually passing FG styles.
func Text(props TextProps) matrix.Node {
	return matrix.FC(neoTextComponent, props)
}

func neoTextComponent(c *matrix.Ctx, p TextProps) matrix.Node {
	th := UseTheme(c)
	st := p.Style
	if !st.FG.IsSet() {
		switch {
		case p.Color != ColorDefault:
			st.FG = th.Palette.RoleColor(p.Color).ToStyleColor()
		case p.Highlight:
			st.FG = th.Palette.FGHighlight.ToStyleColor()
		case p.Secondary:
			st.FG = th.Palette.FGSecondary.ToStyleColor()
		default:
			st.FG = th.Palette.FG.ToStyleColor()
		}
	}
	if p.Bold {
		st.Attrs |= style.AttrBold
	}
	if p.Dim {
		st.Attrs |= style.AttrDim
	}
	return matrix.TextProps(p.Content, matrix.HostProps{
		TestID: p.TestID,
		Style:  st,
	})
}
