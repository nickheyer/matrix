package matrix_test

import (
	"cmp"
	"fmt"
	"strings"
	"testing"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestIncrementalPaintMatchesAFreshMount(t *testing.T) {
	type row struct {
		text string
		fg   ui.Color
	}
	states := make([][]row, 0, 14)
	rows := make([]row, 6)
	for i := range rows {
		rows[i] = row{text: "row", fg: ui.NoColor}
	}
	states = append(states, rows)
	for step := range 12 {
		rows = append([]row(nil), rows...)
		rows[step%len(rows)] = row{text: strings.Repeat("x", step+1), fg: ui.RGB(uint8(step*20), 0, 0)}
		states = append(states, rows)
	}
	states = append(states, append(append([]row(nil), rows[:2]...), rows[3:]...))

	damageSteps(t, 30, 8, len(states)-1, func(step int) ui.Node {
		texts := make([]ui.Node, len(states[step]))
		for i, r := range states[step] {
			texts[i] = ui.Text(r.text, ui.Style{FG: r.fg})
		}
		return ui.Col(ui.Props{Style: ui.Style{Width: ui.Cells(30), Height: ui.Cells(8)}}, texts...)
	})
}

func TestRepaintAfterEachKindOfChangeMatchesAFreshMount(t *testing.T) {
	pick := func(step int, values ...int) int { return values[step%len(values)] }
	box := func(st ui.Style, children ...ui.Node) ui.Node {
		st.Position = ui.PositionAbsolute
		return ui.Box(ui.Props{Style: st}, children...)
	}
	grid := func(n, cols int, text func(i int) string) []ui.Node {
		cells := make([]ui.Node, 0, n)
		for i := range n {
			if s := text(i); s != "" {
				cells = append(cells, box(ui.Style{Left: ui.Int(i % cols * 5), Top: ui.Int(i / cols), Width: ui.Cells(4), Height: ui.Cells(1), BG: ui.RGB(uint8(i*5), 40, 40)}, ui.Text(s)))
			}
		}
		return cells
	}
	red, blue := ui.RGB(120, 0, 0), ui.RGB(0, 0, 120)
	for _, tc := range []struct {
		name  string
		steps int
		scene func(step int) []ui.Node
		w, h  int
	}{
		{"text changes length", 4, func(step int) []ui.Node {
			return []ui.Node{ui.Text([]string{"short", "a much longer line of text here", "", "mid length"}[step%4], ui.Style{BG: red})}
		}, 0, 0},
		{"a box moves", 4, func(step int) []ui.Node {
			return []ui.Node{box(ui.Style{Left: ui.Int(pick(step, 2, 9, 15, 4)), Top: ui.Int(2), Width: ui.Cells(6), Height: ui.Cells(3), BG: red}, ui.Text("box"))}
		}, 0, 0},
		{"a box shrinks to nothing and grows back", 4, func(step int) []ui.Node {
			return []ui.Node{box(ui.Style{Left: ui.Int(3), Top: ui.Int(1), Width: ui.Cells(pick(step, 12, 6, 1, 0, 9)), Height: ui.Cells(3), BG: red})}
		}, 0, 0},
		{"a shadowed box moves", 3, func(step int) []ui.Node {
			return []ui.Node{box(ui.Style{Left: ui.Int(pick(step, 1, 8, 3)), Top: ui.Int(pick(step, 1, 4, 2)), Width: ui.Cells(7), Height: ui.Cells(3), BG: red, Shadow: true})}
		}, 0, 0},
		{"a translucent bordered box moves", 3, func(step int) []ui.Node {
			return []ui.Node{box(ui.Style{Left: ui.Int(pick(step, 1, 6, 12)), Top: ui.Int(1), Width: ui.Cells(9), Height: ui.Cells(4), BG: ui.RGBA(0, 0, 200, 120), Border: ui.BorderRounded, BorderTitle: "glass"})}
		}, 0, 0},
		{"nodes are removed and added back", 3, func(step int) []ui.Node {
			keep := [][]bool{{true, true, true, true, true}, {true, true, false, true, true}, {false, true, false, true, false}, {true, true, true, true, true}}[step]
			var items []ui.Node
			for i, k := range keep {
				if k {
					items = append(items, ui.Text(fmt.Sprintf("item %d", i), ui.Style{BG: blue}))
				}
			}
			return []ui.Node{box(ui.Style{Left: ui.Int(14), Top: ui.Int(0)}, items...)}
		}, 0, 0},
		{"keyed siblings are reordered", 2, func(step int) []ui.Node {
			items := make([]ui.Node, 4)
			for i := range items {
				j := i
				if step == 1 {
					j = 3 - i
				}
				items[i] = ui.Keyed(fmt.Sprint(j), ui.Text(fmt.Sprintf("keyed %d", j), ui.Style{BG: ui.RGB(uint8(40*j), 90, 0)}))
			}
			return []ui.Node{box(ui.Style{Left: ui.Int(10), Top: ui.Int(1)}, items...)}
		}, 0, 0},
		{"overlapping boxes swap z-order", 2, func(step int) []ui.Node {
			return []ui.Node{
				box(ui.Style{Left: ui.Int(2), Top: ui.Int(1), Width: ui.Cells(8), Height: ui.Cells(4), BG: red, ZIndex: pick(step, 1, 0)}, ui.Text("first")),
				box(ui.Style{Left: ui.Int(5), Top: ui.Int(2), Width: ui.Cells(8), Height: ui.Cells(4), BG: blue}, ui.Text("second")),
			}
		}, 0, 0},
		{"a layer moves", 4, func(step int) []ui.Node {
			return []ui.Node{box(ui.Style{Left: ui.Int(pick(step, 1, 10, 4, 18)), Top: ui.Int(pick(step, 1, 3, 2, 0)), Width: ui.Cells(10), Height: ui.Cells(4),
				BG: red, Border: ui.BorderSingle, BorderTitle: "layer", Shadow: true, Layer: true}, ui.Text("contents"))}
		}, 0, 0},
		{"a layer's contents change", 3, func(step int) []ui.Node {
			return []ui.Node{box(ui.Style{Left: ui.Int(4), Top: ui.Int(1), Width: ui.Cells(14), Height: ui.Cells(4), BG: red, Border: ui.BorderSingle, Layer: true},
				ui.Text([]string{"first", "second text", "", "x"}[step]))}
		}, 0, 0},
		{"a layer is resized", 3, func(step int) []ui.Node {
			return []ui.Node{box(ui.Style{Left: ui.Int(4), Top: ui.Int(1), Width: ui.Cells(pick(step, 14, 8, 20)), Height: ui.Cells(pick(step, 4, 6, 2)), BG: red, Border: ui.BorderSingle, Layer: true},
				ui.Text("resized"))}
		}, 0, 0},
		{"a layer next to a changing node is left as it was", 3, func(step int) []ui.Node {
			return []ui.Node{
				box(ui.Style{Left: ui.Int(2), Top: ui.Int(1), Width: ui.Cells(10), Height: ui.Cells(4), BG: blue, Border: ui.BorderSingle, Layer: true}, ui.Text("static")),
				box(ui.Style{Left: ui.Int(pick(step, 8, 9, 7, 10)), Top: ui.Int(3), Width: ui.Cells(8), Height: ui.Cells(2), BG: red}, ui.Text(fmt.Sprint("tick ", step))),
			}
		}, 0, 0},
		{"a scroll offset changes", 4, func(step int) []ui.Node {
			lines := make([]ui.Node, 8)
			for i := range lines {
				lines[i] = ui.Text(fmt.Sprintf("scrolled %d", i))
			}
			return []ui.Node{ui.Box(ui.Props{ScrollY: pick(step, 0, 1, 3, 2, 0), Style: ui.Style{
				Position: ui.PositionAbsolute, Left: ui.Int(6), Top: ui.Int(1), Width: ui.Cells(14), Height: ui.Cells(5), BG: blue, Border: ui.BorderRounded, Overflow: ui.OverflowScroll,
			}}, lines...)}
		}, 0, 0},
		{"a horizontal scroll offset changes", 3, func(step int) []ui.Node {
			return []ui.Node{ui.Row(ui.Props{ScrollX: pick(step, 0, 4, 9, 2), Style: ui.Style{
				Position: ui.PositionAbsolute, Left: ui.Int(3), Top: ui.Int(2), Width: ui.Cells(10), Height: ui.Cells(1), BG: blue, Overflow: ui.OverflowScroll,
			}}, ui.Text("0123456789abcdefghij", ui.Style{Width: ui.Cells(20), NoShrink: true}))}
		}, 0, 0},
		{"children overflow their changing parent", 4, func(step int) []ui.Node {
			return []ui.Node{box(ui.Style{Left: ui.Int(pick(step, 2, 2, 2, 5)), Top: ui.Int(2), Width: ui.Cells(4), Height: ui.Cells(3), BG: []ui.Color{red, blue, red, blue}[step%4]},
				ui.Text([]string{"overflowing text", "overflowing text", "short", "overflowing again"}[step%4], ui.Style{Width: ui.Cells(18), NoShrink: true}),
				box(ui.Style{Left: ui.Int(6), Top: ui.Int(1), Width: ui.Cells(5), Height: ui.Cells(1), BG: blue}, ui.Text("abs")),
				ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(6), Height: ui.Cells(1), NoShrink: true}},
					ui.Text("nested overflow", ui.Style{Width: ui.Cells(15), NoShrink: true, BG: ui.RGB(0, 90, 0)})),
			)}
		}, 0, 0},
		{"a few of many nodes change", 4, func(step int) []ui.Node {
			return grid(48, 6, func(i int) string {
				if (i*7+step*3)%5 == 0 {
					return fmt.Sprintf("%d!", step)
				}
				return fmt.Sprintf("c%02d", i)
			})
		}, 0, 0},
		{"most of many nodes change", 3, func(step int) []ui.Node {
			return grid(48, 6, func(i int) string {
				if (i+step)%4 != 0 {
					return fmt.Sprintf("%d!", step)
				}
				return fmt.Sprintf("c%02d", i)
			})
		}, 0, 0},
		{"many nodes are removed at once", 3, func(step int) []ui.Node {
			return grid(36, 6, func(i int) string {
				if step == 1 || step == 3 && i%2 == 1 {
					return ""
				}
				return fmt.Sprintf("c%02d", i)
			})
		}, 0, 0},
		{"changes far apart from each other", 3, func(step int) []ui.Node {
			dots := make([]ui.Node, 16)
			for i := range dots {
				dots[i] = box(ui.Style{Left: ui.Int(i * 10), Top: ui.Int(i * 5)}, ui.Text(fmt.Sprintf("%c", 'a'+(i+step)%26), ui.Style{BG: red}))
			}
			return dots
		}, 170, 82},
		{"wide glyphs shift next to wide glyphs", 4, func(step int) []ui.Node {
			return []ui.Node{ui.Row(ui.Props{Style: ui.Style{Position: ui.PositionAbsolute, Left: ui.Int(1), Top: ui.Int(3)}},
				ui.Text("世界世"), ui.Text([]string{"ab", "日本", "a日", "x", "日"}[step]), ui.Text("界世界ab"),
			)}
		}, 0, 0},
		{"a portal opens, moves and closes", 4, func(step int) []ui.Node {
			if step == 0 || step == 3 {
				return nil
			}
			return []ui.Node{ui.Portal(ui.PortalProps{}, box(ui.Style{Left: ui.Int(pick(step, 0, 3, 12, 0, 6)), Top: ui.Int(2), Width: ui.Cells(9), Height: ui.Cells(4), BG: red, Border: ui.BorderDouble, Shadow: true}, ui.Text("popup")))}
		}, 0, 0},
		{"two portals swap z-order", 2, func(step int) []ui.Node {
			return []ui.Node{
				ui.Portal(ui.PortalProps{ZIndex: pick(step, 2, 1)}, box(ui.Style{Left: ui.Int(2), Top: ui.Int(1), Width: ui.Cells(8), Height: ui.Cells(3), BG: red}, ui.Text("one"))),
				ui.Portal(ui.PortalProps{ZIndex: pick(step, 1, 2)}, box(ui.Style{Left: ui.Int(6), Top: ui.Int(2), Width: ui.Cells(8), Height: ui.Cells(3), BG: blue}, ui.Text("two"))),
			}
		}, 0, 0},
		{"a canvas that copies cells from outside its rect changes", 3, func(step int) []ui.Node {
			return []ui.Node{ui.Canvas(func(buf *ui.Buffer, r ui.Rect) {
				for x := 0; x < r.W; x++ {
					c := buf.At(r.X+x+step, 0)
					buf.SetCell(r.X+x, r.Y, c)
				}
			}, ui.Props{Style: ui.Style{Position: ui.PositionAbsolute, Left: ui.Int(4), Top: ui.Int(3), Width: ui.Cells(8), Height: ui.Cells(1)}})}
		}, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, h := cmp.Or(tc.w, 30), cmp.Or(tc.h, 8)
			damageSteps(t, w, h, tc.steps, func(step int) ui.Node {
				return ui.Col(ui.Props{}, append(damageBackdrop(h), tc.scene(step)...)...)
			})
		})
	}
}

