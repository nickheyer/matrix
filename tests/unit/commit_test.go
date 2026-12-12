package matrix_test

import (
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestEffectKindsRunInsertionThenLayoutThenPassive(t *testing.T) {
	var log []string
	probe := ui.Component(func(c *ui.Ctx, name string) ui.Node {
		ui.UseInsertionEffect(c, func() ui.Cleanup { log = append(log, name+":insertion"); return nil }, ui.OnMount)
		ui.UseLayoutEffect(c, func() ui.Cleanup { log = append(log, name+":layout"); return nil }, ui.OnMount)
		ui.UseEffect(c, func() ui.Cleanup { log = append(log, name+":passive"); return nil }, ui.OnMount)
		return ui.Box(ui.Props{}, c.Children()...)
	})
	utils.Render(t, probe("parent", probe("child")))
	want := []string{
		"child:insertion", "parent:insertion",
		"child:layout", "parent:layout",
		"child:passive", "parent:passive",
	}
	if !slices.Equal(log, want) {
		t.Fatalf("effects ran in order %q\nwant %q", log, want)
	}
}

func TestHostRefIsAttachedAfterInsertionEffectsAndLaidOutBeforePassiveEffects(t *testing.T) {
	var log []string
	ref := &ui.Ref[*ui.HostNode]{}
	seen := func(kind string) {
		log = append(log, fmt.Sprintf("%s attached=%v rect=%+v", kind, ref.Current != nil, ref.Current.Rect()))
	}
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseInsertionEffect(c, func() ui.Cleanup { seen("insertion"); return nil }, ui.OnMount)
		ui.UseLayoutEffect(c, func() ui.Cleanup { seen("layout"); return nil }, ui.OnMount)
		ui.UseEffect(c, func() ui.Cleanup { seen("passive"); return nil }, ui.OnMount)
		return ui.Box(ui.Props{Ref: ref, Style: ui.Style{Width: ui.Cells(5), Height: ui.Cells(2)}})
	})
	utils.Render(t, app(), utils.WithSize(20, 4))
	want := []string{
		"insertion attached=false rect={X:0 Y:0 W:0 H:0}",
		"layout attached=true rect={X:0 Y:0 W:0 H:0}",
		"passive attached=true rect={X:0 Y:0 W:5 H:2}",
	}
	if !slices.Equal(log, want) {
		t.Fatalf("what each effect saw of the ref:\n%s\nwant:\n%s", strings.Join(log, "\n"), strings.Join(want, "\n"))
	}
}

