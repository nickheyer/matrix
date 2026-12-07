package fiber

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/vdom"
)

type clockOnlyServices struct {
	clk Clock
}

func (s *clockOnlyServices) WindowSize() term.Rect                                            { return term.Rect{W: 80, H: 24} }
func (s *clockOnlyServices) SubscribeWindowSize(func(term.Rect)) Cleanup                      { return func() {} }
func (s *clockOnlyServices) RegisterFocus(string, bool) (bool, func(), Cleanup)               { return false, func() {}, func() {} }
func (s *clockOnlyServices) ActiveFocusID() string                                            { return "" }
func (s *clockOnlyServices) SetFocus(string)                                                  {}
func (s *clockOnlyServices) MoveFocus(FocusDirection) bool                                    { return false }
func (s *clockOnlyServices) SubscribeKey(string, bool, func(*layout.SyntheticKeyEvent)) Cleanup { return func() {} }
func (s *clockOnlyServices) RegisterAnimation(func(time.Duration) bool) Cleanup               { return func() {} }
func (s *clockOnlyServices) SpawnWorker(context.Context, func(context.Context))               {}
func (s *clockOnlyServices) Clock() Clock                                                     { return s.clk }
func (s *clockOnlyServices) Capabilities() term.Capabilities                                  { return term.Capabilities{} }
func (s *clockOnlyServices) CopyClipboard(string)                                             {}
func (s *clockOnlyServices) ReadClipboard() (string, bool)                                    { return "", false }
func (s *clockOnlyServices) SetTheme(*style.Theme)                                            {}
func (s *clockOnlyServices) Theme() *style.Theme                                              { return &style.TokyoNight }
func (s *clockOnlyServices) SetTitle(string)                                                  {}
func (s *clockOnlyServices) ToggleDevTools()                                                  {}
func (s *clockOnlyServices) Quit()                                                            {}

func TestActivityPreservesStateScrollAndSuspendsEffects(t *testing.T) {
	r := NewReconciler(nil, nil)

	var setCount func(int)
	var setScroll func(int)
	var passiveMounts, passiveCleanups int
	var layoutMounts, layoutCleanups int
	var nilCleanupEffectRuns int

	tabPane := func(c *Ctx, label string) vdom.Node {
		count, sc := UseState(c, 0)
		scrollY, ss := UseState(c, 0)
		setCount = sc
		setScroll = ss

		UseEffect(c, func() Cleanup {
			passiveMounts++
			return func() {
				passiveCleanups++
			}
		}, OnMount)

		UseLayoutEffect(c, func() Cleanup {
			layoutMounts++
			return func() {
				layoutCleanups++
			}
		}, OnMount)

		UseEffect(c, func() Cleanup {
			nilCleanupEffectRuns++
			return nil
		}, OnMount)

		return vdom.Box(vdom.HostProps{ScrollY: scrollY}, vdom.Text(fmt.Sprintf("%s:%d:%d", label, count, scrollY), vdom.HostProps{}))
	}

	var setTab func(int)
	app := func(c *Ctx) vdom.Node {
		tab, st := UseState(c, 0)
		setTab = st
		modeA := vdom.ActivityVisible
		modeB := vdom.ActivityHidden
		if tab == 1 {
			modeA = vdom.ActivityHidden
			modeB = vdom.ActivityVisible
		}
		return vdom.Box(vdom.HostProps{},
			vdom.Activity(modeA, FC(tabPane, "tabA")).WithKey("act-a"),
			vdom.Activity(modeB, vdom.Text("tabB", vdom.HostProps{})).WithKey("act-b"),
		)
	}

	r.Render(FC0(app))
	flushAll(r)

	if passiveMounts != 1 || passiveCleanups != 0 || layoutMounts != 1 || layoutCleanups != 0 || nilCleanupEffectRuns != 1 {
		t.Fatalf("unexpected initial effect counts: passive=%d/%d layout=%d/%d nil=%d",
			passiveMounts, passiveCleanups, layoutMounts, layoutCleanups, nilCleanupEffectRuns)
	}

	// Mutate tabA's state and scroll offset while visible.
	setCount(42)
	setScroll(17)
	flushAll(r)

	rootBox := r.Container().Children[0]
	if len(rootBox.Children) != 1 || rootBox.Children[0].ScrollY != 17 || rootBox.Children[0].Children[0].Text != "tabA:42:17" {
		t.Fatalf("expected tabA mounted with state=42 scroll=17, got children=%d", len(rootBox.Children))
	}

	// Switch to tabB -> tabA becomes ActivityHidden.
	setTab(1)
	flushAll(r)

	// Host tree must ONLY contain tabB; tabA's host node is detached.
	if len(rootBox.Children) != 1 || rootBox.Children[0].Text != "tabB" {
		t.Fatalf("expected only tabB in host tree when tabA hidden, got %d children", len(rootBox.Children))
	}
	// Effects on tabA must have been cleaned up while hidden!
	if passiveCleanups != 1 || layoutCleanups != 1 {
		t.Fatalf("expected tabA effects cleaned up on hide, got passive=%d layout=%d", passiveCleanups, layoutCleanups)
	}

	// Schedule a state update on tabA while hidden; verify it commits on OffscreenLane without firing effects!
	setCount(99)
	flushAll(r)
	if passiveMounts != 1 || layoutMounts != 1 {
		t.Fatalf("effects must NOT run while Activity is hidden, got passive=%d layout=%d", passiveMounts, layoutMounts)
	}

	// Switch back to tabA -> tabA becomes ActivityVisible again!
	setTab(0)
	flushAll(r)

	if len(rootBox.Children) != 1 {
		t.Fatalf("expected tabA host box reattached, got %d", len(rootBox.Children))
	}
	gotBox := rootBox.Children[0]
	if gotBox.ScrollY != 17 || gotBox.Children[0].Text != "tabA:99:17" {
		t.Fatalf("expected preserved scroll=17 and updated state=99, got scroll=%d text=%q", gotBox.ScrollY, gotBox.Children[0].Text)
	}
	// Effects must have re-mounted cleanly on reveal (including the nil-cleanup effect).
	if passiveMounts != 2 || layoutMounts != 2 || nilCleanupEffectRuns != 2 {
		t.Fatalf("expected effects remounted on reveal, got passive=%d layout=%d nil=%d",
			passiveMounts, layoutMounts, nilCleanupEffectRuns)
	}
}

