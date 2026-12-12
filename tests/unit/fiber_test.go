package matrix_test

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestStateSetterIsSafeFromManyGoroutines(t *testing.T) {
	var inc func(func(int) int)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, set := ui.UseStateFunc(c, 0)
		inc = set
		return ui.Textf(ui.Style{}, "%d", n)
	})
	h := utils.Render(t, app(), utils.WithSize(10, 1))
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 50 {
				inc(func(prev int) int { return prev + 1 })
			}
		})
	}
	wg.Wait()
	h.Flush()
	fiberExpectLines(t, h, "800")
}

func TestErrorBoundaryCatchesAPanicBelowAParentThatBailedOut(t *testing.T) {
	scene := fiberCrashScene(t)
	scene.setCrash(true)
	scene.h.Flush()
	scene.h.ExpectText("caught:descendant boom")
	if got := scene.appRenders.Load(); got != 1 {
		t.Fatalf("the app above the boundary rendered %d times, want 1 (it has no update of its own)", got)
	}
}

func TestErrorBoundaryFallbackAndSiblingsReadTheContextAboveTheBoundary(t *testing.T) {
	scene := fiberCrashScene(t)
	fiberExpectLines(t, scene.h, "ok:inner", "sib:outer")
	scene.setCrash(true)
	scene.h.Flush()
	fiberExpectLines(t, scene.h, "caught:descendant boom@outer", "sib:outer")
}

func TestErrorBoundaryUnmountsTheFailedSubtree(t *testing.T) {
	scene := fiberCrashScene(t)
	scene.setCrash(true)
	scene.h.Flush()
	if got := scene.childCleanups.Load(); got != 1 {
		t.Fatalf("the crashed child's effect cleanup ran %d times, want 1", got)
	}
}

func TestErrorBoundaryResetRendersTheChildrenAgain(t *testing.T) {
	scene := fiberCrashScene(t)
	scene.setCrash(true)
	scene.h.Flush()
	scene.reset()
	scene.h.Flush()
	fiberExpectLines(t, scene.h, "ok:inner", "sib:outer")
}

func TestChildrenOfABailedOutParentKeepCommittingTheirOwnUpdates(t *testing.T) {
	var parentRenders atomic.Int32
	setters := make([]func(int), 3)
	child := ui.Component(func(c *ui.Ctx, i int) ui.Node {
		n, set := ui.UseState(c, 0)
		setters[i] = set
		return ui.Textf(ui.Style{}, "%d:%d", i, n)
	})
	parent := ui.Component0(func(*ui.Ctx) ui.Node {
		parentRenders.Add(1)
		return ui.Col(ui.Props{}, child(0), child(1), child(2))
	})
	h := utils.Render(t, parent(), utils.WithSize(10, 3))
	want := []string{"0:0", "1:0", "2:0"}
	for round := 1; round <= 3; round++ {
		for i, set := range setters {
			set(round*10 + i)
			h.Flush()
			want[i] = fmt.Sprintf("%d:%d", i, round*10+i)
			fiberExpectLines(t, h, want...)
		}
	}
	if got := parentRenders.Load(); got != 1 {
		t.Fatalf("the parent rendered %d times, want 1", got)
	}
}

func TestDuplicateKeyedSiblingsAreBothUnmounted(t *testing.T) {
	cleanups := map[string]int{}
	mounts := 0
	item := ui.Component(func(c *ui.Ctx, label string) ui.Node {
		ui.UseEffect(c, func() ui.Cleanup {
			mounts++
			return func() { cleanups[label]++ }
		}, label)
		return ui.Text(label)
	})
	h := utils.Render(t, ui.Col(ui.Props{},
		item("a").Key("a"), item("dup1").Key("dup"), item("dup2").Key("dup"), item("b").Key("b"),
	), utils.WithSize(10, 4))
	if mounts != 4 {
		t.Fatalf("mounted %d items, want 4", mounts)
	}
	h.ReRender(ui.Col(ui.Props{}, item("b").Key("b"), item("a").Key("a")))
	fiberExpectLines(t, h, "b", "a")
	if cleanups["dup1"] != 1 || cleanups["dup2"] != 1 {
		t.Fatalf("duplicate-keyed siblings were not both unmounted: cleanups = %v", cleanups)
	}
	if cleanups["a"] != 0 || cleanups["b"] != 0 {
		t.Fatalf("kept siblings were cleaned up: %v", cleanups)
	}
}

