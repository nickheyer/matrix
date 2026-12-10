package syntax_test

import (
	"fmt"

	"github.com/nickheyer/matrix/editor/syntax"
	"github.com/nickheyer/matrix/style"
)

func ExampleForFilename() {
	hl := syntax.ForFilename("server.go", &style.TokyoNight)
	spans := hl.HighlightLine(0, "func main() {}")
	fmt.Println("detected:", syntax.DetectLanguage("server.go"), "spans:", len(spans))
	// Output:
	// detected: go spans: 5
}
