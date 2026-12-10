package fiber

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/internal/vdom"
)

// modelCell is one stateful leaf of the model-checked tree. Its state is a string that only
// ever grows by appending letters, so the final text reveals the exact order in which updates
// were applied.
type modelCell struct {
	append  func(string)
	active  atomic.Int32 // live effects (mounts - cleanups)
	renders atomic.Int32
}

type modelWorld struct {
	cells    [6]*modelCell
	setShape func(func(modelShape) modelShape)
	ctxKey   vdom.ContextKey[int]
}

// modelShape is the structural state owned by the root component.
type modelShape struct {
	Hidden  [3]bool // Activity k hidden?
	Banner  bool    // conditional sibling before the cells
	Swap    bool    // keyed reorder of the two halves
	Ctx     int     // provided context value
	Suspend bool    // cell 5 reads a pending resource
}

type modelCellProps struct {
	W   *modelWorld
	Idx int
	Res *Resource[string]
}

func modelCellComp(c *Ctx, p modelCellProps) vdom.Node {
	cell := p.W.cells[p.Idx]
	cell.renders.Add(1)
	s, set := UseStateFunc(c, "")
	cell.append = func(letter string) {
		set(func(prev string) string { return prev + letter })
	}
	ctxVal := UseContext(c, p.W.ctxKey)
	UseEffect(c, func() Cleanup {
		cell.active.Add(1)
		return func() { cell.active.Add(-1) }
	}, OnMount)
	if p.Res != nil {
		if _, err := UseResource(c, p.Res); err != nil {
			panic(err)
		}
	}
	return vdom.Text(fmt.Sprintf("c%d=%s/%d", p.Idx, s, ctxVal), vdom.HostProps{})
}

func modelMemoWrap(c *Ctx, p modelCellProps) vdom.Node {
	return FC(modelCellComp, p)
}

func modelBanner(c *Ctx) vdom.Node { return vdom.Text("banner", vdom.HostProps{}) }

type modelRootProps struct {
	W       *modelWorld
	Pending *Resource[string]
}

func modelRoot(c *Ctx, p modelRootProps) vdom.Node {
	shape, setShape := UseStateFunc(c, modelShape{})
	p.W.setShape = setShape

	mode := func(k int) vdom.ActivityMode {
		if shape.Hidden[k] {
			return vdom.ActivityHidden
		}
		return vdom.ActivityVisible
	}
	cell := func(i int) vdom.Node { return FC(modelCellComp, modelCellProps{W: p.W, Idx: i}) }
	memo := func(i int) vdom.Node {
		return Memo(modelMemoWrap, modelCellProps{W: p.W, Idx: i}, nil)
	}

	var banner vdom.Node
	if shape.Banner {
		banner = FC0(modelBanner)
	}
	var res *Resource[string]
	if shape.Suspend {
		res = p.Pending
	}

	left := vdom.Box(vdom.HostProps{},
		banner,
		cell(0),
		vdom.Activity(mode(0), memo(1)),
	).WithKey("left")
	right := vdom.Box(vdom.HostProps{},
		vdom.Activity(mode(1), cell(2), vdom.Activity(mode(2), memo(3))),
		vdom.Suspense(vdom.Text("loading", vdom.HostProps{}),
			cell(4),
			FC(modelCellComp, modelCellProps{W: p.W, Idx: 5, Res: res}),
		),
	).WithKey("right")

	halves := []vdom.Node{left, right}
	if shape.Swap {
		halves = []vdom.Node{right, left}
	}
	return vdom.Provider(p.W.ctxKey, shape.Ctx, vdom.Box(vdom.HostProps{}, halves...))
}

