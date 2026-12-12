package matrix_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestUpdatesCommitUrgentThenDefaultThenTransition(t *testing.T) {
	p := renderReconcilerProbe(t)
	p.updateAtEveryPriority()
	p.expectCommits(t, reconcilerPriorityOrder)
}

func TestLaneScopesOpenedFromManyGoroutinesLeaveLaterUpdatesAtTheirOwnPriority(t *testing.T) {
	p := renderReconcilerProbe(t)
	urgent, transition := p.urgent, p.h.Root().StartTransition
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 500 {
				if (g+i)%2 == 0 {
					urgent(func() { transition(func() {}) })
				} else {
					transition(func() { urgent(func() {}) })
				}
			}
		})
	}
	wg.Wait()

	p.updateAtEveryPriority()
	p.expectCommits(t, reconcilerPriorityOrder)
}

func TestTransitionStartedInsideFlushSyncCommitsItsPendingStateFirst(t *testing.T) {
	var start func(func())
	var setValue func(int)
	var commits []string
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		pending, startTransition := ui.UseTransition(c)
		value, set := ui.UseState(c, 0)
		start, setValue = startTransition, set
		frame := fmt.Sprintf("pending=%t value=%d", pending, value)
		ui.UseLayoutEffect(c, func() ui.Cleanup {
			commits = append(commits, frame)
			return nil
		})
		return ui.Text(frame)
	})
	h := utils.Render(t, app())

	h.Root().FlushSync(func() { start(func() { setValue(1) }) })

	want := []string{"pending=false value=0", "pending=true value=0", "pending=false value=1"}
	if !slices.Equal(commits, want) {
		t.Fatalf("a transition started inside FlushSync committed\n%s\nwant\n%s", strings.Join(commits, "\n"), strings.Join(want, "\n"))
	}
}

func TestStoreChangeIsNotLostBehindASuspendedTransition(t *testing.T) {
	store := &reconcilerStore{}
	data := newReconcilerResource(t)
	reader := ui.Component0(func(c *ui.Ctx) ui.Node {
		return ui.Textf(ui.Style{}, "store=%d", ui.UseSyncExternalStore(c, store.subscribe, store.get))
	})
	page := ui.Component(func(c *ui.Ctx, gen int) ui.Node {
		if gen > 0 {
			if _, err := ui.UseResource(c, data.res); err != nil {
				panic(err)
			}
		}
		return ui.Textf(ui.Style{}, "gen=%d", gen)
	})
	var setGen func(int)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		gen, set := ui.UseState(c, 0)
		setGen = set
		return ui.Col(ui.Props{}, reader(), ui.Suspense(ui.Text("loading"), page(gen)))
	})
	h := utils.Render(t, app())
	expectReconcilerLines(t, h, "store=0", "gen=0")

	store.setSilently(1)
	h.Root().StartTransition(func() { setGen(1) })
	h.Flush()
	expectReconcilerLines(t, h, "store=0", "gen=0")

	store.notify()
	h.Flush()
	expectReconcilerLines(t, h, "store=1", "gen=0")

	data.resolve(t)
	h.WaitFor(func() bool { return slices.Equal(reconcilerLines(h), []string{"store=1", "gen=1"}) }, 5*time.Second)
}

func TestInterruptedTransitionEndsWithEveryTypedKeyAndTheLatestStoreValue(t *testing.T) {
	store := &reconcilerStore{}
	var setGen atomic.Pointer[func(int)]
	reader := ui.Component0(func(c *ui.Ctx) ui.Node {
		return ui.Textf(ui.Style{}, "store=%d", ui.UseSyncExternalStore(c, store.subscribe, store.get))
	})
	filler := ui.Memo(func(_ *ui.Ctx, p reconcilerLeafProps) ui.Node {
		return ui.Textf(ui.Style{}, "gen%d.%d", p.Gen, p.Index)
	})
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		typed, setTyped := ui.UseStateFunc(c, "")
		gen, set := ui.UseState(c, 0)
		setGen.Store(&set)
		ui.UseKey(c, func(ev *ui.KeyEvent) {
			if ev.Key == ui.KeyRune {
				r := ev.Rune
				setTyped(func(s string) string { return s + string(r) })
			}
		})
		rows := []ui.Node{ui.Textf(ui.Style{}, "typed=%s gen=%d", typed, gen), reader()}
		for i := range 1000 {
			rows = append(rows, filler(reconcilerLeafProps{Gen: gen, Index: i}))
		}
		return ui.Col(ui.Props{}, rows...)
	})
	l := utils.Run(t, app(), utils.WithRootOptions(ui.WithTimeSlice(50*time.Microsecond)))
	l.WaitText("store=0")

	l.Root().StartTransition(func() { (*setGen.Load())(1) })
	l.Input("abc")
	store.setSilently(1)
	store.notify()
	l.Input("def")

	want := []string{"typed=abcdef gen=1", "store=1", "gen1.0"}
	top := func() []string {
		vt := l.Screen()
		return []string{vt.RowText(0), vt.RowText(1), vt.RowText(2)}
	}
	l.WaitFor(func() bool { return slices.Equal(top(), want) }, 0)
}

