package ui_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

func testFirstLine(h *matrixtest.Harness) string {
	return strings.TrimSpace(strings.Split(h.ScreenText(), "\n")[0])
}

// A Markdown line containing **bold** inside a container that sizes to its content (a Row,
// e.g. an icon next to a message) is shown on one line next to its sibling, also before the
// paragraph has a measured width of its own, and it re-wraps when its text grows.
func TestMarkdownBoldLineInContentSizedContainer(t *testing.T) {
	var setSrc func(string)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		src, ss := matrix.UseState(c, "**Note:** read me")
		setSrc = ss
		return matrix.Row(matrix.HostProps{Style: style.Style{Height: style.Cells(3)}},
			matrix.Text("! ", style.Style{NoShrink: true}),
			ui.Markdown(src),
		)
	}, 60, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if got := testFirstLine(h); got != "! Note: read me" {
		t.Fatalf("first line = %q, want %q\n%s", got, "! Note: read me", h.ScreenText())
	}
	// Growing content in the same container must not stay wrapped at the old, narrower width.
	setSrc("**Warning:** the disk is almost full")
	h.Flush()
	if got := testFirstLine(h); got != "! Warning: the disk is almost full" {
		t.Fatalf("after update first line = %q\n%s", got, h.ScreenText())
	}
}

// A Scrollbar's wheel/arrow steps are relative to the offset it is shown, even when that
// offset returns to a value the scrollbar itself requested earlier (scroll down with the wheel
// over the scrollbar, back up over the rows, then down over the scrollbar again).
func TestScrollbarStepAfterOffsetReturns(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.VirtualList(ui.VirtualListProps{
			ItemCount:  100,
			ShowScroll: true,
			Style:      style.Style{Width: style.Cells(20), Height: style.Cells(10)},
			RenderRow:  func(i int, _ bool) matrix.Node { return matrix.Text(fmt.Sprintf("row %d", i)) },
		})
	}, 30, 12)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	const sbX = 19
	h.WheelDown(sbX, 5) // over the scrollbar: 0 -> 3
	if got := testFirstLine(h); !strings.HasPrefix(got, "row 3 ") {
		t.Fatalf("after scrollbar wheel: %q", got)
	}
	h.WheelUp(3, 5) // over the rows: 3 -> 0
	if got := testFirstLine(h); !strings.HasPrefix(got, "row 0 ") {
		t.Fatalf("after list wheel up: %q", got)
	}
	h.WheelDown(sbX, 5) // over the scrollbar again: must be 0 -> 3, not 0 -> 6
	if got := testFirstLine(h); !strings.HasPrefix(got, "row 3 ") {
		t.Fatalf("scrollbar wheel after the offset returned to 0 jumped to %q, want row 3", got)
	}
	// Same with the ▼ arrow (step 1).
	h.Click(sbX, 9) // 3 -> 4
	h.WheelUp(3, 5) // 4 -> 1
	h.WheelUp(3, 5) // 1 -> 0
	h.WheelDown(3, 5)
	h.WheelUp(3, 5) // back at 0 via 3
	h.Click(sbX, 9) // must be 0 -> 1
	if got := testFirstLine(h); !strings.HasPrefix(got, "row 1 ") {
		t.Fatalf("scrollbar arrow after the offset moved elsewhere landed on %q, want row 1", got)
	}
}

// A FileBrowser that shows its filter from the start (ShowFilter) must not take keyboard focus
// at mount from the widget the app auto-focused.
func TestFileBrowserInitialFilterDoesNotStealFocus(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "a.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{},
			ui.TextInput(ui.TextInputProps{FocusID: "editor", AutoFocus: true}),
			ui.FileBrowser(ui.FileBrowserProps{RootDir: tmp, ShowFilter: true, TestID: "fb",
				Style: style.Style{Height: style.Cells(12)}}),
		)
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if got := h.Engine().ActiveFocusID(); got != "editor" {
		t.Fatalf("focus at mount = %q, want the app's auto-focused %q", got, "editor")
	}
}

// Expanding or collapsing a folder refreshes the listing (as before the listing cache): a file
// created after the browser mounted must show up, instead of the root listing staying frozen
// for the whole session (the widget has no other refresh than navigating away).
func TestFileBrowserTreeActionsRefreshListing(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "a.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.FileBrowser(ui.FileBrowserProps{RootDir: tmp, FocusID: "fb", AutoFocus: true,
			Style: style.Style{Height: style.Cells(14)}})
	}, 60, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if !h.Contains("a.txt") || h.Contains("b.txt") {
		t.Fatalf("unexpected initial listing:\n%s", h.ScreenText())
	}
	if err := os.WriteFile(filepath.Join(tmp, "b.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	h.Press(term.KeyRight) // expand "sub"
	if !h.Contains("b.txt") {
		t.Fatalf("file created on disk not listed after expanding a folder:\n%s", h.ScreenText())
	}
}
