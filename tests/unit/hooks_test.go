package matrix_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestLazyInitializersRunOnlyOnMount(t *testing.T) {
	for _, tc := range []struct {
		name string
		use  func(c *ui.Ctx, inits *int) (value int, increment func())
	}{
		{"UseStateInit", func(c *ui.Ctx, inits *int) (int, func()) {
			v, set := ui.UseStateInit(c, func() int { *inits++; return 10 })
			return v, func() { set(v + 1) }
		}},
		{"UseStateFuncInit", func(c *ui.Ctx, inits *int) (int, func()) {
			v, set := ui.UseStateFuncInit(c, func() int { *inits++; return 10 })
			return v, func() { set(func(prev int) int { return prev + 1 }) }
		}},
		{"UseReducerInit", func(c *ui.Ctx, inits *int) (int, func()) {
			add := func(s, n int) int { return s + n }
			v, dispatch := ui.UseReducerInit(c, add, 5, func(arg int) int { *inits++; return arg * 2 })
			return v, func() { dispatch(1) }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inits := 0
			var increment func()
			counter := ui.Component0(func(c *ui.Ctx) ui.Node {
				v, inc := tc.use(c, &inits)
				increment = inc
				return ui.Textf(ui.Style{}, "value=%d", v)
			})
			h := utils.Render(t, counter())
			h.ExpectText("value=10")
			for _, want := range []string{"value=11", "value=12"} {
				increment()
				h.Flush()
				h.ExpectText(want)
			}
			if inits != 1 {
				t.Fatalf("the initializer ran %d times over three renders, want 1", inits)
			}
		})
	}
}

func TestUseReducerAppliesDispatchedActionsInOrder(t *testing.T) {
	var dispatch func(string)
	list := ui.Component0(func(c *ui.Ctx) ui.Node {
		items, d := ui.UseReducer(c, func(items []string, action string) []string {
			if action == "clear" {
				return nil
			}
			return append(slices.Clone(items), action)
		}, []string{"start"})
		dispatch = d
		return ui.Text("items=[" + strings.Join(items, ",") + "]")
	})
	h := utils.Render(t, list())
	h.ExpectText("items=[start]")

	h.Root().FlushSync(func() {
		dispatch("a")
		dispatch("b")
	})
	h.ExpectText("items=[start,a,b]")

	dispatch("clear")
	h.Flush()
	h.ExpectText("items=[]")
}

func TestUseReducerReducesWithTheReducerOfTheRenderThatAppliesTheAction(t *testing.T) {
	for _, tc := range []struct {
		name string
		act  func(h *utils.Harness, setStep, dispatch func(int))
	}{
		{"dispatched after the new reducer committed", func(h *utils.Harness, setStep, dispatch func(int)) {
			setStep(10)
			h.Flush()
			dispatch(1)
			h.Flush()
		}},
		{"dispatched in the batch that changes the reducer", func(h *utils.Harness, setStep, dispatch func(int)) {
			h.Root().FlushSync(func() {
				setStep(10)
				dispatch(1)
			})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var setStep, dispatch func(int)
			counter := ui.Component0(func(c *ui.Ctx) ui.Node {
				step, ss := ui.UseState(c, 1)
				total, d := ui.UseReducer(c, func(total, times int) int { return total + step*times }, 0)
				setStep, dispatch = ss, d
				return ui.Textf(ui.Style{}, "total=%d", total)
			})
			h := utils.Render(t, counter())
			tc.act(h, setStep, dispatch)
			h.ExpectText("total=10")
		})
	}
}

func TestUseStateFuncUpdatesInOneBatchComposeIntoOneRender(t *testing.T) {
	renders := 0
	var update func(func(int) int)
	counter := ui.Component0(func(c *ui.Ctx) ui.Node {
		renders++
		n, set := ui.UseStateFunc(c, 0)
		update = set
		return ui.Textf(ui.Style{}, "n=%d", n)
	})
	h := utils.Render(t, counter())
	h.Root().FlushSync(func() {
		for range 3 {
			update(func(n int) int { return n + 1 })
		}
	})
	h.ExpectText("n=3")
	if renders != 2 {
		t.Fatalf("three batched updates took %d renders after mount, want 1", renders-1)
	}
}

func TestStateUpdatesKeepDispatchOrderAcrossPriorities(t *testing.T) {
	var update func(func(string) string)
	var rendered []string
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		s, set := ui.UseStateFunc(c, "")
		update = set
		rendered = append(rendered, s)
		return ui.Text("s=" + s)
	})
	h := utils.Render(t, app())
	h.Root().StartTransition(func() { update(func(s string) string { return s + "T" }) })
	h.Root().FlushSync(func() { update(func(s string) string { return s + "U" }) })

	// The urgent update renders first on its own; the transition then replays both in dispatch order.
	if want := []string{"", "U", "TU"}; !slices.Equal(rendered, want) {
		t.Fatalf("rendered states %q, want %q", rendered, want)
	}
}

func TestPanicInAStateUpdaterReachesTheErrorBoundaryNotTheCaller(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pending int
	}{
		{"the only update", 0},
		{"after an update that is still pending", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var update func(func(int) int)
			counter := ui.Component0(func(c *ui.Ctx) ui.Node {
				n, set := ui.UseStateFunc(c, 0)
				update = set
				return ui.Textf(ui.Style{}, "n=%d", n)
			})
			h := utils.Render(t, ui.ErrorBoundary(ui.ErrorBoundaryProps{
				Fallback: func(err error, _ string, _ func()) ui.Node { return ui.Text("caught: " + err.Error()) },
			}, counter()), utils.WithSize(30, 1))
			for range tc.pending {
				update(func(n int) int { return n + 1 })
			}
			update(func(int) int { panic("bad updater") })
			h.Flush()
			h.ExpectText("caught: bad updater")
		})
	}
}

func TestStateSetterIsANoOpAfterUnmount(t *testing.T) {
	childRenders := 0
	var setChild func(int)
	var setShown func(bool)
	child := ui.Component0(func(c *ui.Ctx) ui.Node {
		childRenders++
		n, set := ui.UseState(c, 0)
		setChild = set
		return ui.Textf(ui.Style{}, "child=%d", n)
	})
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		shown, set := ui.UseState(c, true)
		setShown = set
		if !shown {
			return ui.Text("gone")
		}
		return child()
	})
	h := utils.Render(t, app())
	setShown(false)
	h.Flush()
	before := childRenders

	setChild(5)
	h.Flush()
	h.ExpectText("gone")
	if childRenders != before {
		t.Fatalf("a setter called after unmount rendered the component %d more times", childRenders-before)
	}
}

func TestRenderingFewerHooksIsReportedAndTheDroppedEffectCleansUp(t *testing.T) {
	cleanups := 0
	err := hooksOrderError(t, func(c *ui.Ctx, changed bool) {
		if !changed {
			ui.UseEffect(c, func() ui.Cleanup { return func() { cleanups++ } }, ui.OnMount)
		}
	})
	const want = "matrix/fiber: rendered fewer hooks than during the previous render (hooks must be called unconditionally in the same order)"
	if err == nil || err.Error() != want {
		t.Fatalf("error boundary caught %v, want %q", err, want)
	}
	if cleanups != 1 {
		t.Fatalf("the effect that was no longer rendered cleaned up %d times, want 1", cleanups)
	}
}

func TestRenderingMoreHooksIsReported(t *testing.T) {
	err := hooksOrderError(t, func(c *ui.Ctx, changed bool) {
		if changed {
			ui.UseRef(c, 0)
		}
	})
	const want = "matrix/fiber: rendered more hooks than during the previous render (hooks must be called unconditionally in the same order)"
	if err == nil || err.Error() != want {
		t.Fatalf("error boundary caught %v, want %q", err, want)
	}
}

func TestCtxChildrenAreTheChildrenPassedToTheComponent(t *testing.T) {
	card := ui.Component0(func(c *ui.Ctx) ui.Node {
		return ui.Col(ui.Props{}, append([]ui.Node{ui.Text("card")}, c.Children()...)...)
	})
	h := utils.Render(t, card(ui.Text("first"), ui.Text("second")), utils.WithSize(20, 4))
	if got, want := hooksVisibleLines(h), []string{"card", "first", "second"}; !slices.Equal(got, want) {
		t.Fatalf("screen lines %q, want %q", got, want)
	}
}