func TestHandlerPropsTakeEffectWhenAddedSwappedAndRemoved(t *testing.T) {
	focusTarget := func(h *utils.Harness) {
		h.Root().SetFocus("target")
		h.Flush()
	}
	tests := []struct {
		name string
		set  func(p *ui.Props, call func())
		fire func(h *utils.Harness)
	}{
		{
			name: "OnKeyDown",
			set:  func(p *ui.Props, call func()) { p.OnKeyDown = func(*ui.KeyEvent) { call() } },
			fire: func(h *utils.Harness) { focusTarget(h); h.Press("k") },
		},
		{
			name: "OnKeyDownCapture",
			set:  func(p *ui.Props, call func()) { p.OnKeyDownCapture = func(*ui.KeyEvent) { call() } },
			fire: func(h *utils.Harness) { focusTarget(h); h.Press("k") },
		},
		{
			name: "OnKeyUp",
			set:  func(p *ui.Props, call func()) { p.OnKeyUp = func(*ui.KeyEvent) { call() } },
			fire: func(h *utils.Harness) { focusTarget(h); h.ReleaseKey(ui.KeyEnter) },
		},
		{
			name: "OnKeyUpCapture",
			set:  func(p *ui.Props, call func()) { p.OnKeyUpCapture = func(*ui.KeyEvent) { call() } },
			fire: func(h *utils.Harness) { focusTarget(h); h.ReleaseKey(ui.KeyEnter) },
		},
		{
			name: "OnClick",
			set:  func(p *ui.Props, call func()) { p.OnClick = func(*ui.MouseEvent) { call() } },
			fire: func(h *utils.Harness) { h.Click(1, 0) },
		},
		{
			name: "OnClickCapture",
			set:  func(p *ui.Props, call func()) { p.OnClickCapture = func(*ui.MouseEvent) { call() } },
			fire: func(h *utils.Harness) { h.Click(1, 0) },
		},
		{
			name: "OnMouseDown",
			set:  func(p *ui.Props, call func()) { p.OnMouseDown = func(*ui.MouseEvent) { call() } },
			fire: func(h *utils.Harness) { h.Click(1, 0) },
		},
		{
			name: "OnMouseDownCapture",
			set:  func(p *ui.Props, call func()) { p.OnMouseDownCapture = func(*ui.MouseEvent) { call() } },
			fire: func(h *utils.Harness) { h.Click(1, 0) },
		},
		{
			name: "OnMouseUp",
			set:  func(p *ui.Props, call func()) { p.OnMouseUp = func(*ui.MouseEvent) { call() } },
			fire: func(h *utils.Harness) { h.Click(1, 0) },
		},
		{
			name: "OnMouseUpCapture",
			set:  func(p *ui.Props, call func()) { p.OnMouseUpCapture = func(*ui.MouseEvent) { call() } },
			fire: func(h *utils.Harness) { h.Click(1, 0) },
		},
		{
			name: "OnMouseMove",
			set:  func(p *ui.Props, call func()) { p.OnMouseMove = func(*ui.MouseEvent) { call() } },
			fire: func(h *utils.Harness) { h.MoveMouse(1, 0) },
		},
		{
			name: "OnMouseMoveCapture",
			set:  func(p *ui.Props, call func()) { p.OnMouseMoveCapture = func(*ui.MouseEvent) { call() } },
			fire: func(h *utils.Harness) { h.MoveMouse(1, 0) },
		},
		{
			name: "OnMouseEnter",
			set:  func(p *ui.Props, call func()) { p.OnMouseEnter = func(*ui.MouseEvent) { call() } },
			fire: func(h *utils.Harness) { h.MoveMouse(0, 3); h.MoveMouse(1, 0) },
		},
		{
			name: "OnMouseLeave",
			set:  func(p *ui.Props, call func()) { p.OnMouseLeave = func(*ui.MouseEvent) { call() } },
			fire: func(h *utils.Harness) { h.MoveMouse(1, 0); h.MoveMouse(0, 3) },
		},
		{
			name: "OnWheel",
			set:  func(p *ui.Props, call func()) { p.OnWheel = func(*ui.MouseEvent) { call() } },
			fire: func(h *utils.Harness) { h.Wheel(1, 0, ui.MouseWheelDown) },
		},
		{
			name: "OnWheelCapture",
			set:  func(p *ui.Props, call func()) { p.OnWheelCapture = func(*ui.MouseEvent) { call() } },
			fire: func(h *utils.Harness) { h.Wheel(1, 0, ui.MouseWheelDown) },
		},
		{
			name: "OnFocus",
			set:  func(p *ui.Props, call func()) { p.OnFocus = func(*ui.FocusEvent) { call() } },
			fire: func(h *utils.Harness) { h.Root().SetFocus("other"); h.Flush(); focusTarget(h) },
		},
		{
			name: "OnFocusCapture",
			set:  func(p *ui.Props, call func()) { p.OnFocusCapture = func(*ui.FocusEvent) { call() } },
			fire: func(h *utils.Harness) { h.Root().SetFocus("other"); h.Flush(); focusTarget(h) },
		},
		{
			name: "OnBlur",
			set:  func(p *ui.Props, call func()) { p.OnBlur = func(*ui.FocusEvent) { call() } },
			fire: func(h *utils.Harness) { focusTarget(h); h.Root().SetFocus("other"); h.Flush() },
		},
		{
			name: "OnBlurCapture",
			set:  func(p *ui.Props, call func()) { p.OnBlurCapture = func(*ui.FocusEvent) { call() } },
			fire: func(h *utils.Harness) { focusTarget(h); h.Root().SetFocus("other"); h.Flush() },
		},
		{
			name: "OnPaste",
			set:  func(p *ui.Props, call func()) { p.OnPaste = func(*ui.PasteEvent) { call() } },
			fire: func(h *utils.Harness) { focusTarget(h); h.Paste("x") },
		},
		{
			name: "OnPasteCapture",
			set:  func(p *ui.Props, call func()) { p.OnPasteCapture = func(*ui.PasteEvent) { call() } },
			fire: func(h *utils.Harness) { focusTarget(h); h.Paste("x") },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var fired []string
			var setStage func(int)
			stages := []string{"none", "first", "second", "none"}
			app := ui.Component0(func(c *ui.Ctx) ui.Node {
				stage, set := ui.UseState(c, 0)
				setStage = set
				target := ui.Props{ID: "target", Focusable: true, Style: ui.Style{Width: ui.Cells(6), Height: ui.Cells(1)}}
				if label := stages[stage]; label != "none" {
					tt.set(&target, func() { fired = append(fired, label) })
				}
				return ui.Col(ui.Props{},
					ui.Box(target, ui.Text("target")),
					ui.Box(ui.Props{ID: "other", Focusable: true}, ui.Text("other")),
				)
			})
			h := utils.Render(t, app(), utils.WithSize(10, 4))
			var want []string
			for stage, label := range stages {
				setStage(stage)
				h.Flush()
				tt.fire(h)
				if label != "none" {
					want = append(want, label)
				}
				if !slices.Equal(fired, want) {
					t.Fatalf("after rendering the %q handler and firing, the handlers that ran were %q, want %q", label, fired, want)
				}
			}
		})
	}
}

func TestRerenderedOnLayoutClosureIsToldTheUnchangedGeometry(t *testing.T) {
	var calls []string
	var setGen func(int)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		gen, set := ui.UseState(c, 0)
		setGen = set
		return ui.Box(ui.Props{
			Style:    ui.Style{Width: ui.Cells(10), Height: ui.Cells(2)},
			OnLayout: func(r ui.Rect) { calls = append(calls, fmt.Sprintf("gen%d:%+v", gen, r)) },
		})
	})
	h := utils.Render(t, app(), utils.WithSize(40, 10))
	setGen(1)
	h.Flush()
	want := []string{"gen0:{X:0 Y:0 W:10 H:2}", "gen1:{X:0 Y:0 W:10 H:2}"}
	if !slices.Equal(calls, want) {
		t.Fatalf("OnLayout calls = %q, want %q", calls, want)
	}
}

