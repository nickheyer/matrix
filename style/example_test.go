package style_test

import (
	"fmt"

	"github.com/nickheyer/matrix/style"
)

func ExampleColor_BlendOver() {
	fg := style.RGBA(255, 0, 0, 128)
	bg := style.RGB(0, 0, 255)
	out := fg.BlendOver(bg)
	fmt.Printf("kind=%v r>0=%v b>0=%v opaque=%v\n", out.Kind == style.ColorRGB, out.R > 0, out.B > 0, out.IsOpaque())
	// Output:
	// kind=true r>0=true b>0=true opaque=true
}

func ExampleStyle_Equal() {
	a := style.Style{Width: style.Cells(40), Height: style.Cells(10), BG: style.Hex("#1e293b")}
	b := a
	fmt.Println(a.Equal(b))
	// Output:
	// true
}

func ExampleRepeat() {
	cols := style.Repeat(2, style.Fr(1), style.TrackCells(8))
	fmt.Println(len(cols))
	// Output:
	// 4
}
