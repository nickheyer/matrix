package matrix_test

import (
	"slices"
	"testing"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestTabVisitsPositiveTabIndexesFirstThenTreeOrder(t *testing.T) {
	h := utils.Render(t, focusTabIndexColumn(), utils.WithSize(10, 6))
	h.Root().SetFocus("skip")
	h.Flush()
	if got, want := focusVisits(h, "tab", 6), []string{"first", "late", "late2", "a", "b", "first"}; !slices.Equal(got, want) {
		t.Fatalf("Tab visited %q, want %q", got, want)
	}
}

func TestShiftTabVisitsTheTabOrderBackwards(t *testing.T) {
	h := utils.Render(t, focusTabIndexColumn(), utils.WithSize(10, 6))
	h.Root().SetFocus("first")
	h.Flush()
	if got, want := focusVisits(h, "shift+tab", 5), []string{"b", "a", "late2", "late", "first"}; !slices.Equal(got, want) {
		t.Fatalf("Shift+Tab visited %q, want %q", got, want)
	}
}

func TestTabWithNothingFocusedStartsAtAnEndOfTheTabOrder(t *testing.T) {
	for key, want := range map[string]string{"tab": "first", "shift+tab": "b"} {
		t.Run(key, func(t *testing.T) {
			h := utils.Render(t, focusTabIndexColumn(), utils.WithSize(10, 6))
			h.Press(key)
			if got := h.Root().ActiveFocusID(); got != want {
				t.Fatalf("%s with nothing focused focused %q, want %q", key, got, want)
			}
		})
	}
}

func TestNegativeTabIndexIsStillReachableBySpatialNavigation(t *testing.T) {
	h := utils.Render(t, focusTabIndexColumn(), utils.WithSize(10, 6))
	h.Root().SetFocus("a")
	h.Flush()
	if !h.Root().MoveFocus(ui.FocusDown) {
		t.Fatal("moving down from a reported no move")
	}
	if got := h.Root().ActiveFocusID(); got != "skip" {
		t.Fatalf("moving down from a focused %q, want the element below it with TabIndex -1", got)
	}
}

func TestTabStaysInsideTheInnermostHostFocusTrap(t *testing.T) {
	h := utils.Render(t, focusNestedTraps(true), utils.WithSize(20, 12))
	h.Root().SetFocus("before")
	h.Flush()
	if got, want := focusVisits(h, "tab", 4), []string{"i1", "i2", "i1", "i2"}; !slices.Equal(got, want) {
		t.Fatalf("Tab inside nested focus traps visited %q, want %q", got, want)
	}
}

func TestSpatialNavigationStaysInsideTheInnermostHostFocusTrap(t *testing.T) {
	h := utils.Render(t, focusNestedTraps(true), utils.WithSize(20, 12))
	h.Root().SetFocus("i2")
	h.Flush()
	if h.Root().MoveFocus(ui.FocusDown) || h.Root().ActiveFocusID() != "i2" {
		t.Fatalf("moving down from the last element of the inner trap left it for %q", h.Root().ActiveFocusID())
	}
	if !h.Root().MoveFocus(ui.FocusUp) || h.Root().ActiveFocusID() != "i1" {
		t.Fatalf("moving up inside the inner trap focused %q, want i1", h.Root().ActiveFocusID())
	}
}

func TestTabStaysInsideAnOuterHostFocusTrap(t *testing.T) {
	h := utils.Render(t, focusNestedTraps(false), utils.WithSize(20, 12))
	h.Root().SetFocus("o1")
	h.Flush()
	if got, want := focusVisits(h, "tab", 5), []string{"i1", "i2", "o2", "o1", "i1"}; !slices.Equal(got, want) {
		t.Fatalf("Tab inside the outer focus trap visited %q, want %q", got, want)
	}
}

func TestATrappingPortalTakesTabAwayFromAHostFocusTrap(t *testing.T) {
	h := utils.Render(t, ui.Fragment(
		focusNestedTraps(true),
		ui.Portal(ui.PortalProps{FocusTrap: true}, focusStop("p1", 0)),
	), utils.WithSize(20, 12))
	h.Root().SetFocus("i1")
	h.Flush()
	h.Press("tab")
	if got := h.Root().ActiveFocusID(); got != "p1" {
		t.Fatalf("Tab with a trapping portal open focused %q, want p1", got)
	}
}

func TestTheHighestTrappingPortalOwnsTab(t *testing.T) {
	h := utils.Render(t, focusStackedDialogs(nil), utils.WithSize(20, 6))
	for i := range 3 {
		h.Press("tab")
		if got := h.Root().ActiveFocusID(); got != "high" {
			t.Fatalf("Tab #%d with two trapping portals open focused %q, want the higher one's element", i+1, got)
		}
	}
}

func TestKeysReachAnElementFocusedInsideALowerPortal(t *testing.T) {
	var got []string
	h := utils.Render(t, focusStackedDialogs(func(ev *ui.KeyEvent) { got = append(got, ev.Target.ID()) }), utils.WithSize(20, 6))
	h.Root().SetFocus("low")
	h.Flush()
	h.Press("x")
	if !slices.Equal(got, []string{"low"}) {
		t.Fatalf("the element focused in the lower portal received keys for %q, want [low]", got)
	}
}

func TestAnEmptyTopmostFocusTrapHoldsFocusWhereItIs(t *testing.T) {
	h := utils.Render(t, focusPageUnderDialogs(true), utils.WithSize(20, 6))
	h.Root().SetFocus("dialog")
	h.Flush()
	for _, key := range []string{"tab", "shift+tab"} {
		h.Press(key)
		if got := h.Root().ActiveFocusID(); got != "dialog" {
			t.Fatalf("%s under an empty topmost trap moved focus to %q", key, got)
		}
	}
	if h.Root().MoveFocus(ui.FocusUp) || h.Root().ActiveFocusID() != "dialog" {
		t.Fatalf("spatial navigation under an empty topmost trap moved focus to %q", h.Root().ActiveFocusID())
	}
}

func TestFocusSetToAMissingElementUnderAnEmptyTopmostTrapGoesNowhere(t *testing.T) {
	h := utils.Render(t, focusPageUnderDialogs(true), utils.WithSize(20, 6))
	h.Root().SetFocus("closed-button")
	h.Flush()
	if got := h.Root().ActiveFocusID(); got != "" {
		t.Fatalf("focus set to a missing element under an empty topmost trap ended on %q, want nothing", got)
	}
}

func TestClosingTheTopmostTrapHandsTabToTheTrapBelow(t *testing.T) {
	h := utils.Render(t, focusPageUnderDialogs(true), utils.WithSize(20, 6))
	h.ReRender(focusPageUnderDialogs(false))
	h.Root().SetFocus("page")
	h.Flush()
	h.Press("tab")
	if got := h.Root().ActiveFocusID(); got != "dialog" {
		t.Fatalf("Tab from the page with the dialog trap on top focused %q, want dialog", got)
	}
}

func TestFocusSetToAnElementThatIsNotMountedMovesOn(t *testing.T) {
	cases := []struct {
		name string
		tree ui.Node
		want string
	}{
		{"to the first focusable element",
			ui.Col(ui.Props{}, focusStop("first", 0), focusStop("second", 0)),
			"first"},
		{"to the first element of the open focus trap",
			ui.Fragment(focusStop("page", 0), ui.Portal(ui.PortalProps{FocusTrap: true}, focusStop("in-dialog", 0))),
			"in-dialog"},
		{"to the first UseFocus element when no element is focusable",
			ui.Col(ui.Props{}, focusRegistered(ui.FocusOpts{ID: "registered"}), focusRegistered(ui.FocusOpts{ID: "later"})),
			"registered"},
		{"nowhere when nothing is focusable",
			ui.Text("no focusable elements"),
			""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := utils.Render(t, tc.tree, utils.WithSize(20, 6))
			h.Root().SetFocus("closed-with-the-dialog")
			h.Flush()
			if got := h.Root().ActiveFocusID(); got != tc.want {
				t.Fatalf("focus set to an element that is not mounted ended on %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFocusLeavesAFocusedElementThatUnmounts(t *testing.T) {
	tree := func(doomed ui.Node) ui.Node {
		return ui.Col(ui.Props{}, focusStop("first", 0), doomed)
	}
	cases := map[string]func(h *utils.Harness){
		"focused by Tab":      func(h *utils.Harness) { h.Press("tab"); h.Press("tab") },
		"focused by SetFocus": func(h *utils.Harness) { h.Root().SetFocus("doomed"); h.Flush() },
	}
	for name, focus := range cases {
		t.Run(name, func(t *testing.T) {
			h := utils.Render(t, tree(focusStop("doomed", 0)), utils.WithSize(20, 6))
			focus(h)
			if got := h.Root().ActiveFocusID(); got != "doomed" {
				t.Fatalf("focus is on %q before the unmount, want doomed", got)
			}
			h.ReRender(tree(nil))
			if got := h.Root().ActiveFocusID(); got != "first" {
				t.Fatalf("after the focused element unmounted focus is on %q, want first", got)
			}
		})
	}
}

func TestFocusLeavesAnElementThatIsNoLongerOnScreenUnderItsID(t *testing.T) {
	box := func(key, id string) ui.Node {
		return ui.Box(ui.Props{Key: key, ID: id, Focusable: true, Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(1)}})
	}
	cases := []struct {
		name          string
		before, after ui.Node
	}{
		{"its ID changes",
			ui.Col(ui.Props{}, focusStop("first", 0), box("field", "doomed")),
			ui.Col(ui.Props{}, focusStop("first", 0), box("field", "renamed"))},
		{"the overlay it is in closes",
			ui.Col(ui.Props{}, focusStop("first", 0), ui.Portal(ui.PortalProps{}, focusStop("doomed", 0))),
			ui.Col(ui.Props{}, focusStop("first", 0))},
		{"an ancestor unmounts",
			ui.Col(ui.Props{}, focusStop("first", 0), ui.Box(ui.Props{Key: "panel"}, ui.Box(ui.Props{}, focusStop("doomed", 0)))),
			ui.Col(ui.Props{}, focusStop("first", 0))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := utils.Render(t, tc.before, utils.WithSize(20, 6))
			h.Root().SetFocus("doomed")
			h.Flush()
			if got := h.Root().ActiveFocusID(); got != "doomed" {
				t.Fatalf("focus is on %q to begin with, want doomed", got)
			}
			h.ReRender(tc.after)
			if got := h.Root().ActiveFocusID(); got != "first" {
				t.Fatalf("focus is on %q afterwards, want first", got)
			}
		})
	}
}

func TestFocusStaysOnAnElementThatIsMounted(t *testing.T) {
	cases := []struct {
		name   string
		before ui.Node
		after  ui.Node
		id     string
	}{
		{"a focusable box through the next render",
			ui.Col(ui.Props{}, focusStop("first", 0), focusStop("box", 0)),
			ui.Col(ui.Props{}, focusStop("first", 0), focusStop("box", 0), ui.Text("rerendered")),
			"box"},
		{"a focusable box mounting in the same render",
			ui.Col(ui.Props{}, focusStop("first", 0)),
			ui.Col(ui.Props{}, focusStop("first", 0), focusStop("mounting", 0)),
			"mounting"},
		{"a UseFocus element mounting in the same render",
			ui.Col(ui.Props{}, focusStop("first", 0)),
			ui.Col(ui.Props{}, focusStop("first", 0), focusRegistered(ui.FocusOpts{ID: "mounting"})),
			"mounting"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := utils.Render(t, tc.before, utils.WithSize(20, 6))
			h.Root().FlushSync(func() {
				h.Root().SetFocus(tc.id)
				h.Root().Render(tc.after)
			})
			if got := h.Root().ActiveFocusID(); got != tc.id {
				t.Fatalf("focus requested for %s moved to %q", tc.name, got)
			}
		})
	}
}

func TestUnmountingTheFocusedUseFocusElementMovesFocusToTheNextRegisteredOne(t *testing.T) {
	var setIDs func([]string)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ids, set := ui.UseState(c, []string{"a", "b", "c"})
		setIDs = set
		kids := make([]ui.Node, len(ids))
		for i, id := range ids {
			kids[i] = focusRegistered(ui.FocusOpts{ID: id, AutoFocus: id == "a"}).Key(id)
		}
		return ui.Col(ui.Props{}, kids...)
	})
	h := utils.Render(t, app())
	if got := h.Root().ActiveFocusID(); got != "a" {
		t.Fatalf("the AutoFocus element was not focused on mount: focus is on %q", got)
	}
	h.Root().SetFocus("b")
	h.Flush()

	steps := []struct {
		mounted []string
		want    string
	}{
		{[]string{"a", "c"}, "c"},
		{[]string{"a"}, "a"},
		{nil, ""},
	}
	for _, st := range steps {
		setIDs(st.mounted)
		h.Flush()
		if got := h.Root().ActiveFocusID(); got != st.want {
			t.Fatalf("with only %q mounted focus is on %q, want %q", st.mounted, got, st.want)
		}
	}
}

