package fiber

import (
	"context"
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
