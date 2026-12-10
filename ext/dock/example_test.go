package dock_test

import (
	"fmt"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/dock"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

func Example() {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "editor", Title: "main.go", Closable: true, Floatable: true},
		dock.PaneSpec{ID: "readme", Title: "README.md", Closable: true, Floatable: true},
	).SplitPane("editor", dock.SplitVertical, dock.PaneSpec{
		ID: "term", Title: "Terminal", Closable: true, Floatable: true,
	}, false, 0.65)

	app := func(c *matrix.Ctx) matrix.Node {
		l, setL := matrix.UseState(c, initial)
		return dock.Workspace(dock.WorkspaceProps{
			Layout:       l,
			OnChange:     setL,
			ShowMinBar:   true,
			EnableKeymap: true,
			RenderPane: func(_ *matrix.Ctx, pane dock.PaneMeta, active bool) matrix.Node {
				return matrix.Text(fmt.Sprintf("pane:%s active:%v", pane.ID, active))
			},
		})
	}

	h, err := matrixtest.New(app, 60, 16)
	if err != nil {
		panic(err)
	}
	defer h.Close()

	fmt.Println("has editor:", h.Contains("main.go"))
	fmt.Println("has term:", h.Contains("pane:term"))
	// Output:
	// has editor: true
	// has term: true
}

func ExampleDropRegistry() {
	reg := dock.NewDropRegistry()
	reg.RegisterGroup("g1", term.Rect{X: 0, Y: 0, W: 40, H: 20})

	left := reg.ComputeDropTarget(2, 10, "")
	center := reg.ComputeDropTarget(20, 10, "")
	outside := reg.ComputeDropTarget(50, 10, "")

	fmt.Println(left.Zone, left.Rect)
	fmt.Println(center.Zone, center.Rect)
	fmt.Println(outside.Zone)
	// Output:
	// left {0 0 20 20}
	// center {0 0 40 20}
	// none
}
