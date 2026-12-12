package matrix_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestEachMouseActionRunsItsOwnHandlers(t *testing.T) {
	at := func(button ui.MouseButton, action ui.MouseAction) ui.MouseEvent {
		return ui.MouseEvent{X: 1, Y: 0, Button: button, Action: action}
	}
	walk := func(kind string) string {
		return fmt.Sprintf("outer:%[1]s-capture,inner:%[1]s-capture,inner:%[1]s,outer:%[1]s", kind)
	}
	cases := []struct {
		name string
		ev   ui.MouseEvent
		want string
	}{
		{"left press", at(ui.MouseLeft, ui.MousePress), walk("down") + "," + walk("click")},
		{"right press", at(ui.MouseRight, ui.MousePress), walk("down")},
		{"middle press", at(ui.MouseMiddle, ui.MousePress), walk("down")},
		{"release", at(ui.MouseLeft, ui.MouseRelease), walk("up")},
		{"move", at(ui.MouseNone, ui.MouseMove), walk("move")},
		{"drag", at(ui.MouseLeft, ui.MouseDrag), walk("move")},
		{"wheel up", at(ui.MouseNone, ui.MouseWheelUp), walk("wheel")},
		{"wheel down", at(ui.MouseNone, ui.MouseWheelDown), walk("wheel")},
		{"wheel left", at(ui.MouseNone, ui.MouseWheelLeft), walk("wheel")},
		{"wheel right", at(ui.MouseNone, ui.MouseWheelRight), walk("wheel")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var tr dispatchTrace
			h := utils.Render(t, ui.Box(dispatchMouseProps(&tr, "outer", ui.Style{}),
				ui.Box(dispatchMouseProps(&tr, "inner", ui.Style{Width: ui.Cells(4), Height: ui.Cells(1)})),
			), utils.WithSize(10, 2))
			h.Dispatch(tc.ev)
			tr.expect(t, "a "+tc.name, tc.want)
		})
	}
}

func TestClickWalksCaptureDownToTheTargetAndBubblesBackUp(t *testing.T) {
	refs := dispatchRefs("outer", "mid", "leaf")
	var names map[*ui.HostNode]string
	var visits []string
	visit := func(name string) func(*ui.MouseEvent) {
		return func(ev *ui.MouseEvent) {
			visits = append(visits, fmt.Sprintf("%s %s current=%s target=%s",
				name, dispatchPhaseNames[ev.Phase], names[ev.CurrentTarget], names[ev.Target]))
		}
	}
	h := utils.Render(t, ui.Box(ui.Props{Ref: refs["outer"], OnClickCapture: visit("outer-capture"), OnClick: visit("outer")},
		ui.Box(ui.Props{Ref: refs["mid"], OnClickCapture: visit("mid-capture"), OnClick: visit("mid")},
			ui.Box(ui.Props{
				Ref:            refs["leaf"],
				Style:          ui.Style{Width: ui.Cells(4), Height: ui.Cells(1)},
				OnClickCapture: visit("leaf-capture"),
				OnClick:        visit("leaf"),
			}),
		),
	), utils.WithSize(10, 2))
	names = dispatchNodeNames(refs)

	h.Click(1, 0)
	want := []string{
		"outer-capture capture current=outer target=leaf",
		"mid-capture capture current=mid target=leaf",
		"leaf-capture target current=leaf target=leaf",
		"leaf target current=leaf target=leaf",
		"mid bubble current=mid target=leaf",
		"outer bubble current=outer target=leaf",
	}
	if got := strings.Join(visits, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("a click ran\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}

func TestMouseEventLocalCoordinatesAreRelativeToTheCurrentTargetsContentBox(t *testing.T) {
	var got []string
	local := func(name string) func(*ui.MouseEvent) {
		return func(ev *ui.MouseEvent) {
			got = append(got, fmt.Sprintf("%s at (%d,%d) local (%d,%d)", name, ev.X, ev.Y, ev.LocalX, ev.LocalY))
		}
	}
	h := utils.Render(t, ui.Box(ui.Props{Style: ui.Style{Padding: ui.PadXY(3, 1)}, OnClickCapture: local("outer"), OnClick: local("outer")},
		ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(6), Height: ui.Cells(3), Padding: ui.Pad(1)}, OnClick: local("inner")}),
	), utils.WithSize(20, 6))

	h.Click(5, 2)
	// The outer content box starts at (3,1); the inner border box starts there and its content box at (4,2).
	want := "outer at (5,2) local (2,1),inner at (5,2) local (1,0),outer at (5,2) local (2,1)"
	if s := strings.Join(got, ","); s != want {
		t.Fatalf("click handlers saw %q, want %q", s, want)
	}
}

func TestStopPropagationEndsTheClickWalkInEveryPhase(t *testing.T) {
	cases := []struct {
		phase, stopIn, want string
	}{
		{"capture", "outer-capture", "outer-capture"},
		{"target", "inner", "outer-capture,mid-capture,inner"},
		{"bubble", "mid", "outer-capture,mid-capture,inner,mid"},
	}
	for _, tc := range cases {
		t.Run(tc.phase, func(t *testing.T) {
			var tr dispatchTrace
			handler := func(name string) func(*ui.MouseEvent) {
				return func(ev *ui.MouseEvent) {
					tr.add(name)
					if name == tc.stopIn {
						ev.StopPropagation()
					}
				}
			}
			h := utils.Render(t, ui.Box(ui.Props{OnClickCapture: handler("outer-capture"), OnClick: handler("outer")},
				ui.Box(ui.Props{OnClickCapture: handler("mid-capture"), OnClick: handler("mid")},
					ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(1)}, OnClick: handler("inner")}),
				),
			), utils.WithSize(10, 2))
			h.Click(1, 0)
			tr.expect(t, "stopping propagation in "+tc.stopIn, tc.want)
		})
	}
}

