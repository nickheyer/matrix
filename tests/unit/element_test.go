package matrix_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestComponentRendersItsPropsAndTheChildrenItIsGiven(t *testing.T) {
	card := ui.Component(func(c *ui.Ctx, p elementCardProps) ui.Node {
		return ui.Col(ui.Props{}, ui.Text("["+p.Title+"]"), ui.Box(ui.Props{}, c.Children()...))
	})
	badge := ui.Component0(func(*ui.Ctx) ui.Node { return ui.Text("badge") })
	h := utils.Render(t, card(elementCardProps{Title: "title"}, ui.Text("child"), badge()), utils.WithSize(20, 4))
	elementExpectLines(t, h, "[title]", "child", "badge")
}

func TestComponentIsNotRemountedWhenItsParentRerenders(t *testing.T) {
	var mounts atomic.Int32
	card := ui.Component(func(c *ui.Ctx, p elementCardProps) ui.Node {
		ui.UseEffect(c, func() ui.Cleanup { mounts.Add(1); return nil }, ui.OnMount)
		return ui.Col(ui.Props{}, ui.Text("["+p.Title+"]"), ui.Box(ui.Props{}, c.Children()...))
	})
	var setN func(int)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, set := ui.UseState(c, 0)
		setN = set
		return card(elementCardProps{Title: "t"}, ui.Textf(ui.Style{}, "n=%d", n))
	})
	h := utils.Render(t, app(), utils.WithSize(20, 3))
	setN(1)
	h.Flush()
	elementExpectLines(t, h, "[t]", "n=1")
	if got := mounts.Load(); got != 1 {
		t.Fatalf("the component mounted %d times across a parent re-render, want 1", got)
	}
}

func TestMemoSkipsRenderWhenPropsAreEqual(t *testing.T) {
	var renders atomic.Int32
	row := ui.Memo(func(_ *ui.Ctx, n int) ui.Node {
		renders.Add(1)
		return ui.Textf(ui.Style{}, "row=%d", n)
	})
	h, bump := elementRerenderingParent(t, func(int) ui.Node { return row(1) })
	bump()
	h.ExpectText("row=1")
	if got := renders.Load(); got != 1 {
		t.Fatalf("a memo component given equal props rendered %d times, want 1", got)
	}
}

func TestMemoRendersAgainWhenPropsChange(t *testing.T) {
	var renders atomic.Int32
	row := ui.Memo(func(_ *ui.Ctx, n int) ui.Node {
		renders.Add(1)
		return ui.Textf(ui.Style{}, "row=%d", n)
	})
	h, bump := elementRerenderingParent(t, func(n int) ui.Node { return row(n) })
	bump()
	h.ExpectText("row=1")
	if got := renders.Load(); got != 2 {
		t.Fatalf("a memo component given new props rendered %d times, want 2", got)
	}
}

func TestMemoComparatorDecidesWhetherToRender(t *testing.T) {
	tests := []struct {
		name        string
		equal       bool
		wantRenders int32
		wantText    string
	}{
		{name: "comparator reports equal", equal: true, wantRenders: 1, wantText: "v=0"},
		{name: "comparator reports changed", equal: false, wantRenders: 2, wantText: "v=1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var renders atomic.Int32
			view := ui.Memo(func(_ *ui.Ctx, n int) ui.Node {
				renders.Add(1)
				return ui.Textf(ui.Style{}, "v=%d", n)
			}, func(_, _ int) bool { return tt.equal })
			h, bump := elementRerenderingParent(t, func(n int) ui.Node { return view(n) })
			bump()
			h.ExpectText(tt.wantText)
			if got := renders.Load(); got != tt.wantRenders {
				t.Fatalf("rendered %d times, want %d", got, tt.wantRenders)
			}
		})
	}
}

func TestMemo0RendersAgainOnlyWhenItsChildrenChange(t *testing.T) {
	hoisted := ui.Text("kid")
	tests := []struct {
		name        string
		children    func() []ui.Node
		wantRenders int32
	}{
		{name: "no children", children: func() []ui.Node { return nil }, wantRenders: 1},
		{name: "the same child elements", children: func() []ui.Node { return []ui.Node{hoisted} }, wantRenders: 1},
		{name: "fresh child elements", children: func() []ui.Node { return []ui.Node{ui.Text("kid")} }, wantRenders: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var renders atomic.Int32
			wrap := ui.Memo0(func(c *ui.Ctx) ui.Node {
				renders.Add(1)
				return ui.Box(ui.Props{}, c.Children()...)
			})
			_, bump := elementRerenderingParent(t, func(int) ui.Node { return wrap(tt.children()...) })
			bump()
			if got := renders.Load(); got != tt.wantRenders {
				t.Fatalf("rendered %d times across a parent re-render, want %d", got, tt.wantRenders)
			}
		})
	}
}

func TestContextProviderSuppliesTheNearestValue(t *testing.T) {
	lang := ui.CreateContext("default")
	reader := ui.Component(func(c *ui.Ctx, name string) ui.Node {
		return ui.Text(name + "=" + ui.UseContext(c, lang))
	})
	h := utils.Render(t, ui.Col(ui.Props{},
		reader("bare"),
		lang.Provider("outer",
			reader("outer"),
			lang.Provider("inner", reader("inner")),
		),
	), utils.WithSize(20, 4))
	elementExpectLines(t, h, "bare=default", "outer=outer", "inner=inner")
	if got := lang.DefaultValue(); got != "default" {
		t.Fatalf("DefaultValue() = %q, want %q", got, "default")
	}
}

