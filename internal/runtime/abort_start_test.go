package runtime

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/internal/vdom"
)

type rawFailTerm struct {
	*term.MemoryTerminal
	closed atomic.Int32
}

var errNoTTY = errors.New("not a tty")

func (r *rawFailTerm) EnterRaw() error { return errNoTTY }
func (r *rawFailTerm) Close() error {
	r.closed.Add(1)
	return r.MemoryTerminal.Close()
}

func closedWithin(ch <-chan struct{}, d time.Duration) bool {
	select {
	case <-ch:
		return true
	case <-time.After(d):
		return false
	}
}

// An engine that is never going to run - RunContext was handed a context that is already
// cancelled - must still be torn down like one that ran: its context cancelled (workers stop),
// mounted effects cleaned up, Run reported as finished.
func TestRunContextPreCancelledTearsEngineDown(t *testing.T) {
	var cleaned atomic.Int32
	workerStopped := make(chan struct{})
	root := func(c *fiber.Ctx) vdom.Node {
		fiber.UseEffect(c, func() fiber.Cleanup {
			return func() { cleaned.Add(1) }
		}, fiber.OnMount)
		return vdom.Text("x", vdom.HostProps{})
	}
	opts := DefaultOptions()
	opts.Terminal = term.NewMemoryTerminal(20, 4)
	opts.Headless = true
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng.FlushSync() // the caller stepped the engine first: effects are mounted
	eng.SpawnWorker(nil, func(ctx context.Context) {
		<-ctx.Done()
		close(workerStopped)
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := eng.RunContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("RunContext on a cancelled context returned %v", err)
	}
	if eng.baseCtx.Err() == nil {
		t.Fatalf("the engine's context is still live")
	}
	if !closedWithin(workerStopped, 2*time.Second) {
		t.Fatalf("a background worker was left running")
	}
	if cleaned.Load() != 1 {
		t.Fatalf("effect cleanups ran %d times, want 1", cleaned.Load())
	}
	if !closedWithin(eng.runDone, time.Second) {
		t.Fatalf("runDone was not closed: anything waiting for the engine to finish waits forever")
	}
}

// Run failing to put the terminal into raw mode is torn down the same way.
func TestRunEnterRawErrorTearsEngineDown(t *testing.T) {
	workerStopped := make(chan struct{})
	rt := &rawFailTerm{MemoryTerminal: term.NewMemoryTerminal(20, 4)}
	opts := DefaultOptions()
	opts.Terminal = rt
	opts.DisableProbe = true
	eng, err := NewEngine(func(c *fiber.Ctx) vdom.Node { return vdom.Text("x", vdom.HostProps{}) }, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng.SpawnWorker(nil, func(ctx context.Context) {
		<-ctx.Done()
		close(workerStopped)
	})
	if err := eng.Run(); !errors.Is(err, errNoTTY) {
		t.Fatalf("Run returned %v, want the EnterRaw error", err)
	}
	if eng.baseCtx.Err() == nil {
		t.Fatalf("the engine's context is still live after Run failed")
	}
	if !closedWithin(workerStopped, 2*time.Second) {
		t.Fatalf("a background worker was left running after Run failed")
	}
	if rt.closed.Load() == 0 {
		t.Fatalf("the terminal was not closed after Run failed")
	}
	if !closedWithin(eng.runDone, time.Second) {
		t.Fatalf("runDone was not closed")
	}
}
