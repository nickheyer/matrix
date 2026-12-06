package fiber

import (
	"context"
	"sync"

	"github.com/nickheyer/matrix/vdom"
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
	mu        sync.Mutex
	done      bool
	data      T
	err       error
	listeners []func()
}

// NewResource kicks off an async loader goroutine and returns a Suspense-ready Resource[T].
func NewResource[T any](ctx context.Context, load func(context.Context) (T, error)) *Resource[T] {
	r := &Resource[T]{}
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		data, err := load(ctx)
		r.mu.Lock()
		r.data = data
		r.err = err
		r.done = true
		ls := r.listeners
		r.listeners = nil
		r.mu.Unlock()
		for _, fn := range ls {
			fn()
		}
	}()
	return r
}

func (r *Resource[T]) subscribe(fn func()) {
	r.mu.Lock()
	if r.done {
		r.mu.Unlock()
		fn()
		return
	}
	r.listeners = append(r.listeners, fn)
	r.mu.Unlock()
}

// Read returns (data, err, ready).
func (r *Resource[T]) Read() (T, error, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.data, r.err, r.done
}

// suspenseSignal carries a subscribe hook so the Suspense boundary wakes up when the Resource resolves.
type suspenseSignal struct {
	subscribe func(wake func())
}

// UseResource reads a Resource[T] inside a component, suspending to the nearest Suspense boundary
// until the resource finishes loading (exact Go equivalent of React 19 `use(promise)`).
func UseResource[T any](c *Ctx, res *Resource[T]) (T, error) {
	data, err, ready := res.Read()
	if !ready {
		panic(suspenseSignal{subscribe: res.subscribe})
	}
	return data, err
}
