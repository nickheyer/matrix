package matrix

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// Resource is a Suspense-compatible async value handle (analogous to a Promise passed to React 19's `use`).
// It runs in the background independently of component mount/unmount and wakes suspended boundaries on completion.
type Resource[T any] struct {
	mu          sync.Mutex
	done        bool
	data        T
	err         error
	listeners   []resourceListener
	listenerIdx map[any]int
}

type resourceListener struct {
	key  any
	wake func()
}

var errNilResourceLoader = errors.New("matrix: NewResource called with a nil loader")

// NewResource starts load in a background goroutine and returns a Suspense-ready [Resource].
// A nil loader, or one that panics, resolves the Resource with an error rather than crashing.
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

// Read polls the resource without suspending, returning (data, err, ready).
func (r *Resource[T]) Read() (T, error, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.data, r.err, r.done
}

type suspenseSignal struct {
	subscribe func(key any, wake func())
}

type suspenseWaiter struct {
	rec   *reconciler
	kind  uint8
	fiber uint64
	lanes laneMask
}

const (
	waitTransition uint8 = iota
	waitBoundary
	waitComponent
)

// UseResource reads res inside a component, suspending to the nearest [Suspense] boundary while
// pending and returning (data, err) once resolved.
func UseResource[T any](_ *Ctx, res *Resource[T]) (T, error) {
	data, err, ready := res.Read()
	if !ready {
		panic(suspenseSignal{subscribe: res.subscribe})
	}
	return data, err
}

// Readable is any value that [Use] can read during render: a [Context] or a [*Resource].
type Readable[T any] interface {
	readIn(c *Ctx) T
}

func (k Context[T]) readIn(c *Ctx) T { return UseContext(c, k) }

func (r *Resource[T]) readIn(_ *Ctx) T {
	data, err, ready := r.Read()
	if !ready {
		panic(suspenseSignal{subscribe: r.subscribe})
	}
	if err != nil {
		panic(err)
	}
	return data
}

// Use reads a [Context] (returning the nearest Provider's value) or a [*Resource] (suspending
// while pending and panicking with its error for the nearest [ErrorBoundary] if failed).
// Unlike other hooks, Use consumes no hook slot and may be called conditionally or inside loops.
func Use[T any](c *Ctx, r Readable[T]) T {
	if r == nil {
		panic("matrix: Use: nil Readable")
	}
	return r.readIn(c)
}