func TestHitTestingSkipsPointerNoneNodesButNotTheirChildren(t *testing.T) {
	cases := []struct {
		name string
		x, y int
		want string
	}{
		{"a click on the pass-through node lands on the node below", 10, 5, "root target=root"},
		{"a click on its child lands on the child and bubbles through it", 2, 1, "child target=child local=(2,1),ghost"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			refs := dispatchRefs("root", "ghost", "child")
			var names map[*ui.HostNode]string
			var tr dispatchTrace
			h := utils.Render(t, ui.Box(ui.Props{
				Ref:     refs["root"],
				Style:   ui.Style{Width: ui.Cells(40), Height: ui.Cells(20)},
				OnClick: func(ev *ui.MouseEvent) { tr.add("root target=" + names[ev.Target]) },
			},
				ui.Box(ui.Props{
					Ref:   refs["ghost"],
					Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(10), PointerEvents: ui.PointerNone},
					OnClick: func(ev *ui.MouseEvent) {
						tr.add("ghost")
						ev.StopPropagation()
					},
				},
					ui.Box(ui.Props{
						Ref:   refs["child"],
						Style: ui.Style{Width: ui.Cells(5), Height: ui.Cells(3)},
						OnClick: func(ev *ui.MouseEvent) {
							tr.add(fmt.Sprintf("child target=%s local=(%d,%d)", names[ev.Target], ev.LocalX, ev.LocalY))
						},
					}),
				),
			), utils.WithSize(40, 20))
			names = dispatchNodeNames(refs)
			h.Click(tc.x, tc.y)
			tr.expect(t, fmt.Sprintf("a click at (%d,%d)", tc.x, tc.y), tc.want)
		})
	}
}

func TestHitTestingPrefersTheHigherZIndexAmongOverlappingSiblings(t *testing.T) {
	cases := []struct {
		name          string
		firstZ, lastZ int
		want          string
	}{
		{"without z-index the later sibling is on top", 0, 0, "last"},
		{"a higher z-index puts the earlier sibling on top", 5, 0, "first"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var tr dispatchTrace
			layer := func(name string, z int) ui.Node {
				return ui.Box(ui.Props{
					Style: ui.Style{
						Position: ui.PositionAbsolute, Left: ui.Int(0), Top: ui.Int(0),
						Width: ui.Cells(4), Height: ui.Cells(2), ZIndex: z,
					},
					OnClick: tr.mouse(name),
				})
			}
			h := utils.Render(t, ui.Box(ui.Props{}, layer("first", tc.firstZ), layer("last", tc.lastZ)), utils.WithSize(10, 4))
			h.Click(1, 1)
			tr.expect(t, "a click on the overlap", tc.want)
		})
	}
}

func TestHitTestingChecksPortalsInZIndexOrderBeforeTheMainTree(t *testing.T) {
	var tr dispatchTrace
	sized := func(name string, w, h int) ui.Node {
		return ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(w), Height: ui.Cells(h)}, OnClick: tr.mouse(name)})
	}
	h := utils.Render(t, ui.Box(ui.Props{Style: ui.Style{FlexGrow: 1}, OnClick: tr.mouse("main")},
		ui.Portal(ui.PortalProps{ZIndex: 20}, sized("high", 4, 2)),
		ui.Portal(ui.PortalProps{ZIndex: 10}, sized("low", 8, 4)),
	), utils.WithSize(20, 8))

	for _, click := range []struct {
		x, y int
		want string
	}{
		{1, 1, "high"},
		{6, 3, "low"},
		{12, 6, "main"},
	} {
		h.Click(click.x, click.y)
		tr.expect(t, fmt.Sprintf("a click at (%d,%d)", click.x, click.y), click.want)
	}
}

func TestClicksReachChildrenThatOverflowTheirParent(t *testing.T) {
	cases := []struct {
		name   string
		parent ui.Style
		want   string
	}{
		{"a parent with visible overflow", ui.Style{}, "child,page"},
		{"a parent that hides overflow", ui.Style{Overflow: ui.OverflowHidden}, "page"},
		{"an opaque layer", ui.Style{Layer: true}, "page"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var tr dispatchTrace
			parent := tc.parent
			parent.Width, parent.Height = ui.Cells(2), ui.Cells(1)
			h := utils.Render(t, ui.Box(ui.Props{Style: ui.Style{FlexGrow: 1}, OnClick: tr.mouse("page")},
				ui.Box(ui.Props{Style: parent},
					ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(6), Height: ui.Cells(1)}, OnClick: tr.mouse("child")}),
				),
			), utils.WithSize(10, 2))
			h.Click(4, 0)
			tr.expect(t, "a click on the part of the child outside its 2-cell parent", tc.want)
		})
	}
}

func TestClickOnAScrollportBorderMissesTheContentScrolledBeneathIt(t *testing.T) {
	var tr dispatchTrace
	h := utils.Render(t, ui.Box(ui.Props{
		Style:   ui.Style{Width: ui.Cells(8), Height: ui.Cells(4), Border: ui.BorderSingle, Overflow: ui.OverflowScroll},
		ScrollY: 1,
		OnClick: tr.mouse("scrollport"),
	},
		ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(6), Height: ui.Cells(4), NoShrink: true}, OnClick: tr.mouse("content")}),
	), utils.WithSize(10, 5))
	h.Click(2, 0)
	tr.expect(t, "a click on the top border, which the content has scrolled under", "scrollport")
	h.Click(2, 1)
	tr.expect(t, "a click on the first visible row of the content", "content,scrollport")
}

func TestEnterAndLeaveFireOnlyBelowTheCommonAncestor(t *testing.T) {
	var tr dispatchTrace
	hover := func(name string, st ui.Style, children ...ui.Node) ui.Node {
		return ui.Box(ui.Props{Style: st, OnMouseEnter: tr.mouse("enter:" + name), OnMouseLeave: tr.mouse("leave:" + name)}, children...)
	}
	cell := ui.Style{Width: ui.Cells(10), Height: ui.Cells(1)}
	h := utils.Render(t, ui.Row(ui.Props{Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(2)}, OnMouseEnter: tr.mouse("enter:row"), OnMouseLeave: tr.mouse("leave:row")},
		hover("a", ui.Style{Width: ui.Cells(10)}, hover("a1", cell), hover("a2", cell)),
		hover("b", ui.Style{Width: ui.Cells(10)}, hover("b1", cell)),
	), utils.WithSize(30, 6))

	steps := []struct {
		x, y int
		want string
	}{
		{1, 0, "enter:row,enter:a,enter:a1"},
		{2, 0, ""},
		{1, 1, "leave:a1,enter:a2"},
		{11, 0, "leave:a2,leave:a,enter:b,enter:b1"},
		{25, 4, "leave:b1,leave:b,leave:row"},
	}
	for _, st := range steps {
		h.MoveMouse(st.x, st.y)
		tr.expect(t, fmt.Sprintf("moving to (%d,%d)", st.x, st.y), st.want)
	}
}