// expectedModelTexts is the reference: what a from-scratch render of the final state shows.
func expectedModelTexts(shape modelShape, vals [6]string) []string {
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

func expectedModelActive(shape modelShape) [6]int32 {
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

// FuzzIncrementalMatchesModel drives one long-lived tree through random state updates on mixed
// priorities, visibility flips, conditional children, keyed reorders, context changes,
// suspensions and interrupted time slices, and checks after every step that the incrementally
// maintained screen equals what a from-scratch render of the same state would show: no update
// lost, none applied out of order, no state dropped, no effect leaked, and the reconciler idle.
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
		w := &modelWorld{ctxKey: vdom.NewContext("model", 0)}
		for i := range w.cells {
			w.cells[i] = &modelCell{}
		}
		release := make(chan struct{})
		defer func() {
			select {
			case <-release:
			default:
				close(release)
			}
		}()
		pending := NewResource(context.Background(), func(context.Context) (string, error) {
			<-release
			return "done", nil
		})

		r := NewReconciler(nil, nil)
		r.Render(FC(modelRoot, modelRootProps{W: w, Pending: pending}))

		var shape modelShape
		var vals [6]string

		settleModel := func(step int) {
			for i := 0; i < 200; i++ {
				r.PerformWork(10 * time.Millisecond)
				r.FlushPassiveEffects()
				if !r.HasPendingWork() {
					return
				}
			}
			t.Fatalf("step %d: reconciler never went idle", step)
		}
		check := func(step int) {
			t.Helper()
			got := hostTexts(r.Container())
			want := expectedModelTexts(shape, vals)
			if strings.Join(got, "|") != strings.Join(want, "|") {
				t.Fatalf("step %d: screen diverged from model\n got: %v\nwant: %v\nshape: %+v", step, got, want, shape)
			}
			wantActive := expectedModelActive(shape)
			for i, c := range w.cells {
				if a := c.active.Load(); a != wantActive[i] {
					t.Fatalf("step %d: cell %d has %d live effects, want %d (shape %+v)", step, i, a, wantActive[i], shape)
				}
			}
			r.mu.Lock()
			cur := r.root.current
			portals := append([]*layout.Node(nil), r.root.portals...)
			r.mu.Unlock()
			verifyHostParity(t, r.Container(), cur)
			var wantPortals []*layout.Node
			naiveCollectPortals(cur, &wantPortals)
			if len(portals) != len(wantPortals) {
				t.Fatalf("step %d: portal count %d, want %d", step, len(portals), len(wantPortals))
			}
		}

		settleModel(-1)
		check(-1)

		for step, b := range script {
			op, arg := int(b)%12, int(b)/12
			letter := string(rune('a' + step%26))
			appendTo := func(i int) {
				// A cell that never rendered (it sits in a hidden boundary that was hidden
				// since mount and has not been pre-rendered yet) has no setter to call.
				if fn := w.cells[i].append; fn != nil {
					fn(letter)
					vals[i] += letter
				}
			}
			switch op {
			case 0, 1: // default-priority update
				appendTo(arg % 6)
			case 2: // urgent update
				r.RunWithUrgentLane(func() { appendTo(arg % 6) })
			case 3: // transition touching two cells: must stay atomic and ordered
				r.StartTransition(func() {
					appendTo(arg % 6)
					appendTo((arg + 1) % 6)
				})
			case 4: // transition immediately overtaken by an urgent update on the same cell
				r.StartTransition(func() { appendTo(arg % 6) })
				letter = strings.ToUpper(letter)
				r.RunWithUrgentLane(func() { appendTo(arg % 6) })
			case 5:
				k := arg % 3
				shape.Hidden[k] = !shape.Hidden[k]
				next := shape
				w.setShape(func(modelShape) modelShape { return next })
			case 6:
				shape.Banner = !shape.Banner
				next := shape
				w.setShape(func(modelShape) modelShape { return next })
			case 7:
				shape.Swap = !shape.Swap
				next := shape
				r.RunWithUrgentLane(func() { w.setShape(func(modelShape) modelShape { return next }) })
			case 8:
				shape.Ctx++
				next := shape
				w.setShape(func(modelShape) modelShape { return next })
			case 9: // suspend / resume the Suspense content
				shape.Suspend = !shape.Suspend
				next := shape
				w.setShape(func(modelShape) modelShape { return next })
			case 10: // run a few deliberately tiny slices so renders are interrupted mid-way
				for i := 0; i < 1+arg%3; i++ {
					r.PerformWork(time.Nanosecond)
				}
				continue
			case 11: // let several updates pile up before anything renders
				continue
			}
			if arg%2 == 0 {
				// Half of the time more updates are stacked on top before settling.
				continue
			}
			settleModel(step)
			check(step)
		}
		settleModel(len(script))
		check(len(script))

		r.Unmount()
		for i, c := range w.cells {
			if a := c.active.Load(); a != 0 {
				t.Fatalf("cell %d leaked %d effects after Unmount", i, a)
			}
		}
	})
}

