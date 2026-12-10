package fiber

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/nickheyer/matrix/internal/vdom"
)

// FC creates a strongly-typed functional component Element (React function component).
// Pass a named package-level function (rather than a fresh inline closure inside an
// inlinable helper) so the component's Fiber TypeID remains stable across renders.
func FC[P any](fn func(c *Ctx, props P) vdom.Node, props P) *vdom.Element {
	pc := vdom.FuncPointer(fn)
	return &vdom.Element{
		Kind:   vdom.KindFunction,
		TypeID: pc,
		Name:   vdom.FuncNameFromPC(pc),
		Props:  props,
		Render: func(ctx any, p any) vdom.Node {
			return fn(ctx.(*Ctx), p.(P))
		},
	}
}

// FC0 creates a zero-prop functional component Element.
// Pass a named package-level function (rather than a fresh inline closure inside an
// inlinable helper) so the component's Fiber TypeID remains stable across renders.
func FC0(fn func(c *Ctx) vdom.Node) *vdom.Element {
	pc := vdom.FuncPointer(fn)
	return &vdom.Element{
		Kind:   vdom.KindFunction,
		TypeID: pc,
		Name:   vdom.FuncNameFromPC(pc),
		Render: func(ctx any, _ any) vdom.Node {
			return fn(ctx.(*Ctx))
		},
	}
}

// Memo wraps a functional component with React.memo prop-equality bailout.
// If compare is nil, shallow/deep equality is used automatically.
// Pass a named package-level function so the component's Fiber TypeID remains stable across renders.
func Memo[P any](fn func(c *Ctx, props P) vdom.Node, props P, compare func(prev, next P) bool) *vdom.Element {
	pc := vdom.FuncPointer(fn)
	var cmp func(prev, next any) bool
	if compare != nil {
		cmp = func(prev, next any) bool {
			p1, ok1 := prev.(P)
			p2, ok2 := next.(P)
			if !ok1 || !ok2 {
				return false
			}
			return compare(p1, p2)
		}
	}
	return &vdom.Element{
		Kind:    vdom.KindMemo,
		TypeID:  pc,
		Name:    vdom.MemoFuncNameFromPC(pc),
		Props:   props,
		Compare: cmp,
		Render: func(ctx any, p any) vdom.Node {
			return fn(ctx.(*Ctx), p.(P))
		},
	}
}

// Resource is a React-Suspense-compatible async handle (analogous to React's `use(promise)`).
// It runs in the background independently of component mount/unmount and wakes any suspended boundary upon completion.
type Resource[T any] struct {
	mu   sync.Mutex
	done bool
	data T
	err  error
	// listeners are woken once when the resource resolves, in subscription order. There is at
	// most one per key (see subscribe); listenerIdx finds a key's position.
	listeners   []resourceListener
	listenerIdx map[any]int
}

type resourceListener struct {
	key  any
	wake func()
}

var errNilResourceLoader = errors.New("matrix: NewResource called with a nil loader")

// NewResource kicks off an async loader goroutine and returns a Suspense-ready Resource[T].
// A nil loader, or one that panics, resolves the Resource with an error instead of taking
// the process down.
func NewResource[T any](ctx context.Context, load func(context.Context) (T, error)) *Resource[T] {
	r := &Resource[T]{}
	if ctx == nil {
		ctx = context.Background()
	}
	if load == nil {
		var zero T
		r.resolve(zero, errNilResourceLoader)
		return r
	}
	go func() {
		r.resolve(runResourceLoader(ctx, load))
	}()
	return r
}

// runResourceLoader runs a Resource loader, turning a panic into the loader's error: nothing
// above this goroutine could recover it, and whatever is suspended on the Resource would wait
// forever.
func runResourceLoader[T any](ctx context.Context, load func(context.Context) (T, error)) (data T, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			var zero T
			data = zero
			if e, ok := rec.(error); ok {
				err = fmt.Errorf("matrix: Resource loader panicked: %w", e)
			} else {
				err = fmt.Errorf("matrix: Resource loader panicked: %v", rec)
			}
		}
	}()
	return load(ctx)
}

// resolve completes the Resource and wakes everything suspended on it. Only the first call
// has an effect.
func (r *Resource[T]) resolve(data T, err error) {
	r.mu.Lock()
	if r.done {
		r.mu.Unlock()
		return
	}
	r.data = data
	r.err = err
	r.done = true
	ls := r.listeners
	r.listeners = nil
	r.listenerIdx = nil
	r.mu.Unlock()
	for _, l := range ls {
		l.wake()
	}
}

// subscribe registers wake to be called once when the Resource resolves (at once if it already
// has). key identifies who is waiting: a component that suspends again on every render attempt
// while the data is pending - a boundary retried by unrelated updates, a transition restarted
// by newer input - replaces its previous registration instead of adding another, so the list
// is bounded by the number of waiters, not by how often they rendered.
func (r *Resource[T]) subscribe(key any, wake func()) {
	r.mu.Lock()
	if r.done {
		r.mu.Unlock()
		wake()
		return
	}
	if i, ok := r.listenerIdx[key]; ok {
		r.listeners[i].wake = wake
		r.mu.Unlock()
		return
	}
	if r.listenerIdx == nil {
		r.listenerIdx = make(map[any]int)
	}
	r.listenerIdx[key] = len(r.listeners)
	r.listeners = append(r.listeners, resourceListener{key: key, wake: wake})
	r.mu.Unlock()
}

// Read returns (data, err, ready).
func (r *Resource[T]) Read() (T, error, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.data, r.err, r.done
}

// suspenseSignal carries a subscribe hook so the Suspense boundary wakes up when the Resource
// resolves. key identifies the waiter; a later subscription with the same key replaces it.
type suspenseSignal struct {
	subscribe func(key any, wake func())
}

// suspenseWaiter is the subscription key of one way of waiting on a Resource: a transition
// parked on its lanes, a Suspense boundary showing its fallback, or a component with no
// boundary above it. Fibers are named by ID, which both fibers of a pair share.
type suspenseWaiter struct {
	rec   *Reconciler
	kind  uint8
	fiber uint64
	lanes Lanes
}

const (
	waitTransition uint8 = iota
	waitBoundary
	waitComponent
)

// UseResource reads a Resource[T] inside a component, suspending to the nearest Suspense boundary
// until the resource finishes loading (exact Go equivalent of React 19 `use(promise)`).
func UseResource[T any](c *Ctx, res *Resource[T]) (T, error) {
	data, err, ready := res.Read()
	if !ready {
		panic(suspenseSignal{subscribe: res.subscribe})
	}
	return data, err
}