func TestOnLayoutStartsAndStopsWithTheProp(t *testing.T) {
	var calls []ui.Rect
	var setOn func(bool)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		on, set := ui.UseState(c, false)
		setOn = set
		props := ui.Props{Style: ui.Style{Width: ui.Cells(4), Height: ui.Cells(1)}}
		if on {
			props.OnLayout = func(r ui.Rect) { calls = append(calls, r) }
		}
		return ui.Col(ui.Props{}, ui.Text("top"), ui.Box(props))
	})
	h := utils.Render(t, app(), utils.WithSize(10, 3))
	setOn(true)
	h.Flush()
	if want := []ui.Rect{{X: 0, Y: 1, W: 4, H: 1}}; !slices.Equal(calls, want) {
		t.Fatalf("adding OnLayout: calls = %+v, want %+v", calls, want)
	}
	setOn(false)
	h.Flush()
	h.Resize(8, 3)
	if len(calls) != 1 {
		t.Fatalf("a removed OnLayout was still called: %+v", calls)
	}
}

func TestTextAndStyleUpdatesReachTheScreen(t *testing.T) {
	red, blue := ui.RGB(255, 0, 0), ui.RGB(0, 0, 255)
	tests := []struct {
		text   string
		fg     ui.Color
		indent int
		want   string
	}{
		{text: "one", fg: red, want: "one"},
		{text: "two", fg: red, want: "two"},
		{text: "two", fg: blue, want: "two"},
		{text: "two", fg: blue, indent: 2, want: "  two"},
	}
	tree := func(text string, fg ui.Color, indent int) ui.Node {
		return ui.Box(ui.Props{Style: ui.Style{Padding: ui.PadTRBL(0, 0, 0, indent)}}, ui.Text(text, ui.Style{FG: fg}))
	}
	h := utils.Render(t, tree("", ui.DefaultColor, 0), utils.WithSize(10, 1))
	for _, tt := range tests {
		h.ReRender(tree(tt.text, tt.fg, tt.indent))
		commitExpectLines(t, h, tt.want)
		if got := h.Screen().At(tt.indent, 0).FG; got != tt.fg {
			t.Fatalf("after updating to %q: FG = %+v, want %+v", tt.want, got, tt.fg)
		}
	}
}

func TestScrollPropChangesMoveTheContent(t *testing.T) {
	ref := &ui.Ref[*ui.HostNode]{}
	tree := func(x, y int) ui.Node {
		lines := make([]ui.Node, 4)
		for i := range lines {
			lines[i] = ui.Text(fmt.Sprintf("line%d-abcdef", i), ui.Style{Width: ui.Cells(12)})
		}
		return ui.Box(ui.Props{
			Ref:     ref,
			ScrollX: x,
			ScrollY: y,
			Style:   ui.Style{Width: ui.Cells(6), Height: ui.Cells(2), Overflow: ui.OverflowScroll},
		}, lines...)
	}
	h := utils.Render(t, tree(0, 0), utils.WithSize(10, 2))
	commitExpectLines(t, h, "line0-", "line1-")
	h.ReRender(tree(0, 2))
	commitExpectLines(t, h, "line2-", "line3-")
	h.ReRender(tree(4, 1))
	commitExpectLines(t, h, "1-abcd", "2-abcd")
	if ref.Current.ScrollX() != 4 || ref.Current.ScrollY() != 1 {
		t.Fatalf("ScrollX/ScrollY = %d/%d, want 4/1", ref.Current.ScrollX(), ref.Current.ScrollY())
	}
}

func TestRerenderedCanvasDrawsWithItsNewCallback(t *testing.T) {
	canvas := func(glyph rune) ui.Node {
		return ui.Canvas(func(buf *ui.Buffer, r ui.Rect) { buf.FillRect(r, ui.NoColor, glyph) },
			ui.Props{Style: ui.Style{Width: ui.Cells(3), Height: ui.Cells(1)}})
	}
	h := utils.Render(t, canvas('a'), utils.WithSize(5, 1))
	commitExpectLines(t, h, "aaa")
	h.ReRender(canvas('b'))
	commitExpectLines(t, h, "bbb")
}

func TestMovingALayerReusesItsPaintedContent(t *testing.T) {
	tests := []struct {
		name      string
		layer     bool
		recolor   bool
		wantDraws int32
	}{
		{name: "layer moved", layer: true, wantDraws: 1},
		{name: "layer moved and recolored", layer: true, recolor: true, wantDraws: 2},
		{name: "plain box moved", layer: false, wantDraws: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var draws atomic.Int32
			stamp := ui.Memo0(func(*ui.Ctx) ui.Node {
				return ui.Canvas(func(buf *ui.Buffer, r ui.Rect) {
					draws.Add(1)
					buf.FillRect(r, ui.NoColor, '#')
				}, ui.Props{Style: ui.Style{Width: ui.Cells(2), Height: ui.Cells(1)}})
			})
			tree := func(left int, bg ui.Color) ui.Node {
				st := ui.Style{Layer: tt.layer, BG: bg, Position: ui.PositionAbsolute, Top: ui.Int(0), Left: ui.Int(left)}
				return ui.Box(ui.Props{}, ui.Text(".........."), ui.Box(ui.Props{Style: st}, stamp()))
			}
			h := utils.Render(t, tree(0, ui.NoColor), utils.WithSize(10, 1))
			bg := ui.NoColor
			if tt.recolor {
				bg = ui.RGB(1, 2, 3)
			}
			h.ReRender(tree(3, bg))
			commitExpectLines(t, h, "...##.....")
			if got := draws.Load(); got != tt.wantDraws {
				t.Fatalf("the canvas inside was drawn %d times, want %d", got, tt.wantDraws)
			}
		})
	}
}