func TestSpatialNavigationWalksAGridWithASpanningHeader(t *testing.T) {
	h := utils.Render(t, focusDashboardGrid(), utils.WithSize(32, 12))
	h.Root().SetFocus("hdr")
	h.Flush()
	focusExpectMoves(t, h, []focusMove{
		{ui.FocusDown, true, "c01"},
		{ui.FocusRight, true, "c02"},
		{ui.FocusRight, false, "c02"},
		{ui.FocusDown, true, "c12"},
		{ui.FocusLeft, true, "c11"},
		{ui.FocusLeft, true, "c10"},
		{ui.FocusUp, true, "c00"},
		{ui.FocusUp, true, "hdr"},
	})
}

func TestSpatialNavigationDoesNotJumpSidewaysToAFullHeightSidebar(t *testing.T) {
	h := utils.Render(t, ui.Grid(ui.Props{Style: ui.Style{
		GridTemplateColumns: ui.Tracks(ui.TrackCells(20), ui.Fr(1)),
		GridTemplateRows:    ui.Tracks(ui.TrackCells(10), ui.TrackCells(10)),
		Gap:                 1,
	}},
		ui.Box(ui.Props{ID: "sidebar", Focusable: true, Style: ui.Style{RowSpan: 2}}),
		ui.Box(ui.Props{ID: "editor", Focusable: true}),
	), utils.WithSize(80, 21))
	h.Root().SetFocus("editor")
	h.Flush()
	focusExpectMoves(t, h, []focusMove{
		{ui.FocusDown, false, "editor"},
		{ui.FocusLeft, true, "sidebar"},
	})
}

