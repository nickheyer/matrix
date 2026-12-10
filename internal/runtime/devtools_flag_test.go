package runtime

import (
	"testing"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/internal/vdom"
)

func someOtherInspector(c *fiber.Ctx) vdom.Node { return vdom.Text("inspector", vdom.HostProps{}) }

func flameNames(n *FlameNode, out *[]string) {
	if n == nil {
		return
	}
	*out = append(*out, n.Name)
	for _, ch := range n.Children {
		flameNames(ch, out)
	}
}

// The DevTools overlay is kept out of the commit flamegraph because its Portal says it is
// DevTools - whatever the component a DevToolsFactory renders happens to be called.
func TestFlameTreeExcludesDevToolsPortalByFlagNotByName(t *testing.T) {
	opts := DefaultOptions()
	opts.Terminal = term.NewMemoryTerminal(40, 10)
	opts.Headless = true
	opts.EnableDevTools = true
	opts.DevToolsFactory = func(*Engine) vdom.Node { return fiber.FC0(someOtherInspector) }
	app := func(c *fiber.Ctx) vdom.Node {
		return vdom.Box(vdom.HostProps{},
			vdom.Text("app", vdom.HostProps{}),
			// An application Portal is profiled like any other part of the application.
			vdom.Portal(vdom.PortalProps{ZIndex: 5}, fiber.FC0(someOtherInspector)),
		)
	}
	eng, err := NewEngine(app, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Quit()
	eng.FlushSync()
	eng.ToggleDevTools()
	eng.FlushSync()

	snap := eng.reconciler.Snapshot()
	var devPortals, appPortals int
	var walk func(*fiber.FiberSnapshot)
	walk = func(s *fiber.FiberSnapshot) {
		if s.Tag == fiber.Portal {
			if s.DevTools {
				devPortals++
			} else {
				appPortals++
			}
		}
		for _, ch := range s.Children {
			walk(ch)
		}
	}
	walk(snap)
	if devPortals != 1 || appPortals != 1 {
		t.Fatalf("snapshot has %d DevTools portals and %d application portals, want 1 and 1", devPortals, appPortals)
	}

	root, _ := BuildFlameTree(snap)
	var names []string
	flameNames(root, &names)
	inspectors := 0
	for _, n := range names {
		if n == "runtime.someOtherInspector" || n == "someOtherInspector" {
			inspectors++
		}
	}
	if inspectors != 1 {
		t.Fatalf("flame tree lists the inspector component %d times, want 1 (the application's own, not DevTools'): %v", inspectors, names)
	}
}