func TestTransitionInterruptedInTheMiddleOfItsRenderStartsOverAfterTheUrgentUpdate(t *testing.T) {
	// Five cells show "<cell>=<typed>/<round>". The transition moves every cell to round 1 and is
	// held up while it renders cell 2, having rendered cells 0 and 1.
	const cells, gated = 5, 2
	type cellProps struct{ Index, Round int }
	for _, tc := range []struct {
		name   string
		urgent func(typeInto func(cell int, s string), hideCell0 func(bool))
		want   []string
	}{
		{"an urgent update to a cell the transition has rendered",
			func(typeInto func(int, string), _ func(bool)) { typeInto(0, "u") },
			[]string{"0=u/0", "0=u/1", "1=/1", "2=/1", "3=/1", "4=/1"}},
		{"an urgent update to the cell the transition is rendering",
			func(typeInto func(int, string), _ func(bool)) { typeInto(gated, "u") },
			[]string{"2=u/0", "0=/1", "1=/1", "2=u/1", "3=/1", "4=/1"}},
		{"an urgent update to a cell the transition has not reached",
			func(typeInto func(int, string), _ func(bool)) { typeInto(4, "u") },
			[]string{"4=u/0", "0=/1", "1=/1", "2=/1", "3=/1", "4=u/1"}},
		{"an urgent update that removes a cell the transition has rendered",
			func(_ func(int, string), hideCell0 func(bool)) { hideCell0(true) },
			[]string{"1=/0", "2=/0", "3=/0", "4=/0", "0 removed", "1=/1", "2=/1", "3=/1", "4=/1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type gate struct{ entered, release chan struct{} }
			var held atomic.Pointer[gate]
			var mu sync.Mutex
			var commits []string
			logf := func(format string, args ...any) {
				mu.Lock()
				commits = append(commits, fmt.Sprintf(format, args...))
				mu.Unlock()
			}
			var typers [cells]atomic.Pointer[func(string)]
			var setRound atomic.Pointer[func(int)]
			var hideCell0 atomic.Pointer[func(bool)]
			cell := ui.Component(func(c *ui.Ctx, p cellProps) ui.Node {
				typed, set := ui.UseStateFunc(c, "")
				typeInto := func(s string) { set(func(t string) string { return t + s }) }
				typers[p.Index].Store(&typeInto)
				if p.Index == gated && p.Round == 1 {
					if g := held.Swap(nil); g != nil {
						close(g.entered)
						<-g.release
					}
				}
				shown := fmt.Sprintf("%d=%s/%d", p.Index, typed, p.Round)
				ui.UseLayoutEffect(c, func() ui.Cleanup {
					logf("%s", shown)
					return nil
				})
				ui.UseEffect(c, func() ui.Cleanup { return func() { logf("%d removed", p.Index) } }, ui.OnMount)
				return ui.Text(shown)
			})
			app := ui.Component0(func(c *ui.Ctx) ui.Node {
				round, set := ui.UseState(c, 0)
				hidden, setHidden := ui.UseState(c, false)
				setRound.Store(&set)
				hideCell0.Store(&setHidden)
				rows := make([]ui.Node, 0, cells)
				for i := range cells {
					if i == 0 && hidden {
						continue
					}
					rows = append(rows, cell(cellProps{Index: i, Round: round}).Key(fmt.Sprint(i)))
				}
				return ui.Col(ui.Props{}, rows...)
			})
			l := utils.Run(t, app(), utils.WithSize(12, cells))
			l.WaitText(fmt.Sprintf("%d=/0", cells-1))
			mu.Lock()
			commits = nil
			mu.Unlock()

			g := &gate{entered: make(chan struct{}), release: make(chan struct{})}
			held.Store(g)
			l.Root().StartTransition(func() { (*setRound.Load())(1) })
			select {
			case <-g.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("the transition never rendered the gated cell")
			}
			l.Root().FlushSync(func() {
				tc.urgent(func(i int, s string) { (*typers[i].Load())(s) }, *hideCell0.Load())
			})
			close(g.release)

			logged := func() []string {
				mu.Lock()
				defer mu.Unlock()
				return slices.Clone(commits)
			}
			l.WaitFor(func() bool { return len(logged()) >= len(tc.want) }, 0)
			if got := logged(); !slices.Equal(got, tc.want) {
				t.Fatalf("after the transition was interrupted the cells committed\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

func TestStarvedTransitionCommitsOnceItExpiresUnderContinuousInput(t *testing.T) {
	clk := utils.NewClock(time.Time{})
	var handled atomic.Int64
	var transitionStarted atomic.Bool
	var setHeavy atomic.Pointer[func(int)]
	leaf := ui.Memo(func(_ *ui.Ctx, p reconcilerLeafProps) ui.Node {
		return ui.Textf(ui.Style{}, "%d.%d", p.Gen, p.Index)
	})
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		keys, setKeys := ui.UseStateFunc(c, 0)
		heavy, set := ui.UseState(c, 0)
		setHeavy.Store(&set)
		if heavy == 1 {
			transitionStarted.Store(true)
		}
		ui.UseKey(c, func(*ui.KeyEvent) {
			setKeys(func(n int) int { return n + 1 })
			handled.Add(1)
		})
		rows := []ui.Node{ui.Textf(ui.Style{}, "keys=%d heavy=%d", keys, heavy)}
		for i := range 2000 {
			rows = append(rows, leaf(reconcilerLeafProps{Gen: heavy, Index: i}))
		}
		return ui.Col(ui.Props{}, rows...)
	})
	l := utils.Run(t, app(), utils.WithClock(clk))
	l.WaitText("keys=0 heavy=0")

	l.Root().StartTransition(func() { (*setHeavy.Load())(1) })
	l.WaitFor(transitionStarted.Load, 0)

	// Every key is typed as soon as the previous one was handled, so the transition keeps being
	// thrown away for an urgent render until its lane expires.
	stop := make(chan struct{})
	pushed := make(chan int64, 1)
	go func() {
		var n int64
		defer func() { pushed <- n }()
		for {
			l.Input("+")
			n++
			for handled.Load() < n {
				select {
				case <-stop:
					return
				default:
					runtime.Gosched()
				}
			}
		}
	}()
	l.WaitFor(func() bool { return handled.Load() >= 20 }, 0)
	clk.Advance(3500 * time.Millisecond)
	l.WaitText("heavy=1")
	close(stop)

	l.WaitText(fmt.Sprintf("keys=%d heavy=1", <-pushed))
}

func TestSetterCalledFromAnotherGoroutineWhileFlushingAppliesEveryUpdate(t *testing.T) {
	const bumps = 2000
	var set func(func(int) int)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, s := ui.UseStateFunc(c, 0)
		set = s
		return ui.Textf(ui.Style{}, "n=%d", n)
	})
	h := utils.Render(t, app())
	bump := set

	done := runReconcilerWriters(1, bumps, func(int, int) { bump(func(n int) int { return n + 1 }) })
	flushReconcilerUntil(h, done, nil)

	expectReconcilerLines(t, h, fmt.Sprintf("n=%d", bumps))
}

func TestUpdatesFromManyGoroutinesOnEveryLaneAreAllAppliedInOrder(t *testing.T) {
	const writers, perWriter = 4, 200
	var live atomic.Int32
	var setters [writers]atomic.Pointer[func(func([]int) []int)]
	cell := ui.Component(func(c *ui.Ctx, i int) ui.Node {
		seen, set := ui.UseStateFunc(c, []int(nil))
		setters[i].Store(&set)
		echo, setEcho := ui.UseState(c, 0)
		ui.UseEffect(c, func() ui.Cleanup {
			live.Add(1)
			setEcho(len(seen))
			return func() { live.Add(-1) }
		}, len(seen))
		order := "in order"
		for k, n := range seen {
			if n != k {
				order = "out of order"
				break
			}
		}
		return ui.Textf(ui.Style{}, "%d:%d/%d %s", i, len(seen), echo, order)
	})
	var setHidden func(bool)
	var urgent func(func())
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		hidden, set := ui.UseState(c, false)
		setHidden, urgent = set, func(fn func()) { ui.FlushSync(c, fn) }
		mode := ui.ActivityVisible
		if hidden {
			mode = ui.ActivityHidden
		}
		cells := make([]ui.Node, writers)
		for i := range cells {
			cells[i] = cell(i)
		}
		return ui.Activity(mode, cells...)
	})
	h := utils.Render(t, app())
	hide, runUrgent := setHidden, urgent

	done := runReconcilerWriters(writers, perWriter, func(w, n int) {
		set := *setters[w].Load()
		add := func(prev []int) []int { return append(slices.Clone(prev), n) }
		switch n % 4 {
		case 0:
			set(add)
		case 1:
			runUrgent(func() { set(add) })
		default:
			h.Root().StartTransition(func() { set(add) })
		}
		if n%40 == 0 {
			hide(n%80 == 0)
		}
	})
	flushReconcilerUntil(h, done, nil)
	hide(false)
	h.Flush()

	want := make([]string, writers)
	for i := range want {
		want[i] = fmt.Sprintf("%d:%d/%d in order", i, perWriter, perWriter)
	}
	expectReconcilerLines(t, h, want...)
	if got := live.Load(); got != writers {
		t.Fatalf("%d effects are mounted, want one per cell (%d)", got, writers)
	}
	h.Unmount()
	if got := live.Load(); got != 0 {
		t.Fatalf("%d effects still mounted after Unmount", got)
	}
}