func TestSpatialNavigationStaysInsideATrappingPortal(t *testing.T) {
	modalButton := ui.Style{Width: ui.Cells(10), Height: ui.Cells(3)}
	h := utils.Render(t, ui.Fragment(
		focusDashboardGrid(),
		ui.Portal(ui.PortalProps{FocusTrap: true}, ui.Row(ui.Props{Style: ui.Style{Gap: 2}},
			ui.Box(ui.Props{ID: "m-left", Focusable: true, Style: modalButton}),
			ui.Box(ui.Props{ID: "m-right", Focusable: true, Style: modalButton}),
		)),
	), utils.WithSize(80, 24))
	h.Root().SetFocus("m-left")
	h.Flush()
	focusExpectMoves(t, h, []focusMove{
		{ui.FocusRight, true, "m-right"},
		{ui.FocusDown, false, "m-right"},
	})
}

func TestSpatialMoveWithNothingFocusedFocusesTheFirstElement(t *testing.T) {
	h := utils.Render(t, focusDashboardGrid(), utils.WithSize(32, 12))
	focusExpectMoves(t, h, []focusMove{{ui.FocusRight, true, "hdr"}})
}

func TestSpatialMoveWithoutFocusableElementsReportsNoMove(t *testing.T) {
	h := utils.Render(t, ui.Text("nothing to focus"))
	focusExpectMoves(t, h, []focusMove{{ui.FocusDown, false, ""}})
}

