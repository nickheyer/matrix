package ui_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

func TestPopoverAnchoredAndDismissesOnEscapeOrOutsideClick(t *testing.T) {
	closedCount := 0
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		open, setOpen := matrix.UseState(c, false)
		return matrix.Box(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(2)}},
			ui.Popover(ui.PopoverProps{
				Open:      open,
				Title:     "Details",
				Width:     style.Cells(24),
				Height:    style.Cells(5),
				Placement: ui.PlacementBottomStart,
				TestID:    "demo-popover",
				OnClose: func() {
					closedCount++
					setOpen(false)
				},
				Trigger: ui.Button(ui.ButtonProps{
					Label:   "OpenPop",
					TestID:  "pop-btn",
					OnClick: func() { setOpen(!open) },
				}),
			}, matrix.Text("Popover Body Content")),
		)
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if strings.Contains(h.ScreenText(), "Popover Body Content") {
		t.Fatalf("popover should start closed")
	}

	// Click trigger button to open.
	if !h.ClickTestID("pop-btn") {
		t.Fatalf("failed to click pop-btn")
	}
	if !strings.Contains(h.ScreenText(), "Popover Body Content") {
		t.Fatalf("expected popover content after click:\n%s", h.ScreenText())
	}

	// Escape dismisses it cleanly.
	h.SendKey(term.KeyEvent{Key: term.KeyEscape})
	if strings.Contains(h.ScreenText(), "Popover Body Content") || closedCount != 1 {
		t.Fatalf("expected Escape to close popover (closedCount=%d):\n%s", closedCount, h.ScreenText())
	}

	// Re-open and click outside (top-left corner 0,0) to dismiss.
	h.ClickTestID("pop-btn")
	if !strings.Contains(h.ScreenText(), "Popover Body Content") {
		t.Fatalf("expected popover reopened")
	}
	h.Click(0, 0)
	if strings.Contains(h.ScreenText(), "Popover Body Content") || closedCount != 2 {
		t.Fatalf("expected outside click to close popover (closedCount=%d):\n%s", closedCount, h.ScreenText())
	}
}

func TestTooltipShowsAfterHoverDelayAndHidesOnLeave(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.Box(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(4)}},
			ui.Tooltip(ui.TooltipProps{
				Text:   "Helpful hover hint",
				Delay:  200 * time.Millisecond,
				TestID: "demo-tip",
			}, ui.Button(ui.ButtonProps{
				Label:  "HoverMe",
				TestID: "tip-target",
			})),
		)
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	n := h.FindByTestID("tip-target")
	if n == nil {
		t.Fatalf("tip-target not found")
	}

	// Move mouse onto button; before delay elapses, tooltip must stay hidden.
	h.Hover(n.Rect.X+1, n.Rect.Y)
	h.AdvanceClock(100 * time.Millisecond)
	if strings.Contains(h.ScreenText(), "Helpful hover hint") {
		t.Fatalf("tooltip appeared too early before 200ms delay")
	}

	// Advance past delay -> tooltip renders!
	h.AdvanceClock(150 * time.Millisecond)
	if !strings.Contains(h.ScreenText(), "Helpful hover hint") {
		t.Fatalf("expected tooltip after delay:\n%s", h.ScreenText())
	}

	// Move mouse away -> tooltip disappears immediately.
	h.Hover(0, 0)
	if strings.Contains(h.ScreenText(), "Helpful hover hint") {
		t.Fatalf("expected tooltip dismissed on mouse leave:\n%s", h.ScreenText())
	}
}

