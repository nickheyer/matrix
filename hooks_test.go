package matrix_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

type extStore struct {
	mu   sync.Mutex
	val  string
	subs map[int]func()
	seq  int
}

func (s *extStore) Subscribe(fn func()) matrix.Cleanup {
	s.mu.Lock()
	s.seq++
	id := s.seq
	if s.subs == nil {
		s.subs = make(map[int]func())
	}
	s.subs[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.subs, id)
		s.mu.Unlock()
	}
}

func (s *extStore) Set(v string) {
	s.mu.Lock()
	s.val = v
	fns := make([]func(), 0, len(s.subs))
	for _, fn := range s.subs {
		fns = append(fns, fn)
	}
	s.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

func (s *extStore) Get() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.val
}

func resourceChild(c *matrix.Ctx, res *matrix.Resource[string]) matrix.Node {
	val, err := matrix.UseResource(c, res)
	if err != nil {
		return matrix.Text("res-err=" + err.Error())
	}
	return matrix.Text("res=" + val)
}

func TestMatrixAllHooks(t *testing.T) {
	store := &extStore{val: "s0"}
	streamCh := make(chan string, 4)
	resGate := make(chan struct{})
	res := matrix.NewResource(context.Background(), func(_ context.Context) (string, error) {
		<-resGate
		return "res-ok", nil
	})

	var triggerTransition func()
	var setRawInput func(string)
	var layoutEffectRan bool
	var scopedTriggered bool
	var measureRect matrix.Rect
	var appTitle string

	reducer := func(state int, action string) int {
		if action == "inc" {
			return state + 1
		}
		return state
	}

	app := func(c *matrix.Ctx) matrix.Node {
		stateVal, setStateVal := matrix.UseState(c, "v0")
		funcCount, updateFuncCount := matrix.UseStateFunc(c, 1)
		redVal, dispatch := matrix.UseReducer(c, reducer, 10)
		ref := matrix.UseRef(c, "ref-init")
		memoVal := matrix.UseMemo(c, func() string { return "m:" + stateVal }, stateVal)
		cb := matrix.UseCallback(c, func() { dispatch("inc") }, dispatch)
		uid := matrix.UseId(c)
		theme := matrix.UseTheme(c)
		pending, startTransition := matrix.UseTransition(c)
		deferred := matrix.UseDeferredValue(c, stateVal)
		rawIn, setRaw := matrix.UseState(c, "x")
		setRawInput = setRaw
		deb := matrix.UseDebounce(c, rawIn, 50*time.Millisecond)
		th := matrix.UseThrottle(c, rawIn, 50*time.Millisecond)

		ticks, setTicks := matrix.UseStateFunc(c, 0)
		matrix.UseInterval(c, 50*time.Millisecond, func() {
			setTicks(func(p int) int { return p + 1 })
		})
		sp := matrix.UseSpring(c, float64(ticks), matrix.SpringSnappy)
		win := matrix.UseWindowSize(c)
		isWide := matrix.UseMediaQuery(c, matrix.MediaQuery{MinWidth: 50, Orientation: matrix.OrientationLandscape})
		focus := matrix.UseFocus(c, matrix.FocusOpts{ID: "hook-focus", AutoFocus: true})
		clip := matrix.UseClipboard(c)
		onMeasure, mRect := matrix.UseMeasure(c)
		measureRect = mRect

		asyncSt := matrix.UseAsync(c, func(_ context.Context) (string, error) {
			return "async-done", nil
		}, matrix.OnMount)
		streamVal, streamOK := matrix.UseStream(c, streamCh)
		extVal := matrix.UseSyncExternalStore(c, store.Subscribe, store.Get)
		extEqVal := matrix.UseSyncExternalStoreWithEqual(c, store.Subscribe, store.Get, func(a, b string) bool { return a == b })
		appH := matrix.UseApp(c)

		matrix.UseEffect(c, func() matrix.Cleanup {
			ref.Current = "ref-mounted"
			appH.SetTitle("HooksTitle")
			appTitle = "HooksTitle"
			return func() {}
		}, matrix.OnMount)

		matrix.UseLayoutEffect(c, func() matrix.Cleanup {
			layoutEffectRan = true
			return nil
		}, matrix.OnMount)

		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Matches("ctrl+u") {
				setStateVal("v1")
				updateFuncCount(func(n int) int { return n + 1 })
				cb()
				clip.Copy("clip-hello")
			}
		})
		matrix.UseScopedKey(c, "hook-focus", false, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Matches("ctrl+y") {
				scopedTriggered = true
			}
		})

		triggerTransition = func() {
			startTransition(func() {
				setStateVal("v2")
			})
		}

		return matrix.Col(
			matrix.HostProps{
				TestID:   "measure-box",
				OnLayout: onMeasure,
				Style:    style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			},
			matrix.TextProps("focus-target", matrix.HostProps{FocusID: focus.ID, Focusable: true}),
			matrix.Text(fmt.Sprintf("id=%s th=%s red=%d fn=%d pending=%v", uid, theme.Name, redVal, funcCount, pending)),
			matrix.Text(fmt.Sprintf("memo=%s def=%s deb=%s thr=%s sp=%.0f", memoVal, deferred, deb, th, sp)),
			matrix.Text(fmt.Sprintf("win=%dx%d wide=%v async=%s/%v stream=%s/%v", win.W, win.H, isWide, asyncSt.Data, asyncSt.Loading, streamVal, streamOK)),
			matrix.Text(fmt.Sprintf("ext=%s/%s ticks=%d clip=%s", extVal, extEqVal, ticks, clip.Text)),
			matrix.Suspense(matrix.Text("res=pending"), matrix.FC(resourceChild, res)),
		)
	}

	h, err := harness.New(app, 80, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !layoutEffectRan || appTitle != "HooksTitle" {
		t.Fatalf("expected UseLayoutEffect and UseEffect to run")
	}
	if measureRect.W != 80 || measureRect.H != 20 {
		t.Fatalf("expected UseMeasure rect 80x20, got %+v", measureRect)
	}
	if !h.Contains("win=80x20 wide=true") || !h.Contains("res=pending") {
		t.Fatalf("missing initial hook outputs:\n%s", h.ScreenText())
	}

	// Send key events for UseKey and UseScopedKey.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'u', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'y', Mod: term.ModCtrl})
	if !scopedTriggered || !h.Contains("red=11 fn=2") || !h.Contains("memo=m:v1 def=v1") || h.Clipboard() != "clip-hello" {
		t.Fatalf("expected UseKey/UseScopedKey/UseReducer/UseCallback/UseClipboard updates, scoped=%v clip=%q:\n%s",
			scopedTriggered, h.Clipboard(), h.ScreenText())
	}

	// Trigger transition, debounce/throttle, interval, stream, external store, and Suspense resource.
	triggerTransition()
	setRawInput("xy")
	store.Set("s1")
	streamCh <- "msg1"
	close(resGate)
	h.AdvanceClock(100 * time.Millisecond)

	ok := h.WaitFor(time.Second, func() bool {
		return h.Contains("async=async-done/false") &&
			h.Contains("stream=msg1/true") &&
			h.Contains("ext=s1/s1") &&
			h.Contains("res=res-ok") &&
			h.Contains("deb=xy thr=xy")
	})
	if !ok {
		t.Fatalf("timed out waiting for async/stream/resource/store hooks:\n%s", h.ScreenText())
	}
}

// State of an interface type may hold nil: it is the zero value of the type, not a missing one.
func TestStateHooksAcceptNilInterfaceValues(t *testing.T) {
	var set func(error)
	var dispatch func(error)
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		st, s := matrix.UseState[error](c, nil)
		red, d := matrix.UseReducer(c, func(_ error, next error) error { return next }, error(nil))
		set, dispatch = s, d
		txt := "state=nil"
		if st != nil {
			txt = "state=" + st.Error()
		}
		if red != nil {
			txt += " reduced=" + red.Error()
		}
		return matrix.Text(txt, style.Style{})
	}, 40, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Flush()
	if !h.Contains("state=nil") {
		t.Fatalf("mount with nil interface state:\n%s", h.ScreenText())
	}
	set(fmt.Errorf("boom"))
	dispatch(fmt.Errorf("red"))
	h.Flush()
	if !h.Contains("state=boom reduced=red") {
		t.Fatalf("non-nil state:\n%s", h.ScreenText())
	}
	set(nil)
	dispatch(nil)
	h.Flush()
	if !h.Contains("state=nil") || h.Contains("reduced") {
		t.Fatalf("back to nil state:\n%s", h.ScreenText())
	}
}