func TestSpatialNavigationSkipsElementsWithNoVisibleArea(t *testing.T) {
	h := utils.Render(t, ui.Col(ui.Props{},
		focusStop("top", 0),
		ui.Box(ui.Props{Style: ui.Style{Height: ui.Cells(0), Overflow: ui.OverflowHidden}}, focusStop("clipped", 0)),
		focusStop("bottom", 0),
	), utils.WithSize(10, 4))
	h.Root().SetFocus("top")
	h.Flush()
	focusExpectMoves(t, h, []focusMove{{ui.FocusDown, true, "bottom"}})
}

func TestAltArrowsMoveFocusOnlyWithSpatialNavigation(t *testing.T) {
	cases := []struct {
		name  string
		opts  []ui.Option
		visit []string
	}{
		{"enabled", []ui.Option{ui.WithSpatialNavigation()}, []string{"top-right", "bottom-right", "bottom-left", "top-left"}},
		{"disabled", nil, []string{"top-left", "top-left", "top-left", "top-left"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cell := ui.Style{Width: ui.Cells(4), Height: ui.Cells(1)}
			cellBox := func(id string) ui.Node { return ui.Box(ui.Props{ID: id, Focusable: true, Style: cell}) }
			h := utils.Render(t, ui.Col(ui.Props{Style: ui.Style{Gap: 1}},
				ui.Row(ui.Props{Style: ui.Style{Gap: 2}}, cellBox("top-left"), cellBox("top-right")),
				ui.Row(ui.Props{Style: ui.Style{Gap: 2}}, cellBox("bottom-left"), cellBox("bottom-right")),
			), utils.WithSize(20, 4), utils.WithRootOptions(tc.opts...))
			h.Root().SetFocus("top-left")
			h.Flush()
			var got []string
			for _, key := range []string{"alt+right", "alt+down", "alt+left", "alt+up"} {
				h.Press(key)
				got = append(got, h.Root().ActiveFocusID())
			}
			if !slices.Equal(got, tc.visit) {
				t.Fatalf("Alt+Right, Alt+Down, Alt+Left, Alt+Up visited %q, want %q", got, tc.visit)
			}
		})
	}
}

