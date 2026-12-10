package input

import (
	"sync"
	"time"

	"github.com/nickheyer/matrix/term"
)

// DefaultChordTimeout is the default window allowed between strokes of a multi-key chord.
const DefaultChordTimeout = 1000 * time.Millisecond

// Clock schedules timer callbacks for multi-key chord timeouts.
// Both [StdClock] and test fake clocks implement this interface.
type Clock interface {
	AfterFunc(d time.Duration, fn func()) func()
}

type stdClock struct{}

// StdClock returns a [Clock] backed by the Go standard library timer.
func StdClock() Clock { return stdClock{} }

func (stdClock) AfterFunc(d time.Duration, fn func()) func() {
	t := time.AfterFunc(d, fn)
	return func() { t.Stop() }
}

// MatchResult describes the outcome of feeding a [term.KeyEvent] into a [Matcher].
type MatchResult struct {
	// Handled is true if the key executed a binding, extended a pending chord,
	// or canceled a pending chord via Esc.
	Handled bool
	// Binding is non-nil when a binding matched completely.
	Binding *Binding
	// Pending is the display string of the buffered chord prefix (e.g. "g …"), or "".
	Pending string
}

// Matcher executes stateful multi-key chord matching against a [Registry] with
// a configurable timeout backed by a [Clock].
type Matcher struct {
	mu              sync.Mutex
	registry        *Registry
	clock           Clock
	timeout         time.Duration
	pending         Sequence
	pendingGen      uint64 // bumped whenever pending is replaced or cleared; identifies its timer
	stopTimer       func()
	onPendingChange func(pendingDisplay string)
}

// NewMatcher creates a [Matcher] for reg using clk (defaults to [StdClock]) and
// timeout (defaults to [DefaultChordTimeout] when <= 0).
func NewMatcher(reg *Registry, clk Clock, timeout time.Duration) *Matcher {
	if clk == nil {
		clk = StdClock()
	}
	if timeout <= 0 {
		timeout = DefaultChordTimeout
	}
	return &Matcher{
		registry: reg,
		clock:    clk,
		timeout:  timeout,
	}
}

// SetRegistry hot-swaps the active [Registry].
func (m *Matcher) SetRegistry(reg *Registry) {
	m.mu.Lock()
	m.registry = reg
	m.mu.Unlock()
}

// SetClock updates the [Clock] used for chord timeouts.
func (m *Matcher) SetClock(clk Clock) {
	if clk == nil {
		clk = StdClock()
	}
	m.mu.Lock()
	m.clock = clk
	m.mu.Unlock()
}

// SetTimeout updates the chord timeout duration.
func (m *Matcher) SetTimeout(d time.Duration) {
	if d <= 0 {
		d = DefaultChordTimeout
	}
	m.mu.Lock()
	m.timeout = d
	m.mu.Unlock()
}

// OnPendingChange registers a callback invoked whenever the buffered chord
// prefix changes (including when a chord times out or is canceled).
func (m *Matcher) OnPendingChange(fn func(pendingDisplay string)) {
	m.mu.Lock()
	m.onPendingChange = fn
	m.mu.Unlock()
}

// Pending returns the display label of any currently buffered chord prefix
// (e.g. "g …"), or "".
func (m *Matcher) Pending() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return formatPending(m.pending)
}

// Reset cancels any active chord prefix and stops its timeout timer.
func (m *Matcher) Reset() {
	m.mu.Lock()
	changed := len(m.pending) > 0
	m.pending = nil
	m.pendingGen++
	stop := m.stopTimer
	m.stopTimer = nil
	cb := m.onPendingChange
	m.mu.Unlock()

	if stop != nil {
		stop()
	}
	if changed && cb != nil {
		cb("")
	}
}

func (m *Matcher) continuePending(active []compiledBinding, prefix Sequence, ev term.KeyEvent) MatchResult {
	candidate := append(prefix, StrokeFromEvent(ev))
	exact, hasLonger := matchEntries(active, candidate)
	if exact != nil {
		m.Reset()
		b := exact.binding
		return MatchResult{Handled: true, Binding: &b}
	}
	if hasLonger {
		disp := m.setPending(candidate)
		return MatchResult{Handled: true, Pending: disp}
	}
	// Esc that does not continue the chord cancels it without leaking to modals/views.
	if ev.Key == term.KeyEscape {
		m.Reset()
		return MatchResult{Handled: true}
	}
	m.Reset()
	return MatchResult{}
}