func TestObjectRefTracksTheMountedNode(t *testing.T) {
	for _, removal := range commitRefRemovals() {
		t.Run(removal.name, func(t *testing.T) {
			ref := &ui.Ref[*ui.HostNode]{}
			h := utils.Render(t, ui.Col(ui.Props{}, ui.Box(ui.Props{Ref: ref, ID: "box"})))
			if ref.Current.ID() != "box" || ref.Current.Tag() != "Box" {
				t.Fatalf("mounted ref: ID %q Tag %q, want the box", ref.Current.ID(), ref.Current.Tag())
			}
			h.ReRender(removal.next)
			if ref.Current != nil {
				t.Fatalf("the ref still holds %q", ref.Current.ID())
			}
		})
	}
}

func TestCallbackRefsSeeTheNodeAndThenItsRemoval(t *testing.T) {
	tests := []struct {
		name string
		ref  func(log *[]string) any
		want []string
	}{
		{
			name: "func(*HostNode)",
			ref:  func(log *[]string) any { return func(n *ui.HostNode) { *log = append(*log, commitRefEvent(n)) } },
			want: []string{"attach box", "detach"},
		},
		{
			name: "func(*HostNode) Cleanup",
			ref: func(log *[]string) any {
				return func(n *ui.HostNode) ui.Cleanup {
					*log = append(*log, commitRefEvent(n))
					return func() { *log = append(*log, "cleanup") }
				}
			},
			want: []string{"attach box", "cleanup"},
		},
		{
			name: "func(*HostNode) Cleanup returning nil",
			ref: func(log *[]string) any {
				return func(n *ui.HostNode) ui.Cleanup {
					*log = append(*log, commitRefEvent(n))
					return nil
				}
			},
			want: []string{"attach box", "detach"},
		},
	}
	for _, tt := range tests {
		for _, removal := range commitRefRemovals() {
			t.Run(tt.name+"/"+removal.name, func(t *testing.T) {
				var log []string
				h := utils.Render(t, ui.Col(ui.Props{}, ui.Box(ui.Props{Ref: tt.ref(&log), ID: "box"})))
				h.ReRender(removal.next)
				if !slices.Equal(log, tt.want) {
					t.Fatalf("ref calls = %q, want %q", log, tt.want)
				}
			})
		}
	}
}

func TestChangingTheRefPropDetachesTheOldRefFirst(t *testing.T) {
	tests := []struct {
		name string
		ref  func(name string, log *[]string) any
		want []string
	}{
		{
			name: "func(*HostNode)",
			ref: func(name string, log *[]string) any {
				return func(n *ui.HostNode) { *log = append(*log, name+": "+commitRefEvent(n)) }
			},
			want: []string{"first: attach box", "first: detach", "second: attach box"},
		},
		{
			name: "func(*HostNode) Cleanup",
			ref: func(name string, log *[]string) any {
				return func(n *ui.HostNode) ui.Cleanup {
					*log = append(*log, name+": "+commitRefEvent(n))
					return func() { *log = append(*log, name+": cleanup") }
				}
			},
			want: []string{"first: attach box", "first: cleanup", "second: attach box"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var log []string
			refs := []any{tt.ref("first", &log), tt.ref("second", &log)}
			h := utils.Render(t, ui.Box(ui.Props{Ref: refs[0], ID: "box"}))
			h.ReRender(ui.Box(ui.Props{Ref: refs[1], ID: "box"}))
			if !slices.Equal(log, tt.want) {
				t.Fatalf("ref calls = %q, want %q", log, tt.want)
			}
		})
	}
}

func TestChangingAnObjectRefMovesTheNodeToTheNewRef(t *testing.T) {
	first, second := &ui.Ref[*ui.HostNode]{}, &ui.Ref[*ui.HostNode]{}
	h := utils.Render(t, ui.Box(ui.Props{Ref: first, ID: "box"}))
	node := first.Current
	h.ReRender(ui.Box(ui.Props{Ref: second, ID: "box"}))
	if first.Current != nil || second.Current != node {
		t.Fatalf("after switching refs: old ref holds %v, new ref holds %v; want nil and the same node", first.Current, second.Current)
	}
}

func TestStableCallbackRefIsNotCalledAgainOnRerender(t *testing.T) {
	var log []string
	stable := func(n *ui.HostNode) { log = append(log, commitRefEvent(n)) }
	h := utils.Render(t, ui.Box(ui.Props{Ref: stable, ID: "box"}))
	h.ReRender(ui.Box(ui.Props{Ref: stable, ID: "box"}))
	if want := []string{"attach box"}; !slices.Equal(log, want) {
		t.Fatalf("ref calls = %q, want %q", log, want)
	}
}

