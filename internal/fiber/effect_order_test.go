package fiber

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/vdom"
)

// When several effects re-run in one commit, every cleanup of the previous render runs before
// any of the new effect callbacks (React: all destroy functions, then all create functions).
// Otherwise two components that exchange a name they register under tear down each other's
// fresh registration: A releases "x" and takes "y", then B's cleanup releases "y" - A's.
func TestEffectCleanupsRunBeforeAnyNewEffect(t *testing.T) {
	for _, kind := range []string{"layout", "passive"} {
		t.Run(kind, func(t *testing.T) {
			registry := map[string]string{}
			var log []string
			type props struct{ id, name string }
			comp := func(c *Ctx, p props) vdom.Node {
				effect := func() Cleanup {
					log = append(log, "create "+p.id+"="+p.name)
					registry[p.name] = p.id
					return func() {
						log = append(log, "destroy "+p.id+"="+p.name)
						delete(registry, p.name)
					}
				}
				if kind == "layout" {
					UseLayoutEffect(c, effect, p.name)
				} else {
					UseEffect(c, effect, p.name)
				}
				return vdom.Text(p.id+":"+p.name, vdom.HostProps{})
			}
			var setSwapped func(bool)
			root := func(c *Ctx) vdom.Node {
				swapped, set := UseState(c, false)
				setSwapped = set
				a, b := "x", "y"
				if swapped {
					a, b = "y", "x"
				}
				return vdom.Box(vdom.HostProps{},
					FC(comp, props{id: "A", name: a}),
					FC(comp, props{id: "B", name: b}),
				)
			}
			rec := NewReconciler(nil, nil)
			rec.Render(FC0(root))
			settle(t, rec)
			if registry["x"] != "A" || registry["y"] != "B" {
				t.Fatalf("after mount: %v", registry)
			}
			log = nil
			setSwapped(true)
			settle(t, rec)

			var got []string
			for k, v := range registry {
				got = append(got, k+"="+v)
			}
			sort.Strings(got)
			if strings.Join(got, " ") != "x=B y=A" {
				t.Fatalf("after the two components exchanged names the registry is %v, want [x=B y=A]\neffect order: %v", got, log)
			}
			firstCreate := -1
			for i, e := range log {
				if strings.HasPrefix(e, "create") && firstCreate < 0 {
					firstCreate = i
				}
				if strings.HasPrefix(e, "destroy") && firstCreate >= 0 {
					t.Fatalf("a cleanup ran after a new effect: %v", log)
				}
			}
			if len(log) != 4 {
				t.Fatalf("expected 2 cleanups and 2 effects, got %v", log)
			}
		})
	}
}

// The same ordering is what keeps focus registration intact when focus ids move between
// components in one commit - a list whose rows are keyed by item but focusable by position
// ("row-0", "row-1", ...) and gets a new row at the top.
func TestFocusIdsShiftingBetweenRowsStayRegistered(t *testing.T) {
	services := &testFocusRegistry{mockServices: newMockServices(NewFakeClock(time.Unix(0, 0)), 80, 24), ids: map[string]bool{}}
	type rowProps struct {
		item string
		idx  int
	}
	row := func(c *Ctx, p rowProps) vdom.Node {
		UseFocus(c, FocusOpts{ID: fmt.Sprintf("row-%d", p.idx)})
		return vdom.Text(p.item, vdom.HostProps{})
	}
	var setItems func([]string)
	root := func(c *Ctx, _ struct{}) vdom.Node {
		items, set := UseState(c, []string{"b", "c", "d"})
		setItems = set
		kids := make([]vdom.Node, len(items))
		for i, it := range items {
			el := FC(row, rowProps{item: it, idx: i})
			el.Key = it
			kids[i] = el
		}
		return vdom.Box(vdom.HostProps{}, kids...)
	}
	rec := NewReconciler(nil, services)
	rec.Render(FC(root, struct{}{}))
	settle(t, rec)
	if len(services.ids) != 3 {
		t.Fatalf("after mount %d ids registered: %v", len(services.ids), services.ids)
	}
	setItems([]string{"a", "b", "c", "d"}) // every existing row moves down one position
	settle(t, rec)
	for i := 0; i < 4; i++ {
		if id := fmt.Sprintf("row-%d", i); !services.ids[id] {
			t.Fatalf("after inserting a row at the top, focus id %q is no longer registered (registered: %v)", id, services.ids)
		}
	}
}

// testFocusRegistry registers focus ids the way the runtime's FocusManager does: by id.
type testFocusRegistry struct {
	*mockServices
	ids map[string]bool
}

func (a *testFocusRegistry) RegisterFocus(id string, autoFocus bool) (bool, func(), Cleanup) {
	a.ids[id] = true
	return false, func() {}, func() { delete(a.ids, id) }
}
