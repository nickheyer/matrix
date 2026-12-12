package matrix_test

import (
	"fmt"
	"strings"

	ui "github.com/nickheyer/matrix"
)

func ExampleComponent0() {
	Counter := ui.Component0(func(c *ui.Ctx) ui.Node {
		count, setCount := ui.UseState(c, 0)
		theme := ui.Use(c, ui.ThemeContext)
		ui.UseKey(c, func(e *ui.KeyEvent) {
			if e.Key == ui.KeyUp {
				setCount(count + 1)
			}
		})
		return ui.Textf(ui.Style{FG: theme.Accent, Attrs: ui.AttrBold}, "Count: %d", count)
	})

	printExampleScreen(20, 1, Counter(),
		ui.KeyEvent{Key: ui.KeyUp},
		ui.KeyEvent{Key: ui.KeyUp},
	)
	// Output:
	// Count: 2
}

func ExampleGrid() {
	view := ui.Grid(ui.Props{
		Style: ui.Style{
			Width:               ui.Cells(16),
			Height:              ui.Cells(1),
			GridTemplateColumns: ui.Tracks(ui.TrackCells(6), ui.Fr(1)),
		},
	},
		ui.Text("Nav"),
		ui.Text("Dashboard"),
	)
	printExampleScreen(16, 1, view)
	// Output:
	// Nav   Dashboard
}

func ExamplePortal() {
	view := ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(18), Height: ui.Cells(3)}},
		ui.Text("Background"),
		ui.Portal(ui.PortalProps{ZIndex: 10, FocusTrap: true},
			ui.Box(ui.Props{
				Style: ui.Style{
					Position: ui.PositionAbsolute,
					Left:     ui.Int(2),
					Top:      ui.Int(1),
					Width:    ui.Cells(12),
					Height:   ui.Cells(1),
				},
			}, ui.Text("Modal Open")),
		),
	)
	printExampleScreen(18, 2, view)
	// Output:
	// Background
	//   Modal Open
}

func ExamplePixelCanvas() {
	view := ui.PixelCanvas(
		ui.GraphicsBraille,
		func(pb *ui.PixelBuffer) {
			pb.DrawLine(0, 0, pb.Width-1, pb.Height-1, ui.Hex("#ffffff"))
		},
		ui.Props{Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(2)}},
	)
	printExampleScreen(4, 2, view)
	// Output:
	// ⠑⢄
	//   ⠑⢄
}

func ExampleColor_BlendOver() {
	glass := ui.RGBA(255, 0, 0, 128)
	fmt.Println(glass.BlendOver(ui.RGB(0, 0, 255)))
	// Output:
	// #80007f
}

func ExampleColor_LerpOKLCH() {
	blue, violet := ui.Hex("#7aa2f7"), ui.Hex("#bb9af7")
	fmt.Println(blue.LerpOKLCH(violet, 0.5))
	// Output:
	// #9c9efb
}

func ExampleStyle_Equal() {
	a := ui.Style{Width: ui.Cells(40), Height: ui.Cells(10), BG: ui.Hex("#1e293b")}
	b := a
	fmt.Println(a.Equal(b))
	b.Width = ui.Cells(41)
	fmt.Println(a.Equal(b))
	// Output:
	// true
	// false
}

func ExampleRepeat() {
	cols := ui.Repeat(2, ui.Fr(1), ui.TrackCells(8))
	fmt.Println(len(cols), cols[0] == cols[2], cols[1] == cols[3], cols[0] == cols[1])
	// Output:
	// 4 true true false
}

// printExampleScreen renders el on a w by h terminal, delivers the events to it and prints the
// rows of the screen.
func printExampleScreen(w, h int, el ui.Node, events ...ui.Event) {
	term := ui.NewStreamTerminal(w, h, ui.Capabilities{ColorProfile: ui.ProfileTrueColor}, nil, nil)
	root, err := ui.CreateRoot(ui.WithTerminal(term), ui.WithoutProbe())
	if err != nil {
		panic(err)
	}
	defer root.Unmount()
	root.FlushSync(func() { root.Render(el) })
	for _, ev := range events {
		root.Dispatch(ev)
	}
	for row := range strings.SplitSeq(root.Screen().PlainText(), "\n") {
		fmt.Println(strings.TrimRight(row, " "))
	}
}
