package fiber

import (
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/vdom"
)

// UseMediaQuery hands out the live match, so the state behind it is only a re-render trigger.
// A trigger that stores the boolean goes stale when the query itself changes, and a later flip
// back to the stale value was then dropped as "state unchanged".
func TestUseMediaQueryRerendersAfterQueryChangeLeftStoredValueStale(t *testing.T) {
	ms := newMockServices(NewFakeClock(time.Time{}), 80, 24)
	rec := NewReconciler(nil, ms)

	responsive := func(c *Ctx, q MediaQuery) vdom.Node {
		if UseMediaQuery(c, q) {
			return vdom.Text("match", vdom.HostProps{})
		}
		return vdom.Text("no match", vdom.HostProps{})
	}
	var setQuery func(MediaQuery)
	app := func(c *Ctx) vdom.Node {
		q, set := UseState(c, MediaQuery{MaxWidth: 100})
		setQuery = set
		return Memo(responsive, q, nil)
	}
	text := func() string { return rec.Container().Children[0].Text }

	rec.Render(FC0(app))
	flushAll(rec)
	if text() != "match" {
		t.Fatalf("80 cols, MaxWidth 100: got %q", text())
	}

	setQuery(MediaQuery{MinWidth: 120}) // 80 cols no longer match
	flushAll(rec)
	if text() != "no match" {
		t.Fatalf("80 cols, MinWidth 120: got %q", text())
	}

	ms.setSize(130, 24) // matches again: the same value the first query left behind
	flushAll(rec)
	if text() != "match" {
		t.Fatalf("130 cols, MinWidth 120: got %q (the breakpoint flip was dropped)", text())
	}
}

// focusMock is a focus manager whose change notifications can be withheld.
type focusMock struct {
	*mockServices
	mu     sync.Mutex
	active string
	subs   map[int]func(string)
	next   int
}

func (f *focusMock) ActiveFocusID() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active
}

func (f *focusMock) SubscribeFocus(fn func(string)) Cleanup {
	f.mu.Lock()
	id := f.next
	f.next++
	f.subs[id] = fn
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		delete(f.subs, id)
		f.mu.Unlock()
	}
}

func (f *focusMock) move(id string, notify bool) {
	f.mu.Lock()
	f.active = id
	var subs []func(string)
	for _, fn := range f.subs {
		subs = append(subs, fn)
	}
	f.mu.Unlock()
	if notify {
		for _, fn := range subs {
			fn(id)
		}
	}
}

// UseFocus hands out the live focused state too. Whatever the component last rendered, a
// notification that disagrees with it must re-render it - even when an earlier change reached
// the screen through an unrelated re-render rather than through a notification.
func TestUseFocusRerendersWhenRenderedValueDriftedFromNotifications(t *testing.T) {
	fm := &focusMock{mockServices: newMockServices(NewFakeClock(time.Time{}), 80, 24), subs: map[int]func(string){}}
	rec := NewReconciler(nil, fm)

	var setTick func(int)
	app := func(c *Ctx) vdom.Node {
		_, set := UseState(c, 0)
		setTick = set
		h := UseFocus(c, FocusOpts{ID: "field"})
		if h.Focused {
			return vdom.Text("focused", vdom.HostProps{})
		}
		return vdom.Text("blurred", vdom.HostProps{})
	}
	text := func() string { return rec.Container().Children[0].Text }

	rec.Render(FC0(app))
	flushAll(rec)
	if text() != "blurred" {
		t.Fatalf("mount: got %q", text())
	}

	fm.move("field", false) // focus arrives unannounced...
	setTick(1)              // ...and is picked up by an unrelated re-render
	flushAll(rec)
	if text() != "focused" {
		t.Fatalf("after re-render with focus: got %q", text())
	}

	fm.move("other", true) // announced blur: the notified value equals what was last notified
	flushAll(rec)
	if text() != "blurred" {
		t.Fatalf("after announced blur: got %q (the notification was dropped)", text())
	}
}
