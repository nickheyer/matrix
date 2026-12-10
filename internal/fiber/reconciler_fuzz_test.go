package fiber

import (
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/internal/vdom"
)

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