func TestHoverEventsTargetTheNodeEnteredOrLeft(t *testing.T) {
	refs := dispatchRefs("outer", "inner")
	var names map[*ui.HostNode]string
	var got []string
	record := func(name string) func(*ui.MouseEvent) {
		return func(ev *ui.MouseEvent) {
			got = append(got, fmt.Sprintf("%s %s current=%s target=%s local=(%d,%d)",
				name, dispatchPhaseNames[ev.Phase], names[ev.CurrentTarget], names[ev.Target], ev.LocalX, ev.LocalY))
		}
	}
	h := utils.Render(t, ui.Box(ui.Props{
		Ref:          refs["outer"],
		Style:        ui.Style{Width: ui.Cells(12), Height: ui.Cells(4), Padding: ui.PadXY(2, 1)},
		OnMouseEnter: record("enter-outer"),
		OnMouseLeave: record("leave-outer"),
	},
		ui.Box(ui.Props{
			Ref:          refs["inner"],
			Style:        ui.Style{Width: ui.Cells(4), Height: ui.Cells(2)},
			OnMouseEnter: record("enter-inner"),
			OnMouseLeave: record("leave-inner"),
		}),
	), utils.WithSize(20, 6))
	names = dispatchNodeNames(refs)

	h.MoveMouse(3, 1)
	h.MoveMouse(15, 5)
	want := []string{
		"enter-outer target current=outer target=outer local=(1,0)",
		"enter-inner target current=inner target=inner local=(1,0)",
		"leave-inner target current=inner target=inner local=(13,4)",
		"leave-outer target current=outer target=outer local=(13,4)",
	}
	if s := strings.Join(got, "\n"); s != strings.Join(want, "\n") {
		t.Fatalf("hover handlers saw\n%s\nwant\n%s", s, strings.Join(want, "\n"))
	}
}

func TestHoverPassesToTheNearestMountedAncestorWhenTheHoveredNodeUnmounts(t *testing.T) {
	var tr dispatchTrace
	var setShown func(bool)
	panel := ui.Component0(func(c *ui.Ctx) ui.Node {
		shown, set := ui.UseState(c, true)
		setShown = set
		var item ui.Node
		if shown {
			item = ui.Box(ui.Props{
				Style:        ui.Style{Width: ui.Cells(4), Height: ui.Cells(1)},
				OnMouseEnter: tr.mouse("enter:item"),
				OnMouseLeave: tr.mouse("leave:item"),
			})
		}
		return ui.Box(ui.Props{
			Style:        ui.Style{Width: ui.Cells(8), Height: ui.Cells(2)},
			OnMouseEnter: tr.mouse("enter:panel"),
			OnMouseLeave: tr.mouse("leave:panel"),
		}, item)
	})
	h := utils.Render(t, panel(), utils.WithSize(20, 4))
	h.MoveMouse(1, 0)
	tr.expect(t, "hovering the item", "enter:panel,enter:item")

	setShown(false)
	h.Flush()
	h.MoveMouse(2, 0)
	tr.expect(t, "moving over the spot the item was unmounted from", "")
	h.MoveMouse(15, 3)
	tr.expect(t, "moving off the panel", "leave:panel")
}

func TestDragKeepsSendingEventsToThePressedNodeUntilRelease(t *testing.T) {
	var tr dispatchTrace
	h := utils.Render(t, dispatchDragRow(&tr, true), utils.WithSize(30, 6))
	h.Dispatch(ui.MouseEvent{X: 1, Y: 1, Button: ui.MouseLeft, Action: ui.MousePress})
	tr.expect(t, "pressing on left", "enter:row,enter:left")

	h.Dispatch(ui.MouseEvent{X: 8, Y: 1, Button: ui.MouseLeft, Action: ui.MouseDrag})
	tr.expect(t, "dragging over right", "move:left@8")
	h.Dispatch(ui.MouseEvent{X: 8, Y: 1, Button: ui.MouseLeft, Action: ui.MouseRelease})
	tr.expect(t, "releasing over right", "up:left@8,leave:left,enter:right")
	h.Dispatch(ui.MouseEvent{X: 9, Y: 1, Button: ui.MouseLeft, Action: ui.MouseDrag})
	tr.expect(t, "dragging after the release", "move:right@9")
}

func TestOnlyALeftPressCapturesThePointer(t *testing.T) {
	var tr dispatchTrace
	h := utils.Render(t, dispatchDragRow(&tr, true), utils.WithSize(30, 6))
	h.Dispatch(ui.MouseEvent{X: 1, Y: 1, Button: ui.MouseRight, Action: ui.MousePress})
	tr.expect(t, "right-pressing on left", "enter:row,enter:left")

	h.Dispatch(ui.MouseEvent{X: 8, Y: 1, Button: ui.MouseRight, Action: ui.MouseDrag})
	tr.expect(t, "right-dragging over right", "leave:left,enter:right,move:right@8")
}

func TestUnmountingThePressedNodeMidDragReleasesThePointer(t *testing.T) {
	var tr dispatchTrace
	var setLeft func(bool)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		left, set := ui.UseState(c, true)
		setLeft = set
		return dispatchDragRow(&tr, left)
	})
	h := utils.Render(t, app(), utils.WithSize(30, 6))
	h.Dispatch(ui.MouseEvent{X: 1, Y: 1, Button: ui.MouseLeft, Action: ui.MousePress})
	tr.expect(t, "pressing on left", "enter:row,enter:left")

	setLeft(false)
	h.Flush()
	h.Dispatch(ui.MouseEvent{X: 8, Y: 1, Button: ui.MouseLeft, Action: ui.MouseDrag})
	tr.expect(t, "dragging over right after left unmounted", "enter:right,move:right@8")
	h.Dispatch(ui.MouseEvent{X: 8, Y: 1, Button: ui.MouseLeft, Action: ui.MouseRelease})
	tr.expect(t, "releasing over right", "up:right@8")
}

