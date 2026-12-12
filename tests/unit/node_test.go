package matrix_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestNilHostNodeGettersReturnZeroValues(t *testing.T) {
	var n *ui.HostNode
	tests := []struct {
		getter string
		zero   bool
	}{
		{"ID", n.ID() == ""},
		{"Tag", n.Tag() == ""},
		{"Text", n.Text() == ""},
		{"Style", n.Style().Equal(ui.Style{})},
		{"Rect", n.Rect() == ui.Rect{}},
		{"ContentRect", n.ContentRect() == ui.Rect{}},
		{"ClipRect", n.ClipRect() == ui.Rect{}},
		{"ScrollX", n.ScrollX() == 0},
		{"ScrollY", n.ScrollY() == 0},
		{"ContentWidth", n.ContentWidth() == 0},
		{"ContentHeight", n.ContentHeight() == 0},
		{"MaxScrollX", n.MaxScrollX() == 0},
		{"MaxScrollY", n.MaxScrollY() == 0},
		{"Truncated", !n.Truncated()},
		{"Parent", n.Parent() == nil},
	}
	for _, tt := range tests {
		if !tt.zero {
			t.Errorf("(*HostNode)(nil).%s() did not return the zero value", tt.getter)
		}
	}
}

func TestHostNodeReportsItsIDTagAndParent(t *testing.T) {
	outer, inner, label := &ui.Ref[*ui.HostNode]{}, &ui.Ref[*ui.HostNode]{}, &ui.Ref[*ui.HostNode]{}
	utils.Render(t, ui.Box(ui.Props{ID: "outer", Ref: outer},
		ui.Row(ui.Props{ID: "inner", Ref: inner}, ui.TextProps("label", ui.Props{Ref: label})),
	))
	if outer.Current.ID() != "outer" || inner.Current.ID() != "inner" || label.Current.ID() != "" {
		t.Fatalf("IDs = %q, %q, %q; want outer, inner and none", outer.Current.ID(), inner.Current.ID(), label.Current.ID())
	}
	if label.Current.Parent() != inner.Current || inner.Current.Parent() != outer.Current {
		t.Fatal("Parent() does not follow the element nesting")
	}
	if label.Current.Tag() != "Text" || label.Current.Text() != "label" {
		t.Fatalf("text node: Tag() = %q, Text() = %q", label.Current.Tag(), label.Current.Text())
	}
	if inner.Current.Text() != "" {
		t.Fatalf("a box reports Text() = %q, want empty", inner.Current.Text())
	}
}

func TestHostNodeParentsEndAtTheirLayerRoot(t *testing.T) {
	top, inPortal := &ui.Ref[*ui.HostNode]{}, &ui.Ref[*ui.HostNode]{}
	utils.Render(t, ui.Col(ui.Props{Ref: top},
		ui.Text("main"),
		ui.Portal(ui.PortalProps{}, ui.Box(ui.Props{Ref: inPortal})),
	))
	tests := []struct {
		name    string
		node    *ui.HostNode
		rootTag string
	}{
		{name: "main tree", node: top.Current, rootTag: "Viewport"},
		{name: "portal", node: inPortal.Current, rootTag: "Portal"},
	}
	for _, tt := range tests {
		root := tt.node.Parent()
		if root.Tag() != tt.rootTag || root.Parent() != nil {
			t.Errorf("%s: the top element's parent is %q with parent %v, want the %s root with none", tt.name, root.Tag(), root.Parent(), tt.rootTag)
		}
	}
}