func TestTheCursorFollowsItsNodeThroughRepaints(t *testing.T) {
	type state struct {
		x      int
		active bool
		label  string
		second bool
		shape  ui.CursorShape
	}
	states := []state{
		{x: 1, active: true, label: "a"},
		{x: 4, active: true, label: "a"},
		{x: 4, active: true, label: "a changed label"},
		{x: 4, active: true, label: "a changed label", shape: ui.CursorBar},
		{x: 4, active: false, label: "b"},
		{x: 2, active: true, label: "b"},
		{x: 3, active: true, label: "c", second: true},
		{x: 4, active: true, label: "c", second: true},
		{x: 4, active: true, label: "c"},
	}
	scene := func(step int) ui.Node {
		s := states[step]
		nodes := append(damageBackdrop(8),
			ui.Box(ui.Props{Style: ui.Style{Position: ui.PositionAbsolute, Left: ui.Int(2), Top: ui.Int(2), Width: ui.Cells(12), Height: ui.Cells(1), BG: ui.RGB(20, 20, 60)}},
				ui.TextProps("input field", ui.Props{Cursor: ui.CursorRequest{Active: s.active, X: s.x, Shape: s.shape}})),
			ui.Box(ui.Props{Style: ui.Style{Position: ui.PositionAbsolute, Left: ui.Int(16), Top: ui.Int(5), Width: ui.Cells(14), Height: ui.Cells(1), BG: ui.RGB(60, 20, 20)}},
				ui.Text(s.label)),
		)
		if s.second {
			nodes = append(nodes, ui.Box(ui.Props{
				Cursor: ui.CursorRequest{Active: true, X: 1, Shape: ui.CursorUnderline},
				Style:  ui.Style{Position: ui.PositionAbsolute, Left: ui.Int(20), Top: ui.Int(1), Width: ui.Cells(6), Height: ui.Cells(1), BG: ui.RGB(20, 60, 20)},
			}))
		}
		return ui.Col(ui.Props{}, nodes...)
	}
	h, setStep := damageMount(t, 30, 8, scene)
	vt := utils.NewVT(30, 8)
	vt.Feed(h.Terminal().TakeOutput())
	for step := 1; step < len(states); step++ {
		setStep(step)
		vt.Feed(h.Terminal().TakeOutput())
		want := utils.NewVT(30, 8)
		want.Feed(utils.Render(t, scene(step), utils.WithSize(30, 8)).Terminal().TakeOutput())
		if vt.CursorVisible != want.CursorVisible || want.CursorVisible && (vt.X != want.X || vt.Y != want.Y || vt.CursorShape != want.CursorShape) {
			t.Fatalf("step %d: cursor visible=%v at (%d,%d) shape %d, a fresh mount shows visible=%v at (%d,%d) shape %d",
				step, vt.CursorVisible, vt.X, vt.Y, vt.CursorShape, want.CursorVisible, want.X, want.Y, want.CursorShape)
		}
	}
}