func TestEffectPanicsDuringConcurrentUpdatesRecoverAfterReset(t *testing.T) {
	const writers, perWriter = 4, 200
	var live, fallbacks atomic.Int32
	var boom atomic.Bool
	var reset atomic.Pointer[func()]
	var setters [writers]atomic.Pointer[func(func(int) int)]
	cell := ui.Component(func(c *ui.Ctx, i int) ui.Node {
		n, set := ui.UseStateFunc(c, 0)
		setters[i].Store(&set)
		echo, setEcho := ui.UseState(c, 0)
		ui.UseEffect(c, func() ui.Cleanup {
			if boom.CompareAndSwap(true, false) {
				panic(errors.New("effect boom"))
			}
			live.Add(1)
			setEcho(n)
			return func() { live.Add(-1) }
		}, n)
		return ui.Textf(ui.Style{}, "%d:%d/%d", i, n, echo)
	})
	app := ui.Component0(func(*ui.Ctx) ui.Node {
		cells := make([]ui.Node, writers)
		for i := range cells {
			cells[i] = cell(i)
		}
		return ui.ErrorBoundary(ui.ErrorBoundaryProps{
			Fallback: func(_ error, _ string, r func()) ui.Node {
				fallbacks.Add(1)
				reset.Store(&r)
				return ui.Text("recovering")
			},
		}, cells...)
	})
	h := utils.Render(t, app())
	resetFailed := func() bool {
		r := reset.Swap(nil)
		if r != nil {
			(*r)()
		}
		return r != nil
	}

	done := runReconcilerWriters(writers, perWriter, func(w, n int) {
		(*setters[w].Load())(func(v int) int { return v + 1 })
		if n%50 == 25 {
			boom.Store(true)
		}
	})
	flushReconcilerUntil(h, done, func() { resetFailed() })
	h.Flush()
	for attempt := 0; resetFailed(); attempt++ {
		if attempt == 5 {
			t.Fatalf("the boundary kept failing after %d resets:\n%s", attempt, h.PlainText())
		}
		h.Flush()
	}

	lines := reconcilerLines(h)
	if len(lines) != writers {
		t.Fatalf("screen shows %q, want one line per cell", lines)
	}
	for i, line := range lines {
		var idx, n, echo int
		if _, err := fmt.Sscanf(line, "%d:%d/%d", &idx, &n, &echo); err != nil || idx != i || echo != n {
			t.Fatalf("line %d is %q, want cell %d with its effect caught up to its state", i, line, i)
		}
	}
	if fallbacks.Load() == 0 {
		t.Fatal("no effect panic reached the error boundary")
	}
	if got := live.Load(); got != writers {
		t.Fatalf("%d effects are mounted, want one per cell (%d)", got, writers)
	}
	h.Unmount()
	if got := live.Load(); got != 0 {
		t.Fatalf("%d effects still mounted after Unmount", got)
	}
}

func TestErrorBoundaryResetFromAnotherGoroutineRecoversTheContent(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	var reset atomic.Pointer[func()]
	var tick func(func(int) int)
	child := ui.Component0(func(*ui.Ctx) ui.Node {
		if fail.Load() {
			panic(errors.New("boom"))
		}
		return ui.Text("recovered")
	})
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, set := ui.UseStateFunc(c, 0)
		tick = set
		return ui.Col(ui.Props{},
			ui.Textf(ui.Style{}, "tick=%d", n),
			ui.ErrorBoundary(ui.ErrorBoundaryProps{
				Fallback: func(_ error, _ string, r func()) ui.Node {
					reset.Store(&r)
					return ui.Text("failed")
				},
			}, child()),
		)
	})
	h := utils.Render(t, app())
	expectReconcilerLines(t, h, "tick=0", "failed")

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			if r := reset.Swap(nil); r != nil {
				(*r)()
			} else {
				runtime.Gosched()
			}
		}
	})
	for range 300 {
		tick(func(n int) int { return n + 1 })
		h.Flush()
	}
	fail.Store(false)
	h.WaitFor(func() bool { return slices.Equal(reconcilerLines(h), []string{"tick=300", "recovered"}) }, 5*time.Second)
	close(stop)
	wg.Wait()
}

func TestSetterOfAnUnmountedComponentRendersNothing(t *testing.T) {
	renders := 0
	var setShow func(bool)
	var leaked func(int)
	child := ui.Component0(func(c *ui.Ctx) ui.Node {
		renders++
		_, set := ui.UseState(c, 0)
		leaked = set
		return ui.Text("child")
	})
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		renders++
		show, set := ui.UseState(c, true)
		setShow = set
		if !show {
			return ui.Text("gone")
		}
		return child()
	})
	h := utils.Render(t, app())
	setShow(false)
	h.Flush()
	expectReconcilerLines(t, h, "gone")
	h.Terminal().TakeOutput()
	before := renders

	leaked(42)
	h.Flush()

	if renders != before {
		t.Fatalf("a setter of an unmounted component caused %d renders", renders-before)
	}
	if out := h.Terminal().TakeOutput(); out != "" {
		t.Fatalf("a setter of an unmounted component wrote %q to the terminal", out)
	}
	expectReconcilerLines(t, h, "gone")
}

