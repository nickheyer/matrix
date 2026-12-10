package fiber

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/anim"
	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/internal/vdom"
)

type fullMockServices struct {
	*mockServices
	focusMu     sync.Mutex
	focusOrder  []string
	activeFocus string
	movedDirs   []FocusDirection
	keySubs     []struct {
		scope  string
		global bool
		fn     func(*layout.SyntheticKeyEvent)
	}
	animFns []func(time.Duration) bool
}

func newFullMockServices(clk Clock, w, h int) *fullMockServices {
	return &fullMockServices{
		mockServices: newMockServices(clk, w, h),
	}
}

func (f *fullMockServices) RegisterFocus(id string, autoFocus bool) (bool, func(), Cleanup) {
	f.focusMu.Lock()
	found := false
	for _, existing := range f.focusOrder {
		if existing == id {
			found = true
			break
		}
	}
	if !found {
		f.focusOrder = append(f.focusOrder, id)
	}
	if autoFocus && f.activeFocus == "" {
		f.activeFocus = id
	}
	focused := f.activeFocus == id
	f.focusMu.Unlock()

	return focused, func() { f.SetFocus(id) }, func() {
		f.focusMu.Lock()
		out := f.focusOrder[:0]
		for _, existing := range f.focusOrder {
			if existing != id {
				out = append(out, existing)
			}
		}
		f.focusOrder = out
		if f.activeFocus == id {
			f.activeFocus = ""
		}
		f.focusMu.Unlock()
	}
}

func (f *fullMockServices) ActiveFocusID() string {
	f.focusMu.Lock()
	defer f.focusMu.Unlock()
	return f.activeFocus
}

func (f *fullMockServices) SetFocus(id string) {
	f.focusMu.Lock()
	f.activeFocus = id
	f.focusMu.Unlock()
}

func (f *fullMockServices) MoveFocus(dir FocusDirection) bool {
	f.focusMu.Lock()
	f.movedDirs = append(f.movedDirs, dir)
	f.focusMu.Unlock()
	return true
}

func (f *fullMockServices) FocusOrder() []string {
	f.focusMu.Lock()
	defer f.focusMu.Unlock()
	cp := make([]string, len(f.focusOrder))
	copy(cp, f.focusOrder)
	return cp
}

func (f *fullMockServices) SubscribeKey(scopeID string, global bool, fn func(*layout.SyntheticKeyEvent)) Cleanup {
	f.focusMu.Lock()
	idx := len(f.keySubs)
	f.keySubs = append(f.keySubs, struct {
		scope  string
		global bool
		fn     func(*layout.SyntheticKeyEvent)
	}{scope: scopeID, global: global, fn: fn})
	f.focusMu.Unlock()
	return func() {
		f.focusMu.Lock()
		if idx < len(f.keySubs) {
			f.keySubs[idx].fn = nil
		}
		f.focusMu.Unlock()
	}
}

func (f *fullMockServices) emitKey(scopeID string, k term.KeyEvent) {
	f.focusMu.Lock()
	subs := append([]struct {
		scope  string
		global bool
		fn     func(*layout.SyntheticKeyEvent)
	}(nil), f.keySubs...)
	f.focusMu.Unlock()
	ev := &layout.SyntheticKeyEvent{KeyEvent: k}
	for _, s := range subs {
		if s.fn != nil && (s.global || s.scope == scopeID) {
			s.fn(ev)
		}
	}
}

func (f *fullMockServices) RegisterAnimation(fn func(time.Duration) bool) Cleanup {
	f.focusMu.Lock()
	f.animFns = append(f.animFns, fn)
	idx := len(f.animFns) - 1
	f.focusMu.Unlock()
	return func() {
		f.focusMu.Lock()
		if idx < len(f.animFns) {
			f.animFns[idx] = nil
		}
		f.focusMu.Unlock()
	}
}

func (f *fullMockServices) stepAnimations(dt time.Duration) {
	f.focusMu.Lock()
	fns := append([]func(time.Duration) bool(nil), f.animFns...)
	f.focusMu.Unlock()
	for i, fn := range fns {
		if fn != nil && !fn(dt) {
			f.focusMu.Lock()
			f.animFns[i] = nil
			f.focusMu.Unlock()
		}
	}
}