type fuzzEffectTracker struct {
	mounts   atomic.Int64
	cleanups atomic.Int64
	resetFn  func()
}

type fuzzItemProps struct {
	ID          string
	Tag         uint8
	ShouldPanic bool
	Tracker     *fuzzEffectTracker
}

func fuzzTrackedItem(c *Ctx, p fuzzItemProps) vdom.Node {
	if p.ShouldPanic {
		panic(errors.New("fuzz-boom"))
	}
	count, _ := UseState(c, 1)
	tr := p.Tracker
	UseEffect(c, func() Cleanup {
		tr.mounts.Add(1)
		return func() {
			tr.cleanups.Add(1)
		}
	}, OnMount)
	return vdom.Text(fmt.Sprintf("%s:%d:%d", p.ID, p.Tag, count), vdom.HostProps{TestID: p.ID})
}

func fuzzMemoItem(c *Ctx, p fuzzItemProps) vdom.Node {
	tr := p.Tracker
	UseEffect(c, func() Cleanup {
		tr.mounts.Add(1)
		return func() {
			tr.cleanups.Add(1)
		}
	}, OnMount)
	return vdom.Box(vdom.HostProps{TestID: p.ID}, vdom.Text("memo:"+p.ID, vdom.HostProps{}))
}

func fuzzMemoCompare(a, b fuzzItemProps) bool {
	return a.ID == b.ID && a.Tag == b.Tag
}

func expectedHostChildren(f *Fiber, out *[]*layout.Node) {
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		if ch.Tag == OffscreenComponent && ch.Hidden {
			continue
		}
		switch ch.Tag {
		case HostComponent, HostText, HostCanvas:
			if hn, ok := ch.StateNode.(*layout.Node); ok {
				*out = append(*out, hn)
			}
		case Portal:
			continue
		default:
			expectedHostChildren(ch, out)
		}
	}
}

func verifyHostParity(t *testing.T, hostParent *layout.Node, fiberParent *Fiber) {
	t.Helper()
	var want []*layout.Node
	expectedHostChildren(fiberParent, &want)
	if len(hostParent.Children) != len(want) {
		t.Fatalf("host child count mismatch on %q: got %d, want %d", hostParent.Tag, len(hostParent.Children), len(want))
	}
	for i := range want {
		if hostParent.Children[i] != want[i] {
			t.Fatalf("host child %d pointer mismatch on %q: got %p, want %p", i, hostParent.Tag, hostParent.Children[i], want[i])
		}
		if want[i].Parent != hostParent {
			t.Fatalf("host child %d parent pointer mismatch: got %p, want %p", i, want[i].Parent, hostParent)
		}
	}
	var walkFibers func(f *Fiber)
	walkFibers = func(f *Fiber) {
		for ch := f.Child; ch != nil; ch = ch.Sibling {
			if ch.Tag == OffscreenComponent && ch.Hidden {
				continue
			}
			switch ch.Tag {
			case HostComponent, HostText, HostCanvas, Portal:
				if hn, ok := ch.StateNode.(*layout.Node); ok {
					verifyHostParity(t, hn, ch)
				}
			default:
				walkFibers(ch)
			}
		}
	}
	walkFibers(fiberParent)
}