func FuzzIncrementalMatchesModel(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20})
	f.Add([]byte{7, 7, 7, 30, 31, 32, 33, 34, 35, 90, 91, 92, 93, 60, 61, 62, 63, 64, 65})
	f.Add([]byte{200, 13, 201, 14, 202, 15, 203, 16, 204, 17, 205, 18, 206, 19, 207, 20, 208})
	f.Add([]byte{48, 49, 50, 51, 52, 53, 54, 55, 0, 100, 1, 101, 2, 102, 3, 103, 4, 104, 5, 105})
	f.Add([]byte{66, 3, 66, 9, 66, 15, 72, 66, 21, 72, 66, 27, 72, 5, 11, 17, 23, 29, 66, 72})

	f.Fuzz(func(t *testing.T, script []byte) {
		if len(script) > 96 {
			script = script[:96]
		}
		w := &incModelWorld{ctx: ui.CreateContext(0)}
		for i := range w.cells {
			w.cells[i] = &incModelCell{}
		}
		pending := newReconcilerResource(t)
		h := utils.Render(t, incModelRoot(incModelRootProps{W: w, Pending: pending.res}), utils.WithSize(reconcilerModelWidth, 24))

		var shape incModelShape
		var vals [6]string
		check := func(step int) {
			t.Helper()
			if got, want := reconcilerLines(h), incModelTexts(shape, vals); !slices.Equal(got, want) {
				t.Fatalf("step %d: screen diverged from model\n got: %q\nwant: %q\nshape: %+v", step, got, want, shape)
			}
			wantActive := incModelActive(shape)
			for i, c := range w.cells {
				if a := c.active.Load(); a != wantActive[i] {
					t.Fatalf("step %d: cell %d has %d live effects, want %d (shape %+v)", step, i, a, wantActive[i], shape)
				}
			}
		}
		check(-1)

		for step, b := range script {
			op, arg := int(b)%12, int(b)/12
			letter := string(rune('a' + step%26))
			appendTo := func(i int) {
				if fn := w.cells[i].append; fn != nil {
					fn(letter)
					vals[i] += letter
				}
			}
			setShape := func() {
				next := shape
				w.setShape(func(incModelShape) incModelShape { return next })
			}
			switch op {
			case 0, 1:
				appendTo(arg % 6)
			case 2:
				w.urgent(func() { appendTo(arg % 6) })
			case 3:
				h.Root().StartTransition(func() {
					appendTo(arg % 6)
					appendTo((arg + 1) % 6)
				})
			case 4:
				h.Root().StartTransition(func() { appendTo(arg % 6) })
				letter = strings.ToUpper(letter)
				w.urgent(func() { appendTo(arg % 6) })
			case 5:
				shape.Hidden[arg%3] = !shape.Hidden[arg%3]
				setShape()
			case 6:
				shape.Banner = !shape.Banner
				setShape()
			case 7:
				shape.Swap = !shape.Swap
				w.urgent(setShape)
			case 8:
				shape.Ctx++
				setShape()
			case 9:
				shape.Suspend = !shape.Suspend
				setShape()
			case 10:
				h.Flush()
				continue
			case 11:
				continue
			}
			if arg%2 == 0 {
				continue
			}
			h.Flush()
			check(step)
		}
		h.Flush()
		check(len(script))

		h.Unmount()
		for i, c := range w.cells {
			if a := c.active.Load(); a != 0 {
				t.Fatalf("cell %d leaked %d effects after Unmount", i, a)
			}
		}
	})
}

func FuzzKeyedReconciliation(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
	f.Add([]byte{0xff, 0x00, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, 0x99})
	f.Add([]byte{9, 8, 7, 6, 5, 4, 3, 2, 1, 0, 250, 240, 230, 220})

	frameCtx := ui.CreateContext(0)

	f.Fuzz(func(t *testing.T, script []byte) {
		if len(script) == 0 {
			script = []byte{0, 1, 2, 3}
		}
		byteAt := func(i int) byte { return script[i%len(script)] }

		opts := []utils.Option{utils.WithSize(reconcilerModelWidth, 24)}
		if byteAt(0)%3 == 0 {
			opts = append(opts, utils.WithRootOptions(ui.WithStrictMode()))
		}
		h := utils.Render(t, nil, opts...)
		tracker := &keyedTracker{}
		model := &keyedModel{failed: map[int]bool{}}

		frames := int(byteAt(1)%5) + 2
		for frame := range frames {
			base := frame * 13
			nItems := int(byteAt(base+2) % 8)
			usedKeys := make(map[string]bool)
			var children []ui.Node
			var next []keyedModelChild

			for i := range nItems {
				op := byteAt(base + 3 + i*2)
				arg := byteAt(base + 4 + i*2)

				key := ""
				if op%4 != 0 {
					if cand := fmt.Sprintf("k%d", arg%10); !usedKeys[cand] {
						usedKeys[cand] = true
						key = cand
					}
				}
				props := keyedItemProps{ID: key, Tag: arg, Tracker: tracker}
				if props.ID == "" {
					props.ID = fmt.Sprintf("u%d", i)
				}
				child := keyedModelChild{kind: int(op % 6), key: key, text: fmt.Sprintf("%s:%d:1", props.ID, props.Tag)}

				var node *ui.Element
				switch child.kind {
				case keyedText:
					node = ui.Text(props.ID)
					child.text = props.ID
				case keyedTracked:
					node = keyedItem(props)
				case keyedMemo:
					node = keyedMemoItem(props)
					child.text = "memo:" + props.ID
				case keyedActivity:
					mode := ui.ActivityVisible
					if arg%2 == 1 {
						mode = ui.ActivityHidden
						child.hidden = true
					}
					node = ui.Activity(mode, keyedItem(props))
				case keyedPortal:
					node = ui.Portal(ui.PortalProps{ZIndex: int(arg%50) + 10},
						ui.Box(ui.Props{Style: reconcilerOverlayRow(keyedPortalRow + i)}, keyedItem(props)),
					)
				case keyedBoundary:
					props.ShouldPanic = arg%3 == 0
					child.panics = props.ShouldPanic
					node = ui.ErrorBoundary(ui.ErrorBoundaryProps{
						Fallback: func(err error, _ string, reset func()) ui.Node {
							tracker.reset = reset
							return ui.Text("err:" + err.Error())
						},
					}, keyedItem(props))
				}
				if key != "" {
					node = node.Key(key)
				}
				children = append(children, node)
				next = append(next, child)
			}

			var root ui.Node = frameCtx.Provider(frame, ui.Fragment(ui.Box(ui.Props{}, children...)))
			if byteAt(base+1)%4 == 0 {
				root, next = nil, nil
			}
			h.ReRender(root)
			model.mount(next)

			if tracker.reset != nil && frame%2 == 1 {
				reset := tracker.reset
				tracker.reset = nil
				reset()
				h.Flush()
				model.reset()
			}

			want, wantLive := model.expected()
			if got := reconcilerLines(h); !slices.Equal(got, want) {
				t.Fatalf("frame %d: screen diverged from model\n got: %q\nwant: %q", frame, got, want)
			}
			if live := tracker.mounts.Load() - tracker.cleanups.Load(); live != wantLive {
				t.Fatalf("frame %d: %d effects live (mounts %d, cleanups %d), want %d",
					frame, live, tracker.mounts.Load(), tracker.cleanups.Load(), wantLive)
			}
		}

		h.Unmount()
		if m, c := tracker.mounts.Load(), tracker.cleanups.Load(); m != c {
			t.Fatalf("effect leak after Unmount: mounts=%d cleanups=%d", m, c)
		}
	})
}