func TestUseRefKeepsItsValueWithoutCausingRenders(t *testing.T) {
	var refs []*ui.Ref[string]
	var setN func(int)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, set := ui.UseState(c, 0)
		setN = set
		ref := ui.UseRef(c, "initial")
		refs = append(refs, ref)
		return ui.Textf(ui.Style{}, "n=%d ref=%s", n, ref.Current)
	})
	h := utils.Render(t, app())
	refs[0].Current = "changed"
	h.Flush()
	if len(refs) != 1 {
		t.Fatalf("writing Ref.Current rendered the component %d more times", len(refs)-1)
	}
	h.ExpectText("n=0 ref=initial")

	setN(1)
	h.Flush()
	h.ExpectText("n=1 ref=changed")
	if refs[1] != refs[0] {
		t.Fatal("UseRef returned a different Ref on the second render")
	}
}

func TestHookDepsDecideWhenTheHookRunsAgain(t *testing.T) {
	hooks := []struct {
		name string
		use  func(c *ui.Ctx, run func(), deps []any)
	}{
		{"UseMemo", func(c *ui.Ctx, run func(), deps []any) {
			ui.UseMemo(c, func() int { run(); return 0 }, deps...)
		}},
		{"UseEffect", func(c *ui.Ctx, run func(), deps []any) {
			ui.UseEffect(c, func() ui.Cleanup { run(); return nil }, deps...)
		}},
		{"UseLayoutEffect", func(c *ui.Ctx, run func(), deps []any) {
			ui.UseLayoutEffect(c, func() ui.Cleanup { run(); return nil }, deps...)
		}},
		{"UseInsertionEffect", func(c *ui.Ctx, run func(), deps []any) {
			ui.UseInsertionEffect(c, func() ui.Cleanup { run(); return nil }, deps...)
		}},
	}
	modes := []struct {
		name string
		deps func(prop int) []any
		want int
	}{
		{"without deps it runs on every render", func(int) []any { return nil }, 3},
		{"with OnMount it runs once", func(int) []any { return []any{ui.OnMount} }, 1},
		{"with a dependency it runs when the dependency changes", func(p int) []any { return []any{p} }, 2},
	}
	for _, hk := range hooks {
		for _, mode := range modes {
			t.Run(hk.name+"/"+mode.name, func(t *testing.T) {
				runs := 0
				probe := ui.Component(func(c *ui.Ctx, prop int) ui.Node {
					hk.use(c, func() { runs++ }, mode.deps(prop))
					return ui.Text("probe")
				})
				h := utils.Render(t, probe(1))
				h.ReRender(probe(1))
				h.ReRender(probe(2))
				if runs != mode.want {
					t.Fatalf("ran %d times over renders with props 1, 1, 2; want %d", runs, mode.want)
				}
			})
		}
	}
}

func TestUseMemoReturnsTheCachedValueUntilDepsChange(t *testing.T) {
	probe := ui.Component(func(c *ui.Ctx, dep string) ui.Node {
		computed := ui.UseMemo(c, func() string { return "computed from " + dep }, len(dep))
		return ui.Text(computed)
	})
	h := utils.Render(t, probe("ab"))
	h.ReRender(probe("cd"))
	h.ExpectText("computed from ab")
	h.ReRender(probe("xyz"))
	h.ExpectText("computed from xyz")
}

func TestUseCallbackReturnsTheFirstFunctionWhileDepsAreEqual(t *testing.T) {
	var callbacks []func() int
	probe := ui.Component(func(c *ui.Ctx, dep string) ui.Node {
		render := len(callbacks)
		callbacks = append(callbacks, ui.UseCallback(c, func() int { return render }, dep))
		return ui.Text("probe")
	})
	h := utils.Render(t, probe("a"))
	h.ReRender(probe("a"))
	h.ReRender(probe("b"))
	var created []int
	for _, cb := range callbacks {
		created = append(created, cb())
	}
	if want := []int{0, 0, 2}; !slices.Equal(created, want) {
		t.Fatalf("the callbacks returned on renders 0, 1, 2 were created on renders %v, want %v", created, want)
	}
}

func TestStableCallbacksDoNotRerenderMemoChildren(t *testing.T) {
	type rowProps struct {
		label   string
		onPress func()
		setV    func(int)
	}
	rowRenders := 0
	row := ui.Memo(func(_ *ui.Ctx, p rowProps) ui.Node {
		rowRenders++
		return ui.Text(p.label)
	})
	bump := hooksRenderWithStableCallbacks(t, func(c *ui.Ctx, onPress func(), setV func(int)) ui.Node {
		return row(rowProps{label: "row", onPress: onPress, setV: setV})
	})
	for range 3 {
		bump()
	}
	if rowRenders != 1 {
		t.Fatalf("a Memo child whose props are a UseCallback result and a state setter rendered %d times over 4 parent renders, want 1", rowRenders)
	}
}

func TestStableCallbacksDoNotRerunEffects(t *testing.T) {
	effectRuns := 0
	bump := hooksRenderWithStableCallbacks(t, func(c *ui.Ctx, onPress func(), setV func(int)) ui.Node {
		ui.UseEffect(c, func() ui.Cleanup { effectRuns++; return nil }, onPress, setV)
		return nil
	})
	for range 3 {
		bump()
	}
	if effectRuns != 1 {
		t.Fatalf("an effect depending on a UseCallback result and a state setter ran %d times over 4 renders, want 1", effectRuns)
	}
}

func TestUseIDIsStablePerCallAndUniqueAcrossCallsAndInstances(t *testing.T) {
	seen := map[string][]string{}
	var setN func(int)
	probe := ui.Component(func(c *ui.Ctx, name string) ui.Node {
		seen[name+" first"] = append(seen[name+" first"], ui.UseID(c))
		seen[name+" second"] = append(seen[name+" second"], ui.UseID(c))
		return nil
	})
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		_, set := ui.UseState(c, 0)
		setN = set
		return ui.Col(ui.Props{}, probe("x"), probe("y"))
	})
	h := utils.Render(t, app())
	setN(1)
	h.Flush()

	distinct := map[string]string{}
	for call, ids := range seen {
		if len(ids) != 2 || ids[0] == "" || ids[0] != ids[1] {
			t.Fatalf("%s UseID over two renders returned %q, want the same non-empty ID twice", call, ids)
		}
		if other, dup := distinct[ids[0]]; dup {
			t.Fatalf("%s and %s share the ID %q", call, other, ids[0])
		}
		distinct[ids[0]] = call
	}
	if len(distinct) != 4 {
		t.Fatalf("got %d IDs from two calls in two components, want 4", len(distinct))
	}
}

func TestEffectsRunInsertionThenLayoutThenPassiveChildrenFirst(t *testing.T) {
	var log []string
	declare := func(c *ui.Ctx, who string) {
		ui.UseEffect(c, func() ui.Cleanup { log = append(log, "passive "+who); return nil })
		ui.UseLayoutEffect(c, func() ui.Cleanup { log = append(log, "layout "+who); return nil })
		ui.UseInsertionEffect(c, func() ui.Cleanup { log = append(log, "insertion "+who); return nil })
	}
	child := ui.Component0(func(c *ui.Ctx) ui.Node {
		declare(c, "child")
		return ui.Text("child")
	})
	parent := ui.Component0(func(c *ui.Ctx) ui.Node {
		declare(c, "parent")
		return child()
	})
	utils.Render(t, parent())
	want := []string{
		"insertion child", "insertion parent",
		"layout child", "layout parent",
		"passive child", "passive parent",
	}
	if !slices.Equal(log, want) {
		t.Fatalf("effects ran in the order\n%q\nwant\n%q", log, want)
	}
}

func TestEffectCleanupRunsWithTheOldValuesBeforeTheNextRun(t *testing.T) {
	var log []string
	probe := ui.Component(func(c *ui.Ctx, dep int) ui.Node {
		hooksLoggedEffects(c, &log, fmt.Sprint(dep), dep)
		return ui.Text("probe")
	})
	h := utils.Render(t, probe(1))
	log = nil
	h.ReRender(probe(2))
	want := []string{
		"insertion cleanup 1", "insertion run 2",
		"layout cleanup 1", "layout run 2",
		"passive cleanup 1", "passive run 2",
	}
	if !slices.Equal(log, want) {
		t.Fatalf("changing the dependency from 1 to 2 logged\n%q\nwant\n%q", log, want)
	}

	log = nil
	h.ReRender(probe(2))
	if len(log) != 0 {
		t.Fatalf("re-rendering with an unchanged dependency logged %q, want nothing", log)
	}
}