// naiveCollectPortals walks every committed fiber, independently of the subtree flags the
// reconciler prunes its own portal collection with.
func naiveCollectPortals(f *Fiber, out *[]*layout.Node) {
	if f == nil || (f.Tag == OffscreenComponent && f.Hidden) {
		return
	}
	if f.Tag == Portal {
		if pn, ok := f.StateNode.(*layout.Node); ok {
			*out = append(*out, pn)
		}
	}
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		naiveCollectPortals(ch, out)
	}
}

func countActiveTrackedEffects(f *Fiber, inHidden bool) int64 {
	if f == nil {
		return 0
	}
	if f.Tag == OffscreenComponent && f.Hidden {
		inHidden = true
	}
	var sum int64
	if !inHidden && (f.Tag == FunctionComponent || f.Tag == MemoComponent) {
		for hk := f.memoizedState; hk != nil; hk = hk.next {
			if eff, ok := hk.memoizedState.(*effect); ok && eff != nil && eff.state.isActive() {
				sum++
			}
		}
	}
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		sum += countActiveTrackedEffects(ch, inHidden)
	}
	return sum
}

func FuzzKeyedReconciliation(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
	f.Add([]byte{0xff, 0x00, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, 0x99})
	f.Add([]byte{9, 8, 7, 6, 5, 4, 3, 2, 1, 0, 250, 240, 230, 220})

	ctxKey := vdom.NewContext("fuzz", 0)

	f.Fuzz(func(t *testing.T, script []byte) {
		if len(script) == 0 {
			script = []byte{0, 1, 2, 3}
		}
		byteAt := func(i int) byte { return script[i%len(script)] }

		r := NewReconciler(nil, nil)
		r.SetStrictMode(byteAt(0)%3 == 0)
		tracker := &fuzzEffectTracker{}

		frames := int(byteAt(1)%5) + 2
		for frame := 0; frame < frames; frame++ {
			base := frame * 13
			nItems := int(byteAt(base+2) % 8)
			usedKeys := make(map[string]bool)
			var children []vdom.Node

			for i := 0; i < nItems; i++ {
				op := byteAt(base + 3 + i*2)
				arg := byteAt(base + 4 + i*2)

				key := ""
				if op%4 != 0 { // 75% keyed, 25% unkeyed
					cand := fmt.Sprintf("k%d", arg%10)
					if !usedKeys[cand] {
						usedKeys[cand] = true
						key = cand
					}
				}

				props := fuzzItemProps{ID: key, Tag: arg}
				props.Tracker = tracker
				if props.ID == "" {
					props.ID = fmt.Sprintf("u%d", i)
				}

				var node *vdom.Element
				switch op % 6 {
				case 0:
					node = vdom.Text(props.ID, vdom.HostProps{})
				case 1:
					node = FC(fuzzTrackedItem, props)
				case 2:
					node = Memo(fuzzMemoItem, props, fuzzMemoCompare)
				case 3:
					mode := vdom.ActivityVisible
					if arg%2 == 1 {
						mode = vdom.ActivityHidden
					}
					node = vdom.Activity(mode, FC(fuzzTrackedItem, props))
				case 4:
					node = vdom.Portal(vdom.PortalProps{ZIndex: int(arg%50) + 10},
						FC(fuzzTrackedItem, props),
					)
				case 5:
					panicProps := props
					panicProps.ShouldPanic = arg%3 == 0
					node = vdom.ErrorBoundary(vdom.ErrorBoundaryProps{
						Fallback: func(err error, stack string, reset func()) vdom.Node {
							tracker.resetFn = reset
							return vdom.Text("err:"+err.Error(), vdom.HostProps{})
						},
					}, FC(fuzzTrackedItem, panicProps))
				}
				if key != "" {
					node = node.WithKey(key)
				}
				children = append(children, node)
			}

			var root vdom.Node = vdom.Provider(ctxKey, frame,
				vdom.Fragment(
					vdom.Box(vdom.HostProps{}, children...),
				),
			)
			if byteAt(base+1)%4 == 0 {
				root = nil
			}
			r.Render(root)
			flushAll(r)

			if tracker.resetFn != nil && frame%2 == 1 {
				fn := tracker.resetFn
				tracker.resetFn = nil
				fn()
				flushAll(r)
			}

			// Invariant 1: Host tree order & parent pointers match committed Fiber tree.
			r.mu.Lock()
			cur := r.root.current
			portals := append([]*layout.Node(nil), r.root.portals...)
			r.mu.Unlock()

			verifyHostParity(t, r.Container(), cur)

			var wantPortals []*layout.Node
			naiveCollectPortals(cur, &wantPortals)
			if len(portals) != len(wantPortals) {
				t.Fatalf("portal count mismatch: got %d, want %d", len(portals), len(wantPortals))
			}
			for i := range wantPortals {
				if portals[i] != wantPortals[i] {
					t.Fatalf("portal[%d] pointer mismatch", i)
				}
			}

			// Invariant 2: Active effect count matches mounts - cleanups.
			wantActive := countActiveTrackedEffects(cur, false)
			live := tracker.mounts.Load() - tracker.cleanups.Load()
			if live != wantActive {
				t.Fatalf("frame %d active effect mismatch: mounts(%d)-cleanups(%d)=%d, want %d",
					frame, tracker.mounts.Load(), tracker.cleanups.Load(), live, wantActive)
			}
		}

		// Invariant 3: Unmount cleans up all effects without leaks.
		r.Unmount()
		if m, c := tracker.mounts.Load(), tracker.cleanups.Load(); m != c {
			t.Fatalf("effect leak after Unmount: mounts=%d cleanups=%d", m, c)
		}
	})
}