func TestContextReadAfterAConditionalBranchSeesTheProvider(t *testing.T) {
	lang := ui.CreateContext("default")
	var setOn func(bool)
	reader := ui.Component0(func(c *ui.Ctx) ui.Node {
		on, set := ui.UseState(c, false)
		setOn = set
		if on {
			return ui.Text("lang=" + ui.Use(c, lang))
		}
		return ui.Text("off")
	})
	h := utils.Render(t, lang.Provider("go", reader()))
	h.ExpectText("off")
	setOn(true)
	h.Flush()
	h.ExpectText("lang=go")
}

func TestCreateElementTagNamesSelectTheHostLayout(t *testing.T) {
	twoCols := ui.Props{Style: ui.Style{GridTemplateColumns: ui.Repeat(2, ui.Fr(1))}}
	tests := []struct {
		tag   string
		props ui.Props
		want  []string
	}{
		{tag: "box", want: []string{"a", "b", "c"}},
		{tag: "div", want: []string{"a", "b", "c"}},
		{tag: "col", want: []string{"a", "b", "c"}},
		{tag: "column", want: []string{"a", "b", "c"}},
		{tag: "section", want: []string{"a", "b", "c"}},
		{tag: "row", want: []string{"abc"}},
		{tag: "ROW", want: []string{"abc"}},
		{tag: "grid", props: twoCols, want: []string{"a    b", "c"}},
	}
	for _, tt := range tests {
		t.Run(tt.tag, func(t *testing.T) {
			h := utils.Render(t, ui.CreateElement(tt.tag, tt.props, ui.Text("a"), ui.Text("b"), ui.Text("c")), utils.WithSize(10, 4))
			elementExpectLines(t, h, tt.want...)
		})
	}
}

func TestCreateElementTextTagsRenderTheTextPropAndIgnoreChildren(t *testing.T) {
	for _, tag := range []string{"text", "span", "Span"} {
		t.Run(tag, func(t *testing.T) {
			ref := &ui.Ref[*ui.HostNode]{}
			h := utils.Render(t, ui.CreateElement(tag, ui.Props{Text: "hello", Ref: ref}, ui.Text("ignored")), utils.WithSize(10, 2))
			elementExpectLines(t, h, "hello")
			if got := ref.Current.Tag(); got != "Text" {
				t.Fatalf("Tag() = %q, want %q", got, "Text")
			}
		})
	}
}

func TestCreateElementCanvasTagDrawsWithCanvasDraw(t *testing.T) {
	var drawn ui.Rect
	draw := func(buf *ui.Buffer, rect ui.Rect) {
		drawn = rect
		buf.FillRect(rect, ui.NoColor, '#')
	}
	props := ui.Props{CanvasDraw: draw, Style: ui.Style{Width: ui.Cells(3), Height: ui.Cells(2)}}
	h := utils.Render(t, ui.CreateElement("canvas", props), utils.WithSize(6, 3))
	elementExpectLines(t, h, "###", "###")
	if want := (ui.Rect{W: 3, H: 2}); drawn != want {
		t.Fatalf("CanvasDraw was given %+v, want %+v", drawn, want)
	}
}

func TestCreateElementFragmentTagAddsNoHostNode(t *testing.T) {
	ignored := &ui.Ref[*ui.HostNode]{}
	rowRef, aRef := &ui.Ref[*ui.HostNode]{}, &ui.Ref[*ui.HostNode]{}
	h := utils.Render(t, ui.Row(ui.Props{Ref: rowRef},
		ui.CreateElement("fragment", ui.Props{Ref: ignored}, ui.TextProps("a", ui.Props{Ref: aRef}), ui.Text("b")),
		ui.Text("c"),
	), utils.WithSize(10, 2))
	elementExpectLines(t, h, "abc")
	if aRef.Current.Parent() != rowRef.Current {
		t.Fatal("a fragment's child is not a direct child of the fragment's parent host node")
	}
	if ignored.Current != nil {
		t.Fatalf("a ref passed to a fragment was attached to %q", ignored.Current.Tag())
	}
}

func TestCreateElementAcceptsPropsByValueOrPointer(t *testing.T) {
	held := ui.Props{Text: "pointer"}
	tests := []struct {
		name  string
		props any
		want  string
	}{
		{name: "Props", props: ui.Props{Text: "value"}, want: "[value]"},
		{name: "*Props", props: &held, want: "[pointer]"},
		{name: "nil *Props", props: (*ui.Props)(nil), want: "[]"},
		{name: "nil", props: nil, want: "[]"},
		{name: "PortalProps", props: ui.PortalProps{ZIndex: 2}, want: "[]"},
		{name: "a string", props: "text", want: "[]"},
	}
	tree := func(props any) ui.Node {
		return ui.Row(ui.Props{}, ui.Text("["), ui.CreateElement("text", props), ui.Text("]"))
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := utils.Render(t, tree(tt.props), utils.WithSize(12, 1))
			elementExpectLines(t, h, tt.want)
			h.ReRender(tree(ui.Props{Text: "other"}))
			elementExpectLines(t, h, "[other]")
			h.ReRender(tree(tt.props))
			elementExpectLines(t, h, tt.want)
		})
	}
}

