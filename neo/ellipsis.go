package neo

import (
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// EllipsisProps configures a line-clamped [Ellipsis] text node.
type EllipsisProps struct {
	Text     string
	MaxLines int
	Width    style.Dimension
	Style    style.Style
	TestID   string
}

// Ellipsis renders Text clamped to MaxLines (default 1) with trailing ellipsis truncation.
func Ellipsis(props EllipsisProps) matrix.Node {
	return matrix.FC(ellipsisComponent, props)
}

func ellipsisComponent(c *matrix.Ctx, p EllipsisProps) matrix.Node {
	th := UseTheme(c)
	onMeasure, box := matrix.UseMeasure(c)
	maxLines := p.MaxLines
	if maxLines <= 0 {
		maxLines = 1
	}
	st := p.Style
	if !st.FG.IsSet() {
		st.FG = th.Palette.FG.ToStyleColor()
	}
	if !p.Width.IsAuto() {
		st.Width = p.Width
	}
	if maxLines == 1 {
		st.TextWrap = style.WrapTruncate
		st.MaxHeight = 1
		return matrix.TextProps(p.Text, matrix.HostProps{TestID: p.TestID, Style: st})
	}

	st.TextWrap = style.WrapWord
	st.MaxHeight = maxLines
	st.Overflow = style.OverflowHidden
	// Reference -webkit-line-clamp: wrap at the laid-out width and end the last visible line
	// with an ellipsis whenever text is cut, whether by explicit or soft line breaks.
	text := p.Text
	width := box.W
	if w, ok := resolvedCells(p.Width); ok {
		width = w
	}
	var lines []string
	if width > 0 {
		for _, para := range strings.Split(p.Text, "\n") {
			lines = append(lines, term.WrapText(para, width, style.WrapWord)...)
		}
	} else {
		lines = strings.Split(p.Text, "\n")
	}
	if len(lines) > maxLines {
		trimmed := append([]string(nil), lines[:maxLines]...)
		last := trimmed[maxLines-1]
		lw := term.StringWidth(last)
		if width > 0 {
			lw = min(width, lw+1)
		}
		trimmed[maxLines-1] = term.Truncate(last+" …", max(2, lw), "…")
		text = strings.Join(trimmed, "\n")
	}
	st.Width = style.Pct(100)
	if !p.Width.IsAuto() {
		st.Width = p.Width
	}
	return matrix.Box(
		matrix.HostProps{OnLayout: onMeasure, Style: style.Style{Width: st.Width, NoShrink: true}},
		matrix.TextProps(text, matrix.HostProps{TestID: p.TestID, Style: st}),
	)
}