func TestHostNodeTagNamesTheElementKind(t *testing.T) {
	tests := []struct {
		name string
		el   func(ref *ui.Ref[*ui.HostNode]) ui.Node
		want string
	}{
		{name: "Box", el: func(r *ui.Ref[*ui.HostNode]) ui.Node { return ui.Box(ui.Props{Ref: r}) }, want: "Box"},
		{name: "Col", el: func(r *ui.Ref[*ui.HostNode]) ui.Node { return ui.Col(ui.Props{Ref: r}) }, want: "Box"},
		{name: "Row", el: func(r *ui.Ref[*ui.HostNode]) ui.Node { return ui.Row(ui.Props{Ref: r}) }, want: "Box"},
		{name: "Grid", el: func(r *ui.Ref[*ui.HostNode]) ui.Node { return ui.Grid(ui.Props{Ref: r}) }, want: "Box"},
		{name: "Spacer", el: func(r *ui.Ref[*ui.HostNode]) ui.Node {
			return ui.Row(ui.Props{}, ui.CloneElement(ui.Spacer(), ui.Props{Ref: r}))
		}, want: "Box"},
		{name: "TextProps", el: func(r *ui.Ref[*ui.HostNode]) ui.Node { return ui.TextProps("t", ui.Props{Ref: r}) }, want: "Text"},
		{name: "Canvas", el: func(r *ui.Ref[*ui.HostNode]) ui.Node { return ui.Canvas(nil, ui.Props{Ref: r}) }, want: "Canvas"},
		{name: "PixelCanvas", el: func(r *ui.Ref[*ui.HostNode]) ui.Node {
			return ui.PixelCanvas(ui.GraphicsAuto, nil, ui.Props{Ref: r})
		}, want: "Canvas"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ref := &ui.Ref[*ui.HostNode]{}
			utils.Render(t, tt.el(ref))
			if got := ref.Current.Tag(); got != tt.want {
				t.Fatalf("Tag() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestScrollContainerReportsItsScrollMetrics(t *testing.T) {
	scroller := &ui.Ref[*ui.HostNode]{}
	utils.Render(t, ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(6), Padding: ui.Pad(1)}},
		ui.Box(ui.Props{
			Ref:     scroller,
			ScrollX: 2,
			ScrollY: 3,
			Style:   ui.Style{Width: ui.Cells(10), Height: ui.Cells(3), Overflow: ui.OverflowScroll},
		},
			ui.Text("abcdefghijklmnop", ui.Style{Width: ui.Cells(4), TextWrap: ui.WrapTruncate}),
			ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(18), Height: ui.Cells(9)}}),
		),
	), utils.WithSize(30, 8))
	n := scroller.Current
	got := fmt.Sprintf("rect %+v content %+v clip %+v scroll %d,%d content size %dx%d max scroll %d,%d",
		n.Rect(), n.ContentRect(), n.ClipRect(), n.ScrollX(), n.ScrollY(), n.ContentWidth(), n.ContentHeight(), n.MaxScrollX(), n.MaxScrollY())
	want := "rect {X:1 Y:1 W:10 H:3} content {X:1 Y:1 W:10 H:3} clip {X:1 Y:1 W:10 H:3} scroll 2,3 content size 18x10 max scroll 8,7"
	if got != want {
		t.Fatalf("scroll container metrics:\n got %s\nwant %s", got, want)
	}
}

func TestClipRectIsTheVisiblePartOfTheNode(t *testing.T) {
	child := &ui.Ref[*ui.HostNode]{}
	utils.Render(t, ui.Box(ui.Props{ScrollY: 1, Style: ui.Style{Width: ui.Cells(6), Height: ui.Cells(2), Overflow: ui.OverflowHidden}},
		ui.Box(ui.Props{Style: ui.Style{Height: ui.Cells(1), NoShrink: true}}),
		ui.Box(ui.Props{Ref: child, Style: ui.Style{Width: ui.Cells(10), Height: ui.Cells(3), NoShrink: true}}),
	), utils.WithSize(20, 6))
	if got, want := child.Current.Rect(), (ui.Rect{X: 0, Y: 0, W: 10, H: 3}); got != want {
		t.Fatalf("Rect() = %+v, want %+v", got, want)
	}
	if got, want := child.Current.ClipRect(), (ui.Rect{X: 0, Y: 0, W: 6, H: 2}); got != want {
		t.Fatalf("ClipRect() = %+v, want %+v", got, want)
	}
}

func TestTextNodeReportsTruncation(t *testing.T) {
	tests := []struct {
		name      string
		text      string
		style     ui.Style
		wantLine  string
		truncated bool
	}{
		{name: "fits", text: "abc", wantLine: "abc"},
		{name: "cut at its width", text: "very-long-label", style: ui.Style{Width: ui.Cells(4), TextWrap: ui.WrapTruncate}, wantLine: "ver…", truncated: true},
		{name: "wrapped past its height", text: "one two three", style: ui.Style{Height: ui.Cells(1)}, wantLine: "one…", truncated: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ref := &ui.Ref[*ui.HostNode]{}
			h := utils.Render(t, ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(6), Height: ui.Cells(1)}},
				ui.CreateElement("text", ui.Props{Ref: ref, Text: tt.text, Style: tt.style}),
			), utils.WithSize(10, 1))
			nodeExpectLines(t, h, tt.wantLine)
			if ref.Current.Truncated() != tt.truncated || ref.Current.Text() != tt.text || !ref.Current.Style().Equal(tt.style) {
				t.Fatalf("Truncated() = %v, Text() = %q, Style() = %+v; want %v, %q, %+v",
					ref.Current.Truncated(), ref.Current.Text(), ref.Current.Style(), tt.truncated, tt.text, tt.style)
			}
		})
	}
}