func TestASmallChangeLeavesTheRestOfTheScreenUnpainted(t *testing.T) {
	draws := 0
	watched := damageWatchedCanvas(&draws)
	h, setStep := damageMount(t, 30, 8, func(step int) ui.Node {
		nodes := append([]ui.Node{watched()}, damageBackdrop(6)...)
		nodes = append(nodes, ui.Text(fmt.Sprint("counter ", step)))
		if left := []int{0, 0, 4, 20}[step]; left > 0 {
			nodes = append(nodes, ui.Box(ui.Props{Style: ui.Style{Position: ui.PositionAbsolute, Left: ui.Int(left), Width: ui.Cells(3), Height: ui.Cells(1), BG: ui.RGB(1, 2, 3)}}))
		}
		return ui.Col(ui.Props{}, nodes...)
	})
	if draws != 1 {
		t.Fatalf("the first frame drew the canvas %d times", draws)
	}
	setStep(1)
	if draws != 1 || !h.Contains("counter 1") {
		t.Fatalf("a change on the last row repainted the canvas on the first row (%d draws):\n%s", draws, h.PlainText())
	}
	setStep(2)
	if draws != 2 {
		t.Fatalf("a box placed over the canvas did not repaint it (%d draws, want 2)", draws)
	}
	setStep(3)
	if draws != 3 || !strings.HasPrefix(h.PlainText(), "watched") {
		t.Fatalf("a box moving off the canvas did not repaint what it uncovered (%d draws, want 3):\n%s", draws, h.PlainText())
	}
}