func TestEffectCleanupsRunOnUnmount(t *testing.T) {
	var log []string
	probe := ui.Component0(func(c *ui.Ctx) ui.Node {
		hooksLoggedEffects(c, &log, "mounted", ui.OnMount)
		return ui.Text("probe")
	})
	h := utils.Render(t, probe())
	log = nil
	h.ReRender(ui.Text("gone"))
	want := []string{"insertion cleanup mounted", "layout cleanup mounted", "passive cleanup mounted"}
	if !slices.Equal(log, want) {
		t.Fatalf("unmounting logged %q, want %q", log, want)
	}
}

func TestEffectPanicReachesTheNearestErrorBoundary(t *testing.T) {
	for _, kind := range []string{"insertion", "layout", "passive"} {
		t.Run(kind, func(t *testing.T) {
			reported := 0
			bad := ui.Component0(func(c *ui.Ctx) ui.Node {
				hooksUseEffectOfKind(c, kind, func() ui.Cleanup { panic(errors.New("effect exploded")) }, ui.OnMount)
				return ui.Text("content")
			})
			h := utils.Render(t, ui.ErrorBoundary(ui.ErrorBoundaryProps{
				Fallback: func(err error, _ string, _ func()) ui.Node { return ui.Text("caught: " + err.Error()) },
				OnError:  func(error, string) { reported++ },
			}, bad()))
			if got, want := hooksVisibleLines(h), []string{"caught: effect exploded"}; !slices.Equal(got, want) {
				t.Fatalf("screen lines %q, want %q", got, want)
			}
			if reported != 1 {
				t.Fatalf("OnError was called %d times, want 1", reported)
			}
		})
	}
}

func TestEffectCleanupPanicInABoundaryThatAlreadyFailedIsNotFatal(t *testing.T) {
	for _, kind := range []string{"insertion", "layout", "passive"} {
		t.Run(kind, func(t *testing.T) {
			var explode func(bool)
			fragile := ui.Component0(func(c *ui.Ctx) ui.Node {
				hooksUseEffectOfKind(c, kind, func() ui.Cleanup {
					return func() { panic(errors.New("cleanup exploded")) }
				}, ui.OnMount)
				return ui.Text("fragile")
			})
			bomb := ui.Component0(func(c *ui.Ctx) ui.Node {
				boom, set := ui.UseState(c, false)
				explode = set
				if boom {
					panic(errors.New("render exploded"))
				}
				return ui.Text("bomb")
			})
			h := utils.Render(t, ui.ErrorBoundary(ui.ErrorBoundaryProps{
				Fallback: func(err error, _ string, _ func()) ui.Node { return ui.Text("caught: " + err.Error()) },
			}, fragile(), bomb()))

			explode(true)
			if p := hooksRecoverPanic(h.Flush); p != nil {
				t.Fatalf("the cleanup of a component inside a boundary that already caught an error crashed the app: %v", p)
			}
			if got, want := hooksVisibleLines(h), []string{"caught: render exploded"}; !slices.Equal(got, want) {
				t.Fatalf("screen lines %q, want %q", got, want)
			}
		})
	}
}

func TestUseContextRerendersMemoizedConsumersWhenTheValueChanges(t *testing.T) {
	label := ui.CreateContext("")
	consumerRenders, bystanderRenders := 0, 0
	consumer := ui.Memo0(func(c *ui.Ctx) ui.Node {
		consumerRenders++
		return ui.Text("label=" + ui.UseContext(c, label))
	})
	bystander := ui.Memo0(func(*ui.Ctx) ui.Node {
		bystanderRenders++
		return ui.Text("bystander")
	})
	var setLabel func(string)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		v, set := ui.UseState(c, "a")
		setLabel = set
		return label.Provider(v, ui.Col(ui.Props{}, consumer(), bystander()))
	})
	h := utils.Render(t, app())
	setLabel("b")
	h.Flush()
	h.ExpectText("label=b")
	if consumerRenders != 2 || bystanderRenders != 1 {
		t.Fatalf("after the Provider value changed: consumer rendered %d times (want 2), bystander %d (want 1)",
			consumerRenders, bystanderRenders)
	}
}

func TestUseThemeTreatsANilThemeAsTokyoNight(t *testing.T) {
	reader := ui.Component0(func(c *ui.Ctx) ui.Node {
		return ui.Text("theme=" + ui.UseTheme(c).Name)
	})
	h := utils.Render(t, ui.Col(ui.Props{}, reader(), ui.ThemeContext.Provider(nil, reader())),
		utils.WithSize(30, 3), utils.WithRootOptions(ui.WithTheme(&ui.Nord)))
	want := []string{"theme=" + ui.Nord.Name, "theme=" + ui.TokyoNight.Name}
	if got := hooksVisibleLines(h); !slices.Equal(got, want) {
		t.Fatalf("screen lines %q, want %q", got, want)
	}
}

func TestFlushSyncAndStartTransitionRunTheirCallbackBeforeReturning(t *testing.T) {
	var did []string
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseEffect(c, func() ui.Cleanup {
			ui.FlushSync(c, func() { did = append(did, "sync") })
			did = append(did, "between")
			ui.StartTransition(c, func() { did = append(did, "transition") })
			return nil
		}, ui.OnMount)
		return ui.Text("x")
	})
	utils.Render(t, app())
	if want := []string{"sync", "between", "transition"}; !slices.Equal(did, want) {
		t.Fatalf("callbacks ran as %q, want %q", did, want)
	}
}

func TestUpdatePriorityDecidesWhetherASuspendingUpdateShowsTheFallback(t *testing.T) {
	for _, tc := range []struct {
		name, key, want, notWant string
	}{
		{"StartTransition keeps the current content", "t", "data=none", "loading"},
		{"FlushSync shows the fallback", "u", "loading", "data=none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pending := hooksPendingResource(t)
			reader := ui.Component(func(c *ui.Ctx, res *ui.Resource[string]) ui.Node {
				if res == nil {
					return ui.Text("data=none")
				}
				v, _ := ui.UseResource(c, res)
				return ui.Text("data=" + v)
			})
			app := ui.Component0(func(c *ui.Ctx) ui.Node {
				res, setRes := ui.UseState(c, (*ui.Resource[string])(nil))
				ui.UseKey(c, func(ev *ui.KeyEvent) {
					switch {
					case ev.Matches("t"):
						ui.StartTransition(c, func() { setRes(pending) })
					case ev.Matches("u"):
						ui.FlushSync(c, func() { setRes(pending) })
					}
				})
				return ui.Suspense(ui.Text("loading"), reader(res))
			})
			h := utils.Render(t, app())
			h.Press(tc.key)
			h.ExpectText(tc.want)
			if h.Contains(tc.notWant) {
				t.Fatalf("screen shows %q:\n%s", tc.notWant, h.PlainText())
			}
		})
	}
}

func TestUseTransitionRendersPendingBeforeTheTransitionCommits(t *testing.T) {
	var start func(func())
	var setValue func(string)
	var rendered []string
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		v, set := ui.UseState(c, "old")
		pending, s := ui.UseTransition(c)
		start, setValue = s, set
		frame := fmt.Sprintf("pending=%v value=%s", pending, v)
		rendered = append(rendered, frame)
		return ui.Text(frame)
	})
	h := utils.Render(t, app())
	start(func() { setValue("new") })
	h.Flush()
	want := []string{"pending=false value=old", "pending=true value=old", "pending=false value=new"}
	if !slices.Equal(rendered, want) {
		t.Fatalf("rendered\n%q\nwant\n%q", rendered, want)
	}
}

func TestUseDeferredValueStartsFromItsInitialValue(t *testing.T) {
	var seen []string
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		v := ui.UseDeferredValue(c, "final", "initial")
		seen = append(seen, v)
		return ui.Text(v)
	})
	h := utils.Render(t, app())
	h.ExpectText("final")
	if want := []string{"initial", "final"}; !slices.Equal(seen, want) {
		t.Fatalf("deferred values rendered %q, want %q", seen, want)
	}
}

func TestUseDeferredValueTrailsTheValueByOneRender(t *testing.T) {
	var setValue func(string)
	var rendered []string
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		v, set := ui.UseState(c, "a")
		setValue = set
		deferred := ui.UseDeferredValue(c, v)
		rendered = append(rendered, v+"/"+deferred)
		return ui.Text(v + "/" + deferred)
	})
	h := utils.Render(t, app())
	setValue("b")
	h.Flush()
	if want := []string{"a/a", "b/a", "b/b"}; !slices.Equal(rendered, want) {
		t.Fatalf("value/deferred rendered %q, want %q", rendered, want)
	}
}