func TestLaneStarvationExpirationPromotesTransitionUnderContinuousSyncInput(t *testing.T) {
	fc := NewFakeClock(time.Unix(1000, 0))
	r := NewReconciler(nil, &clockOnlyServices{clk: fc})

	var setUrgent func(int)
	var setHeavy func(int)

	app := func(c *Ctx) vdom.Node {
		u, su := UseState(c, 0)
		h, sh := UseState(c, 0)
		setUrgent = su
		setHeavy = sh
		return vdom.Text(fmt.Sprintf("u=%d h=%d", u, h), vdom.HostProps{})
	}

	r.Render(FC0(app))
	flushAll(r)

	// Schedule a low-priority transition update AND an urgent sync update at t=0.
	r.StartTransition(func() { setHeavy(1) })
	r.RunWithUrgentLane(func() { setUrgent(1) })

	// First PerformWork runs SyncLane (not expired yet); heavy stays 0!
	committed, more := r.PerformWork(10 * time.Millisecond)
	if !committed || !more {
		t.Fatalf("expected sync commit with remaining transition, got committed=%v more=%v", committed, more)
	}
	if got := r.Container().Children[0].Text; got != "u=1 h=0" {
		t.Fatalf("expected only urgent lane committed before expiration, got %q", got)
	}

	// Simulate continuous urgent input arriving while advancing clock past TransitionLane's 3s deadline.
	fc.Advance(3500 * time.Millisecond)
	r.RunWithUrgentLane(func() { setUrgent(2) })

	// Next PerformWork must promote the starved TransitionLane alongside SyncLane!
	committed, _ = r.PerformWork(10 * time.Millisecond)
	if !committed {
		t.Fatalf("expected promoted commit to succeed")
	}
	stats := r.LastStats()
	if stats.ExpiredLanes == NoLanes {
		t.Fatalf("expected ExpiredLanes to be non-zero after starvation timeout")
	}
	if r.StarvationPromotions() == 0 {
		t.Fatalf("expected StarvationPromotions > 0")
	}
	if got := r.Container().Children[0].Text; got != "u=2 h=1" {
		t.Fatalf("expected both urgent and starved transition committed together, got %q", got)
	}
}

