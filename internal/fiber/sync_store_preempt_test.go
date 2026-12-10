package fiber

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/vdom"
)

type testStore struct {
	mu   sync.Mutex
	val  int
	subs map[int]func()
	next int
}

func (s *testStore) get() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.val
}

func (s *testStore) setSilently(v int) {
	s.mu.Lock()
	s.val = v
	s.mu.Unlock()
}

func (s *testStore) notify() {
	s.mu.Lock()
	var subs []func()
	for _, fn := range s.subs {
		subs = append(subs, fn)
	}
	s.mu.Unlock()
	for _, fn := range subs {
		fn()
	}
}

func (s *testStore) subscribe(fn func()) Cleanup {
	s.mu.Lock()
	id := s.next
	s.next++
	s.subs[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.subs, id)
		s.mu.Unlock()
	}
}

// A store change is compared against the snapshot that is on screen. A render that read the
// new snapshot but was preempted before it could commit must not count as having shown it:
// the change notification that follows would be swallowed, and the screen would keep the old
// value for as long as the preempted (low priority) work takes to come back.
func TestSyncExternalStoreChangeSurvivesPreemptedRender(t *testing.T) {
	store := &testStore{subs: map[int]func(){}}
	rec := NewReconciler(nil, nil)

	reader := func(c *Ctx, _ int) vdom.Node {
		v := UseSyncExternalStore(c, store.subscribe, store.get)
		return vdom.Text(fmt.Sprintf("store=%d", v), vdom.HostProps{})
	}
	filler := func(c *Ctx, i int) vdom.Node {
		return vdom.Text(fmt.Sprintf("f%d", i), vdom.HostProps{})
	}
	var setGen func(int)
	app := func(c *Ctx) vdom.Node {
		gen, set := UseState(c, 0)
		setGen = set
		kids := []vdom.Node{FC(reader, gen)}
		for i := 0; i < 50; i++ {
			kids = append(kids, FC(filler, gen*1000+i))
		}
		return vdom.Box(vdom.HostProps{}, kids...)
	}
	storeText := func() string { return hostTexts(rec.Container())[0] }

	rec.Render(FC0(app))
	settle(t, rec)
	if storeText() != "store=0" {
		t.Fatalf("mount: %q", storeText())
	}

	// The store moves on; its notification is still on its way when a transition renders the
	// reader (which reads the new snapshot) and is then interrupted.
	store.setSilently(1)
	rec.StartTransition(func() { setGen(1) })
	units := 0
	rec.SetShouldYield(func() bool {
		units++
		return units > 6 // root, app, box, reader and its text have rendered; the fillers have not
	})
	if committed, _ := rec.PerformWork(time.Hour); committed {
		t.Fatalf("the transition was expected to be interrupted")
	}
	if storeText() != "store=0" {
		t.Fatalf("interrupted transition reached the screen: %q", storeText())
	}

	store.notify()
	if rec.HasOnlyBackgroundWork() {
		t.Fatalf("the store change scheduled nothing: the preempted render's snapshot was taken for the one on screen")
	}
	// Render what the notification scheduled, and only that (the transition stays parked).
	rec.PerformWork(0)
	if !rec.HasOnlyBackgroundWork() {
		t.Fatalf("expected the transition to still be pending")
	}
	if storeText() != "store=1" {
		t.Fatalf("store change lost behind a preempted render: screen shows %q", storeText())
	}
	rec.SetShouldYield(nil)
	settle(t, rec)
	if storeText() != "store=1" {
		t.Fatalf("after settling: %q", storeText())
	}
}
