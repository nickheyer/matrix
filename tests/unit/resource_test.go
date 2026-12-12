package matrix_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestNewResourceWithANilLoaderIsReadyWithAnError(t *testing.T) {
	r := ui.NewResource[int](context.Background(), nil)
	data, err, ready := r.Read()
	if !ready || data != 0 || err == nil || err.Error() != "matrix: NewResource called with a nil loader" {
		t.Fatalf("Read() = (%d, %v, %v), want (0, the nil-loader error, true)", data, err, ready)
	}
}

func TestNewResourceTurnsALoaderPanicIntoAnError(t *testing.T) {
	boom := errors.New("boom")
	for _, tc := range []struct {
		name    string
		value   any
		wantMsg string
	}{
		{"panic with an error", boom, "matrix: Resource loader panicked: boom"},
		{"panic with another value", "plain", "matrix: Resource loader panicked: plain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ui.NewResource(context.Background(), func(context.Context) (int, error) { panic(tc.value) })
			data, err := resourceAwait(t, r)
			if data != 0 || err == nil || err.Error() != tc.wantMsg {
				t.Fatalf("resolved with (%d, %v), want (0, %q)", data, err, tc.wantMsg)
			}
			if wrapped, ok := tc.value.(error); ok && !errors.Is(err, wrapped) {
				t.Fatalf("the resource error %v does not wrap the panic value %v", err, wrapped)
			}
		})
	}
}

func TestResourceReadReportsNotReadyUntilTheLoaderReturns(t *testing.T) {
	gate := make(chan struct{})
	r := ui.NewResource(context.Background(), func(context.Context) (string, error) {
		<-gate
		return "data", nil
	})
	if data, err, ready := r.Read(); ready || data != "" || err != nil {
		t.Fatalf("Read() while loading = (%q, %v, %v), want (\"\", nil, false)", data, err, ready)
	}
	close(gate)
	if data, err := resourceAwait(t, r); data != "data" || err != nil {
		t.Fatalf("resolved with (%q, %v), want (data, nil)", data, err)
	}
}

func TestResourceLoaderSeesItsContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	r := ui.NewResource(ctx, func(ctx context.Context) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	})
	<-started
	if _, _, ready := r.Read(); ready {
		t.Fatal("the resource was ready before its context was canceled")
	}
	cancel()
	if _, err := resourceAwait(t, r); !errors.Is(err, context.Canceled) {
		t.Fatalf("resolved with error %v, want context.Canceled", err)
	}
}

func TestNewResourceGivesTheLoaderABackgroundContextForANilOne(t *testing.T) {
	var none context.Context
	r := ui.NewResource(none, func(ctx context.Context) (string, error) {
		return fmt.Sprintf("err=%v deadline-free=%v", ctx.Err(), ctx.Done() == nil), nil
	})
	if data, err := resourceAwait(t, r); data != "err=<nil> deadline-free=true" || err != nil {
		t.Fatalf("resolved with (%q, %v), want the loader to see a live, never-canceled context", data, err)
	}
}

func TestUseSuspendsOnAPendingResourceUntilItLoads(t *testing.T) {
	gate := make(chan struct{})
	res := ui.NewResource(context.Background(), func(context.Context) (string, error) {
		<-gate
		return "loaded", nil
	})
	loader := ui.Component0(func(c *ui.Ctx) ui.Node { return ui.Text(ui.Use(c, res)) })
	h := utils.Render(t, ui.Suspense(ui.Text("loading"), loader()))
	if got := resourceVisibleLines(h); !slices.Equal(got, []string{"loading"}) {
		t.Fatalf("while pending the screen shows %q, want only the fallback", got)
	}
	close(gate)
	h.WaitFor(func() bool { return h.Contains("loaded") }, 0)
	if got := resourceVisibleLines(h); !slices.Equal(got, []string{"loaded"}) {
		t.Fatalf("after loading the screen shows %q, want only the data", got)
	}
}

func TestUseReadsAContextAndMayBeCalledConditionally(t *testing.T) {
	number := ui.CreateContext(1)
	var setFlag func(bool)
	reader := ui.Component0(func(c *ui.Ctx) ui.Node {
		flag, set := ui.UseState(c, false)
		setFlag = set
		label := "ctx off"
		if flag {
			label = fmt.Sprintf("ctx=%d", ui.Use(c, number))
		}
		after, _ := ui.UseState(c, "kept")
		return ui.Text(label + " " + after)
	})
	h := utils.Render(t, ui.ErrorBoundary(ui.ErrorBoundaryProps{
		Fallback: func(err error, _ string, _ func()) ui.Node { return ui.Text("error: " + err.Error()) },
	}, number.Provider(42, reader())))
	h.ExpectText("ctx off kept")
	setFlag(true)
	h.Flush()
	h.ExpectText("ctx=42 kept")
	setFlag(false)
	h.Flush()
	h.ExpectText("ctx off kept")
}