func TestTextTabsExpandToTabStops(t *testing.T) {
	texts := []string{"a\tb|", "name:\tvalue|", "x\ty\nlonger\tz|"}
	refs := make([]*ui.Ref[*ui.HostNode], len(texts))
	nodes := make([]ui.Node, len(texts))
	for i, text := range texts {
		refs[i] = &ui.Ref[*ui.HostNode]{}
		nodes[i] = ui.TextProps(text, ui.Props{Ref: refs[i]})
	}
	h := utils.Render(t, ui.Col(ui.Props{Style: ui.Style{AlignItems: ui.AlignStart}}, nodes...), utils.WithSize(30, 6))
	nodeExpectLines(t, h, "a   b|", "name:   value|", "x   y", "longer  z|")
	for i, wantW := range []int{len("a   b|"), len("name:   value|"), len("longer  z|")} {
		if got := refs[i].Current.Rect().W; got != wantW {
			t.Errorf("text %q is %d cells wide, want the expanded width %d", texts[i], got, wantW)
		}
		if got := refs[i].Current.Text(); got != texts[i] {
			t.Errorf("Text() = %q, want the unexpanded %q", got, texts[i])
		}
	}
}

func TestKeyedChildListChangesKeepEachSurvivingNode(t *testing.T) {
	list := &ui.Ref[*ui.HostNode]{}
	refs := map[string]*ui.Ref[*ui.HostNode]{}
	for _, k := range []string{"a", "b", "c", "x", "y"} {
		refs[k] = &ui.Ref[*ui.HostNode]{}
	}
	tree := func(keys []string) ui.Node {
		items := make([]ui.Node, len(keys))
		for i, k := range keys {
			items[i] = ui.TextProps(k, ui.Props{Key: k, Ref: refs[k]})
		}
		return ui.Col(ui.Props{Ref: list}, items...)
	}
	steps := [][]string{{"a", "b", "c"}, {"c", "a", "b"}, {"a", "b"}, {"x", "a", "y", "b"}, {"b"}, {}, {"a"}}
	h := utils.Render(t, tree(steps[0]), utils.WithSize(10, 5))
	for _, keys := range steps {
		before := map[string]*ui.HostNode{}
		for k, r := range refs {
			before[k] = r.Current
		}
		h.ReRender(tree(keys))
		nodeExpectLines(t, h, keys...)
		for k, r := range refs {
			switch {
			case !slices.Contains(keys, k):
				if r.Current != nil {
					t.Fatalf("after %q: removed child %q still has a node", keys, k)
				}
			case r.Current.Parent() != list.Current || r.Current.Text() != k:
				t.Fatalf("after %q: child %q has text %q and is not under the list", keys, k, r.Current.Text())
			case before[k] != nil && r.Current != before[k]:
				t.Fatalf("after %q: child %q got a new node although its key survived", keys, k)
			}
		}
	}
}

func TestUnkeyedChildrenAreMatchedByPosition(t *testing.T) {
	refs := []*ui.Ref[*ui.HostNode]{{}, {}, {}}
	tree := func(texts ...string) ui.Node {
		items := make([]ui.Node, len(texts))
		for i, text := range texts {
			items[i] = ui.TextProps(text, ui.Props{Ref: refs[i]})
		}
		return ui.Col(ui.Props{}, items...)
	}
	h := utils.Render(t, tree("a", "b", "c"), utils.WithSize(10, 3))
	first := []*ui.HostNode{refs[0].Current, refs[1].Current, refs[2].Current}
	h.ReRender(tree("c", "a", "b"))
	nodeExpectLines(t, h, "c", "a", "b")
	for i, r := range refs {
		if r.Current != first[i] {
			t.Fatalf("the node at position %d was replaced instead of updated", i)
		}
	}
	h.ReRender(tree("c"))
	nodeExpectLines(t, h, "c")
	if refs[0].Current != first[0] || refs[1].Current != nil || refs[2].Current != nil {
		t.Fatal("shrinking the list did not keep the first node and drop the rest")
	}
}

