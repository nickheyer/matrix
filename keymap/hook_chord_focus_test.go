package keymap_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

// A chord in progress owns the next key, whatever has focus. The focused element used to see
// that key first: with a text field focused, the "m" of "ctrl+x m" was typed into the field,
// the binding never ran and the chord stayed pending until it timed out.
func TestChordInProgressTakesItsNextKeyFromTheFocusedField(t *testing.T) {
	var value, pending string
	var maximized, top, escapes int
	reg := keymap.MustNew(
		keymap.Binding{ID: "max", Title: "Maximize", Keys: []string{"ctrl+x m"}, Run: func() { maximized++ }},
		keymap.Binding{ID: "deep", Title: "Deep", Keys: []string{"ctrl+x x y"}, Run: func() { maximized += 100 }},
		keymap.Binding{ID: "top", Title: "Top", Keys: []string{"g g"}, Run: func() { top++ }},
	)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		km := keymap.UseKeymap(c, reg)
		pending = km.PendingChord
		val, setVal := matrix.UseState(c, "")
		value = val
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyEscape {
				escapes++
			}
		})
		return ui.TextInput(ui.TextInputProps{Value: val, OnChange: setVal, AutoFocus: true})
	}, 40, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ctrlX := term.KeyEvent{Key: term.KeyRune, Rune: 'x', Mod: term.ModCtrl}
	key := func(r rune) term.KeyEvent { return term.KeyEvent{Key: term.KeyRune, Rune: r} }

	// The key that completes the chord runs the binding and is not typed.
	h.SendKey(ctrlX)
	if pending == "" {
		t.Fatal("test setup: ctrl+x did not start a chord")
	}
	h.SendKey(key('m'))
	if maximized != 1 || value != "" || pending != "" {
		t.Fatalf("ctrl+x m with a text field focused: binding ran %d times, field holds %q, pending %q", maximized, value, pending)
	}

	// So is a key that only continues it.
	h.SendKey(ctrlX)
	h.SendKey(key('x'))
	if value != "" || pending == "" {
		t.Fatalf("ctrl+x x: field holds %q, pending %q", value, pending)
	}
	h.SendKey(key('y'))
	if maximized != 101 || value != "" || pending != "" {
		t.Fatalf("ctrl+x x y: bindings ran %d, field holds %q, pending %q", maximized, value, pending)
	}

	// Escape cancels the chord and goes no further.
	h.SendKey(ctrlX)
	h.Press(term.KeyEscape)
	if pending != "" || escapes != 0 {
		t.Fatalf("Escape during a chord: pending %q, reached the application %d times", pending, escapes)
	}

	// A key that does not continue the chord ends it and is an ordinary key again: the focused
	// field has it.
	h.SendKey(ctrlX)
	h.SendKey(key('z'))
	if value != "z" || pending != "" || maximized != 101 {
		t.Fatalf("ctrl+x z: field holds %q, pending %q, bindings ran %d", value, pending, maximized)
	}

	// Only a chord in progress takes keys from the focused element. The first key of a chord
	// is the field's like any other key it handles, so "g g" typed into the field is text.
	h.SendKey(key('g'))
	h.SendKey(key('g'))
	if value != "zgg" || top != 0 || pending != "" {
		t.Fatalf("g g typed into the field: field holds %q, binding ran %d times, pending %q", value, top, pending)
	}
	// ... also when it is the key that ended another chord.
	h.SendKey(ctrlX)
	h.SendKey(key('g'))
	if value != "zggg" || pending != "" {
		t.Fatalf("ctrl+x g: field holds %q, pending %q", value, pending)
	}
}

// A disabled keymap takes no keys, in the middle of a chord or otherwise.
func TestDisabledKeymapDoesNotCaptureKeys(t *testing.T) {
	var value string
	ran := 0
	reg := keymap.MustNew(keymap.Binding{ID: "max", Title: "Maximize", Keys: []string{"ctrl+x m"}, Run: func() { ran++ }})
	var setEnabled func(bool)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		enabled, set := matrix.UseState(c, true)
		setEnabled = set
		keymap.UseKeymap(c, reg, keymap.WithEnabled(enabled))
		val, setVal := matrix.UseState(c, "")
		value = val
		return ui.TextInput(ui.TextInputProps{Value: val, OnChange: setVal, AutoFocus: true})
	}, 40, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'x', Mod: term.ModCtrl})
	setEnabled(false)
	h.Flush()
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'm'})
	if ran != 0 || value != "m" {
		t.Fatalf("a keymap disabled in the middle of a chord: binding ran %d times, field holds %q", ran, value)
	}
}
