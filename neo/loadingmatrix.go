package neo

import (
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// LoadingMatrixProps configures Neo's signature 3×3 wave-animated [LoadingMatrix].
type LoadingMatrixProps struct {
	Size     int
	Interval time.Duration
	Color    ColorRole
	Label    string
	TestID   string
	// Style applies to the loader's outer column (size, margin, position, alignment within
	// its parent, ...). The column always centres the grid over the label and does not
	// shrink; a zero Gap is the default gap of one row, and an unset AlignSelf is start.
	Style style.Style
}

// LoadingMatrix renders Neo's signature 3×3 block wave loader (derived from
// NeoIconLoadingMatrix.svelte) animated deterministically via [matrix.UseInterval].
func LoadingMatrix(props LoadingMatrixProps) matrix.Node {
	return matrix.FC(loadingMatrixComponent, props)
}

func loadingMatrixComponent(c *matrix.Ctx, p LoadingMatrixProps) matrix.Node {
	th := UseTheme(c)
	pal := th.Palette
	dim := p.Size
	if dim <= 0 {
		dim = 3
	}
	// Reference blocks-wave: a 1.2s cycle, quantized to loadingMatrixPhases 50ms frames.
	interval := p.Interval
	if interval <= 0 {
		interval = 1200 * time.Millisecond / loadingMatrixPhases
	}

	tick, setTick := matrix.UseStateFunc(c, 0)
	matrix.UseInterval(c, interval, func() {
		setTick(func(n int) int { return n + 1 })
	})

	// Reference fill is currentcolor: the role colour when set, else the text colour.
	baseCol := pal.RoleColor(p.Color)

	gridCanvas := matrix.Canvas(
		func(buf *term.Buffer, rect term.Rect) {
			paintMorphLoadingMatrix(buf, rect, dim, tick, baseCol, &pal, th.Source, th.RenderMode)
		},
		matrix.HostProps{
			TestID: testIDWithSuffix(p.TestID, "grid"),
			Style:  style.Style{Width: style.Cells(dim * 2), Height: style.Cells(dim), NoShrink: true},
		},
	)

	var labelNode matrix.Node
	if p.Label != "" {
		labelNode = matrix.Text(p.Label, style.Style{FG: pal.FGSecondary.ToStyleColor(), TextWrap: style.WrapNone, NoShrink: true})
	}
	// The caller's style is the base of the outer column, as a group bar's is: the column's
	// own layout (grid centred over the label, no shrinking) wins, its defaults fill the rest.
	st := p.Style
	if st.Gap == 0 {
		st.Gap = 1
	}
	st.AlignItems = style.AlignCenter
	if !st.HasAlignSelf {
		st.AlignSelf = style.AlignStart
		st.HasAlignSelf = true
	}
	st.NoShrink = true
	return matrix.Col(
		matrix.HostProps{
			TestID: p.TestID,
			Style:  st,
		},
		gridCanvas,
		labelNode,
	)
}