// This model extends FuzzIncrementalMatchesModel with what it leaves out: transitions that
// suspend on visible content (and are parked until their data arrives), nested Suspense
// boundaries, updates made inside suspended content, an ErrorBoundary whose content throws and
// is reset, a Portal that mounts and unmounts, and StrictMode.

const schedCells = 7

type schedCell struct {
	append  func(string)
	passive atomic.Int32
	layout  atomic.Int32
}

type schedShape struct {
	Hidden   bool
	Banner   bool
	Ctx      int
	OuterGen int
	InnerGen int
	Explode  bool
	Portal   bool
}

type schedWorld struct {
	cells    [schedCells]*schedCell
	setShape func(func(schedShape) schedShape)
	ctxKey   vdom.ContextKey[int]
	res      map[int]*Resource[string]
	reset    func()
}

type schedCellProps struct {
	W       *schedWorld
	Idx     int
	Res     *Resource[string]
	Explode bool
}

func schedCellComp(c *Ctx, p schedCellProps) vdom.Node {
	cell := p.W.cells[p.Idx]
	s, set := UseStateFunc(c, "")
	cell.append = func(letter string) {
		set(func(prev string) string { return prev + letter })
	}
	ctxVal := UseContext(c, p.W.ctxKey)
	UseEffect(c, func() Cleanup {
		cell.passive.Add(1)
		return func() { cell.passive.Add(-1) }
	}, OnMount)
	UseLayoutEffect(c, func() Cleanup {
		cell.layout.Add(1)
		return func() { cell.layout.Add(-1) }
	}, OnMount)
	if p.Res != nil {
		if _, err := UseResource(c, p.Res); err != nil {
			panic(err)
		}
	}
	if p.Explode {
		panic("cell exploded")
	}
	return vdom.Text(fmt.Sprintf("c%d=%s/%d", p.Idx, s, ctxVal), vdom.HostProps{})
}

func schedMemoWrap(c *Ctx, p schedCellProps) vdom.Node { return FC(schedCellComp, p) }