func TestCreateElementRendersComponentFunctions(t *testing.T) {
	plain := func(c *ui.Ctx) ui.Node {
		return ui.Row(ui.Props{}, append([]ui.Node{ui.Text("plain:")}, c.Children()...)...)
	}
	greet := func(_ *ui.Ctx, name string) ui.Node { return ui.Text("hi " + name) }
	describe := func(_ *ui.Ctx, v any) ui.Node { return ui.Textf(ui.Style{}, "any=%v", v) }
	h := utils.Render(t, ui.Col(ui.Props{},
		ui.CreateElement(plain, nil, ui.Text("kid")),
		ui.CreateElement(greet, "react"),
		ui.CreateElement(greet, nil),
		ui.CreateElement(describe, 7),
		ui.CreateElement(describe, nil),
	), utils.WithSize(20, 5))
	elementExpectLines(t, h, "plain:kid", "hi react", "hi", "any=7", "any=<nil>")
}

func TestCreateElementComponentsKeepStateAcrossRenders(t *testing.T) {
	var setPlain, setProps func(int)
	plain := func(c *ui.Ctx) ui.Node {
		n, set := ui.UseState(c, 0)
		setPlain = set
		return ui.Textf(ui.Style{}, "plain=%d", n)
	}
	withProps := func(c *ui.Ctx, label string) ui.Node {
		n, set := ui.UseState(c, 0)
		setProps = set
		return ui.Textf(ui.Style{}, "%s=%d", label, n)
	}
	h, bump := elementRerenderingParent(t, func(gen int) ui.Node {
		return ui.Col(ui.Props{}, ui.CreateElement(plain, nil), ui.CreateElement(withProps, fmt.Sprintf("gen%d", gen)))
	})
	setPlain(5)
	setProps(7)
	h.Flush()
	bump()
	elementExpectLines(t, h, "parent=1", "plain=5", "gen1=7")
}

func TestCreateElementWithAnElementClonesIt(t *testing.T) {
	base := ui.Box(ui.Props{}, ui.Text("old child"))
	h := utils.Render(t, ui.Col(ui.Props{},
		ui.CreateElement(base, ui.Props{Style: ui.Style{Padding: ui.PadTRBL(0, 0, 0, 2)}}, ui.Text("new child")),
		base,
	), utils.WithSize(20, 2))
	elementExpectLines(t, h, "  new child", "old child")
}

func TestCreateElementPanicsOnUnsupportedTypes(t *testing.T) {
	tests := []struct {
		name string
		typ  any
		want string
	}{
		{name: "nil", typ: nil, want: "<nil>"},
		{name: "an int", typ: 42, want: "int"},
		{name: "a function without a context", typ: func() ui.Node { return nil }, want: "func() matrix.Node"},
		{name: "a component constructor", typ: ui.Component0(func(*ui.Ctx) ui.Node { return nil }), want: "func(...matrix.Node) *matrix.Element"},
		{name: "a two-parameter function without a context", typ: func(a, b int) int { return a + b }, want: "func(int, int) int"},
		{name: "a function that does not return a Node", typ: func(*ui.Ctx, string) string { return "" }, want: "func(*matrix.Ctx, string) string"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := elementPanicMessage(func() { ui.CreateElement(tt.typ, nil) })
			if want := "matrix: CreateElement: unsupported element type " + tt.want; msg != want {
				t.Fatalf("panic message = %q, want %q", msg, want)
			}
		})
	}
}

func TestCloneElementReplacesHostPropsButKeepsTheText(t *testing.T) {
	red, blue := ui.RGB(255, 0, 0), ui.RGB(0, 0, 255)
	base := ui.Text("old", ui.Style{FG: red})
	tests := []struct {
		name     string
		override ui.Props
		wantText string
		wantFG   ui.Color
	}{
		{name: "style only", override: ui.Props{Style: ui.Style{FG: blue}}, wantText: "old", wantFG: blue},
		{name: "text only", override: ui.Props{Text: "new"}, wantText: "new", wantFG: ui.DefaultColor},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := utils.Render(t, ui.Col(ui.Props{}, ui.CloneElement(base, tt.override), base), utils.WithSize(10, 2))
			elementExpectLines(t, h, tt.wantText, "old")
			if got := h.Screen().At(0, 0).FG; got != tt.wantFG {
				t.Fatalf("clone FG = %+v, want %+v", got, tt.wantFG)
			}
			if got := h.Screen().At(0, 1).FG; got != red {
				t.Fatalf("cloning changed the original element: FG = %+v, want %+v", got, red)
			}
		})
	}
}

func TestCloneElementReplacesComponentProps(t *testing.T) {
	card := ui.Component(func(_ *ui.Ctx, p elementCardProps) ui.Node { return ui.Text("[" + p.Title + "]") })
	base := card(elementCardProps{Title: "base"})
	h := utils.Render(t, ui.Col(ui.Props{},
		ui.CloneElement(base, elementCardProps{Title: "clone"}),
		ui.CloneElement(base, nil),
	), utils.WithSize(10, 2))
	elementExpectLines(t, h, "[clone]", "[base]")
}

