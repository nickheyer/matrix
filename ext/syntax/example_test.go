package syntax_test

import (
	"fmt"

	"github.com/nickheyer/matrix/ext/syntax"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui/editor"
)

func ExampleForFile() {
	hl := syntax.ForFile("main.go", syntax.WithTheme(&style.TokyoNight))
	doc := editor.NewDocument("package main\nfunc main() { println(\"hi\") }\n")
	hl.PrepareDocument(doc)

	spans := hl.HighlightLine(0, doc.Line(0))
	fmt.Println("line 0 spans:", len(spans) > 0, "ordered:", spans[0].Start < spans[0].End)
	// Output:
	// line 0 spans: true ordered: true
}

func ExampleNormalizeSpans() {
	spans := syntax.NormalizeSpans(12, []editor.TokenSpan{
		{Start: 0, End: 12, FG: style.TokyoNight.Success},
		{Start: 4, End: 7, FG: style.TokyoNight.Warning},
	})
	for _, sp := range spans {
		fmt.Printf("[%d,%d) ", sp.Start, sp.End)
	}
	fmt.Println()
	// Output:
	// [0,4) [4,7) [7,12)
}

func ExampleParseQuery() {
	q, err := syntax.ParseQuery(`
		(function_declaration name: (identifier) @function)
		["func" "return"] @keyword
	`)
	if err != nil {
		panic(err)
	}
	fmt.Println("patterns:", q.PatternCount(), "captures:", q.CaptureNames())
	// Output:
	// patterns: 2 captures: [function keyword]
}
