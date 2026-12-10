package matrix

import "sync"

// Store holds a concurrency-safe snapshot value and notifies subscribed components whenever it
// changes. It pairs directly with [UseStore] so shared application state lives outside the
// component tree without per-app mutex and subscriber boilerplate.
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
		}, nil)
	}
	return UseSyncExternalStore(c, s.Subscribe, s.Get, s)
}
