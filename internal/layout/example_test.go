package layout_test

import (
	"fmt"
	"strings"

	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func ExampleComputeLayout() {
	root := layout.NewNode(layout.KindBox, "root")
	root.Style = style.Style{
		FlexDirection: style.Row,
		Width:         style.Cells(12),
		Height:        style.Cells(1),
	}

	left := layout.NewNode(layout.KindText, "text")
	left.Text = "Hello"
	left.Style = style.Style{FlexGrow: 1}

	right := layout.NewNode(layout.KindText, "text")
	right.Text = "World"
	right.Style = style.Style{Width: style.Cells(5)}

	root.Children = []*layout.Node{left, right}
	left.Parent = root
	right.Parent = root

	layout.ComputeLayout(root, 12, 1)
	buf := term.NewBuffer(12, 1)
	layout.Paint(root, nil, buf, style.Default, nil)

	fmt.Println("left:", left.Rect.X, left.Rect.W, "right:", right.Rect.X, right.Rect.W)
	fmt.Println(strings.TrimRight(buf.PlainText(), " "))
	// Output:
	// left: 0 7 right: 7 5
	// Hello  World
}

func ExampleHitTest() {
	root := layout.NewNode(layout.KindBox, "root")
	root.TestID = "root"
	root.Style = style.Style{Width: style.Cells(20), Height: style.Cells(4)}

	btn := layout.NewNode(layout.KindBox, "btn")
	btn.TestID = "save-btn"
	btn.Style = style.Style{Width: style.Cells(10), Height: style.Cells(2)}
	btn.Parent = root
	root.Children = []*layout.Node{btn}

	layout.ComputeLayout(root, 20, 4)

	hitBtn := layout.HitTest(root, nil, 5, 1)
	hitRoot := layout.HitTest(root, nil, 15, 3)
	fmt.Println(hitBtn.TestID, hitRoot.TestID)
	// Output:
	// save-btn root
}
