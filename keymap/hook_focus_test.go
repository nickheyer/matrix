package keymap_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

// sameProps makes a memoized component: one that renders again only for a reason of its own.
func sameProps[P comparable](a, b P) bool { return a == b }

// keymapBar is what an application's status bar is: a (memoized) component of its own that
// shows the keymap's hints, commands and help. Nothing but the keymap tells it that focus has
// moved.
func keymapBar(c *matrix.Ctx, reg *keymap.Registry) matrix.Node {
	km := keymap.UseKeymap(c, reg)
	var hints, cmds, help []string
	for _, h := range km.Hints(0) {
		hints = append(hints, h.Label)
	}
	for _, cmd := range km.Commands() {
		cmds = append(cmds, cmd.Title)
	}
	for _, g := range km.HelpGroups() {
		for _, e := range g.Entries {
			help = append(help, e.Title)
		}
	}
	return matrix.Col(matrix.HostProps{},
		matrix.Text("hints="+strings.Join(hints, ",")),
		matrix.Text("cmds="+strings.Join(cmds, ",")),
		matrix.Text("help="+strings.Join(help, ",")),
	)
}

// Hints, Commands and HelpGroups list the bindings of the focused scope - also after focus
// has moved, with no other reason for the component that shows them to render again.
func TestKeymapHandleFollowsFocusForScopedBindings(t *testing.T) {
	reg := keymap.MustNew(
		keymap.Binding{ID: "quit", Title: "Quit", Keys: []string{"ctrl+q"}},
		keymap.Binding{ID: "list-open", Title: "OpenItem", Keys: []string{"o"}, Scope: "list"},
		keymap.Binding{ID: "edit-save", Title: "SaveText", Keys: []string{"ctrl+s"}, Scope: "editor"},
		keymap.Binding{ID: "edit-when", Title: "WhenEditor", Keys: []string{"ctrl+w"},
			When: func(ctx keymap.EvalContext) bool { return ctx.FocusID == "editor" }},
	)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{},
			ui.TextInput(ui.TextInputProps{FocusID: "list", AutoFocus: true}),
			ui.TextInput(ui.TextInputProps{FocusID: "editor"}),
			matrix.Memo(keymapBar, reg, sameProps[*keymap.Registry]),
		)
	}, 70, 12)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	want := func(when string, has, hasNot []string) {
		t.Helper()
		for _, prefix := range []string{"hints=", "cmds=", "help="} {
			var line string
			for _, l := range strings.Split(h.ScreenText(), "\n") {
				if strings.HasPrefix(strings.TrimSpace(l), prefix) {
					line = l
				}
			}
			for _, s := range has {
				if !strings.Contains(line, s) {
					t.Errorf("%s: %q does not list %s", when, strings.TrimSpace(line), s)
				}
			}
			for _, s := range hasNot {
				if strings.Contains(line, s) {
					t.Errorf("%s: %q lists %s", when, strings.TrimSpace(line), s)
				}
			}
		}
	}
	want("focus on the list", []string{"Quit", "OpenItem"}, []string{"SaveText", "WhenEditor"})

	h.Press(term.KeyTab)
	if got := h.Engine().ActiveFocusID(); got != "editor" {
		t.Fatalf("test setup: focus is on %q", got)
	}
	want("focus moved to the editor", []string{"Quit", "SaveText", "WhenEditor"}, []string{"OpenItem"})

	h.Engine().SetFocus("list")
	h.Flush()
	want("focus set back to the list", []string{"Quit", "OpenItem"}, []string{"SaveText", "WhenEditor"})
}

// A keymap without anything that depends on focus does not render its component again when
// focus moves.
func TestKeymapWithoutScopedBindingsIgnoresFocusMoves(t *testing.T) {
	reg := keymap.MustNew(keymap.Binding{ID: "quit", Title: "Quit", Keys: []string{"ctrl+q"}})
	renders := 0
	bar := func(c *matrix.Ctx, _ int) matrix.Node {
		renders++
		km := keymap.UseKeymap(c, reg)
		return matrix.Text(km.Mode)
	}
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{},
			ui.TextInput(ui.TextInputProps{FocusID: "a", AutoFocus: true}),
			ui.TextInput(ui.TextInputProps{FocusID: "b"}),
			matrix.Memo(bar, 0, sameProps[int]),
		)
	}, 40, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	before := renders
	h.Press(term.KeyTab)
	h.Press(term.KeyTab)
	if renders != before {
		t.Fatalf("the keymap's component rendered %d more times for focus moves it has no use for", renders-before)
	}
}

// Unmounting a keymap in the middle of a chord drops the chord without reporting the change
// to the component that is going away, and its timeout never fires afterwards.
func TestKeymapUnmountMidChordIsQuiet(t *testing.T) {
	ran := 0
	reg := keymap.MustNew(keymap.Binding{ID: "top", Title: "Top", Keys: []string{"g g"}, Run: func() { ran++ }})
	var pending string
	chordRenders := 0
	chord := func(c *matrix.Ctx, _ int) matrix.Node {
		chordRenders++
		km := keymap.UseKeymap(c, reg)
		pending = km.PendingChord
		return matrix.Text("chord=" + km.PendingChord)
	}
	var setShow func(bool)
	rootRenders := 0
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		rootRenders++
		show, set := matrix.UseState(c, true)
		setShow = set
		if !show {
			return matrix.Text("gone")
		}
		return matrix.FC(chord, 0)
	}, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Type("g")
	if pending == "" {
		t.Fatalf("test setup: no chord pending after its first key")
	}
	rootBefore, chordBefore := rootRenders, chordRenders
	setShow(false)
	h.Flush()
	h.AdvanceClock(keymap.DefaultChordTimeout * 3)
	h.Flush()
	if !h.Contains("gone") {
		t.Fatalf("component still mounted:\n%s", h.ScreenText())
	}
	if chordRenders != chordBefore {
		t.Fatalf("the unmounted keymap component rendered %d more times", chordRenders-chordBefore)
	}
	if rootRenders != rootBefore+1 {
		t.Fatalf("unmounting mid-chord cost %d renders of the root, want 1", rootRenders-rootBefore)
	}
	// Mounted again, it starts without the old chord: the next g is a first key, not a second.
	setShow(true)
	h.Flush()
	h.Type("g")
	if ran != 0 || pending == "" {
		t.Fatalf("after remounting, g completed the chord of the unmounted keymap (ran=%d, pending=%q)", ran, pending)
	}
	h.Type("g")
	if ran != 1 {
		t.Fatalf("chord did not run after remounting (ran=%d)", ran)
	}
}
