package ui_test

import (
	"fmt"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

func ExampleButton() {
	app := func(c *matrix.Ctx) matrix.Node {
		clicks, setClicks := matrix.UseState(c, 0)
		return ui.Panel(
			ui.PanelProps{
				Title: "Actions",
				Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(1), Gap: 1},
			},
			ui.Badge(ui.BadgeProps{Label: fmt.Sprintf("Clicks: %d", clicks), Variant: ui.VariantInfo}),
			ui.Button(ui.ButtonProps{
				Label:   "Run",
				TestID:  "run-btn",
				Variant: ui.VariantPrimary,
				OnClick: func() { setClicks(clicks + 1) },
			}),
		)
	}

	h, err := matrixtest.New(app, 32, 10)
	if err != nil {
		panic(err)
	}
	defer h.Close()

	fmt.Println("before:", h.Contains("Clicks: 0"))
	h.ClickTestID("run-btn")
	fmt.Println("after:", h.Contains("Clicks: 1"))
	// Output:
	// before: true
	// after: true
}

func ExampleVirtualList() {
	app := func(c *matrix.Ctx) matrix.Node {
		sel, setSel := matrix.UseState(c, 0)
		return ui.VirtualList(ui.VirtualListProps{
			ItemCount: 10000,
			RowHeight: 1,
			Selected:  sel,
			AutoFocus: true,
			Style:     style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			OnSelect:  setSel,
			RenderRow: func(i int, selected bool) matrix.Node {
				return matrix.Text(fmt.Sprintf("Item #%d", i))
			},
		})
	}

	h, err := matrixtest.New(app, 24, 3)
	if err != nil {
		panic(err)
	}
	defer h.Close()

	fmt.Println(h.Contains("Item #0"), h.Contains("Item #1"), h.Contains("Item #2"))
	// Output:
	// true true true
}