func TestContextMenuOpensOnRightClickAndInvokesAction(t *testing.T) {
	chosen := ""
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.ContextMenu(ui.ContextMenuProps{
			TestID: "ctx-menu",
			Style:  style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			Items: []ui.MenuItem{
				{ID: "copy", Label: "Copy", Shortcut: "Ctrl+C", OnSelect: func() { chosen = "copy" }},
				{ID: "disabled", Label: "Locked", Disabled: true, OnSelect: func() { chosen = "locked" }},
				{Separator: true},
				{ID: "delete", Label: "Delete", Danger: true, Shortcut: "Del", OnSelect: func() { chosen = "delete" }},
			},
		}, matrix.Box(
			matrix.HostProps{TestID: "canvas-area", Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Text("Right-click anywhere"),
		))
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Right-click at (10, 5) opens the context menu.
	h.Engine().InjectEvent(term.MouseEvent{X: 10, Y: 5, Button: term.MouseRight, Action: term.MousePress})
	h.Flush()
	if !strings.Contains(h.ScreenText(), "Copy") || !strings.Contains(h.ScreenText(), "Delete") {
		t.Fatalf("expected context menu items visible after right-click:\n%s", h.ScreenText())
	}

	// Down once skips disabled item and separator to land on "Delete", then Enter invokes it!
	h.SendKey(term.KeyEvent{Key: term.KeyDown})
	h.SendKey(term.KeyEvent{Key: term.KeyEnter})
	if chosen != "delete" {
		t.Fatalf("expected 'delete' invoked (skipping disabled & separator), got %q", chosen)
	}
	if strings.Contains(h.ScreenText(), "Ctrl+C") {
		t.Fatalf("expected context menu closed after selection:\n%s", h.ScreenText())
	}
}

func TestComboboxSingleAndMultiSelectFuzzyFiltering(t *testing.T) {
	var singleVal string
	var multiVals []string

	opts := []ui.ComboboxOption{
		{Value: "go", Label: "Golang", Description: "systems"},
		{Value: "rs", Label: "Rust", Description: "memory-safe"},
		{Value: "ts", Label: "TypeScript", Description: "web"},
		{Value: "py", Label: "Python", Description: "scripting"},
	}

	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		v, setV := matrix.UseState(c, "")
		mv, setMV := matrix.UseState(c, []string{})
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(1), Gap: 1}},
			ui.Combobox(ui.ComboboxProps{
				Options:     opts,
				Value:       v,
				Placeholder: "Pick language",
				FocusID:     "cb-single",
				AutoFocus:   true,
				TestID:      "cb-single",
				Style:       style.Style{Width: style.Cells(30)},
				OnChange: func(next string) {
					singleVal = next
					setV(next)
				},
			}),
			ui.Combobox(ui.ComboboxProps{
				Options:     opts,
				Values:      mv,
				Multi:       true,
				Placeholder: "Pick tags",
				FocusID:     "cb-multi",
				TestID:      "cb-multi",
				Style:       style.Style{Width: style.Cells(36)},
				OnChangeMulti: func(next []string) {
					multiVals = next
					setMV(next)
				},
			}),
		)
	}, 60, 22)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Type "ru" into focused single-select combobox -> filters to Rust -> Enter selects it!
	h.Type("ru")
	if !strings.Contains(h.ScreenText(), "Rust") {
		t.Fatalf("expected Rust in filtered dropdown:\n%s", h.ScreenText())
	}
	h.SendKey(term.KeyEvent{Key: term.KeyEnter})
	if singleVal != "rs" {
		t.Fatalf("expected singleVal='rs', got %q", singleVal)
	}

	// Click multi-select combobox, select first two items, then Backspace removes second!
	h.ClickTestID("cb-multi")
	h.SendKey(term.KeyEvent{Key: term.KeyEnter}) // Golang
	h.SendKey(term.KeyEvent{Key: term.KeyDown})
	h.SendKey(term.KeyEvent{Key: term.KeyEnter}) // Rust
	if len(multiVals) != 2 || multiVals[0] != "go" || multiVals[1] != "rs" {
		t.Fatalf("expected multiVals=[go rs], got %v", multiVals)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyBackspace})
	if len(multiVals) != 1 || multiVals[0] != "go" {
		t.Fatalf("expected Backspace to pop last tag, got %v", multiVals)
	}
}

func TestFileBrowserListsExpandsFiltersAndOpensFiles(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "alpha"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "alpha", "inside.go"), []byte("package alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "README.md"), []byte("# Hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".secret"), []byte("hidden"), 0o644); err != nil {
		t.Fatal(err)
	}

	var opened ui.FileEntry
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.FileBrowser(ui.FileBrowserProps{
			RootDir:   tmp,
			AutoFocus: true,
			FocusID:   "fb",
			TestID:    "fb",
			Style:     style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			OnOpen: func(e ui.FileEntry) {
				opened = e
			},
		})
	}, 60, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	txt := h.ScreenText()
	if !strings.Contains(txt, "alpha") || !strings.Contains(txt, "README.md") {
		t.Fatalf("expected alpha dir and README.md:\n%s", txt)
	}
	if strings.Contains(txt, ".secret") {
		t.Fatalf("hidden file .secret should be excluded by default:\n%s", txt)
	}

	// Expand "alpha" with Right arrow -> reveals inside.go!
	h.SendKey(term.KeyEvent{Key: term.KeyRight})
	if !strings.Contains(h.ScreenText(), "inside.go") {
		t.Fatalf("expected inside.go after expanding alpha:\n%s", h.ScreenText())
	}

	// Move down to inside.go and press Enter to open.
	h.SendKey(term.KeyEvent{Key: term.KeyDown})
	h.SendKey(term.KeyEvent{Key: term.KeyEnter})
	if opened.Name != "inside.go" || opened.IsDir {
		t.Fatalf("expected opened inside.go, got %+v", opened)
	}

	// Press '.' to toggle hidden files -> .secret appears!
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '.'})
	if !strings.Contains(h.ScreenText(), ".secret") {
		t.Fatalf("expected .secret visible after '.' toggle:\n%s", h.ScreenText())
	}
}