func TestPressingFocusesTheNearestFocusableAncestorWithAnID(t *testing.T) {
	cases := []struct {
		name string
		x, y int
		want string
	}{
		{"a focusable node", 4, 1, "card"},
		{"a plain child of a focusable node", 1, 0, "card"},
		{"a focusable node without an ID inside one with an ID", 1, 2, "outer"},
		{"a node with no focusable ancestor", 1, 4, "start"},
		{"a non-focusable node with an ID", 1, 6, "start"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sized := ui.Style{Width: ui.Cells(6), Height: ui.Cells(2)}
			h := utils.Render(t, ui.Col(ui.Props{},
				ui.Box(ui.Props{ID: "card", Focusable: true, Style: sized}, ui.Text("label")),
				ui.Box(ui.Props{ID: "outer", Focusable: true},
					ui.Box(ui.Props{Focusable: true, Style: sized}),
				),
				ui.Box(ui.Props{Style: sized}),
				ui.Box(ui.Props{ID: "named", Style: sized}),
				ui.Box(ui.Props{ID: "start", Focusable: true, Style: sized}),
			), utils.WithSize(20, 10))
			h.Root().SetFocus("start")
			h.Flush()
			h.Click(tc.x, tc.y)
			if got := h.Root().ActiveFocusID(); got != tc.want {
				t.Fatalf("pressing at (%d,%d) focused %q, want %q", tc.x, tc.y, got, tc.want)
			}
		})
	}
}

func TestKeyDownRunsCaptureAndBubbleAroundTheFocusedNode(t *testing.T) {
	refs := dispatchRefs("outer", "field")
	var names map[*ui.HostNode]string
	var visits []string
	visit := func(name string) func(*ui.KeyEvent) {
		return func(ev *ui.KeyEvent) {
			visits = append(visits, fmt.Sprintf("%s %s current=%s target=%s",
				name, dispatchPhaseNames[ev.Phase], names[ev.CurrentTarget], names[ev.Target]))
		}
	}
	h := utils.Render(t, ui.Col(ui.Props{Ref: refs["outer"], OnKeyDownCapture: visit("outer-capture"), OnKeyDown: visit("outer")},
		ui.Box(ui.Props{Ref: refs["field"], ID: "field", Focusable: true, OnKeyDownCapture: visit("field-capture"), OnKeyDown: visit("field")}),
		ui.Box(ui.Props{ID: "other", Focusable: true}),
	))
	names = dispatchNodeNames(refs)
	h.Root().SetFocus("field")
	h.Flush()

	h.Press("k")
	want := []string{
		"outer-capture capture current=outer target=field",
		"field-capture target current=field target=field",
		"field target current=field target=field",
		"outer bubble current=outer target=field",
	}
	if got := strings.Join(visits, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("a key press ran\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}

func TestKeyReleaseReachesOnlyKeyUpHandlers(t *testing.T) {
	var tr dispatchTrace
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseKey(c, tr.key("subscriber"))
		return ui.Col(dispatchKeyProps(&tr, "outer", ui.Props{}),
			ui.Box(dispatchKeyProps(&tr, "field", ui.Props{ID: "field", Focusable: true})),
			ui.Box(ui.Props{ID: "other", Focusable: true}),
		)
	})
	h := utils.Render(t, app())
	h.Root().SetFocus("field")
	h.Flush()

	h.ReleaseKey(ui.KeyTab)
	tr.expect(t, "releasing Tab", "outer:up-capture,field:up-capture,field:up,outer:up")
	if got := h.Root().ActiveFocusID(); got != "field" {
		t.Fatalf("releasing Tab moved focus to %q", got)
	}
	h.Press("tab")
	tr.expect(t, "pressing Tab", "outer:down-capture,field:down-capture,field:down,outer:down,subscriber")
}

func TestFocusedNodeHandlesKeysBeforeUseKeySubscribers(t *testing.T) {
	var tr dispatchTrace
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseKey(c, tr.key("subscriber"))
		return ui.Box(ui.Props{ID: "f", Focusable: true, OnKeyDown: tr.key("node")})
	})
	h := utils.Render(t, app())
	h.Root().SetFocus("f")
	h.Flush()
	h.Press("x")
	tr.expect(t, "typing x", "node,subscriber")
}

func TestKeysReachUseKeySubscribersWhenNothingIsFocused(t *testing.T) {
	var targets []*ui.HostNode
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseKey(c, func(ev *ui.KeyEvent) { targets = append(targets, ev.Target) })
		return ui.Box(ui.Props{ID: "f", Focusable: true, OnKeyDown: func(*ui.KeyEvent) { t.Error("an unfocused node received a key") }})
	})
	h := utils.Render(t, app())
	h.Press("x")
	if len(targets) != 1 || targets[0] != nil {
		t.Fatalf("the subscriber saw targets %v, want one key with no target", targets)
	}
}

func TestStopPropagationHidesTheKeyFromLaterHandlersSubscribersAndTab(t *testing.T) {
	cases := []struct {
		stopIn, want, wantFocus string
	}{
		{"nowhere", "outer-capture,field,outer,newer-subscriber,older-subscriber", "other"},
		{"outer-capture", "outer-capture", "field"},
		{"field", "outer-capture,field", "field"},
		{"outer", "outer-capture,field,outer", "field"},
		{"newer-subscriber", "outer-capture,field,outer,newer-subscriber", "field"},
	}
	for _, tc := range cases {
		t.Run("stopped in "+tc.stopIn, func(t *testing.T) {
			var tr dispatchTrace
			handler := func(name string) func(*ui.KeyEvent) {
				return func(ev *ui.KeyEvent) {
					tr.add(name)
					if name == tc.stopIn {
						ev.StopPropagation()
					}
				}
			}
			older := ui.Component0(func(c *ui.Ctx) ui.Node {
				ui.UseKey(c, handler("older-subscriber"))
				return ui.Box(ui.Props{ID: "field", Focusable: true, OnKeyDown: handler("field")})
			})
			app := ui.Component0(func(c *ui.Ctx) ui.Node {
				ui.UseKey(c, handler("newer-subscriber"))
				return ui.Col(ui.Props{OnKeyDownCapture: handler("outer-capture"), OnKeyDown: handler("outer")},
					older(),
					ui.Box(ui.Props{ID: "other", Focusable: true}),
				)
			})
			h := utils.Render(t, app())
			h.Root().SetFocus("field")
			h.Flush()

			h.Press("tab")
			tr.expect(t, "Tab stopped in "+tc.stopIn, tc.want)
			if got := h.Root().ActiveFocusID(); got != tc.wantFocus {
				t.Fatalf("after Tab stopped in %s focus is on %q, want %q", tc.stopIn, got, tc.wantFocus)
			}
		})
	}
}

