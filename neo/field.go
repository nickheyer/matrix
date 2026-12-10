package neo

import (
	"math"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// ValidationState communicates input validation feedback.
type ValidationState uint8

// ValidationState constants identify neutral, valid, invalid, and warning input states.
const (
	ValidationNone ValidationState = iota
	ValidationValid
	ValidationInvalid
	ValidationWarning
)

func clampFloat(v, minV, maxV float64) float64 {
	if v < minV || math.IsNaN(v) {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

// fieldLabel renders a reference NeoLabel: text colour, normal weight, padded to line up with
// the field text (label padding 0 1rem), the required asterisk in the error colour at 75%
// with no gap, and the error or success colour when validation marks the field.
func fieldLabel(th ThemeHandle, text string, required, disabled bool, val ValidationState, aligned bool) matrix.Node {
	fg := th.Palette.FG
	switch val {
	case ValidationInvalid:
		fg = th.Palette.Error
	case ValidationValid:
		fg = th.Palette.Success
	}
	if disabled {
		fg = fg.WithAlpha(0.8).BlendOver(th.Palette.BG) // --neo-opacity-disabled
	}
	pad := 1
	if aligned {
		pad = 2
	}
	lbl := matrix.Text(text, style.Style{FG: fg.ToStyleColor(), TextWrap: style.WrapNone, NoShrink: true})
	if !required {
		return matrix.Row(matrix.HostProps{Style: style.Style{Padding: style.Edges{Left: pad}, NoShrink: true}}, lbl)
	}
	star := matrix.Text("*", style.Style{FG: th.Palette.Error.WithAlpha(0.75).BlendOver(th.Palette.BG).ToStyleColor(), TextWrap: style.WrapNone, NoShrink: true})
	return matrix.Row(matrix.HostProps{Style: style.Style{Padding: style.Edges{Left: pad}, NoShrink: true}}, lbl, star)
}
