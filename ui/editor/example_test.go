package editor_test

import (
	"fmt"

	"github.com/nickheyer/matrix/ui/editor"
)

func ExampleNewDocument() {
	doc := editor.NewDocument("alpha\nbeta")
	doc.SetCursorLineCol(0, 5)
	doc.AddCursorBelow()
	doc.Insert("!")

	fmt.Println("after multi-cursor:")
	fmt.Println(doc.Text())

	doc.Undo()
	fmt.Println("after undo:")
	fmt.Println(doc.Text())
	// Output:
	// after multi-cursor:
	// alpha!
	// beta!
	// after undo:
	// alpha
	// beta
}

func ExampleFindAll() {
	doc := editor.NewDocument("foo bar foo baz")
	q := editor.SearchQuery{Pattern: "foo"}

	matches, err := editor.FindAll(doc, q)
	if err != nil {
		panic(err)
	}
	n, err := editor.ReplaceAll(doc, q, "qux")
	if err != nil {
		panic(err)
	}

	fmt.Println("matches:", len(matches), "replaced:", n, "text:", doc.Text())
	// Output:
	// matches: 2 replaced: 2 text: qux bar qux baz
}