func TestUseAsyncTransitionHoldsOptimisticUpdatesUntilItsWorkFinishes(t *testing.T) {
	gate := make(chan struct{})
	var start func(func(context.Context))
	var add func(string)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		base, _ := ui.UseState(c, "a")
		pending, s := ui.UseAsyncTransition(c)
		v, a := ui.UseOptimistic(c, base, func(cur, opt string) string { return cur + opt })
		start, add = s, a
		return ui.Textf(ui.Style{}, "v=%s pending=%v", v, pending)
	})
	h := utils.Render(t, app())
	h.ExpectText("v=a pending=false")

	addOptimistic := add
	start(func(context.Context) {
		addOptimistic("+x")
		<-gate
	})
	h.WaitFor(func() bool { return h.Contains("v=a+x pending=true") }, 0)
	close(gate)
	h.WaitFor(func() bool { return h.Contains("v=a pending=false") }, 0)
}

func TestUseActionStateKeepsStateAndRevertsOptimisticUpdateWhenTheActionFails(t *testing.T) {
	gate := make(chan struct{})
	var dispatch func(string)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		v, add := ui.UseOptimistic(c, "base", func(cur, opt string) string { return cur + opt })
		state, d, pending := ui.UseActionState(c, func(_ context.Context, _ string, payload string) string {
			add(payload)
			<-gate
			panic("action failed")
		}, "s0")
		dispatch = d
		return ui.Textf(ui.Style{}, "v=%s state=%s pending=%v", v, state, pending)
	})
	h := utils.Render(t, app())
	h.ExpectText("v=base state=s0 pending=false")
	dispatch("+y")
	h.WaitFor(func() bool { return h.Contains("v=base+y state=s0 pending=true") }, 0)
	close(gate)
	h.WaitFor(func() bool { return h.Contains("v=base state=s0 pending=false") }, 0)
}

func TestUseActionStateRunsOneActionAtATimeWithoutLosingUpdates(t *testing.T) {
	gate := make(chan struct{})
	var running, maxRunning atomic.Int32
	var dispatch func(int)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		sum, d, pending := ui.UseActionState(c, func(_ context.Context, prev, add int) int {
			n := running.Add(1)
			defer running.Add(-1)
			for {
				m := maxRunning.Load()
				if n <= m || maxRunning.CompareAndSwap(m, n) {
					break
				}
			}
			<-gate
			return prev + add
		}, 0)
		dispatch = d
		return ui.Textf(ui.Style{}, "sum=%d pending=%v", sum, pending)
	})
	h := utils.Render(t, app())
	dispatch(1)
	dispatch(10)
	dispatch(100)
	h.Flush()
	h.ExpectText("sum=0 pending=true")
	close(gate)
	h.WaitFor(func() bool { return h.Contains("sum=111 pending=false") }, 0)
	if got := maxRunning.Load(); got != 1 {
		t.Fatalf("%d actions ran at the same time, want 1", got)
	}
}

func TestUseOptimisticRevertsWhenThePassthroughChanges(t *testing.T) {
	var add func(string)
	var setBase func(string)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		base, set := ui.UseState(c, "a")
		v, a := ui.UseOptimistic(c, base, func(cur, opt string) string { return cur + opt })
		add, setBase = a, set
		return ui.Text("value=" + v)
	})
	h := utils.Render(t, app())
	add("+x")
	h.Flush()
	h.ExpectText("value=a+x")
	setBase("b")
	h.Flush()
	h.ExpectText("value=b")
}

func TestUseOptimisticUpdateInATransitionLastsUntilTheTransitionCommits(t *testing.T) {
	var add func(string)
	var setBase func(string)
	var rendered []string
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		base, set := ui.UseState(c, "a")
		v, a := ui.UseOptimistic(c, base, func(cur, opt string) string { return cur + opt })
		add, setBase = a, set
		rendered = append(rendered, v)
		return ui.Text("value=" + v)
	})
	h := utils.Render(t, app())
	h.Root().StartTransition(func() {
		add("+x")
		setBase("b")
	})
	h.Flush()
	if want := []string{"a", "a+x", "b"}; !slices.Equal(rendered, want) {
		t.Fatalf("rendered values %q, want %q", rendered, want)
	}
}

func TestUseSyncExternalStoreSkipsTheRenderWhenTheSnapshotIsUnchanged(t *testing.T) {
	store := newHooksStore(1)
	renders := 0
	viewer := ui.Component0(func(c *ui.Ctx) ui.Node {
		renders++
		return ui.Textf(ui.Style{}, "store=%d", ui.UseSyncExternalStore(c, store.Subscribe, store.Get))
	})
	h := utils.Render(t, viewer())
	before := renders
	store.Set(1)
	h.Flush()
	if renders != before {
		t.Fatalf("writing the same snapshot rendered %d more times", renders-before)
	}
	store.Set(2)
	h.Flush()
	h.ExpectText("store=2")
	if renders != before+1 {
		t.Fatalf("writing a new snapshot rendered %d times, want 1", renders-before)
	}
}

func TestUseSyncExternalStoreShowsTheLastWriteAfterConcurrentWrites(t *testing.T) {
	store := newHooksStore(0)
	viewer := ui.Component0(func(c *ui.Ctx) ui.Node {
		return ui.Textf(ui.Style{}, "store=%d", ui.UseSyncExternalStore(c, store.Subscribe, store.Get))
	})
	h := utils.Render(t, viewer())
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 20 {
				store.Set(g*100 + i)
			}
		})
	}
	wg.Wait()
	store.Set(999)
	h.Flush()
	h.ExpectText("store=999")
}

func TestUseSyncExternalStoreResubscribesWhenItsDepsChange(t *testing.T) {
	storeA, storeB := newHooksStore(1), newHooksStore(100)
	viewer := ui.Component(func(c *ui.Ctx, s *hooksStore[int]) ui.Node {
		return ui.Textf(ui.Style{}, "store=%d", ui.UseSyncExternalStore(c, s.Subscribe, s.Get, s))
	})
	var useB func(bool)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		b, set := ui.UseState(c, false)
		useB = set
		if b {
			return viewer(storeB)
		}
		return viewer(storeA)
	})
	h := utils.Render(t, app())
	useB(true)
	h.Flush()
	h.ExpectText("store=100")
	if a, b := storeA.Listeners(), storeB.Listeners(); a != 0 || b != 1 {
		t.Fatalf("after switching stores: %d listeners on the old store, %d on the new; want 0 and 1", a, b)
	}

	storeA.Set(7)
	storeB.Set(250)
	h.Flush()
	h.ExpectText("store=250")
}

func TestUseSyncExternalStoreUnsubscribesOnUnmount(t *testing.T) {
	store := newHooksStore(1)
	viewer := ui.Component0(func(c *ui.Ctx) ui.Node {
		return ui.Textf(ui.Style{}, "store=%d", ui.UseSyncExternalStore(c, store.Subscribe, store.Get))
	})
	h := utils.Render(t, viewer())
	if n := store.Listeners(); n != 1 {
		t.Fatalf("a mounted viewer holds %d store listeners, want 1", n)
	}
	h.ReRender(ui.Text("gone"))
	if n := store.Listeners(); n != 0 {
		t.Fatalf("an unmounted viewer left %d store listeners, want 0", n)
	}
}

func TestUseSyncExternalStoreCatchesAWriteBetweenRenderAndSubscribe(t *testing.T) {
	store := newHooksStore(1)
	writer := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseLayoutEffect(c, func() ui.Cleanup { store.Set(2); return nil }, ui.OnMount)
		return nil
	})
	viewer := ui.Component0(func(c *ui.Ctx) ui.Node {
		v := ui.UseSyncExternalStore(c, store.Subscribe, store.Get)
		return ui.Col(ui.Props{}, ui.Textf(ui.Style{}, "store=%d", v), writer())
	})
	h := utils.Render(t, viewer())
	h.ExpectText("store=2")
}

func TestUseSyncExternalStoreWithEqualDecidesWhatCountsAsAChange(t *testing.T) {
	type reading struct{ Value, Stamp int }
	store := newHooksStore(reading{Value: 1, Stamp: 1})
	renders := 0
	viewer := ui.Component0(func(c *ui.Ctx) ui.Node {
		renders++
		r := ui.UseSyncExternalStoreWithEqual(c, store.Subscribe, store.Get,
			func(a, b reading) bool { return a.Value == b.Value })
		return ui.Textf(ui.Style{}, "value=%d stamp=%d", r.Value, r.Stamp)
	})
	h := utils.Render(t, viewer())
	before := renders

	store.Set(reading{Value: 1, Stamp: 2})
	h.Flush()
	if renders != before {
		t.Fatalf("a snapshot the equality function calls equal rendered %d more times", renders-before)
	}
	h.ExpectText("value=1 stamp=1")

	store.Set(reading{Value: 2, Stamp: 3})
	h.Flush()
	h.ExpectText("value=2 stamp=3")
}