// ContinueChord offers ev only to a chord already in progress, leaving every
// other key (including the first stroke of a new chord) unhandled.
func (m *Matcher) ContinueChord(ev term.KeyEvent, ctx EvalContext) MatchResult {
	m.mu.Lock()
	reg := m.registry
	prefix := append(Sequence(nil), m.pending...)
	m.mu.Unlock()
	if reg == nil || len(prefix) == 0 {
		return MatchResult{}
	}
	return m.continuePending(reg.activeEntries(ctx), prefix, ev)
}

// HandleKey evaluates ev against all active bindings in ctx, advancing or
// completing chords. Does NOT invoke result.Binding.Run; call [Matcher.Dispatch]
// to evaluate and execute.
func (m *Matcher) HandleKey(ev term.KeyEvent, ctx EvalContext) MatchResult {
	m.mu.Lock()
	reg := m.registry
	hasPending := len(m.pending) > 0
	var prefix Sequence
	if hasPending {
		prefix = make(Sequence, len(m.pending))
		copy(prefix, m.pending)
	}
	m.mu.Unlock()

	if reg == nil {
		return MatchResult{}
	}

	active := reg.activeEntries(ctx)
	stroke := StrokeFromEvent(ev)

	if hasPending {
		if res := m.continuePending(active, prefix, ev); res.Handled {
			return res
		}
		// Chord failed to match: the prefix is cleared; fall through to try stroke fresh.
	}

	fresh := Sequence{stroke}
	exact, hasLonger := matchEntries(active, fresh)
	if exact != nil {
		b := exact.binding
		return MatchResult{Handled: true, Binding: &b}
	}
	if hasLonger {
		disp := m.setPending(fresh)
		return MatchResult{Handled: true, Pending: disp}
	}
	return MatchResult{}
}

// Dispatch evaluates ev and invokes the matched binding's Run callback if non-nil.
func (m *Matcher) Dispatch(ev term.KeyEvent, ctx EvalContext) MatchResult {
	res := m.HandleKey(ev, ctx)
	if res.Binding != nil && res.Binding.Run != nil {
		res.Binding.Run()
	}
	return res
}

func (m *Matcher) setPending(seq Sequence) string {
	cp := make(Sequence, len(seq))
	copy(cp, seq)
	disp := formatPending(cp)

	m.mu.Lock()
	oldStop := m.stopTimer
	clk := m.clock
	timeout := m.timeout
	cb := m.onPendingChange
	m.pending = cp
	m.pendingGen++
	gen := m.pendingGen
	m.stopTimer = clk.AfterFunc(timeout, func() {
		m.expirePending(gen)
	})
	m.mu.Unlock()

	if oldStop != nil {
		oldStop()
	}
	if cb != nil {
		cb(disp)
	}
	return disp
}

func (m *Matcher) expirePending(gen uint64) {
	m.mu.Lock()
	if gen != m.pendingGen || len(m.pending) == 0 {
		m.mu.Unlock()
		return
	}
	m.pending = nil
	m.pendingGen++
	m.stopTimer = nil
	cb := m.onPendingChange
	m.mu.Unlock()

	if cb != nil {
		cb("")
	}
}

func matchEntries(entries []compiledBinding, seq Sequence) (exact *compiledBinding, hasLongerPrefix bool) {
	for i := range entries {
		e := &entries[i]
		for _, candidate := range e.sequences {
			if candidate.Equal(seq) {
				if exact == nil {
					exact = e
				}
			} else if len(candidate) > len(seq) && candidate.HasPrefix(seq) {
				hasLongerPrefix = true
			}
		}
	}
	return exact, hasLongerPrefix
}

func formatPending(seq Sequence) string {
	if len(seq) == 0 {
		return ""
	}
	return seq.Display() + " …"
}