func TestUseOnAFailedResourcePanicsToTheErrorBoundary(t *testing.T) {
	boom := errors.New("boom")
	res := ui.NewResource(context.Background(), func(context.Context) (string, error) { return "", boom })
	reader := ui.Component0(func(c *ui.Ctx) ui.Node { return ui.Text("data=" + ui.Use(c, res)) })
	var caught error
	h := utils.Render(t, ui.ErrorBoundary(ui.ErrorBoundaryProps{
		Fallback: func(err error, _ string, _ func()) ui.Node {
			caught = err
			return ui.Text("caught:" + err.Error())
		},
	}, ui.Suspense(ui.Text("loading"), reader())))
	h.WaitFor(func() bool { return h.Contains("caught:boom") }, 0)
	if !errors.Is(caught, boom) {
		t.Fatalf("error boundary caught %v, want the loader's error", caught)
	}
}

func TestUseResourceReturnsTheErrorInsteadOfPanicking(t *testing.T) {
	res := ui.NewResource(context.Background(), func(context.Context) (string, error) { return "partial", errors.New("boom") })
	reader := ui.Component0(func(c *ui.Ctx) ui.Node {
		v, err := ui.UseResource(c, res)
		return ui.Textf(ui.Style{}, "data=%s err=%v", v, err)
	})
	h := utils.Render(t, ui.ErrorBoundary(ui.ErrorBoundaryProps{
		Fallback: func(error, string, func()) ui.Node { return ui.Text("boundary caught it") },
	}, ui.Suspense(ui.Text("loading"), reader())))
	h.WaitFor(func() bool { return h.Contains("err=boom") }, 0)
	if got := resourceVisibleLines(h); !slices.Equal(got, []string{"data=partial err=boom"}) {
		t.Fatalf("screen shows %q, want the data and error rendered by the component", got)
	}
}

func TestUseWithANilReadablePanicsToTheErrorBoundary(t *testing.T) {
	var caught error
	reader := ui.Component0(func(c *ui.Ctx) ui.Node {
		return ui.Textf(ui.Style{}, "%d", ui.Use[int](c, nil))
	})
	utils.Render(t, ui.ErrorBoundary(ui.ErrorBoundaryProps{
		Fallback: func(err error, _ string, _ func()) ui.Node { caught = err; return ui.Text("caught") },
	}, reader()))
	if caught == nil || caught.Error() != "matrix: Use: nil Readable" {
		t.Fatalf("error boundary caught %v, want the nil Readable error", caught)
	}
}

func TestResourceThatLoadsWhileItsReaderIsSuspendingStillWakesIt(t *testing.T) {
	gate := make(chan struct{})
	res := ui.NewResource(context.Background(), func(context.Context) (string, error) {
		<-gate
		return "loaded", nil
	})
	var once sync.Once
	reader := ui.Component0(func(c *ui.Ctx) ui.Node {
		// Deferred calls run as Use abandons the render: after it found the resource pending and
		// before anything can wait for it.
		defer once.Do(func() {
			close(gate)
			resourceAwait(t, res)
		})
		return ui.Text(ui.Use(c, res))
	})
	h := utils.Render(t, ui.Suspense(ui.Text("loading"), reader()))
	h.WaitFor(func() bool { return h.Contains("loaded") }, 0)
}

func TestOneResourceWakesEverySuspenseBoundaryReadingIt(t *testing.T) {
	gate := make(chan struct{})
	res := ui.NewResource(context.Background(), func(context.Context) (string, error) {
		<-gate
		return "done", nil
	})
	reader := ui.Component(func(c *ui.Ctx, name string) ui.Node { return ui.Text(name + "=" + ui.Use(c, res)) })
	h := utils.Render(t, ui.Col(ui.Props{},
		ui.Suspense(ui.Text("loading a"), reader("a")),
		ui.Suspense(ui.Text("loading b"), reader("b")),
	))
	close(gate)
	h.WaitFor(func() bool { return h.Contains("a=done") && h.Contains("b=done") }, 0)
}

func TestResourceKeepsLoadingAfterItsReaderUnmounts(t *testing.T) {
	gate := make(chan struct{})
	res := ui.NewResource(context.Background(), func(context.Context) (string, error) {
		<-gate
		return "done", nil
	})
	reader := ui.Component0(func(c *ui.Ctx) ui.Node { return ui.Text("data=" + ui.Use(c, res)) })
	var setShown func(bool)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		shown, set := ui.UseState(c, true)
		setShown = set
		if !shown {
			return ui.Text("reader unmounted")
		}
		return ui.Suspense(ui.Text("loading"), reader())
	})
	h := utils.Render(t, app())
	setShown(false)
	h.Flush()
	close(gate)
	resourceAwait(t, res)
	setShown(true)
	h.Flush()
	h.ExpectText("data=done")
}