func TestALargeChangeRepaintsTheWholeScreen(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(h *utils.Harness, setStep func(int))
		fresh  []utils.Option
	}{
		{"most rows change", func(_ *utils.Harness, setStep func(int)) { setStep(1) }, []utils.Option{utils.WithSize(30, 8)}},
		{"the theme changes", func(h *utils.Harness, _ func(int)) {
			h.Root().SetTheme(&ui.Nord)
			h.Flush()
		}, []utils.Option{utils.WithSize(30, 8), utils.WithRootOptions(ui.WithTheme(&ui.Nord))}},
		{"the terminal is resized", func(h *utils.Harness, _ func(int)) { h.Resize(28, 9) }, []utils.Option{utils.WithSize(28, 9)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draws := 0
			watched := damageWatchedCanvas(&draws)
			step := 0
			scene := func(s int) ui.Node {
				step = s
				nodes := []ui.Node{watched()}
				for i := range 7 {
					nodes = append(nodes, ui.Text(strings.Repeat(fmt.Sprintf("%d%d ", s, i), 9), ui.Style{BG: ui.RGB(uint8(30*s), 0, 0)}))
				}
				return ui.Col(ui.Props{}, nodes...)
			}
			h, setStep := damageMount(t, 30, 8, scene)
			tc.change(h, setStep)
			if draws != 2 {
				t.Fatalf("the canvas was drawn %d times, want once more after the change", draws)
			}
			fresh := utils.Render(t, scene(step), tc.fresh...)
			if d := damageScreenDiff(h.Screen(), fresh.Screen()); d != "" {
				t.Fatalf("the repainted screen differs from a fresh mount: %s\nrepainted:\n%s\nfresh:\n%s", d, h.PlainText(), fresh.PlainText())
			}
		})
	}
}

