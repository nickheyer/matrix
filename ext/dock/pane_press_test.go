package dock_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/dock"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

// A left press inside a pane makes it the active pane even when the pane's content keeps the
// press to itself (a text editor placing its caret stops the mouse-down from bubbling).
func TestPressInPaneContentThatStopsMouseDownActivatesPane(t *testing.T) {
	tiled := dock.NewLayout(dock.PaneSpec{ID: "left", Title: "Left"}).
		SplitPane("left", dock.SplitHorizontal, dock.PaneSpec{ID: "edit", Title: "Edit", Floatable: true}, false, 0.5).
		SelectTab("left")
	floating := tiled.UndockToFloat("edit", term.Rect{X: 5, Y: 3, W: 30, H: 8}).SelectTab("left")

	for name, initial := range map[string]dock.Layout{"tiled": tiled, "floating": floating} {
		var current dock.Layout
		app := func(c *matrix.Ctx) matrix.Node {
			l, setL := matrix.UseState(c, initial)
			current = l
			return dock.Workspace(dock.WorkspaceProps{
				Layout:   l,
				OnChange: func(next dock.Layout) { current = next; setL(next) },
				RenderPane: func(_ *matrix.Ctx, p dock.PaneMeta, _ bool) matrix.Node {
					if p.ID != "edit" {
						return matrix.Text("left body")
					}
					return ui.TextArea(ui.TextAreaProps{Value: "text", FocusID: "edit-area", TestID: "edit-area", Style: style.Style{FlexGrow: 1}})
				},
			})
		}
		h, err := matrixtest.New(app, 60, 16)
		if err != nil {
			t.Fatal(err)
		}
		area := h.FindByTestID("edit-area")
		if area == nil || area.Rect.H < 4 || current.ActivePaneID != "left" {
			h.Close()
			t.Fatalf("%s setup: editor found %v, active %q\n%s", name, area != nil, current.ActivePaneID, h.ScreenText())
		}
		h.Click(area.Rect.X+4, area.Rect.Y+2) // inside the text, not on the border
		focus, active := h.Engine().ActiveFocusID(), current.ActivePaneID
		h.Close()
		if focus != "edit-area" {
			t.Fatalf("%s setup: editor not focused (%q)", name, focus)
		}
		if active != "edit" {
			t.Fatalf("%s: a press in the editor left the active pane at %q, want %q", name, active, "edit")
		}
	}
}