func TestCloneElementReplacesChildrenOnlyWhenGiven(t *testing.T) {
	base := ui.Row(ui.Props{}, ui.Text("old"))
	h := utils.Render(t, ui.Col(ui.Props{},
		ui.CloneElement(base, nil, ui.Text("new"), ui.Text("!")),
		ui.CloneElement(base, nil),
	), utils.WithSize(10, 2))
	elementExpectLines(t, h, "new!", "old")
}

func TestCloneElementKeepsTheKeyUnlessTheOverrideSetsOne(t *testing.T) {
	tests := []struct {
		name     string
		override ui.Props
		want     []string
	}{
		{name: "override without key", override: ui.Props{}, want: []string{"b#2", "a#1"}},
		{name: "override with a new key", override: ui.Props{Key: "renamed"}, want: []string{"b#3", "a#1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			label := elementMountLabel()
			keyed := func(key string) *ui.Element { return ui.Box(ui.Props{Key: key}, label(key)) }
			h := utils.Render(t, ui.Col(ui.Props{}, keyed("a"), keyed("b")), utils.WithSize(10, 2))
			h.ReRender(ui.Col(ui.Props{}, ui.CloneElement(keyed("b"), tt.override), keyed("a")))
			elementExpectLines(t, h, tt.want...)
		})
	}
}

func TestKeyPreservesComponentStateAcrossReorder(t *testing.T) {
	label := elementMountLabel()
	list := func(keys ...string) ui.Node {
		items := make([]ui.Node, len(keys))
		for i, k := range keys {
			items[i] = ui.Keyed(k, label(k))
		}
		return ui.Col(ui.Props{}, items...)
	}
	h := utils.Render(t, list("a", "b", "c"), utils.WithSize(10, 3))
	elementExpectLines(t, h, "a#1", "b#2", "c#3")
	h.ReRender(list("c", "a", "b"))
	elementExpectLines(t, h, "c#3", "a#1", "b#2")
}

func TestChangingAKeyRemountsTheComponent(t *testing.T) {
	label := elementMountLabel()
	h := utils.Render(t, label("x").Key("one"), utils.WithSize(10, 1))
	elementExpectLines(t, h, "x#1")
	h.ReRender(label("x").Key("one"))
	elementExpectLines(t, h, "x#1")
	h.ReRender(label("x").Key("two"))
	elementExpectLines(t, h, "x#2")
}

func TestElementHelpersPassNilThrough(t *testing.T) {
	var typedNil *ui.Element
	if got := ui.Keyed("k", nil); got != nil {
		t.Fatalf("Keyed(k, nil) = %v, want nil", got)
	}
	if got := ui.Keyed("k", typedNil); got != ui.Node(typedNil) {
		t.Fatalf("Keyed(k, (*Element)(nil)) = %v, want the typed nil back", got)
	}
	if got := typedNil.Key("k"); got != nil {
		t.Fatalf("(*Element)(nil).Key(k) = %v, want nil", got)
	}
	if got := ui.CloneElement(nil, ui.Props{Text: "x"}); got != nil {
		t.Fatalf("CloneElement(nil, ...) = %v, want nil", got)
	}
}

func TestNilChildrenRenderNothingAndKeepSiblingState(t *testing.T) {
	label := elementMountLabel()
	var typedNil *ui.Element
	tree := func(middle ui.Node) ui.Node {
		return ui.Col(ui.Props{}, label("a"), middle, typedNil, label("b"), nil, typedNil)
	}
	h := utils.Render(t, tree(nil), utils.WithSize(10, 4))
	elementExpectLines(t, h, "a#1", "b#2")
	h.ReRender(tree(ui.Text("mid")))
	elementExpectLines(t, h, "a#1", "mid", "b#2")
	h.ReRender(tree(typedNil))
	elementExpectLines(t, h, "a#1", "b#2")
}

func TestRowAndColOverrideTheFlexDirectionInProps(t *testing.T) {
	across := ui.Props{Style: ui.Style{FlexDirection: ui.FlexRow}}
	down := ui.Props{Style: ui.Style{FlexDirection: ui.FlexColumn}}
	h := utils.Render(t, ui.Col(ui.Props{},
		ui.Row(down, ui.Text("a"), ui.Text("b")),
		ui.Col(across, ui.Text("c"), ui.Text("d")),
	), utils.WithSize(10, 3))
	elementExpectLines(t, h, "ab", "c", "d")
}

func TestGridPlacesChildrenInGridCells(t *testing.T) {
	props := ui.Props{Style: ui.Style{GridTemplateColumns: ui.Tracks(ui.TrackCells(3), ui.TrackCells(3))}}
	h := utils.Render(t, ui.Grid(props, ui.Text("a"), ui.Text("b"), ui.Text("c"), ui.Text("d")), utils.WithSize(10, 2))
	elementExpectLines(t, h, "a  b", "c  d")
}

func TestTextfFormatsWithTheGivenStyle(t *testing.T) {
	green := ui.RGB(0, 200, 0)
	h := utils.Render(t, ui.Textf(ui.Style{FG: green, Attrs: ui.AttrBold}, "%s=%03d", "n", 7), utils.WithSize(10, 1))
	elementExpectLines(t, h, "n=007")
	for x := range len("n=007") {
		if c := h.Screen().At(x, 0); c.FG != green || c.Attrs&ui.AttrBold == 0 {
			t.Fatalf("cell %d: FG %+v attrs %v, want FG %+v and bold", x, c.FG, c.Attrs, green)
		}
	}
}

