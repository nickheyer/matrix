package ui

import (
	"fmt"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// KeyHint describes a single shortcut entry for StatusBar / KeyHintsBar.
type KeyHint struct {
	Key   string
	Label string
}

// FitKeyHints returns the longest prefix of hints whose rendered keycaps and gaps fit within
// maxWidth terminal cells. When maxWidth <= 0, no hints fit.
func FitKeyHints(hints []KeyHint, maxWidth int) []KeyHint {
	if maxWidth <= 0 || len(hints) == 0 {
		return nil
	}
	used := 0
	for i, h := range hints {
		// 1-cell left/right keycap padding + 1-cell gap between keycap and label = +3 cells.
		w := utf8.RuneCountInString(h.Key) + utf8.RuneCountInString(h.Label) + 3
		if i > 0 {
			w += 2 // 2-cell gap between adjacent hints
		}
		if used+w > maxWidth {
			return hints[:i]
		}
		used += w
	}
	return hints
}

// StatusBarProps configures a sleek application footer bar.
type StatusBarProps struct {
	Left      []matrix.Node
	Hints     []KeyHint
	Right     []matrix.Node
	NoAutoFit bool // disable automatic trimming of overflowing Hints to the measured center width
	TestID    string
	Style     style.Style // laid over the bar's own style
}

// StatusBar renders a modern IDE-style bottom status bar with keycap hints.
func StatusBar(props StatusBarProps) matrix.Node {
	return matrix.FC(statusBarComponent, props)
}

func statusBarComponent(c *matrix.Ctx, p StatusBarProps) matrix.Node {
	th := matrix.UseTheme(c)
	onMeasure, centerRect := matrix.UseMeasure(c)

	hints := p.Hints
	if !p.NoAutoFit && centerRect.W > 0 {
		hints = FitKeyHints(hints, centerRect.W)
	}

	hintNodes := make([]matrix.Node, 0, len(hints))
	for i, h := range hints {
		hintNodes = append(hintNodes, matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
			matrix.Box(
				matrix.HostProps{Style: style.Style{BG: th.SurfaceHover, Padding: style.PadXY(1, 0), Height: style.Cells(1), NoShrink: true}},
				matrix.Text(h.Key, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
			),
			matrix.Text(h.Label, style.Style{FG: th.TextSecondary, TextWrap: style.WrapNone, NoShrink: true}),
		).WithKey(fmt.Sprintf("hint-%d", i)))
	}
	return matrix.Row(
		matrix.HostProps{
			TestID: p.TestID,
			Style: style.Style{
				Height:         style.Cells(1),
				BG:             th.SurfaceElevated,
				Padding:        style.PadXY(1, 0),
				Gap:            2,
				JustifyContent: style.JustifySpaceBetween,
				Overflow:       style.OverflowHidden,
				NoShrink:       true,
			}.Merge(p.Style),
		},
		matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}}, p.Left...),
		matrix.Row(matrix.HostProps{
			OnLayout: onMeasure,
			Style:    style.Style{Gap: 2, FlexGrow: 1, JustifyContent: style.JustifyCenter, Overflow: style.OverflowHidden},
		}, hintNodes...),
		matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}}, p.Right...),
	)
}