func TestAFrameThatHasShownTooManyLinkTargetsIsRepaintedWhole(t *testing.T) {
	const docs = "https://example.com/docs"
	page := func(step int) string { return fmt.Sprint("https://example.com/page/", step) }
	draws := 0
	watched := damageWatchedCanvas(&draws)
	h, setStep := damageMount(t, 30, 3, func(step int) ui.Node {
		return ui.Col(ui.Props{},
			watched(),
			ui.Text("docs", ui.Style{LinkURL: docs}),
			ui.Text("page", ui.Style{LinkURL: page(step)}),
		)
	})
	vt := utils.NewVT(30, 3)
	vt.Feed(h.Terminal().TakeOutput())
	// A frame that is kept for the next paint remembers every link target it has shown, so one
	// that has collected more than a thousand of them is dropped and painted again from nothing.
	const steps = 1100
	for step := 1; step <= steps; step++ {
		setStep(step)
		vt.Feed(h.Terminal().TakeOutput())
	}
	if draws != 2 {
		t.Fatalf("after %d link targets the canvas beside them was drawn %d times, want once at first and once when the frame was dropped", steps, draws)
	}
	if got := vt.At(0, 1).Link; got != docs {
		t.Errorf("the unchanged link leads to %q, want %q", got, docs)
	}
	if got := vt.At(0, 2).Link; got != page(steps) {
		t.Errorf("the changing link leads to %q, want %q", got, page(steps))
	}
}