func schedRoot(c *Ctx, w *schedWorld) vdom.Node {
	shape, setShape := UseStateFunc(c, schedShape{})
	w.setShape = setShape
	res := func(g int) *Resource[string] {
		if g == 0 {
			return nil
		}
		return w.res[g]
	}
	cell := func(i int, r *Resource[string], explode bool) vdom.Node {
		return FC(schedCellComp, schedCellProps{W: w, Idx: i, Res: r, Explode: explode})
	}
	mode := vdom.ActivityVisible
	if shape.Hidden {
		mode = vdom.ActivityHidden
	}
	var banner, portal vdom.Node
	if shape.Banner {
		banner = vdom.Text("banner", vdom.HostProps{})
	}
	if shape.Portal {
		portal = vdom.Portal(vdom.PortalProps{ZIndex: 5}, cell(6, nil, false))
	}
	return vdom.Provider(w.ctxKey, shape.Ctx, vdom.Box(vdom.HostProps{},
		vdom.Box(vdom.HostProps{},
			banner,
			cell(0, nil, false),
			vdom.Activity(mode, Memo(schedMemoWrap, schedCellProps{W: w, Idx: 1}, nil)),
		),
		vdom.Suspense(vdom.Text("L1", vdom.HostProps{}),
			cell(2, nil, false),
			vdom.Suspense(vdom.Text("L2", vdom.HostProps{}), cell(3, res(shape.InnerGen), false)),
			cell(4, res(shape.OuterGen), false),
		),
		vdom.ErrorBoundary(vdom.ErrorBoundaryProps{
			Fallback: func(_ error, _ string, reset func()) vdom.Node {
				w.reset = reset
				return vdom.Text("E", vdom.HostProps{})
			},
		}, cell(5, nil, shape.Explode)),
		portal,
	))
}

// resolveNow completes a manually created Resource synchronously, waking its subscribers.
func resolveNow(r *Resource[string]) {
	r.resolve("ok", nil)
}

type schedState struct {
	shape schedShape
	vals  [schedCells]string
}

type schedEntry struct {
	transition bool
	suspense   bool // changes which resource a boundary's content reads
	cell       int  // -1: shape change
	apply      func(*schedState)
}

