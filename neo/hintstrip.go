package neo

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// KeyHint describes a single key/label pair displayed inside a [HintStrip].
type KeyHint struct {
	Key   string
	Label string
}

// HintStripProps configures a floating glass pill strip of keyboard hints.
type HintStripProps struct {
	Hints  []KeyHint
	TestID string
	Style  style.Style
}

// HintStrip renders a centered glass [Card] pill containing [KeyHint] entries with pointer
// pass-through enabled so underlying canvases stay interactive.
func HintStrip(props HintStripProps) matrix.Node {
	return matrix.FC(hintStripComponent, props)
}

func hintStripComponent(c *matrix.Ctx, p HintStripProps) matrix.Node {
	th := UseTheme(c)
	keyFG := th.Palette.Success.ToStyleColor()
	items := make([]matrix.Node, 0, len(p.Hints))
	for _, h := range p.Hints {
		items = append(items, matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
			matrix.Text(h.Key, style.Style{FG: keyFG, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
			Text(TextProps{Content: h.Label, Secondary: true}),
		).WithKey(h.Key+"-"+h.Label))
	}
	return matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				JustifyContent: style.JustifyCenter,
				Padding:        style.PadTRBL(0, 2, 1, 2),
				NoShrink:       true,
				PointerEvents:  style.PointerNone,
			}.Merge(p.Style),
		},
		Card(CardProps{
			Glass:      true,
			Horizontal: true,
			Rounded:    RadiusPill,
			Gap:        3,
			Padding:    style.PadXY(2, 0),
			TestID:     p.TestID,
		}, items...),
	)
}