func TestLargeCanvasRepaintsIncrementallyWithoutFullScreenRedraw(t *testing.T) {
	watchedDraws := 0
	watched := damageWatchedCanvas(&watchedDraws)
	largeDraws := 0
	label := "frame-0"
	var canvasRef *ui.HostNode

	app := ui.Component0(func(*ui.Ctx) ui.Node {
		return ui.Col(ui.Props{},
			watched(),
			ui.Canvas(func(buf *ui.Buffer, r ui.Rect) {
				largeDraws++
				buf.DrawText(r.X, r.Y, r.W, label, ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
			}, ui.Props{
				Ref:   func(n *ui.HostNode) { canvasRef = n },
				Style: ui.Style{Width: ui.Cells(30), Height: ui.Cells(7)},
			}),
		)
	})

	h := utils.Render(t, app(), utils.WithSize(30, 8))
	if watchedDraws != 1 || largeDraws != 1 {
		t.Fatalf("initial mount: watchedDraws=%d largeDraws=%d, want 1, 1", watchedDraws, largeDraws)
	}
	if canvasRef == nil {
		t.Fatal("canvas ref was not attached")
	}
	if st := h.Root().LastFrameStats(); st.CanvasOnlyPaint {
		t.Fatal("initial full paint reported CanvasOnlyPaint=true")
	}

	label = "frame-1"
	canvasRef.Invalidate()
	h.Flush()

	if watchedDraws != 1 {
		t.Fatalf("large canvas repaint redrew sibling watched canvas (%d draws, want 1)", watchedDraws)
	}
	if largeDraws != 2 {
		t.Fatalf("large canvas was drawn %d times, want 2", largeDraws)
	}
	if !h.Contains("frame-1") {
		t.Fatalf("screen does not contain updated canvas text:\n%s", h.PlainText())
	}
	st := h.Root().LastFrameStats()
	if !st.CanvasOnlyPaint {
		t.Fatal("large canvas-only repaint reported CanvasOnlyPaint=false, want true")
	}
	if st.LayoutVisited != 0 {
		t.Fatalf("canvas-only invalidation visited %d layout nodes, want 0", st.LayoutVisited)
	}
	if st.BytesWritten <= 0 {
		t.Fatalf("BytesWritten = %d, want > 0", st.BytesWritten)
	}
}

func TestASmallChangeWritesASmallUpdate(t *testing.T) {
	h, setStep := damageMount(t, 80, 24, func(step int) ui.Node {
		rows := make([]ui.Node, 24)
		for i := range rows {
			text := strings.Repeat(fmt.Sprintf("%02d-", i), 26)
			if i == 12 && step == 1 {
				text = "X" + text[1:]
			}
			rows[i] = ui.Text(text, ui.Style{FG: ui.RGB(uint8(i*10), 200, 100), BG: ui.RGB(10, 10, uint8(i*5))})
		}
		return ui.Col(ui.Props{}, rows...)
	})
	full := len(h.Terminal().TakeOutput())
	setStep(1)
	small := len(h.Terminal().TakeOutput())
	if small == 0 || small*20 > full {
		t.Fatalf("changing one cell wrote %d bytes; the first frame wrote %d", small, full)
	}
}

func TestAnUnchangedRerenderWritesNothing(t *testing.T) {
	scene := func() ui.Node {
		return ui.Col(ui.Props{}, append(damageBackdrop(6),
			ui.Box(ui.Props{Style: ui.Style{Position: ui.PositionAbsolute, Left: ui.Int(3), Top: ui.Int(1), Width: ui.Cells(10), Height: ui.Cells(3), BG: ui.RGBA(0, 0, 200, 100), Border: ui.BorderRounded, Shadow: true}}),
			ui.TextProps("input", ui.Props{Cursor: ui.CursorRequest{Active: true, X: 2}}),
		)...)
	}
	h := utils.Render(t, scene(), utils.WithSize(30, 8))
	if h.Terminal().TakeOutput() == "" {
		t.Fatal("the first frame wrote nothing")
	}
	h.ReRender(scene())
	if out := h.Terminal().TakeOutput(); out != "" {
		t.Fatalf("re-rendering the same tree wrote %q", out)
	}
}

func BenchmarkPaintSmallChange(b *testing.B) {
	var setLabel func(string)
	label := ui.Component0(func(c *ui.Ctx) ui.Node {
		text, set := ui.UseState(c, "cell-30-2 some text")
		setLabel = set
		return ui.Text(text, ui.Style{Width: ui.Cells(30), FG: ui.RGB(200, 200, 200)})
	})
	rows := make([]ui.Node, 65)
	for i := range rows {
		cells := make([]ui.Node, 6)
		for c := range cells {
			cells[c] = ui.Text(fmt.Sprintf("cell-%02d-%d some text", i, c), ui.Style{Width: ui.Cells(30), FG: ui.RGB(200, 200, 200)})
		}
		if i == 30 {
			cells[2] = label()
		}
		rows[i] = ui.Row(ui.Props{Style: ui.Style{Gap: 2}}, cells...)
	}
	h := utils.Render(b, ui.Col(ui.Props{Style: ui.Style{BG: ui.RGB(10, 10, 20)}}, rows...), utils.WithSize(240, 67))
	texts := [2]string{"cell-30-2 other text", "cell-30-2 some text"}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		setLabel(texts[i&1])
		h.Flush()
	}
}

