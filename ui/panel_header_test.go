package ui_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

func headerLine(t *testing.T, h *matrixtest.Harness, marker string) string {
	t.Helper()
	for _, line := range strings.Split(h.ScreenText(), "\n") {
		if strings.Contains(line, marker) {
			return line
		}
	}
	t.Fatalf("no line with %q:\n%s", marker, h.ScreenText())
	return ""
}

// A Panel's header is one row: when the title, the subtitle and the header slot do not all
// fit, the title stays whole and the subtitle is cut at the edge of the room it has. Neither
// wraps onto a second row that the header does not show.
func TestPanelHeaderKeepsTitleAndTruncatesSubtitle(t *testing.T) {
	const title = "3D Model Viewer"
	const subtitle = "cd ext/3d-renderer && go run ./cmd/3d-renderer-demo"
	app := func(*matrix.Ctx) matrix.Node {
		return ui.Panel(
			ui.PanelProps{
				Title:       title,
				Subtitle:    subtitle,
				HeaderRight: matrix.Text("RIGHT", style.Style{TextWrap: style.WrapNone, NoShrink: true}),
				Style:       style.Style{Width: style.Cells(60), Height: style.Cells(5)},
			},
			matrix.Text("body"),
		)
	}
	h, err := matrixtest.New(app, 80, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	line := headerLine(t, h, "RIGHT")
	if !strings.Contains(line, title) {
		t.Fatalf("the title is not shown whole:\n%s", h.ScreenText())
	}
	// 60 wide, less the border (2) and the header padding (2), the title and its gap (16) and
	// the slot and its gap (6): 34 cells are the subtitle's, and it fills them up to the
	// ellipsis.
	shown := subtitle[:33] + "…"
	if !strings.Contains(line, title+" "+shown) {
		t.Fatalf("the subtitle does not fill the room it has, want %q after the title:\n%s", shown, h.ScreenText())
	}
	if strings.Contains(h.ScreenText(), "3d-renderer-demo") {
		t.Fatalf("the rest of the subtitle wrapped into the panel:\n%s", h.ScreenText())
	}

	// With room for everything, nothing is cut.
	h.Close()
	wide := func(*matrix.Ctx) matrix.Node {
		return ui.Panel(
			ui.PanelProps{Title: title, Subtitle: subtitle, HeaderRight: matrix.Text("RIGHT"), Style: style.Style{Width: style.Cells(100), Height: style.Cells(5)}},
			matrix.Text("body"),
		)
	}
	h2, err := matrixtest.New(wide, 110, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	if line := headerLine(t, h2, "RIGHT"); !strings.Contains(line, title+" "+subtitle) {
		t.Fatalf("title and subtitle are not shown whole when they fit:\n%s", h2.ScreenText())
	}
}

// A title too long for the panel on its own is cut, not wrapped.
func TestPanelHeaderTruncatesATitleThatCannotFit(t *testing.T) {
	app := func(*matrix.Ctx) matrix.Node {
		return ui.Panel(
			ui.PanelProps{
				Title:    "A title that is far too long for this panel",
				Subtitle: "sub",
				Style:    style.Style{Width: style.Cells(24), Height: style.Cells(5)},
			},
			matrix.Text("body"),
		)
	}
	h, err := matrixtest.New(app, 40, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	line := headerLine(t, h, "A title")
	// 24 wide, less the border, the padding and the gap the subtitle would follow: 19 cells.
	if !strings.Contains(line, "A title that is fa…") {
		t.Fatalf("the title is not cut at the panel's edge:\n%s", h.ScreenText())
	}
	if strings.Contains(h.ScreenText(), "too long") {
		t.Fatalf("the title wrapped into the panel:\n%s", h.ScreenText())
	}
}
