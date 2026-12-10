package fiber

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/vdom"
)

func awaitResource[T any](t *testing.T, r *Resource[T]) (T, error) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if data, err, ok := r.Read(); ok {
			return data, err
		}
		if time.Now().After(deadline) {
			t.Fatalf("resource never resolved")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestNewResourceNilLoaderResolvesWithError(t *testing.T) {
	r := NewResource[int](context.Background(), nil)
	_, err, ok := r.Read()
	if !ok || !errors.Is(err, errNilResourceLoader) {
		t.Fatalf("nil loader: ready=%v err=%v", ok, err)
	}
}

func TestNewResourceLoaderPanicBecomesError(t *testing.T) {
	boom := errors.New("boom")
	r := NewResource(context.Background(), func(context.Context) (int, error) { panic(boom) })
	data, err := awaitResource(t, r)
	if data != 0 || !errors.Is(err, boom) || !strings.Contains(err.Error(), "panicked") {
		t.Fatalf("panicking loader: data=%d err=%v", data, err)
	}

	r2 := NewResource(context.Background(), func(context.Context) (string, error) { panic("plain") })
	if _, err := awaitResource(t, r2); err == nil || !strings.Contains(err.Error(), "plain") {
		t.Fatalf("panicking loader (non-error value): err=%v", err)
	}
}

// While its data is pending a component suspends again on every attempt to render it. Each
// attempt must replace the waiter's registration, not add to it - and one wake-up is enough.
func TestResourceListenersDoNotGrowWithRenderAttempts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		boundary bool
	}{{"under Suspense", true}, {"no boundary", false}} {
		t.Run(tc.name, func(t *testing.T) {
			res := &Resource[string]{}
			rec := NewReconciler(nil, nil)
			scheduled := 0
			var bump func(func(int) int)
			reader := func(c *Ctx, _ int) vdom.Node {
				v, _ := UseResource(c, res)
				return vdom.Text("data="+v, vdom.HostProps{})
			}
			app := func(c *Ctx) vdom.Node {
				n, b := UseStateFunc(c, 0)
				bump = b
				if tc.boundary {
					return vdom.Suspense(vdom.Text("loading", vdom.HostProps{}), FC(reader, n))
				}
				return vdom.Box(vdom.HostProps{}, FC(reader, n))
			}
			rec.Render(FC0(app))
			settle(t, rec)
			for i := 0; i < 50; i++ {
				bump(func(n int) int { return n + 1 }) // new props: the reader is attempted again
				settle(t, rec)
			}
			res.mu.Lock()
			n := len(res.listeners)
			res.mu.Unlock()
			if n != 1 {
				t.Fatalf("%d listeners after 51 suspended render attempts of one component, want 1", n)
			}

			rec.SetOnSchedule(func(Lanes) { scheduled++ })
			res.resolve("ok", nil)
			if scheduled != 1 {
				t.Fatalf("resolving scheduled %d updates, want 1", scheduled)
			}
			settle(t, rec)
			if got := hostTexts(rec.Container()); len(got) != 1 || got[0] != "data=ok" {
				t.Fatalf("after resolving: %v", got)
			}
		})
	}
}

// A transition that suspended on visible content is parked until its data arrives. An urgent
// update that removes the content it was waiting for must let the transition render: nothing
// suspends any more, and the resource it waited on may never resolve.
func TestSuspendedTransitionRetriedAfterUrgentUpdate(t *testing.T) {
	rec := NewReconciler(nil, nil)
	ready := NewResource(context.Background(), func(context.Context) (string, error) { return "one", nil })
	waitSettled(t, rec, func() bool { _, _, ok := ready.Read(); return ok })

	never := newTestPending("never") // never released
	defer close(never.release)

	var setRes func(*Resource[string])
	var setShow func(bool)
	var start func(func())
	reader := func(c *Ctx, res *Resource[string]) vdom.Node {
		v, _ := UseResource(c, res)
		return vdom.Text("data="+v, vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		res, sr := UseState(c, ready)
		show, ss := UseState(c, true)
		pending, st := UseTransition(c)
		setRes, setShow, start = sr, ss, st
		var body vdom.Node = vdom.Text("no reader", vdom.HostProps{})
		if show {
			body = vdom.Suspense(vdom.Text("loading", vdom.HostProps{}), FC(reader, res))
		}
		return vdom.Box(vdom.HostProps{},
			vdom.Text(fmt.Sprintf("pending=%v", pending), vdom.HostProps{}),
			body,
		)
	}
	rec.Render(FC0(app))
	settle(t, rec)

	start(func() { setRes(never.res) })
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 2 || got[0] != "pending=true" || got[1] != "data=one" {
		t.Fatalf("setup: %v", got)
	}

	// Urgent update: the reader goes away. The parked transition no longer suspends.
	rec.RunWithUrgentLane(func() { setShow(false) })
	settle(t, rec)
	got := hostTexts(rec.Container())
	if len(got) != 2 || got[0] != "pending=false" || got[1] != "no reader" {
		t.Fatalf("transition stayed parked after the content it waited for was removed: %v, want [pending=false no reader]", got)
	}
}

type testPending[T any] struct {
	res     *Resource[T]
	release chan struct{}
}

func newTestPending[T any](v T) *testPending[T] {
	p := &testPending[T]{release: make(chan struct{})}
	p.res = NewResource(context.Background(), func(context.Context) (T, error) {
		<-p.release
		return v, nil
	})
	return p
}