func TestEveryEffectOfACommitRunsWhenOneOfThemAsksForAFlush(t *testing.T) {
	// Every key the app is sent, and every call of bump, adds one to n.
	asks := []struct {
		name  string
		ask   func(root *ui.Root, bump func())
		wantN int
	}{
		{"FlushSync", func(root *ui.Root, bump func()) { root.FlushSync(bump) }, 1},
		{"Dispatch", func(root *ui.Root, _ func()) { root.Dispatch(ui.KeyEvent{Key: ui.KeyRune, Rune: '+'}) }, 1},
		{"FlushSync and then Dispatch", func(root *ui.Root, bump func()) {
			root.FlushSync(bump)
			root.Dispatch(ui.KeyEvent{Key: ui.KeyRune, Rune: '+'})
		}, 2},
	}
	for _, kind := range commitEffectKinds {
		for _, ask := range asks {
			t.Run(kind.name+" calling "+ask.name, func(t *testing.T) {
				var h *utils.Harness
				var log []string
				var bump func()
				first := ui.Component0(func(c *ui.Ctx) ui.Node {
					kind.use(c, func() ui.Cleanup {
						log = append(log, "first+")
						ask.ask(h.Root(), bump)
						return func() { log = append(log, "first-") }
					}, ui.OnMount)
					return ui.Text("first")
				})
				second := ui.Component0(func(c *ui.Ctx) ui.Node {
					kind.use(c, func() ui.Cleanup {
						log = append(log, "second+")
						return func() { log = append(log, "second-") }
					}, ui.OnMount)
					return ui.Text("second")
				})
				var show func(bool)
				app := ui.Component0(func(c *ui.Ctx) ui.Node {
					n, setN := ui.UseStateFunc(c, 0)
					shown, setShown := ui.UseState(c, false)
					bump, show = func() { setN(func(n int) int { return n + 1 }) }, setShown
					ui.UseKey(c, func(*ui.KeyEvent) { bump() })
					count := ui.Textf(ui.Style{}, "n=%d", n)
					if !shown {
						return count
					}
					return ui.Col(ui.Props{}, count, first(), second())
				})
				h = utils.Render(t, app(), utils.WithSize(10, 3))
				show(true)
				h.Flush()
				commitExpectLines(t, h, fmt.Sprint("n=", ask.wantN), "first", "second")
				if want := []string{"first+", "second+"}; !slices.Equal(log, want) {
					t.Fatalf("effects that ran: %q, want %q", log, want)
				}
				log = nil
				h.Unmount()
				if want := []string{"first-", "second-"}; !slices.Equal(log, want) {
					t.Fatalf("cleanups that ran on unmount: %q, want %q", log, want)
				}
			})
		}
	}
}

func TestEffectThatRemovesItsOwnComponentIsCleanedUpOnce(t *testing.T) {
	for _, kind := range commitEffectKinds {
		t.Run(kind.name, func(t *testing.T) {
			var h *utils.Harness
			var log []string
			var show func(bool)
			child := ui.Component0(func(c *ui.Ctx) ui.Node {
				kind.use(c, func() ui.Cleanup {
					log = append(log, "setup")
					h.Root().FlushSync(func() { show(false) })
					return func() { log = append(log, "cleanup") }
				}, ui.OnMount)
				return ui.Text("child")
			})
			app := ui.Component0(func(c *ui.Ctx) ui.Node {
				shown, set := ui.UseState(c, false)
				show = set
				if !shown {
					return ui.Text("empty")
				}
				return child()
			})
			h = utils.Render(t, app(), utils.WithSize(10, 1))
			show(true)
			h.Flush()
			commitExpectLines(t, h, "empty")
			h.Unmount()
			if want := []string{"setup", "cleanup"}; !slices.Equal(log, want) {
				t.Fatalf("the effect ran %q, want %q", log, want)
			}
		})
	}
}

func TestFlushAskedForByARefCallbackDoesNotDrawAHalfCommittedFrame(t *testing.T) {
	var h *utils.Harness
	var setStep func(int)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		step, set := ui.UseState(c, 0)
		setStep = set
		// The box grows with the step and reports it from its OnLayout, so the texts change in
		// a second commit made while the frame is being laid out.
		echo, setEcho := ui.UseState(c, 0)
		// A new callback on every render: the old one is called with nil while that commit is
		// halfway through bringing the nodes up to date.
		ref := func(n *ui.HostNode) {
			if n == nil {
				h.Root().FlushSync(nil)
			}
		}
		return ui.Col(ui.Props{},
			ui.Textf(ui.Style{}, "top %d", echo),
			ui.TextProps(fmt.Sprint("bottom ", echo), ui.Props{Ref: ref}),
			ui.Box(ui.Props{OnLayout: func(ui.Rect) { setEcho(step) }, Style: ui.Style{Width: ui.Cells(1 + step), Height: ui.Cells(1)}}),
		)
	})
	h = utils.Render(t, app(), utils.WithSize(10, 3))
	vt := utils.NewVT(10, 3)
	vt.Feed(h.Terminal().TakeOutput())
	setStep(1)
	h.Flush()
	commitExpectLines(t, h, "top 1", "bottom 1")
	const frameEnd = "\x1b[?2026l"
	for _, frame := range strings.SplitAfter(h.Terminal().TakeOutput(), frameEnd) {
		vt.Feed(frame)
		if top, bottom := vt.RowText(0), vt.RowText(1); (top == "top 1") != (bottom == "bottom 1") {
			t.Fatalf("a frame was drawn that shows %q above %q", top, bottom)
		}
	}
}