func TestUseFocusInAHiddenActivityIsNotReachable(t *testing.T) {
	h, f := renderHooksActivityFocus(t)
	if got := h.Root().ActiveFocusID(); got != "visible" {
		t.Fatalf("the auto-focused element is not focused: active %q", got)
	}
	if !f.visible.Focused || f.hidden.ID != "hidden" || f.hidden.Focused {
		t.Fatalf("handles: visible %+v, hidden %+v; want visible focused, hidden rendered and not focused", f.visible, f.hidden)
	}
	if h.Contains("hidden") {
		t.Fatalf("the hidden Activity is on screen:\n%s", h.PlainText())
	}
	for _, key := range []string{"tab", "shift+tab"} {
		h.Press(key)
		if got := h.Root().ActiveFocusID(); got != "visible" {
			t.Fatalf("%s moved focus to %q", key, got)
		}
	}
	if f.visible.Move(ui.FocusDown) {
		t.Fatal("FocusHandle.Move reported a move although the only other focusable is hidden")
	}
}

func TestUseFocusBecomesReachableWhenItsActivityIsRevealed(t *testing.T) {
	h, f := renderHooksActivityFocus(t)
	f.reveal(true)
	h.Flush()

	h.Press("tab")
	if got := h.Root().ActiveFocusID(); got != "hidden" || !f.hidden.Focused || f.visible.Focused {
		t.Fatalf("after Tab: active %q, hidden focused %v, visible focused %v", got, f.hidden.Focused, f.visible.Focused)
	}
	h.Press("tab")
	if got := h.Root().ActiveFocusID(); got != "visible" {
		t.Fatalf("the second Tab moved focus to %q, want visible", got)
	}
}

func TestUseFocusGivesUpFocusWhenItsActivityIsHidden(t *testing.T) {
	h, f := renderHooksActivityFocus(t)
	f.reveal(true)
	h.Flush()
	h.Press("tab")

	f.reveal(false)
	h.Flush()
	if got := h.Root().ActiveFocusID(); got != "visible" || !f.visible.Focused {
		t.Fatalf("after hiding the focused element: active %q, visible focused %v", got, f.visible.Focused)
	}
}

func TestFocusHandleFocusFocusesItsElement(t *testing.T) {
	h, f := renderHooksActivityFocus(t)
	f.reveal(true)
	h.Flush()
	f.hidden.Focus()
	h.Flush()
	if got := h.Root().ActiveFocusID(); got != "hidden" || !f.hidden.Focused {
		t.Fatalf("after Focus(): active %q, handle focused %v", got, f.hidden.Focused)
	}
}

func TestFocusHandleFocusCannotKeepFocusInsideAHiddenActivity(t *testing.T) {
	h, f := renderHooksActivityFocus(t)
	f.hidden.Focus()
	h.Flush()
	if got := h.Root().ActiveFocusID(); got != "visible" || !f.visible.Focused {
		t.Fatalf("after focusing a hidden element: active %q, visible focused %v; want focus back on visible", got, f.visible.Focused)
	}
}

func TestFocusHandleMoveMovesFocusSpatially(t *testing.T) {
	h, f := renderHooksActivityFocus(t)
	f.reveal(true)
	h.Flush()
	if !f.visible.Move(ui.FocusDown) || h.Root().ActiveFocusID() != "hidden" {
		t.Fatalf("Move(FocusDown) from the top element did not reach the one below; active %q", h.Root().ActiveFocusID())
	}
	if f.visible.Move(ui.FocusDown) {
		t.Fatal("Move(FocusDown) from the bottom element reported a move")
	}
	if !f.visible.Move(ui.FocusUp) || h.Root().ActiveFocusID() != "visible" {
		t.Fatalf("Move(FocusUp) did not return to the top element; active %q", h.Root().ActiveFocusID())
	}
}

func TestUseFocusWithoutAnIDGeneratesAUniqueOne(t *testing.T) {
	var handles [2]ui.FocusHandle
	field := ui.Component(func(c *ui.Ctx, i int) ui.Node {
		handles[i] = ui.UseFocus(c, ui.FocusOpts{})
		return ui.TextProps(fmt.Sprintf("field %d focused=%v", i, handles[i].Focused),
			ui.Props{ID: handles[i].ID, Focusable: true})
	})
	h := utils.Render(t, ui.Col(ui.Props{}, field(0), field(1)))
	if handles[0].ID == "" || handles[0].ID == handles[1].ID {
		t.Fatalf("generated IDs %q and %q, want two distinct non-empty IDs", handles[0].ID, handles[1].ID)
	}
	if got := h.Root().ActiveFocusID(); got != handles[0].ID {
		t.Fatalf("with nothing focused, the first registered element did not take focus: active %q", got)
	}
	h.Press("tab")
	h.ExpectText("field 1 focused=true")
	h.ExpectText("field 0 focused=false")
}

// The original drove a mock focus manager that could move focus without notifying subscribers. The
// real one notifies on every change, so a component misses a change only while it is not yet
// subscribed (between its render and its layout effects); these cases move focus at each point of
// a commit, and the trailing blur checks the component still hears announced changes afterwards.
func TestUseFocusRendersTheFocusSetAtAnyPointOfACommit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		focus func(d *hooksFocusDrift)
	}{
		{"set by the test after the field mounted", func(d *hooksFocusDrift) {
			d.mount("")
			d.h.Root().SetFocus("field")
			d.h.Flush()
		}},
		{"set in the batch that mounts the field", func(d *hooksFocusDrift) {
			d.h.Root().FlushSync(func() {
				d.setMounted(true)
				d.h.Root().SetFocus("field")
			})
		}},
		{"set by a child's insertion effect while the field mounts", func(d *hooksFocusDrift) {
			d.mount(hooksFocusFromChildInsertion)
		}},
		{"set by a child's layout effect while the field mounts", func(d *hooksFocusDrift) {
			d.mount(hooksFocusFromChildLayout)
		}},
		{"set by a parent's layout effect while the field mounts", func(d *hooksFocusDrift) {
			d.mount(hooksFocusFromParentLayout)
		}},
		{"set by a passive effect while the field mounts", func(d *hooksFocusDrift) {
			d.mount(hooksFocusFromPassive)
		}},
		{"set by a child's layout effect while the field re-renders", func(d *hooksFocusDrift) {
			d.mount("")
			d.h.Root().FlushSync(func() { d.setStage(hooksFocusFromChildLayout) })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := renderHooksFocusDrift(t)
			d.h.ExpectText("other")
			tc.focus(d)
			if got := d.h.Root().ActiveFocusID(); got != "field" {
				t.Fatalf("focus is on %q, want field", got)
			}
			d.h.ExpectText("field focused")

			d.h.Root().SetFocus("other")
			d.h.Flush()
			d.h.ExpectText("field blurred")
		})
	}
}

func TestUseKeyDeliversToTheNewestSubscriberFirstUntilPropagationStops(t *testing.T) {
	var got []string
	listener := ui.Component(func(c *ui.Ctx, name string) ui.Node {
		ui.UseKey(c, func(ev *ui.KeyEvent) {
			got = append(got, name)
			if name == "newer" && ev.Matches("s") {
				ev.StopPropagation()
			}
		})
		return ui.Text(name)
	})
	h := utils.Render(t, ui.Col(ui.Props{}, listener("older"), listener("newer")))
	h.Press("x")
	if want := []string{"newer", "older"}; !slices.Equal(got, want) {
		t.Fatalf("a key reached subscribers in the order %q, want %q", got, want)
	}
	got = nil
	h.Press("s")
	if want := []string{"newer"}; !slices.Equal(got, want) {
		t.Fatalf("a key whose propagation was stopped reached %q, want %q", got, want)
	}
}

func TestUseKeyStopsReceivingKeysAfterUnmount(t *testing.T) {
	presses := 0
	var setShown func(bool)
	listener := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseKey(c, func(*ui.KeyEvent) { presses++ })
		return ui.Text("listening")
	})
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		shown, set := ui.UseState(c, true)
		setShown = set
		if !shown {
			return ui.Text("gone")
		}
		return listener()
	})
	h := utils.Render(t, app())
	h.Press("x")
	setShown(false)
	h.Flush()
	h.Press("x")
	if presses != 1 {
		t.Fatalf("the handler saw %d presses, want 1 (the one before unmount)", presses)
	}
}