func TestNilHolesInAChildListLeaveNoGaps(t *testing.T) {
	list, a, b := &ui.Ref[*ui.HostNode]{}, &ui.Ref[*ui.HostNode]{}, &ui.Ref[*ui.HostNode]{}
	var typedNil *ui.Element
	h := utils.Render(t, ui.Col(ui.Props{Ref: list},
		nil, ui.TextProps("a", ui.Props{Ref: a}), typedNil, ui.TextProps("b", ui.Props{Ref: b}), nil,
	), utils.WithSize(10, 3))
	nodeExpectLines(t, h, "a", "b")
	if a.Current.Parent() != list.Current || b.Current.Parent() != list.Current {
		t.Fatal("children around nil holes are not direct children of the list")
	}
	if a.Current.Rect().Y != 0 || b.Current.Rect().Y != 1 {
		t.Fatalf("children are laid out at rows %d and %d, want 0 and 1", a.Current.Rect().Y, b.Current.Rect().Y)
	}

	h.ReRender(ui.Col(ui.Props{Ref: list}, nil, typedNil))
	nodeExpectLines(t, h)
	if a.Current != nil || b.Current != nil || list.Current.Rect().H != 0 {
		t.Fatalf("a child list of only holes left nodes behind (list height %d)", list.Current.Rect().H)
	}
}

func TestPortalLayersStackByZIndex(t *testing.T) {
	topLeft := ui.Style{Position: ui.PositionAbsolute, Top: ui.Int(0), Left: ui.Int(0)}
	tree := func(zA, zB int) ui.Node {
		return ui.Col(ui.Props{},
			ui.Text("base-text"),
			ui.Portal(ui.PortalProps{ZIndex: zA}, ui.Box(ui.Props{Style: topLeft}, ui.Text("AAAA"))),
			ui.Portal(ui.PortalProps{ZIndex: zB}, ui.Box(ui.Props{Style: topLeft}, ui.Text("BB"))),
		)
	}
	h := utils.Render(t, tree(5, 10), utils.WithSize(10, 1))
	nodeExpectLines(t, h, "BBAA-text")
	h.ReRender(tree(20, 10))
	nodeExpectLines(t, h, "AAAA-text")
}

func TestRemovingAPortalRemovesItsLayer(t *testing.T) {
	topLeft := ui.Style{Position: ui.PositionAbsolute, Top: ui.Int(0), Left: ui.Int(0)}
	tree := func(open bool) ui.Node {
		var overlay ui.Node
		if open {
			overlay = ui.Portal(ui.PortalProps{}, ui.Box(ui.Props{Style: topLeft}, ui.Text("over")))
		}
		return ui.Col(ui.Props{}, ui.Text("base-text"), overlay)
	}
	h := utils.Render(t, tree(true), utils.WithSize(10, 1))
	nodeExpectLines(t, h, "over-text")
	h.ReRender(tree(false))
	nodeExpectLines(t, h, "base-text")
	h.ReRender(tree(true))
	nodeExpectLines(t, h, "over-text")
}

func TestPortalPassesClicksOutsideItsContentToTheTreeBelow(t *testing.T) {
	var clicked []string
	click := func(name string) func(*ui.MouseEvent) {
		return func(*ui.MouseEvent) { clicked = append(clicked, name) }
	}
	topLeft := ui.Style{Position: ui.PositionAbsolute, Top: ui.Int(0), Left: ui.Int(0), Width: ui.Cells(4), Height: ui.Cells(1)}
	h := utils.Render(t, ui.Box(ui.Props{OnClick: click("base"), Style: ui.Style{Width: ui.Cells(10), Height: ui.Cells(2)}},
		ui.Portal(ui.PortalProps{}, ui.Box(ui.Props{Style: topLeft, OnClick: click("overlay")})),
	), utils.WithSize(10, 2))
	h.Click(1, 0)
	h.Click(8, 0)
	h.Click(1, 1)
	if want := []string{"overlay", "base", "base"}; !slices.Equal(clicked, want) {
		t.Fatalf("clicks reached %q, want %q", clicked, want)
	}
}