// A suspended reader subscribes once per render attempt under a key that is the same on every
// attempt (its Suspense boundary, or the component itself without one), so resolving wakes one
// listener, which schedules one update, which renders the reader once.
func TestResolvingAResourceRendersItsReaderOnceAfterManySuspendedAttempts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		boundary bool
	}{{"under Suspense", true}, {"without a boundary", false}} {
		t.Run(tc.name, func(t *testing.T) {
			gate := make(chan struct{})
			res := ui.NewResource(context.Background(), func(context.Context) (string, error) {
				<-gate
				return "ok", nil
			})
			renders := 0
			reader := ui.Component(func(c *ui.Ctx, _ int) ui.Node {
				renders++
				v, _ := ui.UseResource(c, res)
				return ui.Text("data=" + v)
			})
			var bump func(func(int) int)
			app := ui.Component0(func(c *ui.Ctx) ui.Node {
				n, b := ui.UseStateFunc(c, 0)
				bump = b
				if tc.boundary {
					return ui.Suspense(ui.Text("loading"), reader(n))
				}
				return ui.Col(ui.Props{}, reader(n))
			})
			h := utils.Render(t, app())
			for range 50 {
				bump(func(n int) int { return n + 1 })
				h.Flush()
			}
			if renders != 51 {
				t.Fatalf("the reader rendered %d times while pending, want 51 suspended attempts", renders)
			}

			close(gate)
			h.WaitFor(func() bool { return h.Contains("data=ok") }, 0)
			h.Flush()
			if got := renders - 51; got != 1 {
				t.Fatalf("resolving the resource rendered the reader %d times, want 1", got)
			}
			if got := resourceVisibleLines(h); !slices.Equal(got, []string{"data=ok"}) {
				t.Fatalf("screen shows %q, want only the data", got)
			}
		})
	}
}

func TestSuspendedTransitionIsRetriedAfterAnUrgentUpdateRemovesWhatItWaitedFor(t *testing.T) {
	ready := ui.NewResource(context.Background(), func(context.Context) (string, error) { return "one", nil })
	resourceAwait(t, ready)
	gate := make(chan struct{})
	t.Cleanup(func() { close(gate) })
	never := ui.NewResource(context.Background(), func(context.Context) (string, error) {
		<-gate
		return "never shown", nil
	})

	var setRes func(*ui.Resource[string])
	var setShown func(bool)
	var start func(func())
	reader := ui.Component(func(c *ui.Ctx, res *ui.Resource[string]) ui.Node {
		v, _ := ui.UseResource(c, res)
		return ui.Text("data=" + v)
	})
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		res, sr := ui.UseState(c, ready)
		shown, ss := ui.UseState(c, true)
		pending, st := ui.UseTransition(c)
		setRes, setShown, start = sr, ss, st
		body := ui.Node(ui.Text("no reader"))
		if shown {
			body = ui.Suspense(ui.Text("loading"), reader(res))
		}
		return ui.Col(ui.Props{}, ui.Textf(ui.Style{}, "pending=%v", pending), body)
	})
	h := utils.Render(t, app())

	start(func() { setRes(never) })
	h.Flush()
	if got, want := resourceVisibleLines(h), []string{"pending=true", "data=one"}; !slices.Equal(got, want) {
		t.Fatalf("while the transition waits: screen %q, want %q", got, want)
	}

	h.Root().FlushSync(func() { setShown(false) })
	if got, want := resourceVisibleLines(h), []string{"pending=false", "no reader"}; !slices.Equal(got, want) {
		t.Fatalf("the transition stayed parked after the content it waited for was removed: screen %q, want %q", got, want)
	}
}

// resourceAwait polls r until its loader has returned, failing the test after five seconds.
func resourceAwait[T any](t *testing.T, r *ui.Resource[T]) (T, error) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if data, err, ready := r.Read(); ready {
			return data, err
		}
		if time.Now().After(deadline) {
			t.Fatal("the resource never resolved")
		}
		time.Sleep(time.Millisecond)
	}
}

// resourceVisibleLines returns the screen's non-blank lines with trailing padding removed.
func resourceVisibleLines(h *utils.Harness) []string {
	var lines []string
	for line := range strings.SplitSeq(h.PlainText(), "\n") {
		if line = strings.TrimRight(line, " "); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}