func TestTextPropsContentWinsOverPropsText(t *testing.T) {
	ref := &ui.Ref[*ui.HostNode]{}
	h := utils.Render(t, ui.TextProps("content", ui.Props{Text: "ignored", ID: "label", Ref: ref}), utils.WithSize(10, 1))
	elementExpectLines(t, h, "content")
	if ref.Current.Text() != "content" || ref.Current.ID() != "label" {
		t.Fatalf("text node: Text() = %q, ID() = %q", ref.Current.Text(), ref.Current.ID())
	}
}

func TestSpacerTakesTheFreeSpaceInARow(t *testing.T) {
	h := utils.Render(t, ui.Row(ui.Props{}, ui.Text("L"), ui.Spacer(), ui.Text("R")), utils.WithSize(10, 1))
	elementExpectLines(t, h, "L        R")
}

func TestFragmentChildrenJoinTheParentLayout(t *testing.T) {
	h := utils.Render(t, ui.Col(ui.Props{},
		ui.Row(ui.Props{}, ui.Fragment(ui.Text("a"), ui.Text("b")), ui.Text("c")),
		ui.Fragment(ui.Text("d"), ui.Fragment(ui.Text("e"))),
	), utils.WithSize(10, 3))
	elementExpectLines(t, h, "abc", "d", "e")
}

func TestCanvasDrawsIntoItsLaidOutRect(t *testing.T) {
	var drawn ui.Rect
	canvas := ui.Canvas(func(buf *ui.Buffer, rect ui.Rect) {
		drawn = rect
		buf.FillRect(rect, ui.NoColor, '*')
	}, ui.Props{Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(2)}})
	h := utils.Render(t, ui.Col(ui.Props{}, ui.Text("top"), ui.Row(ui.Props{}, ui.Text(">"), canvas)), utils.WithSize(10, 3))
	elementExpectLines(t, h, "top", ">****", " ****")
	if want := (ui.Rect{X: 1, Y: 1, W: 4, H: 2}); drawn != want {
		t.Fatalf("the draw callback was given %+v, want %+v", drawn, want)
	}
}

func TestPixelCanvasSizesItsPixelBufferForTheGraphicsMode(t *testing.T) {
	tests := []struct {
		name  string
		mode  ui.GraphicsMode
		caps  ui.Capabilities
		wantW int
		wantH int
	}{
		{name: "auto without graphics falls back to half blocks", mode: ui.GraphicsAuto, wantW: 3, wantH: 4},
		{name: "quadrant", mode: ui.GraphicsQuadrant, wantW: 6, wantH: 4},
		{name: "braille", mode: ui.GraphicsBraille, wantW: 6, wantH: 8},
		{name: "auto with sixel uses cell pixels", mode: ui.GraphicsAuto, caps: ui.Capabilities{Sixel: true, CellWidthPx: 9, CellHeightPx: 18}, wantW: 27, wantH: 36},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var w, hgt int
			canvas := ui.PixelCanvas(tt.mode, func(pb *ui.PixelBuffer) { w, hgt = pb.Width, pb.Height },
				ui.Props{Style: ui.Style{Width: ui.Cells(3), Height: ui.Cells(2)}})
			utils.Render(t, canvas, utils.WithSize(10, 3), utils.WithCapabilities(tt.caps))
			if w != tt.wantW || hgt != tt.wantH {
				t.Fatalf("draw got a %dx%d pixel buffer, want %dx%d", w, hgt, tt.wantW, tt.wantH)
			}
		})
	}
}

func TestPixelCanvasPaintsHalfBlocksFromItsPixels(t *testing.T) {
	red, blue := ui.RGB(255, 0, 0), ui.RGB(0, 0, 255)
	canvas := ui.PixelCanvas(ui.GraphicsHalfBlock, func(pb *ui.PixelBuffer) {
		pb.FillRect(0, 0, pb.Width, 1, red)
		pb.FillRect(0, 1, pb.Width, 1, blue)
	}, ui.Props{Style: ui.Style{Width: ui.Cells(2), Height: ui.Cells(1)}})
	h := utils.Render(t, canvas, utils.WithSize(4, 1))
	for x := range 2 {
		if c := h.Screen().At(x, 0); c.Rune != '▀' || c.FG != red || c.BG != blue {
			t.Fatalf("cell %d = %q FG %+v BG %+v, want an upper half block red over blue", x, c.Rune, c.FG, c.BG)
		}
	}
}

func TestPixelCanvasWithoutADrawFunctionPaintsNothing(t *testing.T) {
	canvas := ui.PixelCanvas(ui.GraphicsAuto, nil, ui.Props{Style: ui.Style{Width: ui.Cells(2), Height: ui.Cells(1)}})
	h := utils.Render(t, ui.Row(ui.Props{}, ui.Text("["), canvas, ui.Text("]")), utils.WithSize(6, 1))
	elementExpectLines(t, h, "[  ]")
}