func TestEffectsStayBalancedWhileTheLoopRunsThemConcurrently(t *testing.T) {
	for iter := range 15 {
		var mounts, cleanups atomic.Int32
		setter := make(chan func(int), 1)
		comp := ui.Component0(func(c *ui.Ctx) ui.Node {
			tick, set := ui.UseState(c, 0)
			ui.UseEffect(c, func() ui.Cleanup {
				mounts.Add(1)
				return func() { cleanups.Add(1) }
			}, tick)
			ui.UseEffect(c, func() ui.Cleanup { setter <- set; return nil }, ui.OnMount)
			return ui.Textf(ui.Style{}, "tick=%d", tick)
		})
		l := utils.Run(t, comp(), utils.WithSize(10, 1))
		var setTick func(int)
		select {
		case setTick = <-setter:
		case <-time.After(5 * time.Second):
			t.Fatal("the component never mounted")
		}
		for i := 1; i <= 25; i++ {
			setTick(i)
		}
		l.WaitText("tick=25")
		l.Root().Unmount()
		if err := l.Wait(5 * time.Second); err != nil {
			t.Fatalf("iteration %d: Run returned %v", iter, err)
		}
		if m, c := mounts.Load(), cleanups.Load(); m != c {
			t.Fatalf("iteration %d: %d effect mounts but %d cleanups", iter, m, c)
		}
	}
}

func TestReplacingAnElementWithAnotherTypeRemountsIt(t *testing.T) {
	tests := []struct {
		name   string
		before func(label func(string, ...ui.Node) *ui.Element) ui.Node
		after  func(label func(string, ...ui.Node) *ui.Element) ui.Node
		want   []string
	}{
		{
			name: "component replaced by a box around it",
			before: func(label func(string, ...ui.Node) *ui.Element) ui.Node {
				return ui.Col(ui.Props{}, label("a"), label("b"))
			},
			after: func(label func(string, ...ui.Node) *ui.Element) ui.Node {
				return ui.Col(ui.Props{}, ui.Box(ui.Props{}, label("a")), label("b"))
			},
			want: []string{"a#3", "b#2"},
		},
		{
			name: "box replaced by a fragment",
			before: func(label func(string, ...ui.Node) *ui.Element) ui.Node {
				return ui.Col(ui.Props{}, ui.Box(ui.Props{}, label("a")), label("b"))
			},
			after: func(label func(string, ...ui.Node) *ui.Element) ui.Node {
				return ui.Col(ui.Props{}, ui.Fragment(label("a")), label("b"))
			},
			want: []string{"a#3", "b#2"},
		},
		{
			name: "only child keeping its key",
			before: func(label func(string, ...ui.Node) *ui.Element) ui.Node {
				return ui.Col(ui.Props{}, ui.Keyed("k", label("a")))
			},
			after: func(label func(string, ...ui.Node) *ui.Element) ui.Node {
				return ui.Col(ui.Props{}, ui.Box(ui.Props{Key: "k"}, label("a")))
			},
			want: []string{"a#2"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			label := fiberMountLabel()
			h := utils.Render(t, tt.before(label), utils.WithSize(10, 2))
			h.ReRender(tt.after(label))
			fiberExpectLines(t, h, tt.want...)
		})
	}
}

func TestSingleKeyedChildIsFoundAmongThePreviousChildren(t *testing.T) {
	label := fiberMountLabel()
	list := func(keys ...string) ui.Node {
		items := make([]ui.Node, len(keys))
		for i, k := range keys {
			items[i] = ui.Keyed(k, label(k))
		}
		return ui.Col(ui.Props{}, items...)
	}
	h := utils.Render(t, list("a", "b", "c"), utils.WithSize(10, 3))
	h.ReRender(list("c"))
	fiberExpectLines(t, h, "c#3")
	h.ReRender(list("a", "c"))
	fiberExpectLines(t, h, "a#4", "c#3")
}

func TestUnkeyedSiblingsAreMatchedByPosition(t *testing.T) {
	label := fiberMountLabel()
	h := utils.Render(t, ui.Col(ui.Props{}, label("a"), label("b")), utils.WithSize(10, 3))
	h.ReRender(ui.Col(ui.Props{}, label("new"), label("a"), label("b")))
	fiberExpectLines(t, h, "new#1", "a#2", "b#3")
}

