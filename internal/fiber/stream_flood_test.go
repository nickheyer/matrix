package fiber

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/vdom"
)

// trackingServices counts the workers that are still running.
type trackingServices struct {
	*mockServices
	running atomic.Int32
}

func (s *trackingServices) SpawnWorker(ctx context.Context, fn func(context.Context)) {
	s.running.Add(1)
	go func() {
		defer s.running.Add(-1)
		fn(ctx)
	}()
}

// flood keeps ch saturated from several goroutines until stop is closed.
func flood(ch chan int, stop <-chan struct{}) *sync.WaitGroup {
	var wg sync.WaitGroup
	for p := 0; p < 16; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 1; ; i++ {
				select {
				case ch <- i:
				case <-stop:
					return
				}
			}
		}()
	}
	return &wg
}

// A producer that never lets the channel run dry must not keep UseStream draining forever:
// values still have to reach the component, and unmounting still has to end the worker.
func TestUseStreamSurvivesProducerThatNeverPauses(t *testing.T) {
	svc := &trackingServices{mockServices: newMockServices(NewFakeClock(time.Time{}), 80, 24)}
	rec := NewReconciler(nil, svc)
	ch := make(chan int, 4096)
	stop := make(chan struct{})
	wg := flood(ch, stop)
	defer func() { close(stop); wg.Wait() }()

	var setShow func(bool)
	reader := func(c *Ctx) vdom.Node {
		v, ok := UseStream(c, ch)
		return vdom.Text(fmt.Sprintf("%d/%v", v, ok), vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		show, set := UseState(c, true)
		setShow = set
		if !show {
			return nil
		}
		return FC0(reader)
	}
	rec.Render(FC0(app))

	deadline := time.Now().Add(5 * time.Second)
	for {
		rec.PerformWork(0)
		rec.FlushPassiveEffects()
		if texts := hostTexts(rec.Container()); len(texts) == 1 && texts[0] != "0/false" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no value reached the component while the producer kept the channel full")
		}
		time.Sleep(time.Millisecond)
	}

	setShow(false)
	deadline = time.Now().Add(5 * time.Second)
	for svc.running.Load() != 0 {
		rec.PerformWork(0)
		rec.FlushPassiveEffects()
		if time.Now().After(deadline) {
			t.Fatalf("the stream worker is still running after unmount (%d workers)", svc.running.Load())
		}
		time.Sleep(time.Millisecond)
	}
}

// After the channel is swapped, nothing read from the old channel may be applied any more -
// not even a value the old worker had already taken when it was cancelled.
func TestUseStreamIgnoresOldChannelAfterSwap(t *testing.T) {
	svc := &trackingServices{mockServices: newMockServices(NewFakeClock(time.Time{}), 80, 24)}
	rec := NewReconciler(nil, svc)
	oldCh := make(chan int, 4096)
	newCh := make(chan int, 1)
	stop := make(chan struct{})
	wg := flood(oldCh, stop)
	defer func() { close(stop); wg.Wait() }()

	var setCh func(chan int)
	var last atomic.Int64
	app := func(c *Ctx) vdom.Node {
		ch, set := UseState(c, oldCh)
		setCh = set
		v, _ := UseStream(c, (<-chan int)(ch))
		last.Store(int64(v))
		return nil
	}
	rec.Render(FC0(app))
	pump := func(d time.Duration, until func() bool) bool {
		deadline := time.Now().Add(d)
		for !until() {
			rec.PerformWork(0)
			rec.FlushPassiveEffects()
			if time.Now().After(deadline) {
				return false
			}
			time.Sleep(200 * time.Microsecond)
		}
		return true
	}
	if !pump(5*time.Second, func() bool { return last.Load() > 0 }) {
		t.Fatalf("no value from the first channel")
	}

	setCh(newCh)
	newCh <- -7
	if !pump(5*time.Second, func() bool { return last.Load() == -7 }) {
		t.Fatalf("the new channel's value never arrived (last=%d)", last.Load())
	}
	// The old channel is still being flooded; none of it may show up again.
	pump(50*time.Millisecond, func() bool { return last.Load() != -7 })
	if got := last.Load(); got != -7 {
		t.Fatalf("a value from the replaced channel was applied after the swap: %d", got)
	}
	if !pump(5*time.Second, func() bool { return svc.running.Load() == 1 }) {
		t.Fatalf("expected only the new channel's worker to remain, %d running", svc.running.Load())
	}
}