func TestPortalFocusTrapFollowsTheProp(t *testing.T) {
	var setTrap func(bool)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		trap, set := ui.UseState(c, true)
		setTrap = set
		return ui.Col(ui.Props{},
			ui.Box(ui.Props{ID: "outside", Focusable: true}, ui.Text("outside")),
			ui.Portal(ui.PortalProps{FocusTrap: trap}, ui.Col(ui.Props{},
				ui.Box(ui.Props{ID: "in1", Focusable: true}, ui.Text("in1")),
				ui.Box(ui.Props{ID: "in2", Focusable: true}, ui.Text("in2")),
			)),
		)
	})
	h := utils.Render(t, app())
	tabs := func() []string {
		h.Root().SetFocus("in1")
		h.Flush()
		var seq []string
		for range 3 {
			h.Press("tab")
			seq = append(seq, h.Root().ActiveFocusID())
		}
		return seq
	}
	if got, want := tabs(), []string{"in2", "in1", "in2"}; !slices.Equal(got, want) {
		t.Fatalf("Tab inside a trapping portal visited %q, want %q", got, want)
	}
	setTrap(false)
	h.Flush()
	if got, want := tabs(), []string{"in2", "outside", "in1"}; !slices.Equal(got, want) {
		t.Fatalf("Tab after the trap was lifted visited %q, want %q", got, want)
	}
}

func TestFocusPropsApplyAtMountAndOnUpdate(t *testing.T) {
	var setTabIndex func(int)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		tabIndex, set := ui.UseState(c, 2)
		setTabIndex = set
		return ui.Col(ui.Props{},
			ui.Box(ui.Props{ID: "first", Focusable: true}, ui.Text("first")),
			ui.Box(ui.Props{ID: "second", Focusable: true, TabIndex: tabIndex}, ui.Text("second")),
			ui.Box(ui.Props{ID: "third", Focusable: true}, ui.Text("third")),
		)
	})
	h := utils.Render(t, app())
	tabs := func() []string {
		var seq []string
		for range 3 {
			h.Press("tab")
			seq = append(seq, h.Root().ActiveFocusID())
		}
		return seq
	}
	if got, want := tabs(), []string{"second", "first", "third"}; !slices.Equal(got, want) {
		t.Fatalf("Tab order with TabIndex 2 = %q, want %q", got, want)
	}
	setTabIndex(-1)
	h.Flush()
	if got, want := tabs(), []string{"first", "third", "first"}; !slices.Equal(got, want) {
		t.Fatalf("Tab order after changing TabIndex to -1 = %q, want %q", got, want)
	}
}

func TestSwappingAHandlerDoesNotLayTheTreeOutAgain(t *testing.T) {
	var parentLayouts int
	var clicked []int
	var setGen, setWidth func(int)
	inner := ui.Component0(func(c *ui.Ctx) ui.Node {
		gen, sg := ui.UseState(c, 0)
		width, sw := ui.UseState(c, 5)
		setGen, setWidth = sg, sw
		return ui.Box(ui.Props{
			Style:   ui.Style{Width: ui.Cells(width), Height: ui.Cells(1)},
			OnClick: func(*ui.MouseEvent) { clicked = append(clicked, gen) },
		})
	})
	h := utils.Render(t, ui.Box(ui.Props{OnLayout: func(ui.Rect) { parentLayouts++ }}, inner()), utils.WithSize(20, 3))
	if parentLayouts != 1 {
		t.Fatalf("setup: the parent was laid out %d times on mount, want 1", parentLayouts)
	}
	setGen(1)
	h.Flush()
	h.Click(1, 0)
	if parentLayouts != 1 {
		t.Fatalf("swapping a click handler laid the parent out again (%d layouts)", parentLayouts)
	}
	if !slices.Equal(clicked, []int{1}) {
		t.Fatalf("clicks reached handlers of renders %v, want only the new one", clicked)
	}
	setWidth(8)
	h.Flush()
	if parentLayouts != 2 {
		t.Fatalf("a style change laid the parent out %d times in total, want 2", parentLayouts)
	}
}

// nodeExpectLines fails unless the screen, with trailing blanks trimmed from every line and
// trailing empty lines dropped, is exactly want.
func nodeExpectLines(t *testing.T, h *utils.Harness, want ...string) {
	t.Helper()
	lines := strings.Split(h.PlainText(), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if !slices.Equal(lines, want) {
		t.Fatalf("screen lines = %q, want %q; screen:\n%s", lines, want, h.PlainText())
	}
}