func TestWrapperElementsKeepTheirSubtreeAcrossRerenders(t *testing.T) {
	ctx := ui.CreateContext(0)
	memoWrap := ui.Memo0(func(c *ui.Ctx) ui.Node { return ui.Box(ui.Props{}, c.Children()...) })
	plainWrap := ui.Component0(func(c *ui.Ctx) ui.Node { return ui.Box(ui.Props{}, c.Children()...) })
	tests := []struct {
		name string
		wrap func(ui.Node) ui.Node
	}{
		{name: "Box", wrap: func(n ui.Node) ui.Node { return ui.Box(ui.Props{}, n) }},
		{name: "Fragment", wrap: func(n ui.Node) ui.Node { return ui.Fragment(n) }},
		{name: "Context.Provider", wrap: func(n ui.Node) ui.Node { return ctx.Provider(1, n) }},
		{name: "Portal", wrap: func(n ui.Node) ui.Node { return ui.Portal(ui.PortalProps{}, n) }},
		{name: "ErrorBoundary", wrap: func(n ui.Node) ui.Node { return ui.ErrorBoundary(ui.ErrorBoundaryProps{}, n) }},
		{name: "Suspense", wrap: func(n ui.Node) ui.Node { return ui.Suspense(nil, n) }},
		{name: "SuspenseList", wrap: func(n ui.Node) ui.Node { return ui.SuspenseList(ui.SuspenseListProps{}, n) }},
		{name: "Activity", wrap: func(n ui.Node) ui.Node { return ui.Activity(ui.ActivityVisible, n) }},
		{name: "StrictMode", wrap: func(n ui.Node) ui.Node { return ui.StrictMode(n) }},
		{name: "Profiler", wrap: func(n ui.Node) ui.Node { return ui.Profiler(ui.ProfilerProps{}, n) }},
		{name: "Memo", wrap: func(n ui.Node) ui.Node { return memoWrap(n) }},
		{name: "Component", wrap: func(n ui.Node) ui.Node { return plainWrap(n) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			label := fiberMountLabel()
			h := utils.Render(t, tt.wrap(label("x")), utils.WithSize(10, 1))
			before := h.PlainText()
			if !strings.Contains(before, "x#") {
				t.Fatalf("setup: the wrapped label is not on screen:\n%s", before)
			}
			h.ReRender(tt.wrap(label("x")))
			if after := h.PlainText(); after != before {
				t.Fatalf("re-rendering the same tree remounted the label:\nbefore:\n%s\nafter:\n%s", before, after)
			}
		})
	}
}

func TestComponentReturningANilElementRendersNothing(t *testing.T) {
	var cleanups atomic.Int32
	var setShow func(bool)
	child := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseEffect(c, func() ui.Cleanup { return func() { cleanups.Add(1) } }, ui.OnMount)
		return ui.Text("child")
	})
	maybe := ui.Component0(func(c *ui.Ctx) ui.Node {
		show, set := ui.UseState(c, true)
		setShow = set
		var el *ui.Element
		if show {
			el = child()
		}
		return el
	})
	h := utils.Render(t, ui.Col(ui.Props{}, ui.Text("top"), maybe(), ui.Text("bottom")), utils.WithSize(10, 3))
	fiberExpectLines(t, h, "top", "child", "bottom")
	setShow(false)
	h.Flush()
	fiberExpectLines(t, h, "top", "bottom")
	if got := cleanups.Load(); got != 1 {
		t.Fatalf("the child that is no longer returned was cleaned up %d times, want 1", got)
	}
}

func BenchmarkReconcile1000Nodes(b *testing.B) {
	var setTick func(int)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		tick, set := ui.UseState(c, 0)
		setTick = set
		rows := make([]ui.Node, 1000)
		for i := range rows {
			rows[i] = ui.TextProps(fmt.Sprintf("row-%d-%d", i, tick), ui.Props{Key: fmt.Sprintf("r-%d", i), Style: ui.Style{Height: ui.Cells(1)}})
		}
		return ui.Box(ui.Props{}, rows...)
	})
	h := utils.Render(b, app())
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		setTick(i + 1)
		h.Flush()
	}
}

func BenchmarkMemoBailout1000(b *testing.B) {
	var setTick func(int)
	staticRow := ui.Memo(func(_ *ui.Ctx, id int) ui.Node { return ui.Textf(ui.Style{}, "static-%d", id) })
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		tick, set := ui.UseState(c, 0)
		setTick = set
		rows := make([]ui.Node, 1001)
		rows[0] = ui.Textf(ui.Style{}, "tick-%d", tick)
		for i := range 1000 {
			rows[i+1] = staticRow(i).Key(fmt.Sprintf("m-%d", i))
		}
		return ui.Box(ui.Props{}, rows...)
	})
	h := utils.Render(b, app())
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		setTick(i + 1)
		h.Flush()
	}
}

