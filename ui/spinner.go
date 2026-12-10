package ui

import (
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

var brailleSpinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// SpinnerProps configures an animated Braille spinner.
type SpinnerProps struct {
	Label  string
	Color  style.Color
	TestID string
	Style  style.Style // laid over the spinner's own text style
}

// Spinner renders a smooth non-blocking Braille spinner powered by UseInterval.
func Spinner(props SpinnerProps) matrix.Node {
	return matrix.FC(spinnerComponent, props)
}

func spinnerComponent(c *matrix.Ctx, p SpinnerProps) matrix.Node {
	th := matrix.UseTheme(c)
	frame, setFrame := matrix.UseStateFunc(c, 0)
	matrix.UseInterval(c, 80*time.Millisecond, func() {
		setFrame(func(prev int) int { return (prev + 1) % len(brailleSpinnerFrames) })
	})
	fg := p.Color
	if !fg.IsSet() {
		fg = th.Accent
	}
	txt := brailleSpinnerFrames[frame]
	if p.Label != "" {
		txt += " " + p.Label
	}
	return matrix.TextProps(strings.TrimSpace(txt), matrix.HostProps{
		TestID: p.TestID,
		Style:  style.Style{FG: fg, Attrs: style.AttrBold}.Merge(p.Style),
	})
}