// focusStop is a 4x1 focusable box.
func focusStop(id string, tabIndex int) ui.Node {
	return ui.Box(ui.Props{Key: id, ID: id, Focusable: true, TabIndex: tabIndex, Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(1)}})
}

var focusRegistered = ui.Component(func(c *ui.Ctx, opts ui.FocusOpts) ui.Node {
	ui.UseFocus(c, opts)
	return ui.Text(opts.ID)
})

// focusTabIndexColumn stacks a, skip (-1), late (5), b, first (1), late2 (5) one per row.
func focusTabIndexColumn() ui.Node {
	return ui.Col(ui.Props{},
		focusStop("a", 0),
		focusStop("skip", -1),
		focusStop("late", 5),
		focusStop("b", 0),
		focusStop("first", 1),
		focusStop("late2", 5),
	)
}

// focusNestedTraps stacks before, an outer trap holding o1, an inner group (i1, i2) and o2, then after.
func focusNestedTraps(innerTrap bool) ui.Node {
	return ui.Col(ui.Props{},
		focusStop("before", 0),
		ui.Col(ui.Props{FocusTrap: true},
			focusStop("o1", 0),
			ui.Col(ui.Props{FocusTrap: innerTrap}, focusStop("i1", 0), focusStop("i2", 0)),
			focusStop("o2", 0),
		),
		focusStop("after", 0),
	)
}

