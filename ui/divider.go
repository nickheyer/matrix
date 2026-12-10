package ui

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Divider renders a crisp subtle horizontal rule with optional centered label.
func Divider(label string) matrix.Node {
	return matrix.FC(dividerComponent, label)
}

func dividerComponent(c *matrix.Ctx, lbl string) matrix.Node {
	th := matrix.UseTheme(c)
	return matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		if r.Empty() {
			return
		}
		for x := r.X; x < r.X+r.W; x++ {
			buf.SetCell(x, r.Y, term.Cell{Rune: '─', Width: 1, FG: th.BorderSubtle})
		}
		if lbl != "" {
			txt := " " + lbl + " "
			tw := term.StringWidth(txt)
			if tw < r.W {
				sx := r.X + (r.W-tw)/2
				buf.DrawText(sx, r.Y, r.W, txt, th.TextMuted, style.NoColor, style.NoColor, style.AttrDim, "")
			}
		}
	}, matrix.HostProps{Style: style.Style{Height: style.Cells(1), NoShrink: true}})
}
