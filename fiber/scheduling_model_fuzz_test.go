package fiber

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/vdom"
)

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
	r.mu.Lock()
	r.done = true
	r.data = "ok"
	ls := r.listeners
	r.listeners = nil
	r.mu.Unlock()
	for _, fn := range ls {
		fn()
	}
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
		r.StrictMode = strict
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
