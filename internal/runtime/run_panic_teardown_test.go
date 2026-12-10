package runtime

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/internal/vdom"
)

type closeCountingTerm struct {
	*term.MemoryTerminal
	restored, closed atomic.Int32
}

func (c *closeCountingTerm) Restore() error {
	c.restored.Add(1)
	return c.MemoryTerminal.Restore()
}

func (c *closeCountingTerm) Close() error {
	c.closed.Add(1)
	return c.MemoryTerminal.Close()
}

// A panic that leaves Run (a component outside any ErrorBoundary) is the caller's to recover:
// a server that runs one engine per session stays up when a session crashes. The engine the
// panic left behind must not stay half alive then - it used to keep its input reader, its
// flusher, its effect runner, its workers and its timers, with the effects of the tree still
// mounted, for every session that crashed.
func TestPanicOutOfRunTearsEngineDown(t *testing.T) {
	var cleaned atomic.Int32
	var setBoom atomic.Pointer[func(bool)]
	mounted := make(chan struct{})
	workerStopped := make(chan struct{})
	root := func(c *fiber.Ctx) vdom.Node {
		boom, set := fiber.UseState(c, false)
		setBoom.Store(&set)
		fiber.UseEffect(c, func() fiber.Cleanup {
			close(mounted)
			return func() { cleaned.Add(1) }
		}, fiber.OnMount)
		if boom {
			panic("component crashed")
		}
		return vdom.Text("x", vdom.HostProps{})
	}
	ct := &closeCountingTerm{MemoryTerminal: term.NewMemoryTerminal(20, 4)}
	opts := DefaultOptions()
	opts.Terminal = ct
	opts.DisableProbe = true
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng.SpawnWorker(nil, func(ctx context.Context) {
		<-ctx.Done()
		close(workerStopped)
	})

	panicked := make(chan any, 1)
	go func() {
		defer func() { panicked <- recover() }()
		_ = eng.Run()
	}()
	if !closedWithin(mounted, 2*time.Second) {
		t.Fatal("test setup: the tree never mounted")
	}
	(*setBoom.Load())(true)

	select {
	case v := <-panicked:
		if v == nil || !strings.Contains(fmt.Sprint(v), "component crashed") {
			t.Fatalf("Run ended with %v, want the component's panic", v)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the panic did not come out of Run")
	}

	if !closedWithin(eng.quitCh, time.Second) {
		t.Fatal("the engine was not told to quit: its input reader and effect runner keep running")
	}
	if eng.baseCtx.Err() == nil {
		t.Fatal("the engine's context is still live: workers and timers keep running")
	}
	if !closedWithin(workerStopped, 2*time.Second) {
		t.Fatal("a background worker was left running")
	}
	flusherDone := make(chan struct{})
	go func() {
		eng.flushWG.Wait()
		close(flusherDone)
	}()
	if !closedWithin(flusherDone, 2*time.Second) {
		t.Fatal("the terminal flusher was left running")
	}
	if cleaned.Load() != 1 {
		t.Fatalf("effect cleanups ran %d times, want 1", cleaned.Load())
	}
	// The terminal is given back - its modes restored - but left open: whoever recovers the
	// panic reports it to the other end (an exit status, an exit frame) and closes it.
	if ct.restored.Load() == 0 {
		t.Fatal("the terminal's modes were not restored")
	}
	if ct.closed.Load() != 0 {
		t.Fatal("the terminal was closed: the caller can no longer report the crash over it")
	}
	if !closedWithin(eng.runDone, time.Second) {
		t.Fatal("runDone was not closed")
	}
}

// A cleanup that panics over the tree the first panic left behind does not replace that panic
// with one no caller can recover.
func TestPanicOutOfRunSurvivesAPanickingCleanup(t *testing.T) {
	var setBoom atomic.Pointer[func(bool)]
	mounted := make(chan struct{})
	root := func(c *fiber.Ctx) vdom.Node {
		boom, set := fiber.UseState(c, false)
		setBoom.Store(&set)
		fiber.UseEffect(c, func() fiber.Cleanup {
			close(mounted)
			return func() { panic("cleanup crashed too") }
		}, fiber.OnMount)
		if boom {
			panic("component crashed")
		}
		return vdom.Text("x", vdom.HostProps{})
	}
	opts := DefaultOptions()
	opts.Terminal = term.NewMemoryTerminal(20, 4)
	opts.DisableProbe = true
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	panicked := make(chan any, 1)
	go func() {
		defer func() { panicked <- recover() }()
		_ = eng.Run()
	}()
	if !closedWithin(mounted, 2*time.Second) {
		t.Fatal("test setup: the tree never mounted")
	}
	(*setBoom.Load())(true)
	select {
	case v := <-panicked:
		if v == nil || !strings.Contains(fmt.Sprint(v), "component crashed") {
			t.Fatalf("Run ended with %v, want the component's panic", v)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the panic did not come out of Run")
	}
	if eng.baseCtx.Err() == nil {
		t.Fatal("the engine's context is still live")
	}
}
