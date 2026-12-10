package ui

import (
	"fmt"

	"github.com/nickheyer/matrix"
	gchart "github.com/nickheyer/matrix/graphics/chart"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// ProgressBarProps configures a high-precision sub-cell progress bar.
type ProgressBarProps struct {
	Value        float64 // 0.0 .. 1.0
	Label        string
	ShowPercent  bool
	Color        style.Color
	GradientFrom style.Color
	GradientTo   style.Color
	Width        style.Dimension
	TestID       string
	Style        style.Style // laid over the bar's own style (a Width here wins over Width above)
}

var subBlocks = []rune{' ', '▏', '▎', '▍', '▌', '▋', '▊', '▉', '█'}

// ProgressBar renders a smooth 1/8th-cell precision gradient progress bar.
func ProgressBar(props ProgressBarProps) matrix.Node {
	return matrix.FC(progressBarComponent, props)
}

func progressBarComponent(c *matrix.Ctx, p ProgressBarProps) matrix.Node {
	th := matrix.UseTheme(c)
	val := p.Value
	if !gchart.IsFinite(val) || val < 0 {
		val = 0
	}
	if val > 1 {
		val = 1
	}
	from := p.GradientFrom
	to := p.GradientTo
	if !from.IsSet() {
		if p.Color.IsSet() {
			from = p.Color
			to = p.Color
		} else {
			from = th.GradientStart
			to = th.GradientEnd
		}
	}
	if !to.IsSet() {
		to = from
	}

	bar := matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		if r.Empty() {
			return
		}
		filledExact := val * float64(r.W)
		fullCells := int(filledExact)
		frac := int((filledExact - float64(fullCells)) * 8.0)

		for i := 0; i < r.W; i++ {
			t := 0.0
			if r.W > 1 {
				t = float64(i) / float64(r.W-1)
			}
			fg := from.Lerp(to, t)
			if i < fullCells {
				buf.SetCell(r.X+i, r.Y, term.Cell{Rune: '█', Width: 1, FG: fg, BG: th.SurfaceHover})
			} else if i == fullCells && frac > 0 {
				buf.SetCell(r.X+i, r.Y, term.Cell{Rune: subBlocks[frac], Width: 1, FG: fg, BG: th.SurfaceHover})
			} else {
				buf.SetCell(r.X+i, r.Y, term.Cell{Rune: '░', Width: 1, FG: th.BorderSubtle, BG: th.SurfaceHover})
			}
		}
	}, matrix.HostProps{Style: style.Style{FlexGrow: 1, Height: style.Cells(1)}})

	var pctNode matrix.Node
	if p.ShowPercent {
		pctNode = matrix.Text(fmt.Sprintf("%3.0f%%", val*100), style.Style{FG: th.TextSecondary, NoShrink: true})
	}
	var lblNode matrix.Node
	if p.Label != "" {
		lblNode = matrix.Text(p.Label, style.Style{FG: th.TextPrimary, NoShrink: true})
	}

	w := p.Width
	if w.IsAuto() {
		w = style.Pct(100)
	}
	return matrix.Row(
		matrix.HostProps{
			TestID: p.TestID,
			Style:  style.Style{Width: w, Height: style.Cells(1), Gap: 1, NoShrink: true}.Merge(p.Style),
		},
		lblNode,
		bar,
		pctNode,
	)
}
