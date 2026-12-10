package fiber

import (
	"errors"
	"testing"

	"github.com/nickheyer/matrix/internal/vdom"
)

// A cleanup that panics while its whole subtree - ErrorBoundary included - is being unmounted
// must be reported to the nearest boundary that is still mounted. The unmounted boundary can
// neither show a fallback nor be retried, so handing it the error would swallow it.
func TestCleanupPanicSkipsUnmountedErrorBoundary(t *testing.T) {
	for _, layoutEffect := range []bool{false, true} {
		name := "passive"
		if layoutEffect {
			name = "layout"
		}
		t.Run(name, func(t *testing.T) {
			var setShow func(bool)
			var innerErrs, outerErrs int

			child := func(c *Ctx) vdom.Node {
				eff := func() Cleanup {
					return func() { panic(errors.New("cleanup boom")) }
				}
				if layoutEffect {
					UseLayoutEffect(c, eff)
				} else {
					UseEffect(c, eff)
				}
				return vdom.Text("child", vdom.HostProps{})
			}
			app := func(c *Ctx) vdom.Node {
				show, set := UseState(c, true)
				setShow = set
				var content vdom.Node = vdom.Text("gone", vdom.HostProps{})
				if show {
					content = vdom.ErrorBoundary(vdom.ErrorBoundaryProps{
						Fallback: func(err error, stack string, reset func()) vdom.Node {
							return vdom.Text("inner fallback", vdom.HostProps{})
						},
						OnError: func(error, string) { innerErrs++ },
					}, FC0(child))
				}
				return vdom.ErrorBoundary(vdom.ErrorBoundaryProps{
					Fallback: func(err error, stack string, reset func()) vdom.Node {
						return vdom.Text("outer fallback: "+err.Error(), vdom.HostProps{})
					},
					OnError: func(error, string) { outerErrs++ },
				}, vdom.Box(vdom.HostProps{}, content))
			}

			rec := NewReconciler(nil, nil)
			rec.Render(FC0(app))
			settle(t, rec)
			if got := hostTexts(rec.Container()); len(got) != 1 || got[0] != "child" {
				t.Fatalf("mount: got %v", got)
			}

			setShow(false)
			settle(t, rec)

			if innerErrs != 0 {
				t.Fatalf("the unmounted boundary was handed the error (%d calls)", innerErrs)
			}
			if outerErrs != 1 {
				t.Fatalf("the mounted boundary got %d errors, want 1", outerErrs)
			}
			if got := hostTexts(rec.Container()); len(got) != 1 || got[0] != "outer fallback: cleanup boom" {
				t.Fatalf("expected the outer fallback, got %v", got)
			}
		})
	}
}

// With no mounted boundary left above the unmounted one, the error is fatal rather than lost.
func TestCleanupPanicWithOnlyUnmountedBoundaryIsFatal(t *testing.T) {
	var setShow func(bool)
	child := func(c *Ctx) vdom.Node {
		UseEffect(c, func() Cleanup {
			return func() { panic(errors.New("cleanup boom")) }
		})
		return vdom.Text("child", vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		show, set := UseState(c, true)
		setShow = set
		if !show {
			return nil
		}
		return vdom.ErrorBoundary(vdom.ErrorBoundaryProps{
			Fallback: func(err error, stack string, reset func()) vdom.Node {
				return vdom.Text("fallback", vdom.HostProps{})
			},
		}, FC0(child))
	}
	rec := NewReconciler(nil, nil)
	rec.Render(FC0(app))
	settle(t, rec)

	setShow(false)
	rec.PerformWork(0)
	rec.FlushPassiveEffects()
	defer func() {
		if recover() == nil {
			t.Fatalf("a cleanup panic under an unmounted boundary was swallowed")
		}
	}()
	rec.PerformWork(0)
}