func TestPanicsInTheCommitReachTheNearestErrorBoundary(t *testing.T) {
	tests := []struct {
		name  string
		child func(c *ui.Ctx, on bool) ui.Node
	}{
		{name: "insertion effect", child: func(c *ui.Ctx, on bool) ui.Node {
			ui.UseInsertionEffect(c, func() ui.Cleanup { commitPanicIf(on); return nil }, on)
			return ui.Text("ok")
		}},
		{name: "layout effect", child: func(c *ui.Ctx, on bool) ui.Node {
			ui.UseLayoutEffect(c, func() ui.Cleanup { commitPanicIf(on); return nil }, on)
			return ui.Text("ok")
		}},
		{name: "passive effect", child: func(c *ui.Ctx, on bool) ui.Node {
			ui.UseEffect(c, func() ui.Cleanup { commitPanicIf(on); return nil }, on)
			return ui.Text("ok")
		}},
		{name: "layout effect cleanup", child: func(c *ui.Ctx, on bool) ui.Node {
			ui.UseLayoutEffect(c, func() ui.Cleanup { return func() { commitPanicIf(!on) } }, on)
			return ui.Text("ok")
		}},
		{name: "passive effect cleanup", child: func(c *ui.Ctx, on bool) ui.Node {
			ui.UseEffect(c, func() ui.Cleanup { return func() { commitPanicIf(!on) } }, on)
			return ui.Text("ok")
		}},
		{name: "ref callback", child: func(_ *ui.Ctx, on bool) ui.Node {
			return ui.TextProps("ok", ui.Props{Ref: func(n *ui.HostNode) { commitPanicIf(on && n != nil) }})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var reported []string
			child := ui.Component(tt.child)
			var setOn func(bool)
			app := ui.Component0(func(c *ui.Ctx) ui.Node {
				on, set := ui.UseState(c, false)
				setOn = set
				return ui.Col(ui.Props{},
					ui.ErrorBoundary(ui.ErrorBoundaryProps{
						Fallback: func(err error, _ string, _ func()) ui.Node { return ui.Text("caught: " + err.Error()) },
						OnError:  func(err error, _ string) { reported = append(reported, err.Error()) },
					}, child(on)),
					ui.Text("outside"),
				)
			})
			h := utils.Render(t, app(), utils.WithSize(20, 2))
			commitExpectLines(t, h, "ok", "outside")
			setOn(true)
			h.Flush()
			commitExpectLines(t, h, "caught: commit boom", "outside")
			if !slices.Equal(reported, []string{"commit boom"}) {
				t.Fatalf("OnError saw %q, want one report", reported)
			}
		})
	}
}

func TestCleanupPanicOfContentReplacedByAFallbackIsReportedNotFatal(t *testing.T) {
	var reported []string
	var setCrash func(bool)
	content := ui.Component0(func(c *ui.Ctx) ui.Node {
		crash, set := ui.UseState(c, false)
		setCrash = set
		ui.UseEffect(c, func() ui.Cleanup { return func() { panic("cleanup boom") } }, ui.OnMount)
		if crash {
			panic("render boom")
		}
		return ui.Text("content")
	})
	h := utils.Render(t, ui.ErrorBoundary(ui.ErrorBoundaryProps{
		Fallback: func(err error, _ string, _ func()) ui.Node { return ui.Text("caught: " + err.Error()) },
		OnError:  func(err error, _ string) { reported = append(reported, err.Error()) },
	}, content()), utils.WithSize(20, 1))
	setCrash(true)
	h.Flush()
	commitExpectLines(t, h, "caught: render boom")
	if want := []string{"render boom", "cleanup boom"}; !slices.Equal(reported, want) {
		t.Fatalf("OnError saw %q, want %q", reported, want)
	}
}

func TestUncaughtEffectPanicSurfacesFromTheFlushNamingTheComponent(t *testing.T) {
	var setOn func(bool)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		on, set := ui.UseState(c, false)
		setOn = set
		ui.UseEffect(c, func() ui.Cleanup { commitPanicIf(on); return nil }, on)
		return ui.Text("x")
	})
	h := utils.Render(t, app())
	setOn(true)
	msg := commitPanicMessage(h.Flush)
	if !strings.HasPrefix(msg, "matrix: uncaught error in effect of component ") ||
		!strings.Contains(msg, t.Name()) || !strings.Contains(msg, "commit boom") {
		t.Fatalf("Flush panicked with %q, want an uncaught effect error naming the component and the panic", msg)
	}
}

func TestPanickingCleanupDuringRootUnmountDoesNotStopOtherCleanups(t *testing.T) {
	var cleaned []string
	item := ui.Component(func(c *ui.Ctx, name string) ui.Node {
		ui.UseEffect(c, func() ui.Cleanup {
			return func() {
				cleaned = append(cleaned, name)
				commitPanicIf(name == "bad")
			}
		}, ui.OnMount)
		return ui.Text(name)
	})
	h := utils.Render(t, ui.Col(ui.Props{}, item("bad"), item("good")))
	if msg := commitPanicMessage(h.Unmount); msg != "" {
		t.Fatalf("Unmount panicked: %s", msg)
	}
	if want := []string{"bad", "good"}; !slices.Equal(cleaned, want) {
		t.Fatalf("cleanups that ran = %q, want %q", cleaned, want)
	}
}