type fiberCrash struct {
	h             *utils.Harness
	setCrash      func(bool)
	reset         func()
	appRenders    atomic.Int32
	childCleanups atomic.Int32
}

// fiberCrashScene mounts an app that never re-renders itself, providing "outer" to a column of
// an ErrorBoundary (around an "inner" provider and a child that can be made to panic) and a
// sibling. Both the child and the boundary's fallback read the context.
func fiberCrashScene(t *testing.T) *fiberCrash {
	t.Helper()
	scene := &fiberCrash{}
	theme := ui.CreateContext("default")
	fallbackView := ui.Component(func(c *ui.Ctx, msg string) ui.Node {
		return ui.Text(fmt.Sprintf("caught:%s@%s", msg, ui.UseContext(c, theme)))
	})
	child := ui.Component0(func(c *ui.Ctx) ui.Node {
		crash, set := ui.UseState(c, false)
		scene.setCrash = set
		ui.UseEffect(c, func() ui.Cleanup { return func() { scene.childCleanups.Add(1) } })
		value := ui.UseContext(c, theme)
		if crash {
			panic("descendant boom")
		}
		return ui.Text("ok:" + value)
	})
	sibling := ui.Component0(func(c *ui.Ctx) ui.Node { return ui.Text("sib:" + ui.UseContext(c, theme)) })
	app := ui.Component0(func(*ui.Ctx) ui.Node {
		scene.appRenders.Add(1)
		return theme.Provider("outer", ui.Col(ui.Props{},
			ui.ErrorBoundary(ui.ErrorBoundaryProps{
				Fallback: func(err error, _ string, reset func()) ui.Node {
					scene.reset = reset
					return fallbackView(err.Error())
				},
			}, theme.Provider("inner", child())),
			sibling(),
		))
	})
	scene.h = utils.Render(t, app(), utils.WithSize(40, 2))
	return scene
}

// fiberMountLabel returns a component that shows its label and the sequence number of the mount
// that created it, so a remount shows up as a new number.
func fiberMountLabel() func(label string, children ...ui.Node) *ui.Element {
	var mounts atomic.Int32
	return ui.Component(func(c *ui.Ctx, label string) ui.Node {
		n, _ := ui.UseStateInit(c, func() int32 { return mounts.Add(1) })
		return ui.Textf(ui.Style{}, "%s#%d", label, n)
	})
}

// fiberExpectLines fails unless the screen, with trailing blanks trimmed from every line and
// trailing empty lines dropped, is exactly want.
func fiberExpectLines(t *testing.T, h *utils.Harness, want ...string) {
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

func TestCanvasVersionSkipsRepaintOnUnrelatedParentRerender(t *testing.T) {
	var draws atomic.Int32
	var setTick func(int)
	var setVer func(uint64)

	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		tick, st := ui.UseState(c, 0)
		ver, sv := ui.UseState(c, uint64(1))
		setTick = st
		setVer = sv
		return ui.Col(ui.Props{},
			ui.Textf(ui.Style{}, "tick=%d", tick),
			ui.Canvas(func(buf *ui.Buffer, rect ui.Rect) {
				draws.Add(1)
				buf.DrawText(rect.X, rect.Y, rect.W, fmt.Sprintf("v=%d", ver), ui.Color{}, ui.Color{}, ui.Color{}, ui.AttrNone, "")
			}, ui.Props{
				Style:         ui.Style{Width: ui.Cells(10), Height: ui.Cells(1)},
				CanvasVersion: ver,
			}),
		)
	})

	h := utils.Render(t, app(), utils.WithSize(20, 4))
	h.ExpectText("tick=0")
	h.ExpectText("v=1")
	if got := draws.Load(); got != 1 {
		t.Fatalf("initial canvas draws = %d, want 1", got)
	}

	// Re-rendering the parent with the same non-zero CanvasVersion must not repaint the canvas.
	setTick(1)
	h.Flush()
	h.ExpectText("tick=1")
	if got := draws.Load(); got != 1 {
		t.Fatalf("after parent re-render with unchanged CanvasVersion, draws = %d, want 1", got)
	}

	// Incrementing CanvasVersion must trigger a canvas repaint.
	setVer(2)
	h.Flush()
	h.ExpectText("v=2")
	if got := draws.Load(); got != 2 {
		t.Fatalf("after incrementing CanvasVersion, draws = %d, want 2", got)
	}
}

