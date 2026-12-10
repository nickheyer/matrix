package matrix_test

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
)

func TestStoreSetUpdateAndSubscribe(t *testing.T) {
	s := matrix.NewStore(10)
	if got := s.Get(); got != 10 {
		t.Fatalf("initial Get() = %d, want 10", got)
	}

	var calls atomic.Int32
	unsub := s.Subscribe(func() {
		// Re-entrant Get() inside notification must not deadlock.
		_ = s.Get()
		calls.Add(1)
	})
	nilUnsub := s.Subscribe(nil)
	nilUnsub()

	s.Set(20)
	if got := s.Get(); got != 20 {
		t.Fatalf("after Set(20) Get() = %d, want 20", got)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}

	updated := s.Update(func(v int) int { return v + 5 })
	if updated != 25 || s.Get() != 25 {
		t.Fatalf("after Update got (%d, %d), want (25, 25)", updated, s.Get())
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls = %d, want 2", got)
	}

	// Unsubscribe must be idempotent.
	unsub()
	unsub()
	s.Set(30)
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls after unsubscribe = %d, want 2", got)
	}
}

func TestStoreConcurrentAccess(t *testing.T) {
	s := matrix.NewStore(0)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unsub := s.Subscribe(func() { _ = s.Get() })
			defer unsub()
			for range 50 {
				s.Update(func(v int) int { return v + 1 })
				_ = s.Get()
			}
		}()
	}
	wg.Wait()
	if got := s.Get(); got != 400 {
		t.Fatalf("final concurrent count = %d, want 400", got)
	}
}

func TestUseStoreRerendersComponent(t *testing.T) {
	s := matrix.NewStore("alpha")
	app := func(c *matrix.Ctx) matrix.Node {
		val := matrix.UseStore(c, s)
		return matrix.Text(fmt.Sprintf("store:%s", val))
	}

	h, err := harness.New(app, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("store:alpha") {
		t.Fatalf("expected initial store value, got:\n%s", h.ScreenText())
	}

	s.Set("beta")
	if !h.WaitFor(time.Second, func() bool { return h.Contains("store:beta") }) {
		t.Fatalf("expected updated store value, got:\n%s", h.ScreenText())
	}

	s.Update(func(v string) string { return v + "-gamma" })
	if !h.WaitFor(time.Second, func() bool { return h.Contains("store:beta-gamma") }) {
		t.Fatalf("expected Update store value, got:\n%s", h.ScreenText())
	}
}
