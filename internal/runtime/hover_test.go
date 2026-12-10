package runtime

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/internal/vdom"
)

func hoverLog(log *[]string, name string) layout.EventHandlers {
	return layout.EventHandlers{
		OnMouseEnter: func(*layout.SyntheticMouseEvent) { *log = append(*log, "enter "+name) },
		OnMouseLeave: func(*layout.SyntheticMouseEvent) { *log = append(*log, "leave "+name) },
		OnMouseUp:    func(*layout.SyntheticMouseEvent) { *log = append(*log, "up "+name) },
	}
}

func newHoverEngine(t *testing.T, root func(c *fiber.Ctx) vdom.Node) (*Engine, *term.MemoryTerminal) {
	t.Helper()
	mem := term.NewMemoryTerminal(40, 6)
	mem.SetCapabilities(term.Capabilities{ColorProfile: style.ProfileTrueColor, MouseSGR: true, MouseShapes: true})
	opts := DefaultOptions()
	opts.Terminal = mem
	opts.Headless = true
	opts.EnableDevTools = false
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng.FlushSync()
	return eng, mem
}

// When the hovered element is unmounted and the pointer then moves, the element that is gone
// gets no OnMouseLeave (its handlers belong to a component that no longer exists), and the
// ancestors the pointer never left are neither left nor entered a second time.
func TestHoverChangeAfterHoveredNodeUnmounted(t *testing.T) {
	var log []string
	var setShow func(bool)
	row := func(name string) vdom.Node {
		el := vdom.Box(vdom.HostProps{Style: style.Style{Height: style.Cells(1)}, Handlers: hoverLog(&log, name)},
			vdom.Text(name, vdom.HostProps{}))
		el.Key = name
		return el
	}
	root := func(c *fiber.Ctx) vdom.Node {
		show, set := fiber.UseState(c, true)
		setShow = set
		var a vdom.Node
		if show {
			a = row("a")
		}
		return vdom.Box(vdom.HostProps{Style: style.Style{Width: style.Cells(40), Height: style.Cells(6)}},
			vdom.Box(vdom.HostProps{Handlers: hoverLog(&log, "outer")}, a, row("b")),
			vdom.Box(vdom.HostProps{Style: style.Style{Height: style.Cells(1)}, Handlers: hoverLog(&log, "elsewhere")},
				vdom.Text("elsewhere", vdom.HostProps{})),
		)
	}
	eng, _ := newHoverEngine(t, root)
	defer eng.Quit()

	eng.InjectEvent(term.MouseEvent{X: 0, Y: 0, Action: term.MouseMove})
	if got := strings.Join(log, ", "); got != "enter outer, enter a" {
		t.Fatalf("moving onto a: %q", got)
	}

	log = nil
	setShow(false) // a is unmounted under the pointer; b moves up into its place
	eng.FlushSync()
	eng.InjectEvent(term.MouseEvent{X: 1, Y: 0, Action: term.MouseMove})
	if got := strings.Join(log, ", "); got != "enter b" {
		t.Fatalf("moving after the hovered element unmounted: %q, want only %q", got, "enter b")
	}

	log = nil
	eng.InjectEvent(term.MouseEvent{X: 1, Y: 1, Action: term.MouseMove})
	if got := strings.Join(log, ", "); got != "leave b, leave outer, enter elsewhere" {
		t.Fatalf("leaving the group: %q", got)
	}
}

// Releasing a drag ends pointer capture, and what the pointer is over now takes effect at
// once - hover events and pointer shape - not with the next mouse move, which may never come.
func TestReleaseAfterDragUpdatesHoverAndPointerShape(t *testing.T) {
	var log []string
	root := func(c *fiber.Ctx) vdom.Node {
		return vdom.Box(vdom.HostProps{Style: style.Style{Width: style.Cells(40), Height: style.Cells(6)}},
			vdom.Box(vdom.HostProps{
				Style:    style.Style{Height: style.Cells(1), MouseShape: style.MouseShapePointer},
				Handlers: hoverLog(&log, "handle"),
			}, vdom.Text("handle", vdom.HostProps{})),
			vdom.Box(vdom.HostProps{
				Style:    style.Style{Height: style.Cells(1), MouseShape: style.MouseShapeText},
				Handlers: hoverLog(&log, "target"),
			}, vdom.Text("target", vdom.HostProps{})),
		)
	}
	eng, mem := newHoverEngine(t, root)
	defer eng.Quit()

	eng.InjectEvent(term.MouseEvent{X: 1, Y: 0, Action: term.MouseMove})
	eng.InjectEvent(term.MouseEvent{X: 1, Y: 0, Action: term.MousePress, Button: term.MouseLeft})
	eng.InjectEvent(term.MouseEvent{X: 1, Y: 1, Action: term.MouseDrag, Button: term.MouseLeft})
	if got := strings.Join(log, ", "); got != "enter handle" {
		t.Fatalf("during the drag: %q, want hover frozen on the captured handle", got)
	}

	log = nil
	mem.ResetOutput()
	eng.InjectEvent(term.MouseEvent{X: 1, Y: 1, Action: term.MouseRelease, Button: term.MouseLeft})
	if got := strings.Join(log, ", "); got != "up handle, leave handle, enter target" {
		t.Fatalf("on release over another element: %q", got)
	}
	if out := mem.Output(); !strings.Contains(out, "\x1b]22;text\x1b\\") {
		t.Fatalf("on release the pointer kept the dragged element's shape: %q", out)
	}

	// The next move over the same element changes nothing further.
	log = nil
	mem.ResetOutput()
	eng.InjectEvent(term.MouseEvent{X: 2, Y: 1, Action: term.MouseMove})
	if len(log) != 0 || strings.Contains(mem.Output(), "\x1b]22;") {
		t.Fatalf("move after release repeated hover work: %v %q", log, mem.Output())
	}
}