func TestCanvasVersionZeroPreservesLegacyRepaintOnParentRerender(t *testing.T) {
	var draws atomic.Int32
	var setTick func(int)

	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		tick, st := ui.UseState(c, 0)
		setTick = st
		return ui.Col(ui.Props{},
			ui.Textf(ui.Style{}, "tick=%d", tick),
			ui.Canvas(func(buf *ui.Buffer, rect ui.Rect) {
				draws.Add(1)
				buf.DrawText(rect.X, rect.Y, rect.W, fmt.Sprintf("c=%d", tick), ui.Color{}, ui.Color{}, ui.Color{}, ui.AttrNone, "")
			}, ui.Props{
				Style: ui.Style{Width: ui.Cells(10), Height: ui.Cells(1)},
			}),
		)
	})

	h := utils.Render(t, app(), utils.WithSize(20, 4))
	if got := draws.Load(); got != 1 {
		t.Fatalf("initial draws = %d, want 1", got)
	}
	setTick(1)
	h.Flush()
	h.ExpectText("c=1")
	if got := draws.Load(); got != 2 {
		t.Fatalf("with CanvasVersion=0, draws after parent re-render = %d, want 2", got)
	}
}

func TestContextBitmaskPruningAndCollisionHandling(t *testing.T) {
	// Create 65 contexts so ctxA and ctxCollision share the same 64-bit mask bit (id & 63).
	ctxA := ui.CreateContext("a0")
	for range 63 {
		_ = ui.CreateContext(0)
	}
	ctxCollision := ui.CreateContext("c0")
	ctxUnused := ui.CreateContext("u0")

	var aRenders, cRenders, unrelatedRenders atomic.Int32
	consumerA := ui.Memo0(func(c *ui.Ctx) ui.Node {
		aRenders.Add(1)
		return ui.Text("A=" + ui.UseContext(c, ctxA))
	})
	consumerC := ui.Memo0(func(c *ui.Ctx) ui.Node {
		cRenders.Add(1)
		return ui.Text("C=" + ui.UseContext(c, ctxCollision))
	})
	unrelated := ui.Memo0(func(*ui.Ctx) ui.Node {
		unrelatedRenders.Add(1)
		return ui.Text("unrelated")
	})

	var setA, setC, setU func(string)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		a, sa := ui.UseState(c, "a1")
		cv, sc := ui.UseState(c, "c1")
		u, su := ui.UseState(c, "u1")
		setA, setC, setU = sa, sc, su
		return ctxA.Provider(a,
			ctxCollision.Provider(cv,
				ctxUnused.Provider(u,
					ui.Col(ui.Props{},
						ui.Box(ui.Props{}, consumerA()),
						ui.Box(ui.Props{}, consumerC()),
						ui.Box(ui.Props{}, unrelated()),
					),
				),
			),
		)
	})

	h := utils.Render(t, app(), utils.WithSize(20, 4))
	h.ExpectText("A=a1")
	h.ExpectText("C=c1")
	if aRenders.Load() != 1 || cRenders.Load() != 1 || unrelatedRenders.Load() != 1 {
		t.Fatalf("initial renders = (%d, %d, %d), want (1, 1, 1)", aRenders.Load(), cRenders.Load(), unrelatedRenders.Load())
	}

	// Updating an unused context prunes the entire subtree in O(1).
	setU("u2")
	h.Flush()
	if aRenders.Load() != 1 || cRenders.Load() != 1 || unrelatedRenders.Load() != 1 {
		t.Fatalf("after unused context update, renders = (%d, %d, %d), want (1, 1, 1)", aRenders.Load(), cRenders.Load(), unrelatedRenders.Load())
	}

	// Updating ctxA updates only consumerA, even though ctxCollision shares the same bit.
	setA("a2")
	h.Flush()
	h.ExpectText("A=a2")
	if aRenders.Load() != 2 || cRenders.Load() != 1 || unrelatedRenders.Load() != 1 {
		t.Fatalf("after ctxA update, renders = (%d, %d, %d), want (2, 1, 1)", aRenders.Load(), cRenders.Load(), unrelatedRenders.Load())
	}

	// Updating ctxCollision updates only consumerC.
	setC("c2")
	h.Flush()
	h.ExpectText("C=c2")
	if aRenders.Load() != 2 || cRenders.Load() != 2 || unrelatedRenders.Load() != 1 {
		t.Fatalf("after ctxCollision update, renders = (%d, %d, %d), want (2, 2, 1)", aRenders.Load(), cRenders.Load(), unrelatedRenders.Load())
	}
}
