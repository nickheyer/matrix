package style_test

import (
	"fmt"

	"github.com/nickheyer/matrix/style"
)

func ExampleColor_BlendOver() {
	bg := style.RGB(0, 0, 0)
	fg := style.RGBA(200, 100, 50, 128)
	blended := fg.BlendOver(bg)

	fmt.Println(blended.String())
	// Output:
	// #643219
}

func ExampleStyle_Equal() {
	a := style.Style{
		Width:   style.Pct(100),
		Padding: style.PadXY(2, 1),
		Border:  style.BorderRounded,
	}
	b := a
	fmt.Println("equal:", a.Equal(b))
	fmt.Println("insets:", a.BorderInsets().Horizontal(), a.BorderInsets().Vertical())
	// Output:
	// equal: true
	// insets: 2 2
}

func ExampleRepeat() {
	cols := style.Tracks(
		style.TrackCells(16),
	)
	cols = append(cols, style.Repeat(2, style.Fr(1))...)
	cols = append(cols, style.MinMax(style.TrackCells(8), style.Fr(2)))

	fmt.Println("tracks:", len(cols), "lastKind:", cols[len(cols)-1].Kind)
	// Output:
	// tracks: 4 lastKind: 4
}