// focusStackedDialogs puts a page under two trapping portals, the higher one first in the tree;
// the lower portal's element "low" handles key presses with onLowKey.
func focusStackedDialogs(onLowKey func(*ui.KeyEvent)) ui.Node {
	return ui.Fragment(
		focusStop("page", 0),
		ui.Portal(ui.PortalProps{ZIndex: 50, FocusTrap: true}, focusStop("high", 0)),
		ui.Portal(ui.PortalProps{ZIndex: 10, FocusTrap: true},
			ui.Box(ui.Props{ID: "low", Focusable: true, OnKeyDown: onLowKey, Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(1)}}),
		),
	)
}

// focusPageUnderDialogs is a page (a focusable box and a UseFocus element) under a trapping dialog
// whose element sits below the page's, optionally topped by an empty trapping portal.
func focusPageUnderDialogs(withEmptyTop bool) ui.Node {
	nodes := []ui.Node{
		ui.Col(ui.Props{}, focusStop("page", 0), focusRegistered(ui.FocusOpts{ID: "registered"})),
		ui.Portal(ui.PortalProps{ZIndex: 10, FocusTrap: true}, ui.Box(ui.Props{Style: ui.Style{Padding: ui.PadXY(0, 3)}}, focusStop("dialog", 0))),
	}
	if withEmptyTop {
		nodes = append(nodes, ui.Portal(ui.PortalProps{ZIndex: 20, FocusTrap: true}))
	}
	return ui.Fragment(nodes...)
}

// focusDashboardGrid is a 3x3 grid of 10-cell columns with 2-, 4- and 4-row tracks and a gap of
// 1: a header spanning the first row above cells c00..c02 and c10..c12.
func focusDashboardGrid() ui.Node {
	cell := func(id string, span int) ui.Node {
		return ui.Box(ui.Props{ID: id, Focusable: true, Style: ui.Style{ColSpan: span}})
	}
	return ui.Grid(ui.Props{Style: ui.Style{
		GridTemplateColumns: ui.Repeat(3, ui.TrackCells(10)),
		GridTemplateRows:    ui.Tracks(ui.TrackCells(2), ui.TrackCells(4), ui.TrackCells(4)),
		Gap:                 1,
	}},
		cell("hdr", 3),
		cell("c00", 1), cell("c01", 1), cell("c02", 1),
		cell("c10", 1), cell("c11", 1), cell("c12", 1),
	)
}

// focusVisits presses key n times and returns where focus was after each press.
func focusVisits(h *utils.Harness, key string, n int) []string {
	visits := make([]string, n)
	for i := range visits {
		h.Press(key)
		visits[i] = h.Root().ActiveFocusID()
	}
	return visits
}

type focusMove struct {
	dir   ui.FocusDirection
	moved bool
	want  string
}

var focusDirectionNames = map[ui.FocusDirection]string{
	ui.FocusUp: "up", ui.FocusDown: "down", ui.FocusLeft: "left", ui.FocusRight: "right",
}

// focusExpectMoves applies each spatial move in turn, checking its result and where focus lands.
func focusExpectMoves(t *testing.T, h *utils.Harness, moves []focusMove) {
	t.Helper()
	for i, m := range moves {
		from := h.Root().ActiveFocusID()
		moved := h.Root().MoveFocus(m.dir)
		if got := h.Root().ActiveFocusID(); moved != m.moved || got != m.want {
			t.Fatalf("move %d (%s from %q) returned %v and focused %q, want %v and %q",
				i+1, focusDirectionNames[m.dir], from, moved, got, m.moved, m.want)
		}
	}
}