func TestPreventDefaultKeepsTabFromMovingFocus(t *testing.T) {
	cases := []struct {
		name, key, preventIn, want string
	}{
		{"tab", "tab", "", "c"},
		{"shift+tab", "shift+tab", "", "a"},
		{"tab prevented by the focused node", "tab", "node", "b"},
		{"shift+tab prevented by the focused node", "shift+tab", "node", "b"},
		{"tab prevented by a UseKey subscriber", "tab", "subscriber", "b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sawPrevented bool
			app := ui.Component0(func(c *ui.Ctx) ui.Node {
				ui.UseKey(c, func(ev *ui.KeyEvent) {
					if tc.preventIn == "subscriber" {
						ev.PreventDefault()
					}
					sawPrevented = ev.DefaultPrevented()
				})
				return ui.Col(ui.Props{},
					ui.Box(ui.Props{ID: "a", Focusable: true}),
					ui.Box(ui.Props{ID: "b", Focusable: true, OnKeyDown: func(ev *ui.KeyEvent) {
						if tc.preventIn == "node" {
							ev.PreventDefault()
						}
					}}),
					ui.Box(ui.Props{ID: "c", Focusable: true}),
				)
			})
			h := utils.Render(t, app())
			h.Root().SetFocus("b")
			h.Flush()

			h.Press(tc.key)
			if got := h.Root().ActiveFocusID(); got != tc.want {
				t.Fatalf("after %s focus is on %q, want %q", tc.key, got, tc.want)
			}
			if prevented := tc.preventIn != ""; sawPrevented != prevented {
				t.Fatalf("the subscriber saw DefaultPrevented() = %v, want %v", sawPrevented, prevented)
			}
		})
	}
}

func TestFocusEventsRunCaptureAndBubbleWithTheRelatedTarget(t *testing.T) {
	refs := dispatchRefs("outer", "a", "b")
	var names map[*ui.HostNode]string
	var visits []string
	visit := func(name string) func(*ui.FocusEvent) {
		return func(ev *ui.FocusEvent) {
			visits = append(visits, fmt.Sprintf("%s %s current=%s target=%s related=%s",
				name, dispatchPhaseNames[ev.Phase], names[ev.CurrentTarget], names[ev.Target], names[ev.RelatedTarget]))
		}
	}
	focusable := func(id string) ui.Node {
		return ui.Box(ui.Props{
			Ref: refs[id], ID: id, Focusable: true,
			OnFocusCapture: visit(id + ":focus-capture"), OnFocus: visit(id + ":focus"),
			OnBlurCapture: visit(id + ":blur-capture"), OnBlur: visit(id + ":blur"),
		})
	}
	h := utils.Render(t, ui.Col(ui.Props{
		Ref:            refs["outer"],
		OnFocusCapture: visit("outer:focus-capture"), OnFocus: visit("outer:focus"),
		OnBlurCapture: visit("outer:blur-capture"), OnBlur: visit("outer:blur"),
	}, focusable("a"), focusable("b")))
	names = dispatchNodeNames(refs)

	h.Root().SetFocus("a")
	h.Flush()
	h.Root().SetFocus("b")
	h.Flush()
	want := []string{
		"outer:focus-capture capture current=outer target=a related=",
		"a:focus-capture target current=a target=a related=",
		"a:focus target current=a target=a related=",
		"outer:focus bubble current=outer target=a related=",
		"outer:blur-capture capture current=outer target=a related=b",
		"a:blur-capture target current=a target=a related=b",
		"a:blur target current=a target=a related=b",
		"outer:blur bubble current=outer target=a related=b",
		"outer:focus-capture capture current=outer target=b related=a",
		"b:focus-capture target current=b target=b related=a",
		"b:focus target current=b target=b related=a",
		"outer:focus bubble current=outer target=b related=a",
	}
	if got := strings.Join(visits, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("moving focus a -> b ran\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}

func TestStopPropagationInBlurCaptureSkipsTheBlurredNode(t *testing.T) {
	var tr dispatchTrace
	h := utils.Render(t, ui.Col(ui.Props{
		OnBlurCapture: func(ev *ui.FocusEvent) {
			tr.add("outer:blur-capture")
			ev.StopPropagation()
		},
		OnBlur: tr.focus("outer:blur"),
	},
		ui.Box(ui.Props{ID: "a", Focusable: true, OnBlur: tr.focus("a:blur")}),
		ui.Box(ui.Props{ID: "b", Focusable: true, OnFocus: tr.focus("b:focus")}),
	))
	h.Root().SetFocus("a")
	h.Flush()
	h.Root().SetFocus("b")
	h.Flush()
	tr.expect(t, "moving focus a -> b", "outer:blur-capture,b:focus")
}

func TestFocusMovedOffAMissingElementFiresFocusOnItsReplacement(t *testing.T) {
	var tr dispatchTrace
	h := utils.Render(t, ui.Box(ui.Props{
		ID: "first", Focusable: true, Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(1)},
		OnFocus: tr.focus("first:focus"),
	}))
	h.Root().SetFocus("closed-with-the-dialog")
	h.Flush()
	tr.expect(t, "focusing an element that is not mounted", "first:focus")
}

func TestFocusingTheFocusedElementAgainFiresNoFocusEvents(t *testing.T) {
	var tr dispatchTrace
	h := utils.Render(t, ui.Box(ui.Props{
		ID: "a", Focusable: true, Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(1)},
		OnFocus: tr.focus("a:focus"), OnBlur: tr.focus("a:blur"),
	}))
	h.Root().SetFocus("a")
	h.Flush()
	tr.expect(t, "focusing a", "a:focus")
	h.Root().SetFocus("a")
	h.Flush()
	h.Click(0, 0)
	tr.expect(t, "focusing a again", "")
}

func TestPasteRunsCaptureAndBubbleAroundTheFocusedNode(t *testing.T) {
	var tr dispatchTrace
	h := utils.Render(t, ui.Box(ui.Props{OnPasteCapture: tr.paste("outer-capture"), OnPaste: tr.paste("outer")},
		ui.Box(ui.Props{ID: "field", Focusable: true, OnPaste: tr.paste("field")}),
		ui.Box(ui.Props{OnPaste: tr.paste("sibling")}),
	))
	h.Root().SetFocus("field")
	h.Flush()
	h.Paste("hi")
	tr.expect(t, `pasting "hi"`, "outer-capture:hi,field:hi,outer:hi")
}

func TestPasteBubblesFromAFocusedNodeWithoutAHandlerToItsAncestors(t *testing.T) {
	refs := dispatchRefs("field")
	var names map[*ui.HostNode]string
	var tr dispatchTrace
	target := func(name string) func(*ui.PasteEvent) {
		return func(ev *ui.PasteEvent) { tr.add(name + " target=" + names[ev.Target]) }
	}
	h := utils.Render(t, ui.Box(ui.Props{OnPaste: target("outer")},
		ui.Box(ui.Props{OnPaste: target("panel")},
			ui.Box(ui.Props{Ref: refs["field"], ID: "field", Focusable: true}),
		),
	))
	names = dispatchNodeNames(refs)
	h.Root().SetFocus("field")
	h.Flush()
	h.Paste("hi")
	tr.expect(t, "pasting into a field without a paste handler", "panel target=field,outer target=field")
}

func TestPasteWithNothingFocusedGoesToTheFirstTopLevelHandlerOfTheFocusScope(t *testing.T) {
	cases := []struct {
		name string
		tree func(tr *dispatchTrace) ui.Node
		want string
	}{
		{"the first of two top-level handlers", func(tr *dispatchTrace) ui.Node {
			return ui.Fragment(ui.Box(ui.Props{OnPaste: tr.paste("first")}), ui.Box(ui.Props{OnPaste: tr.paste("second")}))
		}, "first:hi"},
		{"not a nested handler", func(tr *dispatchTrace) ui.Node {
			return ui.Box(ui.Props{}, ui.Box(ui.Props{OnPaste: tr.paste("nested")}))
		}, ""},
		{"not a portal that does not trap focus", func(tr *dispatchTrace) ui.Node {
			return ui.Box(ui.Props{OnPaste: tr.paste("page")}, ui.Portal(ui.PortalProps{}, ui.Box(ui.Props{OnPaste: tr.paste("overlay")})))
		}, "page:hi"},
		{"the top-level handler inside an open trapping portal", func(tr *dispatchTrace) ui.Node {
			return ui.Box(ui.Props{OnPaste: tr.paste("page")}, ui.Portal(ui.PortalProps{FocusTrap: true}, ui.Box(ui.Props{OnPaste: tr.paste("dialog")})))
		}, "dialog:hi"},
		{"a host focus trap's own handler, bubbling out of the trap", func(tr *dispatchTrace) ui.Node {
			return ui.Box(ui.Props{OnPaste: tr.paste("page")}, ui.Box(ui.Props{FocusTrap: true, OnPaste: tr.paste("trap")}))
		}, "trap:hi,page:hi"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var tr dispatchTrace
			h := utils.Render(t, tc.tree(&tr))
			h.Paste("hi")
			tr.expect(t, "pasting with nothing focused", tc.want)
		})
	}
}