func TestStrictModeDoubleInvokesRenderAndDoubleMountsEffects(t *testing.T) {
	r := NewReconciler(nil, nil)

	var renderCalls atomic.Int32
	var passiveMounts atomic.Int32
	var passiveCleanups atomic.Int32
	var layoutMounts atomic.Int32
	var layoutCleanups atomic.Int32
	var setN func(int)

	comp := func(c *Ctx) vdom.Node {
		renderCalls.Add(1)
		n, sn := UseState(c, 1)
		setN = sn
		UseEffect(c, func() Cleanup {
			passiveMounts.Add(1)
			return func() { passiveCleanups.Add(1) }
		}, OnMount)
		UseLayoutEffect(c, func() Cleanup {
			layoutMounts.Add(1)
			return func() { layoutCleanups.Add(1) }
		}, OnMount)
		return vdom.Text(fmt.Sprintf("n=%d", n), vdom.HostProps{})
	}

	r.Render(vdom.StrictMode(FC0(comp)))
	flushAll(r)

	// On mount in StrictMode: render runs 2x, each effect runs mount -> cleanup -> mount (2 mounts, 1 cleanup).
	if got := renderCalls.Load(); got != 2 {
		t.Fatalf("expected 2 render calls on StrictMode mount, got %d", got)
	}
	if passiveMounts.Load() != 2 || passiveCleanups.Load() != 1 {
		t.Fatalf("expected passive effect mount->cleanup->mount (2/1), got %d/%d", passiveMounts.Load(), passiveCleanups.Load())
	}
	if layoutMounts.Load() != 2 || layoutCleanups.Load() != 1 {
		t.Fatalf("expected layout effect mount->cleanup->mount (2/1), got %d/%d", layoutMounts.Load(), layoutCleanups.Load())
	}

	// On state update: render runs 2x again, OnMount effects do NOT re-run.
	setN(2)
	flushAll(r)
	if got := renderCalls.Load(); got != 4 {
		t.Fatalf("expected 4 total render calls after 1 update in StrictMode, got %d", got)
	}
	if passiveMounts.Load() != 2 || layoutMounts.Load() != 2 {
		t.Fatalf("OnMount effects should not re-run on update, got passive=%d layout=%d", passiveMounts.Load(), layoutMounts.Load())
	}
	if got := r.Container().Children[0].Text; got != "n=2" {
		t.Fatalf("expected n=2, got %q", got)
	}
}

func TestSnapshotTreeCapturesHookKindsAndValues(t *testing.T) {
	r := NewReconciler(nil, nil)

	comp := func(c *Ctx) vdom.Node {
		name, _ := UseState(c, "matrix")
		count, _ := UseReducer(c, func(s, a int) int { return s + a }, 7)
		ref := UseRef(c, 3.14)
		memo := UseMemo(c, func() string { return strings.ToUpper(name) }, name)
		id := UseId(c)
		UseEffect(c, func() Cleanup { return nil }, OnMount)
		return vdom.Text(fmt.Sprintf("%s-%d-%.2f-%s-%s", name, count, ref.Current, memo, id), vdom.HostProps{})
	}

	r.Render(FC0(comp))
	flushAll(r)

	snap := r.Snapshot()
	if snap == nil || len(snap.Children) != 1 {
		t.Fatalf("expected root snapshot with 1 child")
	}
	cs := snap.Children[0]
	if cs.HookCount != 6 || len(cs.Hooks) != 6 {
		t.Fatalf("expected 6 hooks captured, got count=%d len=%d", cs.HookCount, len(cs.Hooks))
	}
	wantKinds := []string{"State", "Reducer", "Ref", "Memo", "Id", "Effect"}
	for i, wk := range wantKinds {
		if cs.Hooks[i].Kind != wk {
			t.Fatalf("hook[%d] kind = %q, want %q", i, cs.Hooks[i].Kind, wk)
		}
	}
	if cs.Hooks[0].Value != `"matrix"` {
		t.Fatalf("hook[0] state value = %q, want %q", cs.Hooks[0].Value, `"matrix"`)
	}
	if cs.Hooks[1].Value != "7" {
		t.Fatalf("hook[1] reducer value = %q, want 7", cs.Hooks[1].Value)
	}
	if cs.Hooks[2].Value != "3.14" {
		t.Fatalf("hook[2] ref value = %q, want 3.14", cs.Hooks[2].Value)
	}
	if cs.Hooks[3].Value != `"MATRIX"` {
		t.Fatalf("hook[3] memo value = %q, want %q", cs.Hooks[3].Value, `"MATRIX"`)
	}
	if !strings.HasPrefix(cs.Hooks[5].Value, "active") {
		t.Fatalf("hook[5] effect value = %q, want active prefix", cs.Hooks[5].Value)
	}
}