func FuzzSchedulingModel(f *testing.F) {
	f.Add([]byte{1, 0x13, 0x26, 0x31, 0x52, 0x63, 0x77, 0x8a, 0x9b, 0xa1, 0xb3, 0xc5, 0xd1, 0xe3, 0xf5})
	f.Add([]byte{0, 0x16, 0x21, 0x02, 0x11, 0x1a, 0x23, 0x18, 0x3a, 0x45})
	f.Add([]byte{0, 0x17, 0x32, 0x61, 0x1a, 0x07, 0x2b, 0x0b, 0x1c, 0x2c, 0x55, 0x1a, 0x10})
	f.Add([]byte{1, 0x16, 0x07, 0x02, 0x12, 0x32, 0x42, 0x09, 0x1a, 0x3a, 0x15, 0x05, 0x1a})
	f.Add([]byte{0, 0x06, 0x17, 0x22, 0x42, 0x13, 0x29, 0x1a, 0x0a, 0x08, 0x2f, 0x0e, 0x1b, 0x0b})
	f.Add([]byte("0&72Z0"))
	f.Add([]byte("0&7'\xff0"))
	f.Add([]byte("0&2227(20"))
	f.Add([]byte("0&\xff2'\xff0"))
	f.Add([]byte("0\x16002700Z0"))
	f.Add([]byte("0&'0(2)7"))
	f.Add([]byte("0\x8d&\x8d\x8d\x8d\x8d\x8d\x8d"))
	f.Add([]byte("0'0C\xcd\xcd*'\xef&0"))

	f.Fuzz(func(t *testing.T, script []byte) {
		if len(script) == 0 {
			return
		}
		if len(script) > 96 {
			script = script[:96]
		}
		opts := []utils.Option{utils.WithSize(reconcilerModelWidth, 24)}
		if script[0]&1 == 1 {
			opts = append(opts, utils.WithRootOptions(ui.WithStrictMode()))
		}
		script = script[1:]

		w := &schedModelWorld{ctx: ui.CreateContext(0), res: map[int]*reconcilerResource{}}
		for i := range w.cells {
			w.cells[i] = &schedModelCell{}
		}
		h := utils.Render(t, schedModelRoot(w), opts...)

		var base schedModelState
		var log []schedModelEntry
		resolved := map[int]bool{}
		var bSuspOuter, bSuspInner bool
		ebFallback := false
		awaitingWake := false
		portalMounted := false
		gen := 0

		pend := func(g int) bool { return g != 0 && !resolved[g] }
		apply := func(withTransitions bool) schedModelState {
			s := base
			for _, e := range log {
				if e.transition && !withTransitions {
					continue
				}
				e.apply(&s)
			}
			return s
		}
		purgeCell := func(i int) {
			out := log[:0]
			for _, e := range log {
				if e.cell != i {
					out = append(out, e)
				}
			}
			log = out
			base.vals[i] = ""
		}

		visible := func() schedModelState {
			nt := apply(false)
			bSuspOuter = pend(nt.shape.OuterGen)
			if !bSuspOuter {
				bSuspInner = pend(nt.shape.InnerGen)
			}
			hasT, tShape, tOuterCells, tInnerCell := false, false, false, false
			for _, e := range log {
				if !e.transition {
					continue
				}
				hasT = true
				switch {
				case e.cell < 0:
					tShape = true
				case e.cell >= 2 && e.cell <= 4:
					tOuterCells = true
					tInnerCell = tInnerCell || e.cell == 3
				}
			}
			if !hasT {
				base, log = nt, nil
				return nt
			}
			full := apply(true)
			tShape = tShape && full.shape != nt.shape
			rs := nt.shape
			if tShape {
				rs = full.shape
			}
			attemptOuter := tShape || (bSuspOuter && tOuterCells)
			attemptInner := attemptOuter || (!bSuspOuter && bSuspInner && tInnerCell)
			blocked := attemptInner && pend(rs.InnerGen) && !bSuspInner
			if !blocked && attemptOuter && pend(rs.OuterGen) && !bSuspOuter {
				blocked = true
			}
			if blocked {
				return nt
			}
			if attemptOuter {
				bSuspOuter = pend(rs.OuterGen)
			}
			if attemptInner && !bSuspOuter {
				bSuspInner = pend(rs.InnerGen)
			}
			base, log = full, nil
			return full
		}

		check := func(step int) {
			t.Helper()
			v := visible()
			s := v.shape
			cellT := func(i int) string { return fmt.Sprintf("c%d=%s/%d", i, v.vals[i], s.Ctx) }
			var want []string
			if s.Banner {
				want = append(want, "banner")
			}
			want = append(want, cellT(0))
			if !s.Hidden {
				want = append(want, cellT(1))
			}
			if pend(s.OuterGen) {
				want = append(want, "L1")
			} else {
				want = append(want, cellT(2))
				if pend(s.InnerGen) {
					want = append(want, "L2")
				} else {
					want = append(want, cellT(3))
				}
				want = append(want, cellT(4))
			}
			if ebFallback {
				want = append(want, "E")
			} else {
				want = append(want, cellT(5))
			}
			if s.Portal {
				want = append(want, cellT(6))
			}
			live := [schedModelCells]bool{
				true,
				!s.Hidden,
				!pend(s.OuterGen),
				!pend(s.OuterGen) && !pend(s.InnerGen),
				!pend(s.OuterGen),
				!ebFallback,
				s.Portal,
			}
			wantLive := func(i int) int32 {
				if live[i] {
					return 1
				}
				return 0
			}
			matches := func() bool {
				for i, c := range w.cells {
					if c.passive.Load() != wantLive(i) || c.layout.Load() != wantLive(i) {
						return false
					}
				}
				return slices.Equal(reconcilerLines(h), want)
			}
			if awaitingWake {
				// A resolved resource wakes the boundaries waiting on it from its loader's goroutine,
				// just after Read starts reporting it ready.
				deadline := time.Now().Add(2 * time.Second)
				h.WaitFor(func() bool { return matches() || time.Now().After(deadline) }, 5*time.Second)
				awaitingWake = false
			}
			if got := reconcilerLines(h); !slices.Equal(got, want) {
				t.Fatalf("step %d: screen diverged from model\n got: %q\nwant: %q\nshape: %+v blockedLog=%d", step, got, want, s, len(log))
			}
			for i, c := range w.cells {
				if a := c.passive.Load(); a != wantLive(i) {
					t.Fatalf("step %d: cell %d has %d live passive effects, want %d (shape %+v)", step, i, a, wantLive(i), s)
				}
				if a := c.layout.Load(); a != wantLive(i) {
					t.Fatalf("step %d: cell %d has %d live layout effects, want %d (shape %+v)", step, i, a, wantLive(i), s)
				}
			}
		}

		check(-1)

		alive := func(i int) bool {
			switch i {
			case 5:
				return !ebFallback
			case 6:
				return portalMounted
			}
			return w.cells[i].append != nil
		}
		shapeOpS := func(transition, suspense bool, fn func(*schedModelShape)) {
			log = append(log, schedModelEntry{transition: transition, suspense: suspense, cell: -1, apply: func(s *schedModelState) { fn(&s.shape) }})
			set := func() {
				w.setShape(func(p schedModelShape) schedModelShape { fn(&p); return p })
			}
			if transition {
				h.Root().StartTransition(set)
			} else {
				set()
			}
		}
		shapeOp := func(transition bool, fn func(*schedModelShape)) { shapeOpS(transition, false, fn) }

		for step, b := range script {
			op, arg := int(b)%16, int(b)/16
			letter := string(rune('a' + step%26))
			appendTo := func(i int, transition, urgent bool) {
				if !alive(i) {
					return
				}
				l := letter
				log = append(log, schedModelEntry{transition: transition, cell: i, apply: func(s *schedModelState) { s.vals[i] += l }})
				fn := w.cells[i].append
				switch {
				case transition:
					h.Root().StartTransition(func() { fn(l) })
				case urgent:
					w.urgent(func() { fn(l) })
				default:
					fn(l)
				}
			}
			tr := arg&1 == 1
			switch op {
			case 0:
				appendTo(arg%schedModelCells, false, false)
			case 1:
				appendTo([]int{0, 1, 5, 6}[arg%4], false, true)
			case 2:
				appendTo(arg%schedModelCells, true, false)
			case 3:
				shapeOp(tr, func(s *schedModelShape) { s.Hidden = !s.Hidden })
			case 4:
				shapeOp(false, func(s *schedModelShape) { s.Banner = !s.Banner })
			case 5:
				shapeOp(tr, func(s *schedModelShape) { s.Ctx++ })
			case 6, 7:
				gen++
				g := gen
				w.res[g] = newReconcilerResource(t)
				if op == 6 {
					shapeOpS(tr, true, func(s *schedModelShape) { s.OuterGen = g })
				} else {
					shapeOpS(tr, true, func(s *schedModelShape) { s.InnerGen = g })
				}
			case 8:
				shapeOpS(tr, true, func(s *schedModelShape) { s.OuterGen = 0 })
			case 9:
				shapeOpS(tr, true, func(s *schedModelShape) { s.InnerGen = 0 })
			case 10:
				for g := 1; g <= gen; g++ {
					if !resolved[g] {
						resolved[g] = true
						awaitingWake = true
						w.res[g].resolve(t)
					}
				}
			case 11:
				if !ebFallback {
					purgeCell(5)
					shapeOp(false, func(s *schedModelShape) { s.Explode = true })
					h.Flush()
					ebFallback = true
				} else {
					shapeOp(false, func(s *schedModelShape) { s.Explode = false })
					h.Flush()
					w.reset()
					h.Flush()
					ebFallback = false
				}
				check(step)
				continue
			case 12:
				if portalMounted {
					purgeCell(6)
				}
				portalMounted = !portalMounted
				shapeOp(false, func(s *schedModelShape) { s.Portal = !s.Portal })
				h.Flush()
				check(step)
				continue
			case 13:
				h.Flush()
				check(step)
				continue
			case 14:
				continue
			case 15:
				appendTo(arg%schedModelCells, true, false)
				appendTo((arg+3)%schedModelCells, true, false)
			}
			if arg%2 == 0 {
				continue
			}
			h.Flush()
			check(step)
		}
		for g, res := range w.res {
			if !resolved[g] {
				resolved[g] = true
				awaitingWake = true
				res.resolve(t)
			}
		}
		h.Flush()
		check(len(script))

		h.Unmount()
		for i, c := range w.cells {
			if a, l := c.passive.Load(), c.layout.Load(); a != 0 || l != 0 {
				t.Fatalf("cell %d leaked effects after Unmount: passive %d, layout %d", i, a, l)
			}
		}
	})
}