func TestUseClipboardCopyWritesTheTerminalClipboard(t *testing.T) {
	var clip ui.ClipboardHandle
	h := utils.Render(t, hooksClipboardViewer(&clip))
	clip.Copy("hello-matrix")
	h.Flush()
	h.ExpectText("clip=hello-matrix")
	if got := h.Terminal().Clipboard(); got != "hello-matrix" {
		t.Fatalf("terminal clipboard %q, want hello-matrix", got)
	}
	if got, ok := clip.Read(); !ok || got != "hello-matrix" {
		t.Fatalf("Read() = (%q, %v), want (hello-matrix, true)", got, ok)
	}
}

func TestUseClipboardReadReturnsTheTerminalClipboardAsItIsNow(t *testing.T) {
	var clip ui.ClipboardHandle
	h := utils.Render(t, hooksClipboardViewer(&clip))
	if got, ok := clip.Read(); ok || got != "" {
		t.Fatalf("Read() of an empty clipboard = (%q, %v), want (\"\", false)", got, ok)
	}
	_ = h.Terminal().CopyClipboard("copied elsewhere")
	if got, ok := clip.Read(); !ok || got != "copied elsewhere" {
		t.Fatalf("Read() = (%q, %v), want (copied elsewhere, true)", got, ok)
	}
}

func TestUseClipboardStartsWithTheTerminalClipboard(t *testing.T) {
	var clip ui.ClipboardHandle
	h := utils.Render(t, ui.Text("idle"))
	_ = h.Terminal().CopyClipboard("seed")
	h.ReRender(hooksClipboardViewer(&clip))
	h.ExpectText("clip=seed")
}

func TestUseAppSetTitleSetsTheTerminalTitle(t *testing.T) {
	var app ui.AppHandle
	h := utils.Render(t, hooksAppProbe(&app))
	app.SetTitle("Custom Title")
	if got := h.Terminal().Title(); got != "Custom Title" {
		t.Fatalf("terminal title %q, want Custom Title", got)
	}
}

func TestUseAppSetThemeSwitchesTheApplicationTheme(t *testing.T) {
	var app ui.AppHandle
	h := utils.Render(t, hooksAppProbe(&app))
	if got := app.Theme(); got != h.Root().Theme() {
		t.Fatalf("Theme() = %q, want the root's %q", got.Name, h.Root().Theme().Name)
	}
	app.SetTheme(&ui.Nord)
	h.Flush()
	h.ExpectText("theme=" + ui.Nord.Name)
	if h.Root().Theme() != &ui.Nord || app.Theme() != &ui.Nord {
		t.Fatalf("after SetTheme(Nord): root theme %q, Theme() %q", h.Root().Theme().Name, app.Theme().Name)
	}
}

func TestUseAppReportsTheRootCapabilitiesAndClock(t *testing.T) {
	caps := ui.Capabilities{ColorProfile: ui.ProfileANSI256, KittyGraphics: true, CellWidthPx: 9, CellHeightPx: 18}
	var app ui.AppHandle
	h := utils.Render(t, hooksAppProbe(&app), utils.WithCapabilities(caps))
	if got := app.Capabilities(); got != caps {
		t.Fatalf("Capabilities() = %+v, want %+v", got, caps)
	}
	if app.Clock() != ui.Clock(h.Clock()) {
		t.Fatal("Clock() is not the root's clock")
	}
}

func TestUseAppMoveFocusMovesFocusSpatially(t *testing.T) {
	var app ui.AppHandle
	field := ui.Component(func(c *ui.Ctx, id string) ui.Node {
		h := ui.UseFocus(c, ui.FocusOpts{ID: id})
		return ui.TextProps(id, ui.Props{ID: h.ID, Focusable: true, Style: ui.Style{Width: ui.Cells(6)}})
	})
	h := utils.Render(t, ui.Row(ui.Props{}, field("left"), field("right"), hooksAppProbe(&app)))
	if !app.MoveFocus(ui.FocusRight) || h.Root().ActiveFocusID() != "right" {
		t.Fatalf("MoveFocus(FocusRight) from left: active %q, want right", h.Root().ActiveFocusID())
	}
	if app.MoveFocus(ui.FocusRight) {
		t.Fatal("MoveFocus(FocusRight) from the rightmost focusable reported a move")
	}
}

func TestUseAppQuitFromAnotherGoroutineStopsTheEventLoop(t *testing.T) {
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		quit := ui.UseApp(c).Quit
		ui.UseEffect(c, func() ui.Cleanup {
			go quit()
			return nil
		}, ui.OnMount)
		return ui.Text("quitting")
	})
	l := utils.Run(t, app(), utils.WithSize(20, 2))
	if err := l.Wait(5 * time.Second); err != nil {
		t.Fatalf("Run returned %v after Quit, want nil", err)
	}
}

func TestUseIntervalTicksOnTheClockAndSeesTheLatestState(t *testing.T) {
	ticker := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, setN := ui.UseState(c, 0)
		ui.UseInterval(c, time.Second, func() { setN(n + 1) })
		return ui.Textf(ui.Style{}, "ticks=%d", n)
	})
	h := utils.Render(t, ticker())
	h.Advance(999 * time.Millisecond)
	h.ExpectText("ticks=0")
	h.Advance(time.Millisecond)
	h.ExpectText("ticks=1")
	h.Advance(2 * time.Second)
	h.ExpectText("ticks=3")
}

func TestUseIntervalRestartsWhenItsPeriodChanges(t *testing.T) {
	ticks := 0
	ticker := ui.Component(func(c *ui.Ctx, every time.Duration) ui.Node {
		ui.UseInterval(c, every, func() { ticks++ })
		return ui.Text("ticker")
	})
	h := utils.Render(t, ticker(time.Second))
	h.Advance(1500 * time.Millisecond)
	h.ReRender(ticker(200 * time.Millisecond))
	h.Advance(time.Second)
	if ticks != 6 {
		t.Fatalf("1 tick at 1s then 1s at 200ms gave %d ticks, want 6", ticks)
	}
}

func TestUseIntervalNeverTicksWhenDisabledOrUnmounted(t *testing.T) {
	for _, tc := range []struct {
		name    string
		every   time.Duration
		unmount bool
	}{
		{"zero period", 0, false},
		{"negative period", -time.Second, false},
		{"unmounted", time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ticks := 0
			ticker := ui.Component0(func(c *ui.Ctx) ui.Node {
				ui.UseInterval(c, tc.every, func() { ticks++ })
				return ui.Text("ticker")
			})
			h := utils.Render(t, ticker())
			if tc.unmount {
				h.ReRender(ui.Text("gone"))
			}
			h.Advance(10 * time.Second)
			if ticks != 0 {
				t.Fatalf("ticked %d times, want 0", ticks)
			}
			if n := h.Clock().PendingCount(); n != 0 {
				t.Fatalf("%d timers are still scheduled", n)
			}
		})
	}
}

func TestUseTimeoutFiresOnceAfterItsDelay(t *testing.T) {
	fired := 0
	alarm := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseTimeout(c, time.Second, func() { fired++ })
		return ui.Text("alarm")
	})
	h := utils.Render(t, alarm())
	h.Advance(999 * time.Millisecond)
	if fired != 0 {
		t.Fatalf("fired %d times before its delay", fired)
	}
	h.Advance(time.Millisecond)
	h.Advance(10 * time.Second)
	if fired != 1 {
		t.Fatalf("fired %d times, want 1", fired)
	}
}

func TestUseTimeoutRestartsWhenItsDelayChanges(t *testing.T) {
	var firedAt []time.Duration
	var h *utils.Harness
	start := utils.DefaultEpoch
	alarm := ui.Component(func(c *ui.Ctx, after time.Duration) ui.Node {
		ui.UseTimeout(c, after, func() { firedAt = append(firedAt, h.Clock().Now().Sub(start)) })
		return ui.Text("alarm")
	})
	h = utils.Render(t, alarm(time.Second))
	h.Advance(500 * time.Millisecond)
	h.ReRender(alarm(2 * time.Second))
	h.Advance(5 * time.Second)
	if want := []time.Duration{2500 * time.Millisecond}; !slices.Equal(firedAt, want) {
		t.Fatalf("fired at %v, want %v", firedAt, want)
	}
}

