package neo

import (
	"unicode"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// MarkProps configures a substring-highlighting [Mark] text node.
type MarkProps struct {
	Text          string
	Filter        string
	CaseSensitive bool
	Color         ColorRole
	Style         style.Style
	TestID        string
}

// Mark renders Text with every occurrence of Filter (ignoring case unless CaseSensitive) in
// bold, in the palette's highlight text color or the role color of Color. Like the reference
// NeoMark it paints no background of its own: matches keep the background they are drawn on.
func Mark(props MarkProps) matrix.Node {
	return matrix.FC(markComponent, props)
}

func markComponent(c *matrix.Ctx, p MarkProps) matrix.Node {
	th := UseTheme(c)
	fg := th.Palette.FG.ToStyleColor()
	if p.Style.FG.IsSet() {
		fg = p.Style.FG
	}
	if p.Filter == "" || p.Text == "" {
		return matrix.TextProps(p.Text, matrix.HostProps{TestID: p.TestID, Style: style.Style{FG: fg}})
	}

	// Reference NeoMark: <mark> in --neo-text-color-highlight, bold, background inherited.
	hiFG := th.Palette.FGHighlight.ToStyleColor()
	if p.Color != ColorDefault {
		hiFG = th.Palette.RoleColor(p.Color).ToStyleColor()
	}
	hiBG := style.NoColor

	type runeSpan struct {
		r     rune
		start int
		end   int
	}
	textRunes := make([]runeSpan, 0, len(p.Text))
	for i, r := range p.Text {
		if n := len(textRunes); n > 0 {
			textRunes[n-1].end = i
		}
		textRunes = append(textRunes, runeSpan{r: r, start: i})
	}
	if n := len(textRunes); n > 0 {
		textRunes[n-1].end = len(p.Text)
	}
	filterRunes := []rune(p.Filter)
	if len(filterRunes) == 0 {
		return matrix.TextProps(p.Text, matrix.HostProps{TestID: p.TestID, Style: style.Style{FG: fg}})
	}

	var spans []matrix.Node
	unlitIdx := 0
	for i := 0; i < len(textRunes); {
		matched := false
		if i+len(filterRunes) <= len(textRunes) {
			matched = true
			for j, fr := range filterRunes {
				tr := textRunes[i+j].r
				if p.CaseSensitive {
					if tr != fr {
						matched = false
						break
					}
				} else if !runeEqualFold(tr, fr) {
					matched = false
					break
				}
			}
		}
		if !matched {
			i++
			continue
		}
		if i > unlitIdx {
			spans = append(spans, matrix.Text(p.Text[textRunes[unlitIdx].start:textRunes[i].start], style.Style{FG: fg, TextWrap: style.WrapNone, NoShrink: true}))
		}
		matchEnd := textRunes[i+len(filterRunes)-1].end
		spans = append(spans, matrix.Text(p.Text[textRunes[i].start:matchEnd], style.Style{
			FG:       hiFG,
			BG:       hiBG,
			Attrs:    style.AttrBold,
			TextWrap: style.WrapNone,
			NoShrink: true,
		}))
		i += len(filterRunes)
		unlitIdx = i
	}
	if unlitIdx < len(textRunes) {
		spans = append(spans, matrix.Text(p.Text[textRunes[unlitIdx].start:], style.Style{FG: fg, TextWrap: style.WrapNone, NoShrink: true}))
	}

	return matrix.Row(
		matrix.HostProps{TestID: p.TestID, Style: style.Style{NoShrink: true}},
		spans...,
	)
}

func runeEqualFold(a, b rune) bool {
	if a == b {
		return true
	}
	if a < 128 && b < 128 {
		if 'A' <= a && a <= 'Z' {
			a += 'a' - 'A'
		}
		if 'A' <= b && b <= 'Z' {
			b += 'a' - 'A'
		}
		return a == b
	}
	for f := unicode.SimpleFold(a); f != a; f = unicode.SimpleFold(f) {
		if f == b {
			return true
		}
	}
	return false
}