func TestHoveringANodeSendsItsMouseShape(t *testing.T) {
	shapes := []struct {
		name     string
		shape    ui.MouseShape
		css, x11 string
	}{
		{"default", ui.MouseShapeDefault, "default", "left_ptr"},
		{"pointer", ui.MouseShapePointer, "pointer", "hand2"},
		{"text", ui.MouseShapeText, "text", "xterm"},
		{"crosshair", ui.MouseShapeCrosshair, "crosshair", "crosshair"},
		{"move", ui.MouseShapeMove, "move", "fleur"},
		{"grab", ui.MouseShapeGrab, "grab", "hand1"},
		{"grabbing", ui.MouseShapeGrabbing, "grabbing", "hand1"},
		{"ew-resize", ui.MouseShapeResizeEW, "ew-resize", "sb_h_double_arrow"},
		{"ns-resize", ui.MouseShapeResizeNS, "ns-resize", "sb_v_double_arrow"},
		{"not-allowed", ui.MouseShapeNotAllowed, "not-allowed", "X_cursor"},
		{"wait", ui.MouseShapeWait, "wait", "watch"},
		{"progress", ui.MouseShapeProgress, "progress", "watch"},
		{"help", ui.MouseShapeHelp, "help", "question_arrow"},
		{"unknown", ui.MouseShape(200), "", "xterm"},
	}
	for _, sh := range shapes {
		for _, term := range dispatchShapeTerminals {
			want := sh.css
			if term.x11 {
				want = sh.x11
			}
			t.Run(term.name+"/"+sh.name, func(t *testing.T) {
				h := utils.Render(t, ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(1), MouseShape: sh.shape}}),
					utils.WithSize(10, 2), utils.WithCapabilities(term.caps))
				h.Terminal().TakeOutput()
				h.MoveMouse(1, 0)
				if got := dispatchOSC22s(h.Terminal().TakeOutput()); len(got) != 1 || got[0] != want {
					t.Fatalf("hovering a %v node on %s sent pointer names %q, want [%q]", sh.shape, term.name, got, want)
				}
			})
		}
	}
}

func TestLeavingAShapedNodeRestoresTheDefaultPointer(t *testing.T) {
	for _, term := range dispatchShapeTerminals {
		t.Run(term.name, func(t *testing.T) {
			h := utils.Render(t, dispatchShapedRow(), utils.WithSize(20, 2), utils.WithCapabilities(term.caps))
			h.MoveMouse(1, 0)
			h.Terminal().TakeOutput()
			h.MoveMouse(15, 0)
			if got := dispatchOSC22s(h.Terminal().TakeOutput()); len(got) != 1 || got[0] != term.reset {
				t.Fatalf("leaving the shaped node on %s sent pointer names %q, want [%q]", term.name, got, term.reset)
			}
		})
	}
}

func TestMouseShapeComesFromTheNearestAncestorThatSetsOne(t *testing.T) {
	h := utils.Render(t, ui.Box(ui.Props{Style: ui.Style{MouseShape: ui.MouseShapeText}},
		ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(1)}}),
		ui.Box(ui.Props{Style: ui.Style{MouseShape: ui.MouseShapePointer}},
			ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(1)}}),
		),
	), utils.WithSize(10, 3), utils.WithCapabilities(dispatchKittyCaps))
	h.Terminal().TakeOutput()
	h.MoveMouse(1, 0)
	h.MoveMouse(1, 1)
	if got := dispatchOSC22s(h.Terminal().TakeOutput()); strings.Join(got, ",") != "text,pointer" {
		t.Fatalf("hovering the two leaves sent pointer names %q, want [text pointer]", got)
	}
}

func TestMouseShapeIsSentOnlyWhenItChanges(t *testing.T) {
	h := utils.Render(t, dispatchShapedRow(), utils.WithSize(20, 2), utils.WithCapabilities(dispatchKittyCaps))
	h.MoveMouse(1, 0)
	h.Terminal().TakeOutput()
	h.MoveMouse(2, 0)
	h.MoveMouse(5, 0)
	if got := dispatchOSC22s(h.Terminal().TakeOutput()); len(got) != 0 {
		t.Fatalf("moving between nodes with the same shape sent pointer names %q", got)
	}
}