func TestPortalRendersOverTheMainTree(t *testing.T) {
	topLeft := ui.Style{Position: ui.PositionAbsolute, Top: ui.Int(0), Left: ui.Int(0)}
	h := utils.Render(t, ui.Col(ui.Props{},
		ui.Text("base-content"),
		ui.Portal(ui.PortalProps{ZIndex: 10}, ui.Box(ui.Props{Style: topLeft}, ui.Text("over"))),
	), utils.WithSize(14, 2))
	elementExpectLines(t, h, "over-content")
}

func TestPortalWithoutZIndexStacksAboveLowerZIndexes(t *testing.T) {
	topLeft := ui.Style{Position: ui.PositionAbsolute, Top: ui.Int(0), Left: ui.Int(0)}
	h := utils.Render(t, ui.Col(ui.Props{},
		ui.Portal(ui.PortalProps{}, ui.Box(ui.Props{Style: topLeft}, ui.Text("default"))),
		ui.Portal(ui.PortalProps{ZIndex: 99}, ui.Box(ui.Props{Style: topLeft}, ui.Text("ninety-nine"))),
	), utils.WithSize(14, 1))
	elementExpectLines(t, h, "defaultnine")
}

func TestErrorBoundaryRendersFallbackInPlaceOfAPanickingChild(t *testing.T) {
	var reported []string
	var stack string
	boom := ui.Component0(func(*ui.Ctx) ui.Node { panic("boom") })
	h := utils.Render(t, ui.Col(ui.Props{},
		ui.ErrorBoundary(ui.ErrorBoundaryProps{
			Fallback: func(err error, st string, _ func()) ui.Node {
				stack = st
				return ui.Text("caught: " + err.Error())
			},
			OnError: func(err error, _ string) { reported = append(reported, err.Error()) },
		}, ui.Text("never shown"), boom()),
		ui.Text("sibling"),
	), utils.WithSize(20, 2))
	elementExpectLines(t, h, "caught: boom", "sibling")
	if !slices.Equal(reported, []string{"boom"}) {
		t.Fatalf("OnError saw %q, want one report of %q", reported, "boom")
	}
	if !strings.Contains(stack, t.Name()) {
		t.Fatalf("the stack given to Fallback does not show the panicking component:\n%s", stack)
	}
}

func TestErrorBoundaryWithoutFallbackRendersNothing(t *testing.T) {
	boom := ui.Component0(func(*ui.Ctx) ui.Node { panic("boom") })
	h := utils.Render(t, ui.Col(ui.Props{},
		ui.Text("before"),
		ui.ErrorBoundary(ui.ErrorBoundaryProps{}, boom()),
		ui.Text("after"),
	), utils.WithSize(10, 3))
	elementExpectLines(t, h, "before", "after")
}

func TestPanicInAnErrorBoundaryFallbackReachesTheBoundaryAbove(t *testing.T) {
	for _, tc := range []struct {
		name          string
		brokenAtFirst bool
	}{
		{"when the fallback is first rendered", true},
		{"when the fallback is rendered again later", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reported []string
			report := func(who string) func(error, string) {
				return func(err error, _ string) { reported = append(reported, who+": "+err.Error()) }
			}
			var breakFallback func(bool)
			child := ui.Component0(func(*ui.Ctx) ui.Node { panic("child failed") })
			fallback := ui.Component0(func(c *ui.Ctx) ui.Node {
				broken, set := ui.UseState(c, tc.brokenAtFirst)
				breakFallback = set
				if broken {
					panic("fallback failed")
				}
				return ui.Text("inner caught")
			})
			h := utils.Render(t, ui.ErrorBoundary(ui.ErrorBoundaryProps{
				Fallback: func(err error, _ string, _ func()) ui.Node { return ui.Text("outer caught: " + err.Error()) },
				OnError:  report("outer"),
			}, ui.ErrorBoundary(ui.ErrorBoundaryProps{
				Fallback: func(error, string, func()) ui.Node { return fallback() },
				OnError:  report("inner"),
			}, child())), utils.WithSize(30, 1))
			if !tc.brokenAtFirst {
				elementExpectLines(t, h, "inner caught")
				breakFallback(true)
				h.Flush()
			}
			elementExpectLines(t, h, "outer caught: fallback failed")
			if want := []string{"inner: child failed", "outer: fallback failed"}; !slices.Equal(reported, want) {
				t.Fatalf("OnError reports %q, want %q", reported, want)
			}
		})
	}
}

func TestSuspenseFallbackThatSuspendsShowsTheFallbackAbove(t *testing.T) {
	for _, tc := range []struct {
		name             string
		suspendedAtFirst bool
	}{
		{"when the fallback is first rendered", true},
		{"when the fallback is rendered again later", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			contentGate, spinnerGate := make(chan struct{}), make(chan struct{})
			content, spinner := elementGatedResource(contentGate, "content"), elementGatedResource(spinnerGate, "spinner")
			reader := ui.Component(func(c *ui.Ctx, res *ui.Resource[string]) ui.Node { return ui.Text(ui.Use(c, res)) })
			var animate func(bool)
			fallback := ui.Component0(func(c *ui.Ctx) ui.Node {
				animated, set := ui.UseState(c, tc.suspendedAtFirst)
				animate = set
				if animated {
					return reader(spinner)
				}
				return ui.Text("inner loading")
			})
			h := utils.Render(t, ui.Suspense(ui.Text("outer loading"),
				ui.Suspense(fallback(), reader(content)),
			), utils.WithSize(20, 1))
			if !tc.suspendedAtFirst {
				elementExpectLines(t, h, "inner loading")
				h.Root().FlushSync(func() { animate(true) })
			}
			elementExpectLines(t, h, "outer loading")
			close(spinnerGate)
			h.WaitFor(func() bool { return h.Contains("spinner") }, 0)
			elementExpectLines(t, h, "spinner")
			close(contentGate)
			h.WaitFor(func() bool { return h.Contains("content") }, 0)
			elementExpectLines(t, h, "content")
		})
	}
}