func FuzzSchedulingModel(f *testing.F) {
	f.Add([]byte{1, 0x13, 0x26, 0x31, 0x52, 0x63, 0x77, 0x8a, 0x9b, 0xa1, 0xb3, 0xc5, 0xd1, 0xe3, 0xf5})
	f.Add([]byte{0, 0x16, 0x21, 0x02, 0x11, 0x1a, 0x23, 0x18, 0x3a, 0x45})
	f.Add([]byte{0, 0x17, 0x32, 0x61, 0x1a, 0x07, 0x2b, 0x0b, 0x1c, 0x2c, 0x55, 0x1a, 0x10})
	f.Add([]byte{1, 0x16, 0x07, 0x02, 0x12, 0x32, 0x42, 0x09, 0x1a, 0x3a, 0x15, 0x05, 0x1a})
	f.Add([]byte{0, 0x06, 0x17, 0x22, 0x42, 0x13, 0x29, 0x1a, 0x0a, 0x08, 0x2f, 0x0e, 0x1b, 0x0b})
	// Counterexamples this model found before (see suspense_retry_test.go).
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
		strict := script[0]&1 == 1
		script = script[1:]

		w := &schedWorld{ctxKey: vdom.NewContext("model", 0), res: map[int]*Resource[string]{}}
		for i := range w.cells {
			w.cells[i] = &schedCell{}
		}
		r := NewReconciler(nil, nil)
		r.SetStrictMode(strict)
		r.Render(FC(schedRoot, w))

		var base schedState
		var log []schedEntry
		resolved := map[int]bool{}
		var bSuspOuter, bSuspInner bool
		ebFallback := false
		woken := false // a resource resolved since the last check
		portalMounted := false
		gen := 0

		pend := func(g int) bool { return g != 0 && !resolved[g] }
		apply := func(withTransitions bool) schedState {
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

		settleModel := func(step int) {
			for i := 0; i < 200; i++ {
				r.PerformWork(10 * time.Millisecond)
				r.FlushPassiveEffects()
				if !r.HasPendingWork() {
					return
				}
			}
			t.Fatalf("step %d: reconciler never went idle", step)
		}

		// visible computes what must be on screen once the reconciler is idle, and advances
		// the model's record of which boundaries are showing their fallback.
		visible := func() schedState {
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
			// The transition pass renders the boundaries' content when the root re-renders
			// (a shape change - one that rebases to the committed shape bails out), or when it
			// updates a cell inside a boundary that is showing its fallback (the boundary
			// retries). The cells read the resources of the latest root render.
			tShape = tShape && full.shape != nt.shape
			rs := nt.shape
			if tShape {
				rs = full.shape
			}
			attemptOuter := tShape || (bSuspOuter && tOuterCells)
			attemptInner := attemptOuter || (!bSuspOuter && bSuspInner && tInnerCell)
			// A transition that suspends under a boundary showing content is parked whole.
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
			woken = false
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
			got := hostTexts(r.Container())
			if strings.Join(got, "|") != strings.Join(want, "|") {
				t.Fatalf("step %d: screen diverged from model\n got: %v\nwant: %v\nshape: %+v blockedLog=%d", step, got, want, s, len(log))
			}
			var gotPortal []string
			for _, p := range r.Portals() {
				gotPortal = append(gotPortal, hostTexts(p)...)
			}
			var wantPortal []string
			if s.Portal {
				wantPortal = []string{cellT(6)}
			}
			if strings.Join(gotPortal, "|") != strings.Join(wantPortal, "|") {
				t.Fatalf("step %d: portal content %v, want %v", step, gotPortal, wantPortal)
			}
			live := [schedCells]bool{
				true,
				!s.Hidden,
				!pend(s.OuterGen),
				!pend(s.OuterGen) && !pend(s.InnerGen),
				!pend(s.OuterGen),
				!ebFallback,
				s.Portal,
			}
			for i, c := range w.cells {
				want := int32(0)
				if live[i] {
					want = 1
				}
				if a := c.passive.Load(); a != want {
					t.Fatalf("step %d: cell %d has %d live passive effects, want %d (shape %+v)", step, i, a, want, s)
				}
				if a := c.layout.Load(); a != want {
					t.Fatalf("step %d: cell %d has %d live layout effects, want %d (shape %+v)", step, i, a, want, s)
				}
			}
			r.mu.Lock()
			cur := r.root.current
			portals := append([]*layout.Node(nil), r.root.portals...)
			r.mu.Unlock()
			verifyHostParity(t, r.Container(), cur)
			var wantPortals []*layout.Node
			naiveCollectPortals(cur, &wantPortals)
			if len(portals) != len(wantPortals) {
				t.Fatalf("step %d: portal count %d, want %d", step, len(portals), len(wantPortals))
			}
		}

		settleModel(-1)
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
		shapeOpS := func(transition, suspense bool, fn func(*schedShape)) {
			log = append(log, schedEntry{transition: transition, suspense: suspense, cell: -1, apply: func(s *schedState) { fn(&s.shape) }})
			set := func() {
				w.setShape(func(p schedShape) schedShape { fn(&p); return p })
			}
			if transition {
				r.StartTransition(set)
			} else {
				set()
			}
		}
		shapeOp := func(transition bool, fn func(*schedShape)) { shapeOpS(transition, false, fn) }

		for step, b := range script {
			op, arg := int(b)%16, int(b)/16
			letter := string(rune('a' + step%26))
			appendTo := func(i int, transition, urgent bool) {
				if !alive(i) {
					return
				}
				l := letter
				log = append(log, schedEntry{transition: transition, cell: i, apply: func(s *schedState) { s.vals[i] += l }})
				fn := w.cells[i].append
				switch {
				case transition:
					r.StartTransition(func() { fn(l) })
				case urgent:
					r.RunWithUrgentLane(func() { fn(l) })
				default:
					fn(l)
				}
			}
			tr := arg&1 == 1
			switch op {
			case 0:
				appendTo(arg%schedCells, false, false)
			case 1:
				// Urgent updates render in a pass of their own, before the default-lane work.
				// The model treats all non-transition work as one pass, so urgent updates go
				// only to cells outside the Suspense boundaries.
				appendTo([]int{0, 1, 5, 6}[arg%4], false, true)
			case 2:
				appendTo(arg%schedCells, true, false)
			case 3:
				shapeOp(tr, func(s *schedShape) { s.Hidden = !s.Hidden })
			case 4:
				shapeOp(false, func(s *schedShape) { s.Banner = !s.Banner })
			case 5:
				shapeOp(tr, func(s *schedShape) { s.Ctx++ })
			case 6, 7:
				gen++
				g := gen
				w.res[g] = &Resource[string]{}
				if op == 6 {
					shapeOpS(tr, true, func(s *schedShape) { s.OuterGen = g })
				} else {
					shapeOpS(tr, true, func(s *schedShape) { s.InnerGen = g })
				}
			case 8:
				shapeOpS(tr, true, func(s *schedShape) { s.OuterGen = 0 })
			case 9:
				shapeOpS(tr, true, func(s *schedShape) { s.InnerGen = 0 })
			case 10:
				// Resolve every outstanding resource. (Resolving only some may resume only the
				// transition lanes that waited on them, which then commit without the others -
				// as in React - and the model does not track lanes individually.)
				for g := 1; g <= gen; g++ {
					if !resolved[g] {
						resolved[g] = true
						woken = true
						resolveNow(w.res[g])
					}
				}
			case 11:
				if !ebFallback {
					purgeCell(5)
					shapeOp(false, func(s *schedShape) { s.Explode = true })
					settleModel(step)
					ebFallback = true
				} else {
					shapeOp(false, func(s *schedShape) { s.Explode = false })
					settleModel(step)
					w.reset()
					settleModel(step)
					ebFallback = false
				}
				check(step)
				continue
			case 12:
				if portalMounted {
					purgeCell(6)
				}
				portalMounted = !portalMounted
				shapeOp(false, func(s *schedShape) { s.Portal = !s.Portal })
				settleModel(step)
				check(step)
				continue
			case 13:
				// Interrupted slices may commit part of the queued work. The model only knows
				// whether a transition is parked, and which boundaries show their fallback, once
				// it settles, so slices are taken only while neither can change, and the render
				// they interrupt is finished right away (FuzzIncrementalMatchesModel, whose model
				// does not depend on history, covers updates that arrive while a render is paused).
				for _, e := range log {
					if e.transition || e.suspense {
						arg = -1
						break
					}
				}
				if woken || arg < 0 {
					continue
				}
				for i := 0; i < 1+arg%3; i++ {
					r.PerformWork(time.Nanosecond)
				}
				settleModel(step)
				check(step)
				continue
			case 14:
				continue
			case 15:
				appendTo(arg%schedCells, true, false)
				appendTo((arg+3)%schedCells, true, false)
			}
			if arg%2 == 0 {
				continue
			}
			settleModel(step)
			check(step)
		}
		// Let everything that is still waiting for data finish, then compare once more.
		for g, res := range w.res {
			if !resolved[g] {
				resolved[g] = true
				resolveNow(res)
			}
		}
		settleModel(len(script))
		check(len(script))

		r.Unmount()
		for i, c := range w.cells {
			if a, l := c.passive.Load(), c.layout.Load(); a != 0 || l != 0 {
				t.Fatalf("cell %d leaked effects after Unmount: passive %d, layout %d", i, a, l)
			}
		}
	})
}