func TestUnmountDetachesRefsTopDownThenRunsCleanupsChildrenFirst(t *testing.T) {
	var log []string
	utils.Render(t, commitCleanupTree(&log)).ReRender(nil)
	want := []string{
		"ref:parent", "ref:child", "ref:grandchild", "ref:sibling",
		"insertion:grandchild", "layout:grandchild",
		"insertion:child", "layout:child",
		"insertion:sibling", "layout:sibling",
		"insertion:parent", "layout:parent",
		"passive:grandchild", "passive:child", "passive:sibling", "passive:parent",
	}
	if !slices.Equal(log, want) {
		t.Fatalf("unmount order:\n%s\nwant:\n%s", strings.Join(log, "\n"), strings.Join(want, "\n"))
	}
}

func TestRootUnmountCleansUpInTheSameOrderAsRemovingTheTree(t *testing.T) {
	var removed, unmounted []string
	utils.Render(t, commitCleanupTree(&removed)).ReRender(nil)
	utils.Render(t, commitCleanupTree(&unmounted)).Unmount()
	if !slices.Equal(unmounted, removed) {
		t.Fatalf("Root.Unmount order:\n%s\nremoving the same tree:\n%s", strings.Join(unmounted, "\n"), strings.Join(removed, "\n"))
	}
}

func TestHidingAnActivitySuspendsItsLayoutAndPassiveEffectsUntilItIsShown(t *testing.T) {
	var log []string
	tracked := commitEffectTracker(&log)
	h := utils.Render(t, ui.Activity(ui.ActivityVisible, tracked()))
	log = nil
	h.ReRender(ui.Activity(ui.ActivityHidden, tracked()))
	if want := []string{"layout-", "passive-"}; !slices.Equal(log, want) {
		t.Fatalf("hiding ran %q, want %q", log, want)
	}
	log = nil
	h.ReRender(ui.Activity(ui.ActivityVisible, tracked()))
	if want := []string{"layout+", "passive+"}; !slices.Equal(log, want) {
		t.Fatalf("showing ran %q, want %q", log, want)
	}
}

func TestShowingAnActivityLeavesEveryEffectRunning(t *testing.T) {
	tests := []struct {
		name  string
		modes []ui.ActivityMode
	}{
		{name: "hidden after mounting", modes: []ui.ActivityMode{ui.ActivityVisible, ui.ActivityHidden, ui.ActivityVisible}},
		{name: "mounted hidden", modes: []ui.ActivityMode{ui.ActivityHidden, ui.ActivityVisible}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var log []string
			tracked := commitEffectTracker(&log)
			h := utils.Render(t, ui.Activity(tt.modes[0], tracked()))
			for _, mode := range tt.modes[1:] {
				h.ReRender(ui.Activity(mode, tracked()))
			}
			running := map[string]int{}
			for _, e := range log {
				if kind, ok := strings.CutSuffix(e, "+"); ok {
					running[kind]++
				} else {
					running[strings.TrimSuffix(e, "-")]--
				}
			}
			for _, kind := range []string{"insertion", "layout", "passive"} {
				if running[kind] != 1 {
					t.Errorf("%d %s effects are running once the Activity is shown, want 1 (log %q)", running[kind], kind, log)
				}
			}
		})
	}
}

func TestEffectEventInAHiddenActivitySeesTheStateItWasGivenWhileHidden(t *testing.T) {
	var seen []int
	var setN func(int)
	// A memoized component is not rendered again when its Activity is shown, so what its
	// interval sees then is what its last render, while hidden, left behind.
	counter := ui.Memo0(func(c *ui.Ctx) ui.Node {
		n, set := ui.UseState(c, 0)
		setN = set
		ui.UseInterval(c, time.Second, func() { seen = append(seen, n) })
		return ui.Textf(ui.Style{}, "n=%d", n)
	})
	h := utils.Render(t, ui.Activity(ui.ActivityVisible, counter()))
	h.ReRender(ui.Activity(ui.ActivityHidden, counter()))
	setN(5)
	h.Advance(3 * time.Second)
	if len(seen) != 0 {
		t.Fatalf("the interval ticked %d times while its Activity was hidden", len(seen))
	}
	h.ReRender(ui.Activity(ui.ActivityVisible, counter()))
	h.ExpectText("n=5")
	h.Advance(time.Second)
	if want := []int{5}; !slices.Equal(seen, want) {
		t.Fatalf("the interval saw n = %v after the Activity was shown, want %v", seen, want)
	}
}

func TestShowingAnActivityLeavesANestedHiddenActivitySuspended(t *testing.T) {
	var log []string
	tracked := commitEffectTracker(&log)
	tree := func(outer, inner ui.ActivityMode) ui.Node {
		return ui.Activity(outer, ui.Col(ui.Props{}, ui.Text("outer"), ui.Activity(inner, tracked())))
	}
	h := utils.Render(t, tree(ui.ActivityVisible, ui.ActivityVisible), utils.WithSize(10, 2))
	h.ReRender(tree(ui.ActivityHidden, ui.ActivityHidden))
	log = nil
	h.ReRender(tree(ui.ActivityVisible, ui.ActivityHidden))
	commitExpectLines(t, h, "outer")
	if len(log) != 0 {
		t.Fatalf("showing the outer Activity ran %q inside the still hidden inner one", log)
	}
	h.ReRender(tree(ui.ActivityVisible, ui.ActivityVisible))
	commitExpectLines(t, h, "outer", "inner")
	if want := []string{"layout+", "passive+"}; !slices.Equal(log, want) {
		t.Fatalf("showing the inner Activity ran %q, want %q", log, want)
	}
}