func TestUseTimeoutNeverFiresWhenDisabledOrUnmounted(t *testing.T) {
	for _, tc := range []struct {
		name    string
		after   time.Duration
		unmount bool
	}{
		{"negative delay", -time.Millisecond, false},
		{"unmounted before the delay", time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fired := 0
			alarm := ui.Component0(func(c *ui.Ctx) ui.Node {
				ui.UseTimeout(c, tc.after, func() { fired++ })
				return ui.Text("alarm")
			})
			h := utils.Render(t, alarm())
			if tc.unmount {
				h.ReRender(ui.Text("gone"))
			}
			h.Advance(10 * time.Second)
			if fired != 0 {
				t.Fatalf("fired %d times, want 0", fired)
			}
		})
	}
}

func TestUseImperativeHandleExposesTheHandleOnlyWhileMounted(t *testing.T) {
	type api struct{ Name string }
	var ref ui.Ref[api]
	var setShown func(bool)
	child := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseImperativeHandle(c, &ref, func() api { return api{Name: "handle"} }, ui.OnMount)
		return ui.Text("child")
	})
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		shown, set := ui.UseState(c, true)
		setShown = set
		if !shown {
			return nil
		}
		return child()
	})
	h := utils.Render(t, app())
	if ref.Current.Name != "handle" {
		t.Fatalf("while mounted the ref holds %+v, want the handle", ref.Current)
	}
	setShown(false)
	h.Flush()
	if ref.Current != (api{}) {
		t.Fatalf("after unmount the ref holds %+v, want the zero value", ref.Current)
	}
}

func TestUseImperativeHandleRecreatesTheHandleWhenDepsChange(t *testing.T) {
	type api struct{ Name string }
	var ref ui.Ref[api]
	creates := 0
	child := ui.Component(func(c *ui.Ctx, name string) ui.Node {
		ui.UseImperativeHandle(c, &ref, func() api { creates++; return api{Name: name} }, name)
		return ui.Text("child")
	})
	h := utils.Render(t, child("a"))
	h.ReRender(child("a"))
	h.ReRender(child("b"))
	if creates != 2 || ref.Current.Name != "b" {
		t.Fatalf("over renders a, a, b: %d creates and ref %+v; want 2 creates and name b", creates, ref.Current)
	}
}

func TestUseEffectEventIsStableAcrossRenders(t *testing.T) {
	effectRuns := 0
	var setN func(int)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, set := ui.UseState(c, 0)
		setN = set
		onTick := ui.UseEffectEvent(c, func() int { return n })
		ui.UseEffect(c, func() ui.Cleanup { effectRuns++; return nil }, onTick)
		return ui.Textf(ui.Style{}, "n=%d", n)
	})
	h := utils.Render(t, app())
	for i := 1; i <= 2; i++ {
		setN(i)
		h.Flush()
	}
	h.ExpectText("n=2")
	if effectRuns != 1 {
		t.Fatalf("an effect depending on the UseEffectEvent function ran %d times over 3 renders, want 1", effectRuns)
	}
}

func TestUseEffectEventCallsTheLatestRendersFunction(t *testing.T) {
	var first func() string
	var setN func(int)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, set := ui.UseState(c, 0)
		setN = set
		ev := ui.UseEffectEvent(c, func() string { return fmt.Sprint("n=", n) })
		if first == nil {
			first = ev
		}
		return ui.Text("x")
	})
	h := utils.Render(t, app())
	setN(7)
	h.Flush()
	if got := first(); got != "n=7" {
		t.Fatalf("the function from the first render returned %q, want the latest render's n=7", got)
	}
}

func TestUseEffectEventForwardsVariadicArguments(t *testing.T) {
	var join func(sep string, parts ...string) string
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		join = ui.UseEffectEvent(c, func(sep string, parts ...string) string { return strings.Join(parts, sep) })
		return ui.Text("x")
	})
	utils.Render(t, app())
	if got := join("+", "a", "b", "c"); got != "a+b+c" {
		t.Fatalf("join(+, a, b, c) = %q", got)
	}
	if got := join("+"); got != "" {
		t.Fatalf("join(+) = %q, want empty", got)
	}
}

func TestUseEffectEventRejectsANonFunction(t *testing.T) {
	var caught error
	bad := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseEffectEvent(c, 42)
		return ui.Text("unreachable")
	})
	utils.Render(t, ui.ErrorBoundary(ui.ErrorBoundaryProps{
		Fallback: func(err error, _ string, _ func()) ui.Node { caught = err; return ui.Text("caught") },
	}, bad()))
	if caught == nil || caught.Error() != "matrix: UseEffectEvent needs a function" {
		t.Fatalf("error boundary caught %v", caught)
	}
}

func TestUseEffectEventFastPathsStayStableAndInvokeLatest(t *testing.T) {
	var firstZero func()
	var firstDur func(time.Duration)
	var setN func(int)
	var gotZero int
	var gotDur time.Duration
	effectRuns := 0

	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		n, set := ui.UseState(c, 1)
		setN = set
		zeroFn := ui.UseEffectEvent(c, func() { gotZero = n })
		durFn := ui.UseEffectEvent(c, func(dt time.Duration) { gotDur = dt * time.Duration(n) })
		if firstZero == nil {
			firstZero = zeroFn
			firstDur = durFn
		}
		ui.UseEffect(c, func() ui.Cleanup { effectRuns++; return nil }, zeroFn, durFn)
		return ui.Textf(ui.Style{}, "n=%d", n)
	})
	h := utils.Render(t, app())
	setN(5)
	h.Flush()

	firstZero()
	firstDur(10 * time.Millisecond)
	if gotZero != 5 || gotDur != 50*time.Millisecond {
		t.Fatalf("got (%d, %v), want (5, 50ms)", gotZero, gotDur)
	}
	if effectRuns != 1 {
		t.Fatalf("effect depending on fast-path UseEffectEvents ran %d times, want 1", effectRuns)
	}
}

func TestUseFrameMountsTogglesAndUnmountsCleanly(t *testing.T) {
	var setActive func(bool)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		active, set := ui.UseState(c, true)
		setActive = set
		ui.UseFrame(c, active, func(time.Duration) {})
		return ui.Textf(ui.Style{}, "active=%t", active)
	})
	h := utils.Render(t, app())
	h.ExpectText("active=true")
	setActive(false)
	h.Flush()
	h.ExpectText("active=false")
}

func TestUseFrameWithHostNodeInvalidateDrivesCanvasWithoutRerenders(t *testing.T) {
	var renders atomic.Int32
	var ticks atomic.Int32
	var canvasNode atomic.Pointer[ui.HostNode]

	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		renders.Add(1)
		ui.UseFrame(c, true, func(dt time.Duration) {
			if dt <= 0 {
				return
			}
			ticks.Add(1)
			if node := canvasNode.Load(); node != nil {
				node.Invalidate()
			}
		})
		return ui.Canvas(func(b *ui.Buffer, r ui.Rect) {
			b.DrawText(r.X, r.Y, r.W, fmt.Sprintf("tick=%d", ticks.Load()), ui.DefaultColor, ui.NoColor, ui.NoColor, 0, "")
		}, ui.Props{
			Style:         ui.Style{Width: ui.Cells(20), Height: ui.Cells(3)},
			CanvasVersion: 1,
			Ref: func(n *ui.HostNode) {
				canvasNode.Store(n)
			},
		})
	})

	l := utils.Run(t, app(), utils.WithSize(40, 10))
	l.WaitFor(func() bool { return ticks.Load() >= 3 && l.Root().LastFrameStats().CanvasOnlyPaint }, 3*time.Second)

	if got := renders.Load(); got != 1 {
		t.Fatalf("UseFrame + HostNode.Invalidate caused React re-renders: got %d, want 1", got)
	}
	stats := l.Root().LastFrameStats()
	if !stats.CanvasOnlyPaint {
		t.Fatalf("expected CanvasOnlyPaint=true, got stats=%+v", stats)
	}
	if stats.LayoutVisited != 0 {
		t.Fatalf("expected LayoutVisited=0 on UseFrame canvas repaint, got %d", stats.LayoutVisited)
	}
}

func TestUseDebugValueKeepsHookOrder(t *testing.T) {
	var setN func(int)
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseDebugValue(c, "label")
		n, set := ui.UseState(c, 1)
		setN = set
		ui.UseDebugValue(c, n, func(v any) any { return fmt.Sprint("n is ", v) })
		return ui.Textf(ui.Style{}, "n=%d", n)
	})
	h := utils.Render(t, app())
	setN(2)
	h.Flush()
	h.ExpectText("n=2")
}

