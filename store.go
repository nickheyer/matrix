package matrix

import "sync"

// Store holds a concurrency-safe snapshot value and notifies subscribed components whenever it
// changes. It pairs directly with [UseStore], [UseStoreSelector], and [UseStoreSlice] so shared
// application state lives outside the component tree without per-app mutex and subscriber boilerplate.
type Store[T any] struct {
	mu   sync.RWMutex
	val  T
	seq  uint64
	subs map[uint64]func()
}

// NewStore creates a [Store] initialized with initial.
func NewStore[T any](initial T) *Store[T] {
	return &Store[T]{
		val:  initial,
		subs: make(map[uint64]func()),
	}
}

// Get returns the current snapshot value.
func (s *Store[T]) Get() T {
	s.mu.RLock()
	v := s.val
	s.mu.RUnlock()
	return v
}

// Set replaces the stored snapshot with v and notifies all active subscribers outside the lock.
func (s *Store[T]) Set(v T) {
	s.mu.Lock()
	s.val = v
	fns := s.snapshotSubsLocked()
	s.mu.Unlock()
	notifySubs(fns)
}

// Update transforms the current snapshot under the write lock using fn, stores the result,
// notifies all active subscribers outside the lock, and returns the updated value.
func (s *Store[T]) Update(fn func(T) T) T {
	s.mu.Lock()
	next := fn(s.val)
	s.val = next
	fns := s.snapshotSubsLocked()
	s.mu.Unlock()
	notifySubs(fns)
	return next
}

// Subscribe registers fn to be invoked after future [Store.Set] or [Store.Update] calls and
// returns an idempotent [Cleanup] function that removes the subscription.
func (s *Store[T]) Subscribe(fn func()) Cleanup {
	if fn == nil {
		return func() {}
	}
	s.mu.Lock()
	s.seq++
	id := s.seq
	if s.subs == nil {
		s.subs = make(map[uint64]func())
	}
	s.subs[id] = fn
	s.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			delete(s.subs, id)
			s.mu.Unlock()
		})
	}
}

func (s *Store[T]) snapshotSubsLocked() []func() {
	if len(s.subs) == 0 {
		return nil
	}
	fns := make([]func(), 0, len(s.subs))
	for _, fn := range s.subs {
		fns = append(fns, fn)
	}
	return fns
}

func notifySubs(fns []func()) {
	for _, fn := range fns {
		fn()
	}
}

// UseStore subscribes a component to s via [UseSyncExternalStore] and returns its current value,
// re-rendering whenever s changes.
func UseStore[T any](c *Ctx, s *Store[T]) T {
	if s == nil {
		return UseSyncExternalStore(c, func(func()) Cleanup { return func() {} }, func() T {
			var zero T
			return zero
		})
	}
	return UseSyncExternalStore(c, s.Subscribe, s.Get, s)
}

// UseStoreSelector subscribes to a derived slice of s via selector and re-renders
// only when equal(prev, next) returns false (if equal is nil, reflects or always updates).
func UseStoreSelector[T, S any](c *Ctx, s *Store[T], selector func(T) S, equal func(a, b S) bool) S {
	if s == nil || selector == nil {
		return UseSyncExternalStoreWithEqual(c, func(func()) Cleanup { return func() {} }, func() S {
			var zero S
			return zero
		}, equal)
	}
	get := func() S { return selector(s.Get()) }
	if equal != nil {
		return UseSyncExternalStoreWithEqual(c, s.Subscribe, get, equal, s)
	}
	return UseSyncExternalStore(c, s.Subscribe, get, s)
}

// UseStoreSlice subscribes to a comparable derived slice of s and re-renders
// only when the selected value changes under ==.
func UseStoreSlice[T any, S comparable](c *Ctx, s *Store[T], selector func(T) S) S {
	return UseStoreSelector(c, s, selector, func(a, b S) bool { return a == b })
}
