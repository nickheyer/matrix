package matrix_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

// App is the Quick Start of README.md, to the letter: TestReadmeQuickStartIsThisApp fails
// when the two differ, so the first program a reader copies is one that compiles and runs.
func App(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	count, setCount := matrix.UseState(c, 0)

	return matrix.Col(
		matrix.HostProps{
			Style: style.Style{
				Width:          style.Pct(100),
				Height:         style.Pct(100),
				BG:             th.Canvas,
				JustifyContent: style.JustifyCenter,
				AlignItems:     style.AlignCenter,
			},
		},
		ui.Panel(
			ui.PanelProps{Title: "Counter", Style: style.Style{Padding: style.PadXY(3, 1), Gap: 1}},
			matrix.Text(fmt.Sprintf("Count: %d", count), style.Style{FG: th.Accent, Attrs: style.AttrBold}),
			ui.Button(ui.ButtonProps{
				Label:   "Increment",
				Variant: ui.VariantPrimary,
				OnClick: func() { setCount(count + 1) },
			}),
		),
	)
}

func TestQuickStartCounter(t *testing.T) {
	h, err := matrixtest.New(App, 80, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("Counter") || !h.Contains("Count: 0") || !h.Contains("Increment") {
		t.Fatalf("unexpected first frame:\n%s", h.ScreenText())
	}
	h.AssertSnapshot(t, "quickstart")

	for range 2 {
		if !h.ClickText("Increment") {
			t.Fatal("no Increment button to click")
		}
	}
	if !h.Contains("Count: 2") {
		t.Fatalf("two clicks did not count to 2:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEnter)
	if !h.Contains("Count: 3") {
		t.Fatalf("Enter on the focused button did not count to 3:\n%s", h.ScreenText())
	}
}

// funcSource returns the source of the top-level function name in src, from its func keyword
// to its closing brace.
func funcSource(t *testing.T, src, name string) string {
	t.Helper()
	start := strings.Index(src, "func "+name+"(")
	if start < 0 {
		t.Fatalf("no func %s in source", name)
	}
	end := strings.Index(src[start:], "\n}\n")
	if end < 0 {
		t.Fatalf("func %s is not closed", name)
	}
	return src[start : start+end+2]
}

func TestReadmeQuickStartIsThisApp(t *testing.T) {
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(readme), "## Quick Start")
	if !ok {
		t.Fatal("README.md has no Quick Start section")
	}
	_, block, ok := strings.Cut(rest, "```go\n")
	if !ok {
		t.Fatal("the Quick Start has no Go code block")
	}
	block, _, _ = strings.Cut(block, "```")
	for _, want := range []string{"package main", `"github.com/nickheyer/matrix"`, "matrix.RunWith(App"} {
		if !strings.Contains(block, want) {
			t.Errorf("the Quick Start program lacks %q", want)
		}
	}

	self, err := os.ReadFile("quickstart_test.go")
	if err != nil {
		t.Fatal(err)
	}
	inReadme, here := funcSource(t, block, "App"), funcSource(t, string(self), "App")
	if inReadme != here {
		t.Fatalf("README.md's Quick Start App and the one tested here differ.\n--- README.md\n%s\n--- quickstart_test.go\n%s", inReadme, here)
	}
}