func waitCondition(t *testing.T, r *Reconciler, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		flushAll(r)
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func TestUseStreamAndUseAsyncLifecycle(t *testing.T) {
	clk := NewFakeClock(time.Time{})
	svc := newFullMockServices(clk, 80, 24)
	r := NewReconciler(nil, svc)

	ch1 := make(chan string, 16)
	ch2 := make(chan string, 16)
	var curStream string
	var curStreamOK bool
	var curAsync AsyncState[int]
	var setDep func(int)
	var setCh func(chan string)

	app := func(c *Ctx) vdom.Node {
		dep, sd := UseState(c, 1)
		ch, sc := UseState(c, ch1)
		setDep = sd
		setCh = sc

		val, ok := UseStream(c, ch, dep)
		curStream = val
		curStreamOK = ok

		curAsync = UseAsync(c, func(ctx context.Context) (int, error) {
			if dep == 2 {
				return 0, errors.New("async-fail")
			}
			return dep * 100, nil
		}, dep)
		return vdom.Text(fmt.Sprintf("%s:%d:%v", val, curAsync.Data, curAsync.Err), vdom.HostProps{})
	}

	r.Render(FC0(app))
	waitCondition(t, r, func() bool { return !curAsync.Loading && curAsync.Data == 100 })

	// Burst on ch1 coalesces to last item ("d")
	ch1 <- "a"
	ch1 <- "b"
	ch1 <- "c"
	ch1 <- "d"
	waitCondition(t, r, func() bool { return curStreamOK && curStream == "d" })

	// Close ch1 and swap to ch2 + change dep -> error path in UseAsync
	close(ch1)
	setCh(ch2)
	setDep(2)
	waitCondition(t, r, func() bool { return !curAsync.Loading && curAsync.Err != nil && curAsync.Err.Error() == "async-fail" })

	// Nil channel path + Reload
	setCh(nil)
	setDep(3)
	waitCondition(t, r, func() bool { return !curAsync.Loading && curAsync.Data == 300 })
	curAsync.Reload()
	waitCondition(t, r, func() bool { return !curAsync.Loading && curAsync.Data == 300 })

	// Also verify UseAsync/UseStream fallback when Services == nil
	rNoSvc := NewReconciler(nil, nil)
	chNoSvc := make(chan int, 4)
	var gotVal int
	var gotAsync AsyncState[string]
	noSvcApp := func(c *Ctx) vdom.Node {
		v, _ := UseStream(c, chNoSvc)
		gotVal = v
		gotAsync = UseAsync(c, func(context.Context) (string, error) { return "ok", nil })
		return vdom.Text("nosvc", vdom.HostProps{})
	}
	rNoSvc.Render(FC0(noSvcApp))
	chNoSvc <- 77
	chNoSvc <- 88
	close(chNoSvc)
	waitCondition(t, rNoSvc, func() bool { return gotVal == 88 && !gotAsync.Loading && gotAsync.Data == "ok" })
	rNoSvc.Unmount()
	r.Unmount()
}

func TestUseFocusActivityHiddenAndVisible(t *testing.T) {
	clk := NewFakeClock(time.Time{})
	svc := newFullMockServices(clk, 80, 24)
	r := NewReconciler(nil, svc)

	var hiddenHandle, visibleHandle FocusHandle
	focusChild := func(c *Ctx, id string) vdom.Node {
		h := UseFocus(c, FocusOpts{ID: id, AutoFocus: id == "vis-btn"})
		if id == "hid-btn" {
			hiddenHandle = h
		} else {
			visibleHandle = h
		}
		return vdom.Text(id, vdom.HostProps{FocusID: h.ID, Focusable: true})
	}

	var setShowHidden func(bool)
	app := func(c *Ctx) vdom.Node {
		showHidden, ss := UseState(c, false)
		setShowHidden = ss
		modeH := vdom.ActivityHidden
		if showHidden {
			modeH = vdom.ActivityVisible
		}
		return vdom.Box(vdom.HostProps{},
			vdom.Activity(vdom.ActivityVisible, FC(focusChild, "vis-btn")).WithKey("v"),
			vdom.Activity(modeH, FC(focusChild, "hid-btn")).WithKey("h"),
		)
	}

	r.Render(FC0(app))
	flushAll(r)
	// Also flush any pending OffscreenLane work for the initially-hidden Activity!
	for r.HasPendingWork() {
		flushAll(r)
	}

	order := svc.FocusOrder()
	if len(order) != 1 || order[0] != "vis-btn" {
		t.Fatalf("hidden Activity MUST NOT register in FocusManager.order; got order=%v", order)
	}
	if !visibleHandle.Focused {
		t.Fatal("expected vis-btn to be AutoFocused")
	}
	if hiddenHandle.ID != "hid-btn" || hiddenHandle.Focused {
		t.Fatalf("unexpected hidden FocusHandle: %+v", hiddenHandle)
	}

	// Programmatic Focus & Move from handles
	hiddenHandle.Focus()
	if svc.ActiveFocusID() != "hid-btn" {
		t.Fatalf("expected activeFocus=hid-btn, got %q", svc.ActiveFocusID())
	}
	if !visibleHandle.Move(FocusDown) {
		t.Fatal("expected MoveFocus to return true")
	}

	// Reveal hidden Activity -> hid-btn layout effect mounts & registers in FocusOrder!
	setShowHidden(true)
	flushAll(r)
	order2 := svc.FocusOrder()
	if len(order2) != 2 {
		t.Fatalf("expected both focusables registered when revealed, got %v", order2)
	}

	// Hide again -> hid-btn cleanup unregisters from FocusOrder!
	setShowHidden(false)
	flushAll(r)
	order3 := svc.FocusOrder()
	if len(order3) != 1 || order3[0] != "vis-btn" {
		t.Fatalf("expected hid-btn unregistered on Activity hide, got %v", order3)
	}

	// Auto-generated ID when FocusOpts.ID == "" and Services == nil fallback
	rNil := NewReconciler(nil, nil)
	var autoH FocusHandle
	nilComp := func(c *Ctx) vdom.Node {
		autoH = UseFocus(c, FocusOpts{})
		return vdom.Text("x", vdom.HostProps{})
	}
	rNil.Render(FC0(nilComp))
	flushAll(rNil)
	if autoH.ID == "" || autoH.Move(FocusUp) {
		t.Fatalf("unexpected UseFocus with nil services: %+v", autoH)
	}
	autoH.Focus()
	r.Unmount()
}

func TestHooksSpringWindowSizeScopedKeyTransitionDeferredMeasureThemeReducerCallback(t *testing.T) {
	clk := NewFakeClock(time.Time{})
	svc := newFullMockServices(clk, 100, 40)
	r := NewReconciler(nil, svc)

	type reducerAct int
	const (
		actInc reducerAct = iota + 1
	)
	reducer := func(s int, a reducerAct) int {
		if a == actInc {
			return s + 5
		}
		return s
	}

	var (
		gotSize     term.Rect
		gotSpring   float64
		setTarget   func(float64)
		gotPending  bool
		startTrans  func(func())
		setUrgent   func(string)
		gotDeferred string
		gotMeasured term.Rect
		onLayoutFn  func(term.Rect)
		gotTheme    *style.Theme
		gotCount    int
		dispatch    func(reducerAct)
		gotCB       func() int
		globalKeys  int
		scopedKeys  int
		gotApp      AppHandle
	)

	themeKey := ThemeContext
	_ = themeKey

	comp := func(c *Ctx) vdom.Node {
		gotSize = UseWindowSize(c)
		target, st := UseState(c, 0.0)
		setTarget = st
		gotSpring = UseSpring(c, target, anim.SpringSnappy)

		gotPending, startTrans = UseTransition(c)
		urg, su := UseState(c, "init")
		setUrgent = su
		gotDeferred = UseDeferredValue(c, urg)

		onLayoutFn, gotMeasured = UseMeasure(c)
		gotTheme = UseTheme(c)
		gotCount, dispatch = UseReducer(c, reducer, 10)
		gotCB = UseCallback(c, func() int { return gotCount * 2 }, gotCount)

		UseKey(c, func(ev *layout.SyntheticKeyEvent) {
			globalKeys++
		})
		UseScopedKey(c, "box-1", false, func(ev *layout.SyntheticKeyEvent) {
			scopedKeys++
		})
		gotApp = UseApp(c)
		return vdom.Box(vdom.HostProps{OnLayout: onLayoutFn}, vdom.Text(gotDeferred, vdom.HostProps{}))
	}

	r.Render(vdom.Provider(ThemeContext, (*style.Theme)(nil), FC0(comp)))
	flushAll(r)

	if gotSize != (term.Rect{W: 100, H: 40}) {
		t.Fatalf("initial UseWindowSize = %+v", gotSize)
	}
	if gotTheme != &style.TokyoNight {
		t.Fatalf("expected UseTheme nil fallback to TokyoNight, got %+v", gotTheme)
	}
	if gotCB() != 20 {
		t.Fatalf("UseCallback returned %d, want 20", gotCB())
	}

	// Window size subscription update
	svc.setSize(120, 50)
	flushAll(r)
	if gotSize != (term.Rect{W: 120, H: 50}) {
		t.Fatalf("updated UseWindowSize = %+v", gotSize)
	}

	// Spring animation
	setTarget(100.0)
	flushAll(r)
	for i := 0; i < 100; i++ {
		svc.stepAnimations(16 * time.Millisecond)
		flushAll(r)
	}
	if gotSpring < 99.0 {
		t.Fatalf("expected UseSpring to approach 100, got %f", gotSpring)
	}

	// Scoped + global keys
	svc.emitKey("box-1", term.KeyEvent{Key: term.KeyEnter})
	svc.emitKey("other", term.KeyEvent{Key: term.KeyEnter})
	if globalKeys != 2 || scopedKeys != 1 {
		t.Fatalf("expected globalKeys=2 scopedKeys=1, got %d, %d", globalKeys, scopedKeys)
	}

	// Reducer & UseTransition & UseDeferredValue
	dispatch(actInc)
	startTrans(func() {
		setUrgent("deferred-next")
	})
	_ = gotPending
	flushAll(r)
	if gotCount != 15 || gotDeferred != "deferred-next" {
		t.Fatalf("expected gotCount=15 gotDeferred=deferred-next, got %d %q", gotCount, gotDeferred)
	}

	// UseMeasure deduplication + update
	onLayoutFn(term.Rect{X: 1, Y: 2, W: 30, H: 10})
	onLayoutFn(term.Rect{X: 1, Y: 2, W: 30, H: 10})
	flushAll(r)
	if gotMeasured != (term.Rect{X: 1, Y: 2, W: 30, H: 10}) {
		t.Fatalf("UseMeasure = %+v", gotMeasured)
	}

	// UseApp handles (with services != nil)
	gotApp.SetTitle("T")
	gotApp.SetTheme(&style.Nord)
	if gotApp.Theme() != &style.Nord {
		t.Fatal("UseApp SetTheme/Theme failed")
	}
	gotApp.ToggleDevTools()
	_ = gotApp.Capabilities()
	if !gotApp.MoveFocus(FocusRight) {
		t.Fatal("UseApp MoveFocus failed")
	}
	gotApp.Quit()

	// UseThrottle with interval <= 0
	rZero := NewReconciler(nil, newFullMockServices(clk, 80, 24))
	var thVal string
	var setTh func(string)
	thComp := func(c *Ctx) vdom.Node {
		v, sv := UseState(c, "x")
		setTh = sv
		thVal = UseThrottle(c, v, 0)
		return vdom.Text(thVal, vdom.HostProps{})
	}
	rZero.Render(FC0(thComp))
	flushAll(rZero)
	setTh("y")
	flushAll(rZero)
	if thVal != "y" {
		t.Fatalf("UseThrottle(interval<=0) = %q, want 'y'", thVal)
	}

	// UseApp & UseWindowSize & UseScopedKey with nil services
	var nilCtx *Ctx
	if nilCtx.Services() != nil {
		t.Fatal("expected nil Ctx.Services() to be nil")
	}
	rNil := NewReconciler(nil, nil)
	var nilApp AppHandle
	var nilWS term.Rect
	rNil.Render(FC0(func(c *Ctx) vdom.Node {
		nilWS = UseWindowSize(c)
		UseScopedKey(c, "", true, nil)
		nilApp = UseApp(c)
		return vdom.Text("ok", vdom.HostProps{})
	}))
	flushAll(rNil)
	nilApp.Quit()
	nilApp.SetTheme(&style.Nord)
	_ = nilApp.Theme()
	nilApp.SetTitle("x")
	nilApp.ToggleDevTools()
	_ = nilApp.Capabilities()
	if nilApp.MoveFocus(FocusLeft) || nilWS != (term.Rect{W: 80, H: 24}) {
		t.Fatal("unexpected nil-services AppHandle/WindowSize behavior")
	}

	r.Unmount()
}

func TestRealClockFormattingLanesPositionChangedAndReconcilerEdges(t *testing.T) {
	// RealClock AfterFunc & Every
	rc := RealClock()
	if rc.Now().IsZero() {
		t.Fatal("RealClock.Now() should not be zero")
	}
	rc.AfterFunc(0, nil)()
	stopNeg := rc.AfterFunc(-time.Millisecond, func() {})
	stopNeg()
	fired := make(chan struct{}, 1)
	stopAfter := rc.AfterFunc(5*time.Millisecond, func() {
		select {
		case fired <- struct{}{}:
		default:
		}
	})
	<-fired
	stopAfter()

	rc.Every(0, nil)()
	var ticks atomic.Int32
	stopEvery := rc.Every(5*time.Millisecond, func() {
		ticks.Add(1)
	})
	deadline := time.Now().Add(500 * time.Millisecond)
	for ticks.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	stopEvery()
	if ticks.Load() < 2 {
		t.Fatalf("RealClock.Every expected >=2 ticks, got %d", ticks.Load())
	}

	// FakeClock NextDeadline & nil/negative edges
	fc := NewFakeClock(time.Time{})
	fc.Advance(-time.Second)
	fc.AfterFunc(-time.Millisecond, nil)()
	fc.Every(0, nil)()
	if _, ok := fc.NextDeadline(); ok {
		t.Fatal("empty FakeClock should have no NextDeadline")
	}
	fc.AfterFunc(10*time.Millisecond, func() {})
	if dl, ok := fc.NextDeadline(); !ok || dl.IsZero() {
		t.Fatal("expected valid NextDeadline")
	}

	// Lanes helpers
	if LaneIndex(NoLanes) != -1 || LaneIndex(TransitionLane1) != 3 {
		t.Fatalf("unexpected LaneIndex")
	}
	for _, l := range []Lanes{SyncLane, InputContinuousLane, DefaultLane, TransitionLane1, IdleLane, OffscreenLane, Lanes(1 << 20)} {
		_ = LaneExpirationTimeout(l)
	}

	// MediaQuery.Matches all branches
	rect := term.Rect{W: 100, H: 40}
	caps := term.Capabilities{ColorProfile: style.ProfileANSI256}
	if (MediaQuery{MinWidth: 120}).Matches(rect, caps) {
		t.Fatal("MinWidth should fail")
	}
	if (MediaQuery{MaxWidth: 80}).Matches(rect, caps) {
		t.Fatal("MaxWidth should fail")
	}
	if (MediaQuery{MinHeight: 50}).Matches(rect, caps) {
		t.Fatal("MinHeight should fail")
	}
	if (MediaQuery{MaxHeight: 20}).Matches(rect, caps) {
		t.Fatal("MaxHeight should fail")
	}
	if (MediaQuery{Orientation: OrientationPortrait}).Matches(rect, caps) {
		t.Fatal("OrientationPortrait should fail for 100x40")
	}
	if (MediaQuery{Orientation: OrientationLandscape}).Matches(term.Rect{W: 20, H: 40}, caps) {
		t.Fatal("OrientationLandscape should fail for 20x40")
	}
	if (MediaQuery{RequireColor: true}).Matches(rect, term.Capabilities{ColorProfile: style.ProfileNone}) {
		t.Fatal("RequireColor should fail for ProfileNone")
	}
	if (MediaQuery{RequireTrueColor: true}).Matches(rect, caps) {
		t.Fatal("RequireTrueColor should fail for ProfileANSI256")
	}

	// formatAnyShort, formatHookValue, valuesEqual
	if formatAnyShort(nil) != "<nil>" ||
		formatAnyShort("hi") != `"hi"` ||
		formatAnyShort(true) != "true" ||
		formatAnyShort(false) != "false" ||
		formatAnyShort(42) != "42" ||
		formatAnyShort(func() {}) != "func" ||
		!strings.Contains(formatAnyShort(make([]int, 10)), "len=10") ||
		!strings.Contains(formatAnyShort(map[int]int{1: 1, 2: 2, 3: 3, 4: 4, 5: 5, 6: 6, 7: 7}), "len=7") {
		t.Fatal("formatAnyShort failed expected representations")
	}
	if formatHookValue(nil) != "<nil>" || formatHookValue(&hook{kind: hookRef}) != "ref(<nil>)" {
		t.Fatal("formatHookValue nil edges failed")
	}
	if !valuesEqual(nil, nil) || valuesEqual(nil, 1) || valuesEqual(1, "1") || !valuesEqual([]int{1, 2}, []int{1, 2}) {
		t.Fatal("valuesEqual edge cases failed")
	}
	if SnapshotTree(nil) != nil {
		t.Fatal("SnapshotTree(nil) should be nil")
	}

	// hostPropsOnlyPositionChanged & Layer drag in Reconciler + Portals() + StrictMode + Memo compare + Keyed reordering
	p1 := vdom.HostProps{Style: style.Style{Layer: true, Position: style.PositionAbsolute, Top: style.IntPtr(1), Left: style.IntPtr(2), ZIndex: 5}}
	p2 := vdom.HostProps{Style: style.Style{Layer: true, Position: style.PositionAbsolute, Top: style.IntPtr(10), Left: style.IntPtr(20), ZIndex: 9}}
	p3 := vdom.HostProps{Text: "changed", Style: p2.Style}
	if !hostPropsOnlyPositionChanged(&p1, &p2) || hostPropsOnlyPositionChanged(&p1, &p3) {
		t.Fatal("hostPropsOnlyPositionChanged failed")
	}

	rec := NewReconciler(nil, nil)
	rec.SetStrictMode(true)
	var setPhase func(int)
	memoLeaf := func(c *Ctx, label string) vdom.Node {
		return vdom.Text(label, vdom.HostProps{})
	}
	reconcileApp := func(c *Ctx) vdom.Node {
		phase, sp := UseState(c, 0)
		setPhase = sp
		switch phase {
		case 0:
			return vdom.StrictMode(
				vdom.Box(vdom.HostProps{},
					vdom.Text("k1", vdom.HostProps{}).WithKey("k1"),
					vdom.Text("k2", vdom.HostProps{}).WithKey("k2"),
					vdom.Text("k3", vdom.HostProps{}).WithKey("k3"),
					Memo(memoLeaf, "m1", func(a, b string) bool { return a == b }),
					vdom.Portal(vdom.PortalProps{ZIndex: 200},
						vdom.Box(vdom.HostProps{Style: style.Style{Layer: true, Position: style.PositionAbsolute, Left: style.IntPtr(1), Top: style.IntPtr(1)}}, vdom.Text("win", vdom.HostProps{})),
					),
				),
			)
		case 1:
			// Reorder, replace type on same key k2 (Text -> Box), delete k1, insert k4, move Portal window only!
			return vdom.StrictMode(
				vdom.Box(vdom.HostProps{},
					vdom.Text("k3", vdom.HostProps{}).WithKey("k3"),
					vdom.Box(vdom.HostProps{}).WithKey("k2"),
					vdom.Text("k4", vdom.HostProps{}).WithKey("k4"),
					Memo(memoLeaf, "m1", func(a, b string) bool { return a == b }),
					vdom.Portal(vdom.PortalProps{ZIndex: 250},
						vdom.Box(vdom.HostProps{Style: style.Style{Layer: true, Position: style.PositionAbsolute, Left: style.IntPtr(8), Top: style.IntPtr(4), ZIndex: 2}}, vdom.Text("win", vdom.HostProps{})),
					),
				),
			)
		default:
			// Single element key match with changed type (Box -> Text)
			return vdom.Text("solo", vdom.HostProps{}).WithKey("solo")
		}
	}

	rec.Render(FC0(reconcileApp))
	flushAll(rec)
	if len(rec.Portals()) != 1 || rec.Portals()[0].Style.ZIndex != 200 {
		t.Fatalf("unexpected initial Portals: %+v", rec.Portals())
	}

	setPhase(1)
	flushAll(rec)
	if len(rec.Portals()) != 1 || rec.Portals()[0].Style.ZIndex != 250 {
		t.Fatalf("unexpected updated Portals: %+v", rec.Portals())
	}
	if rec.Snapshot() == nil {
		t.Fatal("Snapshot() returned nil")
	}

	setPhase(2)
	flushAll(rec)
	if len(rec.Portals()) != 0 {
		t.Fatalf("expected 0 Portals after phase 2, got %d", len(rec.Portals()))
	}
	rec.SetStrictMode(false)
	rec.Render(nil)
	flushAll(rec)
	rec.Unmount()
}

func TestConcurrentPassiveEffectFlushAndRerenderUnmountRaceFree(t *testing.T) {
	for iter := 0; iter < 15; iter++ {
		rec := NewReconciler(nil, nil)
		var setTick func(int)
		var mounts, cleanups atomic.Int32
		comp := func(c *Ctx) vdom.Node {
			tick, st := UseState(c, 0)
			setTick = st
			UseEffect(c, func() Cleanup {
				mounts.Add(1)
				return func() { cleanups.Add(1) }
			}, tick)
			return vdom.Text("t", vdom.HostProps{})
		}

		stopCh := make(chan struct{})
		doneFlush := make(chan struct{})
		go func() {
			defer close(doneFlush)
			for {
				select {
				case <-stopCh:
					rec.FlushPassiveEffects()
					return
				default:
					rec.FlushPassiveEffects()
					time.Sleep(100 * time.Microsecond)
				}
			}
		}()

		rec.Render(FC0(comp))
		rec.PerformWork(0)
		for i := 1; i <= 25; i++ {
			setTick(i)
			rec.PerformWork(0)
		}
		close(stopCh)
		<-doneFlush
		rec.Unmount()
		if mounts.Load() != cleanups.Load() {
			t.Fatalf("iter %d: passive effect leak mounts=%d cleanups=%d", iter, mounts.Load(), cleanups.Load())
		}
	}
}

func TestActivityChildDeletionCleanup(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var hidden, showChild bool
	var setHidden func(bool)
	var setShowChild func(bool)
	var mounts, cleanups int

	childComp := func(c *Ctx) vdom.Node {
		UseEffect(c, func() Cleanup {
			mounts++
			return func() { cleanups++ }
		}, OnMount)
		return vdom.Text("child", vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		h, sh := UseState(c, false)
		sc, ssc := UseState(c, true)
		setHidden = sh
		setShowChild = ssc
		hidden = h
		showChild = sc
		mode := vdom.ActivityVisible
		if hidden {
			mode = vdom.ActivityHidden
		}
		var ch vdom.Node
		if showChild {
			ch = FC0(childComp).WithKey("c")
		}
		return vdom.Activity(mode, ch)
	}

	rec.Render(FC0(app))
	flushAll(rec)
	if mounts != 1 || cleanups != 0 {
		t.Fatalf("expected 1 mount / 0 cleanups, got %d / %d", mounts, cleanups)
	}

	// Hide + remove child simultaneously -> cleanup must run cleanly and never leak!
	setHidden(true)
	setShowChild(false)
	flushAll(rec)
	if cleanups != 1 {
		t.Fatalf("expected cleanup on hidden Activity child deletion, got %d", cleanups)
	}

	// Re-add child while hidden, then reveal while removing -> no leaked cleanups.
	setShowChild(true)
	flushAll(rec)
	setHidden(false)
	setShowChild(false)
	flushAll(rec)
	rec.Unmount()
}

func TestHostPropsViewReadsThePropsAnInterfaceHolds(t *testing.T) {
	boxed := any(vdom.HostProps{Text: "label", TestID: "t", Style: style.Style{Gap: 3}})
	view, ok := hostPropsView(boxed)
	if !ok || view.Text != "label" || view.TestID != "t" || view.Style.Gap != 3 {
		t.Fatalf("view of boxed host props: ok=%v %+v", ok, view)
	}
	// The view is the boxed value itself, not a copy of it.
	if again, _ := hostPropsView(boxed); again != view {
		t.Fatal("two views of the same interface value point at different props")
	}
	held := vdom.HostProps{Text: "pointer"}
	for name, v := range map[string]any{
		"nil":          nil,
		"portal props": vdom.PortalProps{ZIndex: 2},
		"a pointer":    &held,
		"a string":     "text",
	} {
		view, ok := hostPropsView(v)
		if ok || view == nil || view.Text != "" || view.TestID != "" {
			t.Fatalf("%s: ok=%v view=%+v, want empty props and false", name, ok, view)
		}
	}
}

// Values made of floats are compared by their bits first and field by field only when those
// differ. Both ways have to agree: zero and negative zero are different values, a NaN is
// identical to any NaN, and everything else is identical exactly when its bits are.
func TestValuesEqualOnFloatCarryingValues(t *testing.T) {
	type swatch struct {
		Tag     uint8 // followed by padding
		L, C, H float64
		Stops   [3]float32
	}
	nan1 := math.NaN()
	nan2 := math.Float64frombits(math.Float64bits(nan1) ^ 1)
	negZero := math.Copysign(0, -1)
	base := swatch{Tag: 1, L: 0.5, C: 0.25, H: 120, Stops: [3]float32{0, 0.5, 1}}
	for name, tc := range map[string]struct {
		a, b any
		want bool
	}{
		"a copy":                        {base, base, true},
		"another field":                 {base, swatch{Tag: 1, L: 0.5, C: 0.25, H: 121, Stops: [3]float32{0, 0.5, 1}}, false},
		"another array element":         {base, swatch{Tag: 1, L: 0.5, C: 0.25, H: 120, Stops: [3]float32{0, 0.5, 0.9}}, false},
		"zero and negative zero":        {swatch{L: 0}, swatch{L: negZero}, false},
		"negative zero twice":           {swatch{L: negZero}, swatch{L: negZero}, true},
		"the same NaN":                  {swatch{C: nan1}, swatch{C: nan1}, true},
		"two different NaNs":            {swatch{C: nan1}, swatch{C: nan2}, true},
		"a NaN and a number":            {swatch{C: nan1}, swatch{C: 1}, false},
		"bare floats":                   {float32(1.5), float32(1.5), true},
		"bare floats, different NaNs":   {float32(math.NaN()), math.Float32frombits(math.Float32bits(float32(math.NaN())) ^ 1), true},
		"bare complex numbers":          {complex(1, 2), complex(1, 2), true},
		"bare complex numbers, differ":  {complex(1, 2), complex(1, 3), false},
		"arrays of floats":              {[2]float64{1, 2}, [2]float64{1, 2}, true},
		"arrays of floats, zero's sign": {[2]float64{1, 0}, [2]float64{1, negZero}, false},
		"different types":               {swatch{}, [2]float64{}, false},
	} {
		if got := valuesEqual(tc.a, tc.b); got != tc.want {
			t.Errorf("%s: valuesEqual = %v, want %v", name, got, tc.want)
		}
		if got := valuesEqual(tc.b, tc.a); got != tc.want {
			t.Errorf("%s (swapped): valuesEqual = %v, want %v", name, got, tc.want)
		}
	}
	// One value, boxed once, is equal to itself without looking at it.
	var boxed any = base
	if !valuesEqual(boxed, boxed) {
		t.Error("a value is not equal to itself")
	}
}

func TestValuesEqualAndIdenticalStateStringFloatAndZeroSize(t *testing.T) {
	type labeledFloat struct {
		Label string
		Val   float64
	}
	type zeroFloatWrap struct {
		Empty [0]float64
	}
	nan1 := math.NaN()
	nan2 := math.Float64frombits(math.Float64bits(nan1) ^ 1)
	negZero := math.Copysign(0, -1)

	s1 := "alpha-label"
	s2 := strings.Clone(s1) // distinct backing array, identical content

	cases := map[string]struct {
		a, b any
		want bool
	}{
		"string+float identical backing": {
			labeledFloat{Label: s1, Val: 1.5},
			labeledFloat{Label: s1, Val: 1.5},
			true,
		},
		"string+float distinct backing equal content": {
			labeledFloat{Label: s1, Val: 1.5},
			labeledFloat{Label: s2, Val: 1.5},
			true,
		},
		"string+float distinct backing different NaN": {
			labeledFloat{Label: s1, Val: nan1},
			labeledFloat{Label: s2, Val: nan2},
			true,
		},
		"string+float differing content": {
			labeledFloat{Label: s1, Val: 1.5},
			labeledFloat{Label: "beta-label", Val: 1.5},
			false,
		},
		"string+float zero vs neg zero": {
			labeledFloat{Label: s1, Val: 0},
			labeledFloat{Label: s1, Val: negZero},
			false,
		},
		"zero-length float array": {
			[0]float64{},
			[0]float64{},
			true,
		},
		"struct wrapping zero-length float array": {
			zeroFloatWrap{},
			zeroFloatWrap{},
			true,
		},
		"identicalState float struct equal": {
			struct {
				Tag uint8
				X   float64
			}{Tag: 2, X: 3.25},
			struct {
				Tag uint8
				X   float64
			}{Tag: 2, X: 3.25},
			true,
		},
		"identicalState float struct NaNs": {
			struct {
				Tag uint8
				X   float64
			}{Tag: 2, X: nan1},
			struct {
				Tag uint8
				X   float64
			}{Tag: 2, X: nan2},
			true,
		},
		"identicalState float struct zero vs neg zero": {
			struct {
				Tag uint8
				X   float64
			}{Tag: 2, X: 0},
			struct {
				Tag uint8
				X   float64
			}{Tag: 2, X: negZero},
			false,
		},
	}

	for name, tc := range cases {
		if got := valuesEqual(tc.a, tc.b); got != tc.want {
			t.Errorf("%s: valuesEqual = %v, want %v", name, got, tc.want)
		}
		if got := valuesEqual(tc.b, tc.a); got != tc.want {
			t.Errorf("%s (swapped): valuesEqual = %v, want %v", name, got, tc.want)
		}
		if got := identicalState(tc.a, tc.b); got != tc.want {
			t.Errorf("%s: identicalState = %v, want %v", name, got, tc.want)
		}
		if got := identicalState(tc.b, tc.a); got != tc.want {
			t.Errorf("%s (swapped): identicalState = %v, want %v", name, got, tc.want)
		}
	}
}
