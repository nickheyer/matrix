package interact_test

import (
	"fmt"

	"github.com/nickheyer/matrix/interact"
)

func ExampleListWindow() {
	var win interact.ListWindow
	win = win.MoveTo(12, 50, 5)
	start, end := win.VisibleRange(50, 5)
	fmt.Printf("sel=%d range=[%d,%d)\n", win.Sel, start, end)
	// Output:
	// sel=12 range=[8,13)
}