// damageBackdrop returns n rows of distinct text to fill the screen behind the nodes under test,
// so that a cell left stale by a repaint shows up as a difference.
func damageBackdrop(n int) []ui.Node {
	rows := make([]ui.Node, n)
	for i := range rows {
		rows[i] = ui.Text(strings.Repeat(fmt.Sprintf("%c%d·", 'a'+i, i), 12), ui.Style{FG: ui.RGB(150, uint8(20*i), 170)})
	}
	return rows
}

// damageWatchedCanvas returns a memoized canvas that writes "watched" and counts its draws in
// draws. Being memoized, it is only drawn when the frame repaints the cells it covers.
func damageWatchedCanvas(draws *int) func(children ...ui.Node) *ui.Element {
	return ui.Memo0(func(*ui.Ctx) ui.Node {
		return ui.Canvas(func(buf *ui.Buffer, r ui.Rect) {
			*draws++
			buf.DrawText(r.X, r.Y, r.W, "watched", ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
		}, ui.Props{Style: ui.Style{Width: ui.Cells(7), Height: ui.Cells(1)}})
	})
}

// damageMount mounts scene(0) behind a state hook in a w x h terminal and returns the harness
// and a function that moves the app to scene(step) and flushes the frame.
func damageMount(t *testing.T, w, h int, scene func(step int) ui.Node) (*utils.Harness, func(step int)) {
	t.Helper()
	var setStep func(int)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		step, set := ui.UseState(c, 0)
		setStep = set
		return scene(step)
	})
	mounted := utils.Render(t, app(), utils.WithSize(w, h))
	return mounted, func(step int) {
		setStep(step)
		mounted.Flush()
	}
}

// damageSteps mounts scene(0) and moves it through scene(1) .. scene(steps), failing as soon as
// the repainted screen differs from a fresh mount of the same scene.
func damageSteps(t *testing.T, w, h, steps int, scene func(step int) ui.Node) {
	t.Helper()
	mounted, setStep := damageMount(t, w, h, scene)
	for step := 1; step <= steps; step++ {
		setStep(step)
		fresh := utils.Render(t, scene(step), utils.WithSize(w, h))
		if d := damageScreenDiff(mounted.Screen(), fresh.Screen()); d != "" {
			t.Fatalf("step %d: the repainted screen differs from a fresh mount: %s\nrepainted:\n%s\nfresh:\n%s", step, d, mounted.PlainText(), fresh.PlainText())
		}
	}
}

// damageScreenDiff describes the first cell where got and want differ, or returns "".
func damageScreenDiff(got, want *ui.Buffer) string {
	if got.Width != want.Width || got.Height != want.Height {
		return fmt.Sprintf("size %dx%d, want %dx%d", got.Width, got.Height, want.Width, want.Height)
	}
	for i := range want.Cells {
		if a, b := got.Cells[i], want.Cells[i]; !a.Equal(b) {
			return fmt.Sprintf("cell (%d,%d) is %q fg %v bg %v w%d, want %q fg %v bg %v w%d",
				i%want.Width, i/want.Width, utils.CellGlyph(a), a.FG, a.BG, a.Width, utils.CellGlyph(b), b.FG, b.BG, b.Width)
		}
	}
	return ""
}