func BenchmarkLeafUpdateInLargeTree(b *testing.B) {
	var bump func(func(int) int)
	leaf := ui.Component0(func(c *ui.Ctx) ui.Node {
		v, set := ui.UseStateFunc(c, 0)
		bump = set
		return ui.Text(fmt.Sprint(v))
	})
	rows := make([]ui.Node, 0, 1001)
	for range 1000 {
		cells := make([]ui.Node, 10)
		for j := range cells {
			cells[j] = ui.Text("cell")
		}
		rows = append(rows, ui.Box(ui.Props{}, cells...))
	}
	rows = append(rows, leaf())
	h := utils.Render(b, ui.Box(ui.Props{}, rows...))

	b.ReportAllocs()
	for b.Loop() {
		bump(func(n int) int { return n + 1 })
		h.Flush()
	}
}

// reconcilerModelWidth fits the longest line the fuzz models can produce on one row.
const reconcilerModelWidth = 200

const (
	keyedPortalRow = 10
	schedPortalRow = 10
)

// reconcilerOverlayRow places the content of a Portal on its own screen row, below everything
// the models render in the main tree.
func reconcilerOverlayRow(row int) ui.Style {
	return ui.Style{Position: ui.PositionAbsolute, Top: ui.Int(row)}
}

// reconcilerLines returns the non-blank rows of the screen, trimmed, top to bottom.
func reconcilerLines(h *utils.Harness) []string {
	var lines []string
	for line := range strings.SplitSeq(h.PlainText(), "\n") {
		if s := strings.TrimSpace(line); s != "" {
			lines = append(lines, s)
		}
	}
	return lines
}

func expectReconcilerLines(t *testing.T, h *utils.Harness, want ...string) {
	t.Helper()
	if got := reconcilerLines(h); !slices.Equal(got, want) {
		t.Fatalf("screen shows %q, want %q", got, want)
	}
}

// runReconcilerWriters calls write(w, n) for n = 0..perWriter-1 on one goroutine per writer and
// returns a channel that is closed once every writer is done.
func runReconcilerWriters(writers, perWriter int, write func(w, n int)) <-chan struct{} {
	var wg sync.WaitGroup
	for w := range writers {
		wg.Go(func() {
			for n := range perWriter {
				write(w, n)
			}
		})
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	return done
}

// flushReconcilerUntil flushes h, calling between after every flush when it is not nil, until done
// is closed, and then one last time.
func flushReconcilerUntil(h *utils.Harness, done <-chan struct{}, between func()) {
	for open := true; open; {
		select {
		case <-done:
			open = false
		default:
		}
		h.Flush()
		if between != nil {
			between()
		}
	}
}

// reconcilerProbe renders one state per priority and records the values of every commit.
type reconcilerProbe struct {
	h                                    *utils.Harness
	setTransition, setDefault, setUrgent func(int)
	urgent                               func(func())
	commits                              []string
}

func renderReconcilerProbe(t *testing.T) *reconcilerProbe {
	t.Helper()
	p := &reconcilerProbe{}
	probe := ui.Component0(func(c *ui.Ctx) ui.Node {
		tv, setT := ui.UseState(c, 0)
		dv, setD := ui.UseState(c, 0)
		uv, setU := ui.UseState(c, 0)
		p.setTransition, p.setDefault, p.setUrgent = setT, setD, setU
		p.urgent = func(fn func()) { ui.FlushSync(c, fn) }
		frame := fmt.Sprintf("transition=%d default=%d urgent=%d", tv, dv, uv)
		ui.UseLayoutEffect(c, func() ui.Cleanup {
			p.commits = append(p.commits, frame)
			return nil
		})
		return ui.Text(frame)
	})
	p.h = utils.Render(t, probe())
	return p
}

// updateAtEveryPriority schedules a transition, a default and an urgent update, in that order,
// and flushes them all.
func (p *reconcilerProbe) updateAtEveryPriority() {
	p.h.Root().StartTransition(func() { p.setTransition(1) })
	p.setDefault(1)
	p.h.Root().FlushSync(func() { p.setUrgent(1) })
}

func (p *reconcilerProbe) expectCommits(t *testing.T, want []string) {
	t.Helper()
	if !slices.Equal(p.commits, want) {
		t.Fatalf("commits:\n%s\nwant:\n%s", strings.Join(p.commits, "\n"), strings.Join(want, "\n"))
	}
}

type reconcilerLeafProps struct {
	Gen, Index int
}

// reconcilerStore is an external store for UseSyncExternalStore that can change without telling
// its subscribers.
type reconcilerStore struct {
	mu    sync.Mutex
	value int
	subs  map[int]func()
	next  int
}

func (s *reconcilerStore) get() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.value
}