// hooksVisibleLines returns the screen's non-blank lines with trailing padding removed.
func hooksVisibleLines(h *utils.Harness) []string {
	var lines []string
	for line := range strings.SplitSeq(h.PlainText(), "\n") {
		if line = strings.TrimRight(line, " "); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func hooksRecoverPanic(fn func()) (p any) {
	defer func() { p = recover() }()
	fn()
	return nil
}

// hooksOrderError renders a component that calls hooks(c, false) and then hooks(c, true) under an
// error boundary and returns the error the boundary caught.
func hooksOrderError(t *testing.T, hooks func(c *ui.Ctx, changed bool)) error {
	t.Helper()
	var caught error
	var change func(bool)
	probe := ui.Component0(func(c *ui.Ctx) ui.Node {
		changed, set := ui.UseState(c, false)
		change = set
		hooks(c, changed)
		return ui.Text("ok")
	})
	h := utils.Render(t, ui.ErrorBoundary(ui.ErrorBoundaryProps{
		Fallback: func(err error, _ string, _ func()) ui.Node { caught = err; return ui.Text("error") },
	}, probe()))
	change(true)
	h.Flush()
	return caught
}

// hooksRenderWithStableCallbacks renders body under a parent that re-renders on every call of the
// returned bump, handing body a UseCallback result with OnMount deps and a state setter.
func hooksRenderWithStableCallbacks(t *testing.T, body func(c *ui.Ctx, onPress func(), setV func(int)) ui.Node) (bump func()) {
	var setN func(int)
	n := 0
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		v, set := ui.UseState(c, 0)
		setN, n = set, v
		_, setV := ui.UseState(c, 0)
		onPress := ui.UseCallback(c, func() {}, ui.OnMount)
		return ui.Col(ui.Props{}, ui.Textf(ui.Style{}, "n=%d", v), body(c, onPress, setV))
	})
	h := utils.Render(t, app())
	return func() {
		setN(n + 1)
		h.Flush()
	}
}

func hooksUseEffectOfKind(c *ui.Ctx, kind string, create func() ui.Cleanup, deps ...any) {
	switch kind {
	case "insertion":
		ui.UseInsertionEffect(c, create, deps...)
	case "layout":
		ui.UseLayoutEffect(c, create, deps...)
	default:
		ui.UseEffect(c, create, deps...)
	}
}

// hooksLoggedEffects declares an insertion, a layout and a passive effect that log each run and
// cleanup with label.
func hooksLoggedEffects(c *ui.Ctx, log *[]string, label string, deps ...any) {
	for _, kind := range []string{"insertion", "layout", "passive"} {
		hooksUseEffectOfKind(c, kind, func() ui.Cleanup {
			*log = append(*log, kind+" run "+label)
			return func() { *log = append(*log, kind+" cleanup "+label) }
		}, deps...)
	}
}

// hooksPendingResource returns a resource whose loader blocks until the test ends.
func hooksPendingResource(t *testing.T) *ui.Resource[string] {
	gate := make(chan struct{})
	t.Cleanup(func() { close(gate) })
	return ui.NewResource(context.Background(), func(context.Context) (string, error) {
		<-gate
		return "late", nil
	})
}

type hooksStore[T any] struct {
	mu        sync.Mutex
	val       T
	listeners map[int]func()
	nextID    int
}

func newHooksStore[T any](initial T) *hooksStore[T] {
	return &hooksStore[T]{val: initial, listeners: map[int]func(){}}
}

func (s *hooksStore[T]) Get() T {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.val
}

func (s *hooksStore[T]) Set(next T) {
	s.mu.Lock()
	s.val = next
	notify := make([]func(), 0, len(s.listeners))
	for _, fn := range s.listeners {
		notify = append(notify, fn)
	}
	s.mu.Unlock()
	for _, fn := range notify {
		fn()
	}
}

func (s *hooksStore[T]) Subscribe(fn func()) ui.Cleanup {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	id := s.nextID
	s.listeners[id] = fn
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.listeners, id)
	}
}

func (s *hooksStore[T]) Listeners() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.listeners)
}

type hooksActivityFocus struct {
	visible, hidden ui.FocusHandle
	reveal          func(bool)
}

// renderHooksActivityFocus renders an auto-focused "visible" element above a "hidden" one whose
// Activity starts hidden; reveal toggles that Activity.
func renderHooksActivityFocus(t *testing.T) (*utils.Harness, *hooksActivityFocus) {
	f := &hooksActivityFocus{}
	button := ui.Component(func(c *ui.Ctx, id string) ui.Node {
		h := ui.UseFocus(c, ui.FocusOpts{ID: id, AutoFocus: id == "visible"})
		if id == "visible" {
			f.visible = h
		} else {
			f.hidden = h
		}
		return ui.TextProps(id, ui.Props{ID: h.ID, Focusable: true})
	})
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		shown, set := ui.UseState(c, false)
		f.reveal = set
		mode := ui.ActivityHidden
		if shown {
			mode = ui.ActivityVisible
		}
		return ui.Col(ui.Props{},
			ui.Activity(ui.ActivityVisible, button("visible")),
			ui.Activity(mode, button("hidden")),
		)
	})
	return utils.Render(t, app(), utils.WithSize(20, 4)), f
}

const (
	hooksFocusFromChildInsertion = "child insertion effect"
	hooksFocusFromChildLayout    = "child layout effect"
	hooksFocusFromParentLayout   = "parent layout effect"
	hooksFocusFromPassive        = "passive effect"
)

type hooksFocusDrift struct {
	h          *utils.Harness
	setMounted func(bool)
	setStage   func(string)
}

// mount mounts the "field" in one batch with the stage that decides which effect focuses it.
func (d *hooksFocusDrift) mount(stage string) {
	d.h.Root().FlushSync(func() {
		d.setMounted(true)
		d.setStage(stage)
	})
}

// renderHooksFocusDrift renders an auto-focused "other" element; once mounted, a "field" element
// follows it, and the effect named by the current stage moves focus to the field.
func renderHooksFocusDrift(t *testing.T) *hooksFocusDrift {
	d := &hooksFocusDrift{}
	focusAt := func(c *ui.Ctx, use func(*ui.Ctx, func() ui.Cleanup, ...any), stage, at string) {
		use(c, func() ui.Cleanup {
			if stage == at {
				d.h.Root().SetFocus("field")
			}
			return nil
		}, stage)
	}
	trigger := ui.Component(func(c *ui.Ctx, stage string) ui.Node {
		focusAt(c, ui.UseInsertionEffect, stage, hooksFocusFromChildInsertion)
		focusAt(c, ui.UseLayoutEffect, stage, hooksFocusFromChildLayout)
		return nil
	})
	// Every focus change re-renders the tree from the root; Memo keeps the field out of that, so
	// only UseFocus's own subscription can update what it shows.
	field := ui.Memo(func(c *ui.Ctx, stage string) ui.Node {
		h := ui.UseFocus(c, ui.FocusOpts{ID: "field"})
		label := "field blurred"
		if h.Focused {
			label = "field focused"
		}
		return ui.Col(ui.Props{}, ui.TextProps(label, ui.Props{ID: h.ID, Focusable: true}), trigger(stage))
	})
	other := ui.Component0(func(c *ui.Ctx) ui.Node {
		h := ui.UseFocus(c, ui.FocusOpts{ID: "other", AutoFocus: true})
		return ui.TextProps("other", ui.Props{ID: h.ID, Focusable: true})
	})
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		mounted, setMounted := ui.UseState(c, false)
		stage, setStage := ui.UseState(c, "")
		d.setMounted, d.setStage = setMounted, setStage
		focusAt(c, ui.UseLayoutEffect, stage, hooksFocusFromParentLayout)
		focusAt(c, ui.UseEffect, stage, hooksFocusFromPassive)
		var f ui.Node
		if mounted {
			f = field(stage)
		}
		return ui.Col(ui.Props{}, other(), f)
	})
	d.h = utils.Render(t, app())
	return d
}

func hooksClipboardViewer(handle *ui.ClipboardHandle) ui.Node {
	return ui.Component0(func(c *ui.Ctx) ui.Node {
		*handle = ui.UseClipboard(c)
		return ui.Text("clip=" + handle.Text)
	})()
}

func hooksAppProbe(handle *ui.AppHandle) ui.Node {
	return ui.Component0(func(c *ui.Ctx) ui.Node {
		*handle = ui.UseApp(c)
		return ui.Text("theme=" + ui.UseTheme(c).Name)
	})()
}