func TestSuspenseShowsTheFallbackUntilTheResourceResolves(t *testing.T) {
	gate := make(chan struct{})
	res := elementGatedResource(gate, "loaded")
	reader := ui.Component0(func(c *ui.Ctx) ui.Node {
		v, _ := ui.UseResource(c, res)
		return ui.Text(v)
	})
	h := utils.Render(t, ui.Suspense(ui.Text("loading..."), reader()), utils.WithSize(12, 1))
	elementExpectLines(t, h, "loading...")
	close(gate)
	h.WaitFor(func() bool { return h.Contains("loaded") }, 0)
	elementExpectLines(t, h, "loaded")
}

func TestSuspenseListRevealsBoundariesInItsRevealOrder(t *testing.T) {
	tests := []struct {
		name      string
		order     ui.RevealOrder
		pendingA  bool
		wantFirst []string
	}{
		{name: "forwards holds a ready boundary behind an earlier pending one", order: ui.RevealForwards, pendingA: true, wantFirst: []string{"A...", "B..."}},
		{name: "forwards shows a ready boundary ahead of a later pending one", order: ui.RevealForwards, pendingA: false, wantFirst: []string{"A-ready", "B..."}},
		{name: "backwards holds a ready boundary behind a later pending one", order: ui.RevealBackwards, pendingA: false, wantFirst: []string{"A...", "B..."}},
		{name: "backwards shows a ready boundary after an earlier pending one", order: ui.RevealBackwards, pendingA: true, wantFirst: []string{"A...", "B-ready"}},
		{name: "together holds every boundary while one is pending", order: ui.RevealTogether, pendingA: false, wantFirst: []string{"A...", "B..."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gate := make(chan struct{})
			res := elementGatedResource(gate, "")
			part := ui.Component(func(c *ui.Ctx, name string) ui.Node {
				if pending := name == "A" == tt.pendingA; pending {
					ui.UseResource(c, res)
				}
				return ui.Text(name + "-ready")
			})
			h := utils.Render(t, ui.SuspenseList(ui.SuspenseListProps{RevealOrder: tt.order},
				ui.Suspense(ui.Text("A..."), part("A")),
				ui.Suspense(ui.Text("B..."), part("B")),
			), utils.WithSize(10, 2))
			elementExpectLines(t, h, tt.wantFirst...)
			close(gate)
			h.WaitFor(func() bool { return h.Contains("A-ready") && h.Contains("B-ready") }, 0)
			elementExpectLines(t, h, "A-ready", "B-ready")
		})
	}
}

func TestActivityHiddenRemovesContentButKeepsItsState(t *testing.T) {
	var setN func(int)
	var setMode func(ui.ActivityMode)
	counter := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, set := ui.UseState(c, 0)
		setN = set
		return ui.Textf(ui.Style{}, "n=%d", n)
	})
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		mode, set := ui.UseState(c, ui.ActivityVisible)
		setMode = set
		return ui.Col(ui.Props{}, ui.Activity(mode, counter()), ui.Text("below"))
	})
	h := utils.Render(t, app(), utils.WithSize(10, 2))
	setN(5)
	h.Flush()
	elementExpectLines(t, h, "n=5", "below")

	setMode(ui.ActivityHidden)
	h.Flush()
	elementExpectLines(t, h, "below")

	setMode(ui.ActivityVisible)
	h.Flush()
	elementExpectLines(t, h, "n=5", "below")
}

func TestActivityMountedHiddenRendersItsContentWhenShown(t *testing.T) {
	var renders atomic.Int32
	var setMode func(ui.ActivityMode)
	content := ui.Component0(func(*ui.Ctx) ui.Node {
		renders.Add(1)
		return ui.Text("content")
	})
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		mode, set := ui.UseState(c, ui.ActivityHidden)
		setMode = set
		return ui.Col(ui.Props{}, ui.Text("top"), ui.Activity(mode, content()))
	})
	h := utils.Render(t, app(), utils.WithSize(10, 2))
	elementExpectLines(t, h, "top")
	if renders.Load() == 0 {
		t.Fatal("a hidden Activity did not render its content in the background")
	}
	setMode(ui.ActivityVisible)
	h.Flush()
	elementExpectLines(t, h, "top", "content")
}