func (s *reconcilerStore) setSilently(v int) {
	s.mu.Lock()
	s.value = v
	s.mu.Unlock()
}

func (s *reconcilerStore) notify() {
	s.mu.Lock()
	subs := slices.Collect(maps.Values(s.subs))
	s.mu.Unlock()
	for _, fn := range subs {
		fn()
	}
}

func (s *reconcilerStore) subscribe(fn func()) ui.Cleanup {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subs == nil {
		s.subs = map[int]func(){}
	}
	id := s.next
	s.next++
	s.subs[id] = fn
	return func() {
		s.mu.Lock()
		delete(s.subs, id)
		s.mu.Unlock()
	}
}

// reconcilerResource is a Resource whose loader blocks until resolve is called.
type reconcilerResource struct {
	res     *ui.Resource[string]
	release chan struct{}
}

func newReconcilerResource(t *testing.T) *reconcilerResource {
	r := &reconcilerResource{release: make(chan struct{})}
	r.res = ui.NewResource(t.Context(), func(ctx context.Context) (string, error) {
		select {
		case <-r.release:
			return "ok", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	return r
}

// resolve lets the loader return and waits until the resource reports ready. It does not flush.
func (r *reconcilerResource) resolve(t *testing.T) {
	t.Helper()
	close(r.release)
	deadline := time.Now().Add(5 * time.Second)
	for _, _, ready := r.res.Read(); !ready; _, _, ready = r.res.Read() {
		if time.Now().After(deadline) {
			t.Fatal("the resource never became ready after its loader was released")
		}
		runtime.Gosched()
	}
}

type incModelCell struct {
	append func(string)
	active atomic.Int32
}

type incModelShape struct {
	Hidden  [3]bool
	Banner  bool
	Swap    bool
	Ctx     int
	Suspend bool
}

type incModelWorld struct {
	cells    [6]*incModelCell
	setShape func(func(incModelShape) incModelShape)
	urgent   func(func())
	ctx      ui.Context[int]
}

type incModelCellProps struct {
	W   *incModelWorld
	Idx int
	Res *ui.Resource[string]
}

type incModelRootProps struct {
	W       *incModelWorld
	Pending *ui.Resource[string]
}

var incModelCellComp = ui.Component(func(c *ui.Ctx, p incModelCellProps) ui.Node {
	cell := p.W.cells[p.Idx]
	s, set := ui.UseStateFunc(c, "")
	cell.append = func(letter string) {
		set(func(prev string) string { return prev + letter })
	}
	ctxVal := ui.UseContext(c, p.W.ctx)
	ui.UseEffect(c, func() ui.Cleanup {
		cell.active.Add(1)
		return func() { cell.active.Add(-1) }
	}, ui.OnMount)
	if p.Res != nil {
		if _, err := ui.UseResource(c, p.Res); err != nil {
			panic(err)
		}
	}
	return ui.Text(fmt.Sprintf("c%d=%s/%d", p.Idx, s, ctxVal))
})

var incModelMemoCell = ui.Memo(func(_ *ui.Ctx, p incModelCellProps) ui.Node { return incModelCellComp(p) })

var incModelBanner = ui.Component0(func(*ui.Ctx) ui.Node { return ui.Text("banner") })

var incModelRoot = ui.Component(func(c *ui.Ctx, p incModelRootProps) ui.Node {
	shape, setShape := ui.UseStateFunc(c, incModelShape{})
	p.W.setShape = setShape
	p.W.urgent = func(fn func()) { ui.FlushSync(c, fn) }

	mode := func(k int) ui.ActivityMode {
		if shape.Hidden[k] {
			return ui.ActivityHidden
		}
		return ui.ActivityVisible
	}
	cell := func(i int) ui.Node { return incModelCellComp(incModelCellProps{W: p.W, Idx: i}) }
	memo := func(i int) ui.Node { return incModelMemoCell(incModelCellProps{W: p.W, Idx: i}) }

	var banner ui.Node
	if shape.Banner {
		banner = incModelBanner()
	}
	var res *ui.Resource[string]
	if shape.Suspend {
		res = p.Pending
	}

	left := ui.Box(ui.Props{},
		banner,
		cell(0),
		ui.Activity(mode(0), memo(1)),
	).Key("left")
	right := ui.Box(ui.Props{},
		ui.Activity(mode(1), cell(2), ui.Activity(mode(2), memo(3))),
		ui.Suspense(ui.Text("loading"),
			cell(4),
			incModelCellComp(incModelCellProps{W: p.W, Idx: 5, Res: res}),
		),
	).Key("right")

	halves := []ui.Node{left, right}
	if shape.Swap {
		halves = []ui.Node{right, left}
	}
	return p.W.ctx.Provider(shape.Ctx, ui.Box(ui.Props{}, halves...))
})

func incModelTexts(shape incModelShape, vals [6]string) []string {
	cell := func(i int) string { return fmt.Sprintf("c%d=%s/%d", i, vals[i], shape.Ctx) }
	var left, right []string
	if shape.Banner {
		left = append(left, "banner")
	}
	left = append(left, cell(0))
	if !shape.Hidden[0] {
		left = append(left, cell(1))
	}
	if !shape.Hidden[1] {
		right = append(right, cell(2))
		if !shape.Hidden[2] {
			right = append(right, cell(3))
		}
	}
	if shape.Suspend {
		right = append(right, "loading")
	} else {
		right = append(right, cell(4), cell(5))
	}
	if shape.Swap {
		return append(right, left...)
	}
	return append(left, right...)
}

func incModelActive(shape incModelShape) [6]int32 {
	vis := [6]bool{
		true,
		!shape.Hidden[0],
		!shape.Hidden[1],
		!shape.Hidden[1] && !shape.Hidden[2],
		!shape.Suspend,
		!shape.Suspend,
	}
	var out [6]int32
	for i, v := range vis {
		if v {
			out[i] = 1
		}
	}
	return out
}

type keyedTracker struct {
	mounts   atomic.Int64
	cleanups atomic.Int64
	reset    func()
}

type keyedItemProps struct {
	ID          string
	Tag         uint8
	ShouldPanic bool
	Tracker     *keyedTracker
}

var keyedItem = ui.Component(func(c *ui.Ctx, p keyedItemProps) ui.Node {
	if p.ShouldPanic {
		panic(errors.New("fuzz-boom"))
	}
	count, _ := ui.UseState(c, 1)
	tr := p.Tracker
	ui.UseEffect(c, func() ui.Cleanup {
		tr.mounts.Add(1)
		return func() { tr.cleanups.Add(1) }
	}, ui.OnMount)
	return ui.Text(fmt.Sprintf("%s:%d:%d", p.ID, p.Tag, count))
})

var keyedMemoItem = ui.Memo(func(c *ui.Ctx, p keyedItemProps) ui.Node {
	tr := p.Tracker
	ui.UseEffect(c, func() ui.Cleanup {
		tr.mounts.Add(1)
		return func() { tr.cleanups.Add(1) }
	}, ui.OnMount)
	return ui.Box(ui.Props{}, ui.Text("memo:"+p.ID))
}, func(a, b keyedItemProps) bool { return a.ID == b.ID && a.Tag == b.Tag })

// The kinds of child FuzzKeyedReconciliation renders, numbered as the script selects them.
const (
	keyedText = iota
	keyedTracked
	keyedMemo
	keyedActivity
	keyedPortal
	keyedBoundary
)

type keyedModelChild struct {
	kind   int
	key    string
	text   string
	hidden bool
	panics bool
	inst   int
}

// keyedModel tracks which component instance each child is, which is what decides whether an
// error boundary still shows its fallback.
type keyedModel struct {
	children []keyedModelChild
	failed   map[int]bool
	lastInst int
	resetOf  int
}

// mount matches next against the mounted children: by key, by position when unkeyed (a lone
// child takes the first unkeyed one), and only when the kind is the same. Error boundaries then
// render in order; the last one showing its fallback is the one whose reset the tracker holds.
func (m *keyedModel) mount(next []keyedModelChild) {
	for i := range next {
		ch := &next[i]
		prev := -1
		for j, old := range m.children {
			if old.key == ch.key && (ch.key != "" || len(next) == 1 || j == i) {
				prev = j
				break
			}
		}
		if prev >= 0 && m.children[prev].kind == ch.kind {
			ch.inst = m.children[prev].inst
		} else {
			m.lastInst++
			ch.inst = m.lastInst
		}
		if ch.kind == keyedBoundary && (m.failed[ch.inst] || ch.panics) {
			m.failed[ch.inst] = true
			m.resetOf = ch.inst
		}
	}
	m.children = next
}

// reset clears the boundary whose reset the tracker held, if it is still mounted; it renders its
// item again and fails again if the item still panics.
func (m *keyedModel) reset() {
	inst := m.resetOf
	m.resetOf = 0
	for _, ch := range m.children {
		if ch.inst == inst {
			m.failed[inst] = ch.panics
			if ch.panics {
				m.resetOf = inst
			}
		}
	}
}

// expected returns the screen lines (main tree first, then each Portal on its own row) and the
// number of mounted item effects.
func (m *keyedModel) expected() ([]string, int64) {
	var lines, overlay []string
	var live int64
	for _, ch := range m.children {
		switch {
		case ch.kind == keyedText:
			lines = append(lines, ch.text)
		case ch.kind == keyedPortal:
			overlay = append(overlay, ch.text)
			live++
		case ch.kind == keyedActivity && ch.hidden:
		case ch.kind == keyedBoundary && m.failed[ch.inst]:
			lines = append(lines, "err:fuzz-boom")
		default:
			lines = append(lines, ch.text)
			live++
		}
	}
	return append(lines, overlay...), live
}

const schedModelCells = 7

type schedModelCell struct {
	append  func(string)
	passive atomic.Int32
	layout  atomic.Int32
}

type schedModelShape struct {
	Hidden   bool
	Banner   bool
	Ctx      int
	OuterGen int
	InnerGen int
	Explode  bool
	Portal   bool
}

type schedModelWorld struct {
	cells    [schedModelCells]*schedModelCell
	setShape func(func(schedModelShape) schedModelShape)
	urgent   func(func())
	ctx      ui.Context[int]
	res      map[int]*reconcilerResource
	reset    func()
}

type schedModelCellProps struct {
	W       *schedModelWorld
	Idx     int
	Res     *ui.Resource[string]
	Explode bool
}

var schedModelCellComp = ui.Component(func(c *ui.Ctx, p schedModelCellProps) ui.Node {
	cell := p.W.cells[p.Idx]
	s, set := ui.UseStateFunc(c, "")
	cell.append = func(letter string) {
		set(func(prev string) string { return prev + letter })
	}
	ctxVal := ui.UseContext(c, p.W.ctx)
	ui.UseEffect(c, func() ui.Cleanup {
		cell.passive.Add(1)
		return func() { cell.passive.Add(-1) }
	}, ui.OnMount)
	ui.UseLayoutEffect(c, func() ui.Cleanup {
		cell.layout.Add(1)
		return func() { cell.layout.Add(-1) }
	}, ui.OnMount)
	if p.Res != nil {
		if _, err := ui.UseResource(c, p.Res); err != nil {
			panic(err)
		}
	}
	if p.Explode {
		panic("cell exploded")
	}
	return ui.Text(fmt.Sprintf("c%d=%s/%d", p.Idx, s, ctxVal))
})

var schedModelMemoCell = ui.Memo(func(_ *ui.Ctx, p schedModelCellProps) ui.Node { return schedModelCellComp(p) })

var schedModelRoot = ui.Component(func(c *ui.Ctx, w *schedModelWorld) ui.Node {
	shape, setShape := ui.UseStateFunc(c, schedModelShape{})
	w.setShape = setShape
	w.urgent = func(fn func()) { ui.FlushSync(c, fn) }
	res := func(g int) *ui.Resource[string] {
		if g == 0 {
			return nil
		}
		return w.res[g].res
	}
	cell := func(i int, r *ui.Resource[string], explode bool) ui.Node {
		return schedModelCellComp(schedModelCellProps{W: w, Idx: i, Res: r, Explode: explode})
	}
	mode := ui.ActivityVisible
	if shape.Hidden {
		mode = ui.ActivityHidden
	}
	var banner, portal ui.Node
	if shape.Banner {
		banner = ui.Text("banner")
	}
	if shape.Portal {
		portal = ui.Portal(ui.PortalProps{ZIndex: 5},
			ui.Box(ui.Props{Style: reconcilerOverlayRow(schedPortalRow)}, cell(6, nil, false)),
		)
	}
	return w.ctx.Provider(shape.Ctx, ui.Box(ui.Props{},
		ui.Box(ui.Props{},
			banner,
			cell(0, nil, false),
			ui.Activity(mode, schedModelMemoCell(schedModelCellProps{W: w, Idx: 1})),
		),
		ui.Suspense(ui.Text("L1"),
			cell(2, nil, false),
			ui.Suspense(ui.Text("L2"), cell(3, res(shape.InnerGen), false)),
			cell(4, res(shape.OuterGen), false),
		),
		ui.ErrorBoundary(ui.ErrorBoundaryProps{
			Fallback: func(_ error, _ string, reset func()) ui.Node {
				w.reset = reset
				return ui.Text("E")
			},
		}, cell(5, nil, shape.Explode)),
		portal,
	))
})

type schedModelState struct {
	shape schedModelShape
	vals  [schedModelCells]string
}

type schedModelEntry struct {
	transition bool
	suspense   bool
	cell       int
	apply      func(*schedModelState)
}

var reconcilerPriorityOrder = []string{
	"transition=0 default=0 urgent=0",
	"transition=0 default=0 urgent=1",
	"transition=0 default=1 urgent=1",
	"transition=1 default=1 urgent=1",
}
