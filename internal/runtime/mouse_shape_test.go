package runtime

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/internal/vdom"
)

// The mouse pointer takes the shape of what it is over: Style.MouseShape of the node under it
// or of the nearest ancestor that sets one, and the terminal's own pointer again elsewhere.
func TestMousePointerTakesTheShapeOfTheHoveredNode(t *testing.T) {
	root := func(c *fiber.Ctx) vdom.Node {
		return vdom.Box(vdom.HostProps{Style: style.Style{Width: style.Cells(40), Height: style.Cells(6)}},
			vdom.Box(vdom.HostProps{Style: style.Style{Height: style.Cells(1), MouseShape: style.MouseShapePointer}},
				vdom.Text("a button", vdom.HostProps{}), // inherits the hand from its parent
			),
			vdom.Text("an input", vdom.HostProps{Style: style.Style{Height: style.Cells(1), MouseShape: style.MouseShapeText}}),
			vdom.Text("plain text", vdom.HostProps{Style: style.Style{Height: style.Cells(1)}}),
		)
	}
	run := func(caps term.Capabilities) (*Engine, *term.MemoryTerminal) {
		mem := term.NewMemoryTerminal(40, 6)
		mem.SetCapabilities(caps)
		opts := DefaultOptions()
		opts.Terminal = mem
		opts.Headless = true
		opts.EnableDevTools = false
		eng, err := NewEngine(root, opts)
		if err != nil {
			t.Fatal(err)
		}
		eng.FlushSync()
		mem.ResetOutput()
		return eng, mem
	}
	move := func(eng *Engine, mem *term.MemoryTerminal, x, y int) string {
		mem.ResetOutput()
		eng.InjectEvent(term.MouseEvent{X: x, Y: y, Action: term.MouseMove})
		return mem.Output()
	}

	eng, mem := run(term.Capabilities{ColorProfile: style.ProfileTrueColor, MouseSGR: true, MouseShapes: true})
	if got := move(eng, mem, 3, 0); !strings.Contains(got, "\x1b]22;pointer\x1b\\") {
		t.Fatalf("over the button: %q, want the pointer shape", got)
	}
	if got := move(eng, mem, 5, 0); strings.Contains(got, "\x1b]22;") {
		t.Fatalf("moving within the button sent the shape again: %q", got)
	}
	if got := move(eng, mem, 3, 1); !strings.Contains(got, "\x1b]22;text\x1b\\") {
		t.Fatalf("over the input: %q, want the text shape", got)
	}
	if got := move(eng, mem, 3, 2); !strings.Contains(got, "\x1b]22;\x1b\\") {
		t.Fatalf("over plain text: %q, want the terminal's own pointer back", got)
	}

	// xterm names shapes after the X11 cursor font.
	eng, mem = run(term.Capabilities{ColorProfile: style.ProfileTrueColor, MouseSGR: true, MouseShapes: true, TerminalName: "XTerm(411)"})
	if got := move(eng, mem, 3, 0); !strings.Contains(got, "\x1b]22;hand2\x1b\\") {
		t.Fatalf("over the button in xterm: %q, want the X11 cursor name", got)
	}

	if got := move(eng, mem, 3, 2); !strings.Contains(got, "\x1b]22;xterm\x1b\\") {
		t.Fatalf("leaving the button in xterm: %q, want its stock pointer by name", got)
	}

	// A terminal without pointer shapes is sent nothing.
	eng, mem = run(term.Capabilities{ColorProfile: style.ProfileTrueColor, MouseSGR: true})
	if got := move(eng, mem, 3, 0); strings.Contains(got, "\x1b]22;") {
		t.Fatalf("a terminal without pointer shapes was sent %q", got)
	}
}