func TestStrictModeDoubleInvokesOnlyInsideIt(t *testing.T) {
	var log []string
	probe := ui.Component(func(c *ui.Ctx, name string) ui.Node {
		log = append(log, name+":render")
		ui.UseEffect(c, func() ui.Cleanup {
			log = append(log, name+":mount")
			return func() { log = append(log, name+":cleanup") }
		}, ui.OnMount)
		return ui.Text(name)
	})
	h := utils.Render(t, ui.Col(ui.Props{}, probe("outside"), ui.StrictMode(probe("inside"))), utils.WithSize(10, 2))
	elementExpectLines(t, h, "outside", "inside")
	want := []string{
		"outside:render", "inside:render", "inside:render",
		"outside:mount", "inside:mount", "inside:cleanup", "inside:mount",
	}
	if !slices.Equal(log, want) {
		t.Fatalf("log = %q\nwant  %q", log, want)
	}
}

func TestProfilerReportsMountThenUpdate(t *testing.T) {
	var phases []string
	var setN func(int)
	counter := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, set := ui.UseState(c, 0)
		setN = set
		return ui.Textf(ui.Style{}, "n=%d", n)
	})
	onRender := func(id, phase string, _, _ time.Duration) { phases = append(phases, id+":"+phase) }
	h := utils.Render(t, ui.Profiler(ui.ProfilerProps{ID: "p", OnRender: onRender}, counter()))
	setN(1)
	h.Flush()
	if want := []string{"p:mount", "p:update"}; !slices.Equal(phases, want) {
		t.Fatalf("phases = %q, want %q", phases, want)
	}
}

func TestProfilerIgnoresCommitsThatRenderNothingInside(t *testing.T) {
	var reports atomic.Int32
	var setOutside func(int)
	outside := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, set := ui.UseState(c, 0)
		setOutside = set
		return ui.Textf(ui.Style{}, "outside=%d", n)
	})
	onRender := func(string, string, time.Duration, time.Duration) { reports.Add(1) }
	h := utils.Render(t, ui.Col(ui.Props{},
		ui.Profiler(ui.ProfilerProps{ID: "p", OnRender: onRender}, ui.Text("inside")),
		outside(),
	), utils.WithSize(12, 2))
	setOutside(1)
	h.Flush()
	h.ExpectText("outside=1")
	if got := reports.Load(); got != 1 {
		t.Fatalf("the Profiler reported %d commits, want only the mount", got)
	}
}

func TestProfilerReportsTheTimeSpentRenderingInside(t *testing.T) {
	const work = 20 * time.Millisecond
	type report struct {
		phase        string
		actual, base time.Duration
	}
	var reports []report
	slow := ui.Memo0(func(*ui.Ctx) ui.Node {
		for start := time.Now(); time.Since(start) < work; {
		}
		return ui.Text("slow")
	})
	var setN func(int)
	quick := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, set := ui.UseState(c, 0)
		setN = set
		return ui.Textf(ui.Style{}, "quick=%d", n)
	})
	onRender := func(_, phase string, actual, base time.Duration) {
		reports = append(reports, report{phase, actual, base})
	}
	h := utils.Render(t, ui.Profiler(ui.ProfilerProps{ID: "p", OnRender: onRender}, slow(), quick()))
	setN(1)
	h.Flush()

	if len(reports) != 2 || reports[0].phase != "mount" || reports[1].phase != "update" {
		t.Fatalf("reports = %+v, want a mount and an update", reports)
	}
	if mount := reports[0]; mount.actual < work || mount.base < work {
		t.Errorf("mount: actualDuration %v, baseDuration %v; want both to include the %v the slow component rendered for", mount.actual, mount.base, work)
	}
	// The update renders only the quick component: the slow one, memoized, still counts toward
	// what rendering everything would take.
	if update := reports[1]; update.base-update.actual < work {
		t.Errorf("update: actualDuration %v, baseDuration %v; want the base to exceed the actual by the slow component's %v", update.actual, update.base, work)
	}
}

// elementRerenderingParent mounts a parent component that renders child(n) for its state n and
// returns a function that bumps n from 0 to 1 and flushes the re-render.
func elementRerenderingParent(t *testing.T, child func(n int) ui.Node) (*utils.Harness, func()) {
	t.Helper()
	var setN func(int)
	parent := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, set := ui.UseState(c, 0)
		setN = set
		return ui.Col(ui.Props{}, ui.Textf(ui.Style{}, "parent=%d", n), child(n))
	})
	h := utils.Render(t, parent(), utils.WithSize(20, 4))
	return h, func() {
		setN(1)
		h.Flush()
		h.ExpectText("parent=1")
	}
}

// elementMountLabel returns a component that shows its label and the sequence number of the
// mount that created it, so a remount shows up as a new number.
func elementMountLabel() func(label string, children ...ui.Node) *ui.Element {
	var mounts atomic.Int32
	return ui.Component(func(c *ui.Ctx, label string) ui.Node {
		n, _ := ui.UseStateInit(c, func() int32 { return mounts.Add(1) })
		return ui.Textf(ui.Style{}, "%s#%d", label, n)
	})
}

func elementGatedResource(gate <-chan struct{}, value string) *ui.Resource[string] {
	return ui.NewResource(context.Background(), func(context.Context) (string, error) {
		<-gate
		return value, nil
	})
}

func elementPanicMessage(fn func()) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg = fmt.Sprint(r)
		}
	}()
	fn()
	return ""
}

// elementExpectLines fails unless the screen, with trailing blanks trimmed from every line and
// trailing empty lines dropped, is exactly want.
func elementExpectLines(t *testing.T, h *utils.Harness, want ...string) {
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

type elementCardProps struct{ Title string }