func TestShowingAnActivityWhileItsEffectDepsChangeRunsEachEffectOnce(t *testing.T) {
	var log []string
	content := ui.Component(func(c *ui.Ctx, gen int) ui.Node {
		ui.UseLayoutEffect(c, func() ui.Cleanup {
			log = append(log, fmt.Sprintf("layout+%d", gen))
			return func() { log = append(log, fmt.Sprintf("layout-%d", gen)) }
		}, gen)
		ui.UseEffect(c, func() ui.Cleanup {
			log = append(log, fmt.Sprintf("passive+%d", gen))
			return func() { log = append(log, fmt.Sprintf("passive-%d", gen)) }
		}, gen)
		return ui.Text("content")
	})
	h := utils.Render(t, ui.Activity(ui.ActivityVisible, content(0)))
	h.ReRender(ui.Activity(ui.ActivityHidden, content(0)))
	log = nil
	h.ReRender(ui.Activity(ui.ActivityVisible, content(1)))
	if want := []string{"layout+1", "passive+1"}; !slices.Equal(log, want) {
		t.Fatalf("showing with new deps ran %q, want %q", log, want)
	}
}

func TestPortalInsideAHiddenActivityIsNotShown(t *testing.T) {
	topLeft := ui.Style{Position: ui.PositionAbsolute, Top: ui.Int(0), Left: ui.Int(0)}
	tree := func(mode ui.ActivityMode) ui.Node {
		return ui.Col(ui.Props{},
			ui.Text("base-text"),
			ui.Activity(mode, ui.Portal(ui.PortalProps{}, ui.Box(ui.Props{Style: topLeft}, ui.Text("over")))),
		)
	}
	h := utils.Render(t, tree(ui.ActivityVisible), utils.WithSize(10, 1))
	commitExpectLines(t, h, "over-text")
	h.ReRender(tree(ui.ActivityHidden))
	commitExpectLines(t, h, "base-text")
	h.ReRender(tree(ui.ActivityVisible))
	commitExpectLines(t, h, "over-text")
}

// commitRefRemovals lists the two ways a mounted Box with ID "box", the only child of a Col,
// stops being referenced: the element goes away, or it stays without its Ref prop.
func commitRefRemovals() []struct {
	name string
	next ui.Node
} {
	return []struct {
		name string
		next ui.Node
	}{
		{name: "element removed", next: ui.Col(ui.Props{})},
		{name: "ref prop removed", next: ui.Col(ui.Props{}, ui.Box(ui.Props{ID: "box"}))},
	}
}

// commitCleanupTree builds parent(child(grandchild), sibling), each logging its ref detach and
// its insertion, layout and passive effect cleanups.
func commitCleanupTree(log *[]string) ui.Node {
	leaf := ui.Component(func(c *ui.Ctx, name string) ui.Node {
		ui.UseInsertionEffect(c, func() ui.Cleanup { return func() { *log = append(*log, "insertion:"+name) } }, ui.OnMount)
		ui.UseLayoutEffect(c, func() ui.Cleanup { return func() { *log = append(*log, "layout:"+name) } }, ui.OnMount)
		ui.UseEffect(c, func() ui.Cleanup { return func() { *log = append(*log, "passive:"+name) } }, ui.OnMount)
		ref := func(n *ui.HostNode) {
			if n == nil {
				*log = append(*log, "ref:"+name)
			}
		}
		return ui.Box(ui.Props{Ref: ref}, c.Children()...)
	})
	return leaf("parent", leaf("child", leaf("grandchild")), leaf("sibling"))
}

// commitEffectTracker returns a component that logs the start ("+") and cleanup ("-") of one
// mount-only effect of each kind.
func commitEffectTracker(log *[]string) func(children ...ui.Node) *ui.Element {
	track := func(kind string) func() ui.Cleanup {
		return func() ui.Cleanup {
			*log = append(*log, kind+"+")
			return func() { *log = append(*log, kind+"-") }
		}
	}
	return ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseInsertionEffect(c, track("insertion"), ui.OnMount)
		ui.UseLayoutEffect(c, track("layout"), ui.OnMount)
		ui.UseEffect(c, track("passive"), ui.OnMount)
		return ui.Text("inner")
	})
}

func commitRefEvent(n *ui.HostNode) string {
	if n == nil {
		return "detach"
	}
	return "attach " + n.ID()
}

func commitPanicIf(cond bool) {
	if cond {
		panic("commit boom")
	}
}

func commitPanicMessage(fn func()) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg = fmt.Sprint(r)
		}
	}()
	fn()
	return ""
}

// commitExpectLines fails unless the screen, with trailing blanks trimmed from every line and
// trailing empty lines dropped, is exactly want.
// commitEffectKinds are the three effect hooks, to run one test against each.
var commitEffectKinds = []struct {
	name string
	use  func(c *ui.Ctx, create func() ui.Cleanup, deps ...any)
}{
	{"insertion effect", ui.UseInsertionEffect},
	{"layout effect", ui.UseLayoutEffect},
	{"passive effect", ui.UseEffect},
}

func commitExpectLines(t *testing.T, h *utils.Harness, want ...string) {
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