func TestMouseShapeIsNotSentWithoutTerminalSupport(t *testing.T) {
	h := utils.Render(t, dispatchShapedRow(), utils.WithSize(20, 2), utils.WithCapabilities(ui.Capabilities{TerminalName: "kitty(0.35.2)"}))
	h.MoveMouse(1, 0)
	h.MoveMouse(15, 0)
	if got := dispatchOSC22s(h.Terminal().Output()); len(got) != 0 {
		t.Fatalf("a terminal without mouse-shape support was sent pointer names %q", got)
	}
}

func TestDragKeepsTheMouseShapeOfThePressedNode(t *testing.T) {
	h := utils.Render(t, ui.Row(ui.Props{},
		ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(1), MouseShape: ui.MouseShapeGrabbing}}),
		ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(1), MouseShape: ui.MouseShapePointer}}),
	), utils.WithSize(20, 2), utils.WithCapabilities(dispatchKittyCaps))
	h.Terminal().TakeOutput()
	h.Dispatch(ui.MouseEvent{X: 1, Y: 0, Button: ui.MouseLeft, Action: ui.MousePress})
	h.Dispatch(ui.MouseEvent{X: 5, Y: 0, Button: ui.MouseLeft, Action: ui.MouseDrag})
	if got := dispatchOSC22s(h.Terminal().TakeOutput()); strings.Join(got, ",") != "grabbing" {
		t.Fatalf("pressing and dragging onto a pointer node sent pointer names %q, want [grabbing]", got)
	}
	h.Dispatch(ui.MouseEvent{X: 5, Y: 0, Button: ui.MouseLeft, Action: ui.MouseRelease})
	if got := dispatchOSC22s(h.Terminal().TakeOutput()); strings.Join(got, ",") != "pointer" {
		t.Fatalf("releasing over the pointer node sent pointer names %q, want [pointer]", got)
	}
}

func TestHoveringTruncatedTextRevealsTheFullTextAfterADelay(t *testing.T) {
	h := utils.Render(t, dispatchTooltipApp(), utils.WithSize(30, 8))
	h.MoveMouse(1, 0)
	h.Advance(199 * time.Millisecond)
	if h.Contains("Full Text") {
		t.Fatalf("the overflow tooltip appeared before its delay:\n%s", h.PlainText())
	}
	h.Advance(time.Millisecond)
	h.ExpectText("╭─ Full Text ─")
	h.ExpectText("│ truncated-long-text │")
}

func TestOverflowTooltipCloses(t *testing.T) {
	cases := []struct {
		name string
		act  func(h *utils.Harness)
	}{
		{"on a key press", func(h *utils.Harness) { h.Press("x") }},
		{"when the pointer leaves the text", func(h *utils.Harness) { h.MoveMouse(1, 1) }},
		{"on a mouse press", func(h *utils.Harness) { h.Click(1, 0) }},
		{"on a drag", func(h *utils.Harness) {
			h.Dispatch(ui.MouseEvent{X: 1, Y: 0, Button: ui.MouseLeft, Action: ui.MouseDrag})
		}},
		{"on the wheel", func(h *utils.Harness) { h.Wheel(1, 0, ui.MouseWheelDown) }},
		{"on a resize", func(h *utils.Harness) { h.Resize(32, 8) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := utils.Render(t, dispatchTooltipApp(), utils.WithSize(30, 8))
			h.MoveMouse(1, 0)
			h.Advance(200 * time.Millisecond)
			h.ExpectText("Full Text")
			tc.act(h)
			if h.Contains("Full Text") {
				t.Fatalf("the overflow tooltip stayed open %s:\n%s", tc.name, h.PlainText())
			}
		})
	}
}

func TestLeavingTruncatedTextBeforeTheDelayCancelsTheTooltip(t *testing.T) {
	h := utils.Render(t, dispatchTooltipApp(), utils.WithSize(30, 8))
	h.MoveMouse(1, 0)
	h.Advance(100 * time.Millisecond)
	h.MoveMouse(1, 1)
	h.Advance(time.Second)
	if h.Contains("Full Text") {
		t.Fatalf("the overflow tooltip appeared after the pointer left the text:\n%s", h.PlainText())
	}
}

func TestMovingAcrossTheSameTruncatedTextKeepsTheTooltipDelay(t *testing.T) {
	h := utils.Render(t, dispatchTooltipApp(), utils.WithSize(30, 8))
	h.MoveMouse(0, 0)
	h.Advance(150 * time.Millisecond)
	h.MoveMouse(2, 0)
	h.Advance(50 * time.Millisecond)
	h.ExpectText("Full Text")
}

func TestTruncatedTextThatIgnoresThePointerStillGetsItsTooltip(t *testing.T) {
	h := utils.Render(t, ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(6)}},
		ui.Text("truncated-long-text", ui.Style{Width: ui.Cells(4), TextWrap: ui.WrapTruncate, PointerEvents: ui.PointerNone}),
	), utils.WithSize(30, 8))
	h.MoveMouse(1, 0)
	h.Advance(200 * time.Millisecond)
	h.ExpectText("│ truncated-long-text │")
}

func TestTextThatFitsHasNoOverflowTooltip(t *testing.T) {
	h := utils.Render(t, dispatchTooltipApp(), utils.WithSize(30, 8))
	h.MoveMouse(1, 1)
	h.Advance(time.Second)
	if h.Contains("Full Text") {
		t.Fatalf("hovering text that fits opened an overflow tooltip:\n%s", h.PlainText())
	}
}

func TestWithoutOverflowTooltipsDisablesTheTooltip(t *testing.T) {
	h := utils.Render(t, dispatchTooltipApp(), utils.WithSize(30, 8), utils.WithRootOptions(ui.WithoutOverflowTooltips()))
	h.MoveMouse(1, 0)
	h.Advance(time.Second)
	if h.Contains("Full Text") {
		t.Fatalf("WithoutOverflowTooltips still opened the tooltip:\n%s", h.PlainText())
	}
}

// dispatchTrace records, in order, which event handlers ran.
type dispatchTrace struct{ entries []string }

func (tr *dispatchTrace) add(entry string) { tr.entries = append(tr.entries, entry) }

func (tr *dispatchTrace) mouse(name string) func(*ui.MouseEvent) {
	return func(*ui.MouseEvent) { tr.add(name) }
}

func (tr *dispatchTrace) key(name string) func(*ui.KeyEvent) {
	return func(*ui.KeyEvent) { tr.add(name) }
}

func (tr *dispatchTrace) focus(name string) func(*ui.FocusEvent) {
	return func(*ui.FocusEvent) { tr.add(name) }
}

func (tr *dispatchTrace) paste(name string) func(*ui.PasteEvent) {
	return func(ev *ui.PasteEvent) { tr.add(name + ":" + ev.Text) }
}

// expect fails the test unless the handlers recorded since the last call ran in order want
// (comma-separated), then starts a new recording.
func (tr *dispatchTrace) expect(t *testing.T, after, want string) {
	t.Helper()
	got := strings.Join(tr.entries, ",")
	tr.entries = nil
	if got != want {
		t.Fatalf("after %s the handlers ran %q, want %q", after, got, want)
	}
}

var dispatchPhaseNames = map[ui.EventPhase]string{
	ui.PhaseNone:    "none",
	ui.PhaseCapture: "capture",
	ui.PhaseTarget:  "target",
	ui.PhaseBubble:  "bubble",
}

func dispatchRefs(names ...string) map[string]*ui.Ref[*ui.HostNode] {
	refs := make(map[string]*ui.Ref[*ui.HostNode], len(names))
	for _, name := range names {
		refs[name] = &ui.Ref[*ui.HostNode]{}
	}
	return refs
}

// dispatchNodeNames maps each mounted node back to the name of the ref that holds it.
func dispatchNodeNames(refs map[string]*ui.Ref[*ui.HostNode]) map[*ui.HostNode]string {
	names := make(map[*ui.HostNode]string, len(refs))
	for name, ref := range refs {
		names[ref.Current] = name
	}
	return names
}

// dispatchMouseProps wires every mouse handler pair except enter/leave to tr under name.
func dispatchMouseProps(tr *dispatchTrace, name string, st ui.Style) ui.Props {
	return ui.Props{
		Style:              st,
		OnMouseDownCapture: tr.mouse(name + ":down-capture"),
		OnMouseDown:        tr.mouse(name + ":down"),
		OnClickCapture:     tr.mouse(name + ":click-capture"),
		OnClick:            tr.mouse(name + ":click"),
		OnMouseUpCapture:   tr.mouse(name + ":up-capture"),
		OnMouseUp:          tr.mouse(name + ":up"),
		OnMouseMoveCapture: tr.mouse(name + ":move-capture"),
		OnMouseMove:        tr.mouse(name + ":move"),
		OnWheelCapture:     tr.mouse(name + ":wheel-capture"),
		OnWheel:            tr.mouse(name + ":wheel"),
	}
}

// dispatchKeyProps adds every key handler pair, recorded under name, to p.
func dispatchKeyProps(tr *dispatchTrace, name string, p ui.Props) ui.Props {
	p.OnKeyDownCapture = tr.key(name + ":down-capture")
	p.OnKeyDown = tr.key(name + ":down")
	p.OnKeyUpCapture = tr.key(name + ":up-capture")
	p.OnKeyUp = tr.key(name + ":up")
	return p
}

// dispatchDragRow is a 20x4 row holding a 6x3 "left" box (an inert placeholder unless withLeft)
// and a 6x3 "right" box at column 7, recording hover changes, moves and releases with the
// pointer column.
func dispatchDragRow(tr *dispatchTrace, withLeft bool) ui.Node {
	pane := func(name string) ui.Node {
		at := func(kind string) func(*ui.MouseEvent) {
			return func(ev *ui.MouseEvent) { tr.add(fmt.Sprintf("%s:%s@%d", kind, name, ev.X)) }
		}
		return ui.Box(ui.Props{
			Key:          name,
			Style:        ui.Style{Width: ui.Cells(6), Height: ui.Cells(3)},
			OnMouseEnter: tr.mouse("enter:" + name),
			OnMouseLeave: tr.mouse("leave:" + name),
			OnMouseMove:  at("move"),
			OnMouseUp:    at("up"),
		})
	}
	var left ui.Node = ui.Box(ui.Props{Key: "placeholder", Style: ui.Style{Width: ui.Cells(6), Height: ui.Cells(3)}})
	if withLeft {
		left = pane("left")
	}
	return ui.Row(ui.Props{
		Style:        ui.Style{Width: ui.Cells(20), Height: ui.Cells(4), Gap: 1},
		OnMouseEnter: tr.mouse("enter:row"),
		OnMouseLeave: tr.mouse("leave:row"),
	}, left, pane("right"))
}

var dispatchKittyCaps = ui.Capabilities{MouseSGR: true, MouseShapes: true, TerminalName: "kitty(0.35.2)"}

// dispatchShapeTerminals are a terminal taking CSS pointer names and xterm, which takes X11 cursor
// names, keeps its current pointer when sent an empty name, and calls its stock pointer "xterm".
var dispatchShapeTerminals = []struct {
	name  string
	caps  ui.Capabilities
	x11   bool
	reset string
}{
	{"kitty", dispatchKittyCaps, false, ""},
	{"xterm", ui.Capabilities{MouseSGR: true, MouseShapes: true, TerminalName: "XTerm(411)"}, true, "xterm"},
}

// dispatchShapedRow is two adjacent 4x1 pointer-shaped boxes on a row with no shape.
func dispatchShapedRow() ui.Node {
	shaped := ui.Style{Width: ui.Cells(4), Height: ui.Cells(1), MouseShape: ui.MouseShapePointer}
	return ui.Row(ui.Props{}, ui.Box(ui.Props{Style: shaped}), ui.Box(ui.Props{Style: shaped}))
}

// dispatchOSC22s returns the pointer name of every OSC 22 (set mouse pointer) sequence in out.
func dispatchOSC22s(out string) []string {
	var names []string
	for {
		_, rest, ok := strings.Cut(out, "\x1b]22;")
		if !ok {
			return names
		}
		name, after, _ := strings.Cut(rest, "\x1b\\")
		names = append(names, name)
		out = after
	}
}

// dispatchTooltipApp shows a truncated text on row 0 and a text that fits on row 1.
func dispatchTooltipApp() ui.Node {
	return ui.Col(ui.Props{},
		ui.Text("truncated-long-text", ui.Style{Width: ui.Cells(4), TextWrap: ui.WrapTruncate}),
		ui.Text("fits"),
	)
}
