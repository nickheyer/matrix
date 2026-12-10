package keymap_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

// A global single-key binding fires before a scoped chord that starts with the same key can ever
// complete, so the scoped chord is unreachable. Validate must report it (and NewStrict reject it).
func TestValidateReportsGlobalPrefixShadowingScopedChord(t *testing.T) {
	var fired []string
	bindings := []keymap.Binding{
		{ID: "global-g", Keys: []string{"g"}, Run: func() { fired = append(fired, "global-g") }},
		{ID: "editor-top", Keys: []string{"g g"}, Scope: "editor", Run: func() { fired = append(fired, "editor-top") }},
	}
	reg := keymap.MustNew(bindings...)

	// Demonstrate the shadowing at runtime: inside the "editor" scope "g g" never runs editor-top.
	m := keymap.NewMatcher(reg, matrix.NewFakeClock(time.Time{}), time.Second)
	ctx := keymap.EvalContext{FocusID: "editor"}
	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx)
	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx)
	if strings.Join(fired, ",") != "global-g,global-g" {
		t.Fatalf("unexpected dispatch %v", fired)
	}

	found := false
	for _, c := range reg.Validate() {
		if c.Kind == keymap.ConflictPrefixShadow && c.FirstID == "global-g" && c.SecondID == "editor-top" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Validate missed the unreachable scoped chord: %+v", reg.Validate())
	}
	if _, err := keymap.NewStrict(bindings...); err == nil {
		t.Fatal("NewStrict accepted a registry whose scoped chord can never fire")
	}

	// A scoped single key overriding a global chord inside its own scope stays allowed (same as a
	// scoped override of a global duplicate), and unrelated scopes never conflict.
	if _, err := keymap.NewStrict(
		keymap.Binding{ID: "global-top", Keys: []string{"g g"}},
		keymap.Binding{ID: "panel-g", Keys: []string{"g"}, Scope: "panel"},
		keymap.Binding{ID: "a-x", Keys: []string{"x"}, Scope: "a"},
		keymap.Binding{ID: "b-xy", Keys: []string{"x y"}, Scope: "b"},
	); err != nil {
		t.Fatalf("unexpected conflict: %v", err)
	}
}

// Key events that arrive in one input batch are each dispatched against the state the previous one
// left behind: a binding that switches mode must affect the very next key in the batch.
func TestUseKeymapModeSwitchAppliesToNextKeyInBatch(t *testing.T) {
	var downs int
	app := func(c *matrix.Ctx) matrix.Node {
		var km keymap.Handle
		reg := keymap.MustNewStrict(
			keymap.Binding{ID: "insert", Keys: []string{"i"}, Mode: keymap.ModeNormal, Run: func() { km.SetMode(keymap.ModeInsert) }},
			keymap.Binding{ID: "normal", Keys: []string{"esc"}, Mode: keymap.ModeInsert, Run: func() { km.SetMode(keymap.ModeNormal) }},
			keymap.Binding{ID: "down", Keys: []string{"j"}, Mode: keymap.ModeNormal, Run: func() { downs++ }},
		)
		km = keymap.UseKeymap(c, reg)
		return matrix.Text("mode=" + km.Mode)
	}
	h, err := matrixtest.New(app, 30, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyRune, Rune: 'i'})
	h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyRune, Rune: 'j'})
	h.Flush()
	if downs != 0 {
		t.Fatalf("'j' typed right after 'i' ran the Normal-mode binding (mode switch ignored within the batch)")
	}
	if !h.Contains("mode=insert") {
		t.Fatalf("expected insert mode:\n%s", h.ScreenText())
	}
	h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyEscape})
	h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyRune, Rune: 'j'})
	h.Flush()
	if downs != 1 || !h.Contains("mode=normal") {
		t.Fatalf("after Esc+j in one batch: downs=%d\n%s", downs, h.ScreenText())
	}
}

// manualClock models a real OS timer: a callback that has already started cannot be recalled by its
// stop function (time.Timer.Stop returns false; the callback still runs).
type manualClock struct {
	mu  sync.Mutex
	fns []func()
}

func (c *manualClock) Now() time.Time { return time.Time{} }
func (c *manualClock) AfterFunc(_ time.Duration, fn func()) matrix.Cleanup {
	c.mu.Lock()
	c.fns = append(c.fns, fn)
	c.mu.Unlock()
	return func() {}
}
func (c *manualClock) Every(time.Duration, func()) matrix.Cleanup { return func() {} }

// A chord timeout that fires concurrently with the next keystrokes must only expire the chord it was
// armed for, never a newer pending chord that happens to have the same keys.
func TestMatcherStaleTimeoutDoesNotCancelNewerChord(t *testing.T) {
	ran := 0
	reg := keymap.MustNewStrict(keymap.Binding{ID: "top", Keys: []string{"g g"}, Run: func() { ran++ }})
	clk := &manualClock{}
	m := keymap.NewMatcher(reg, clk, time.Second)
	ctx := keymap.EvalContext{}

	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx) // arms timer #0
	staleTimeout := clk.fns[0]                                   // ...which fires right now, racing the next keys
	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'x'}, ctx) // breaks the chord
	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx) // new chord prefix, timer #1
	staleTimeout()                                               // stale callback for the old chord completes

	if p := m.Pending(); p != "g …" {
		t.Fatalf("stale timeout cleared the newer pending chord: pending=%q", p)
	}
	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx)
	if ran != 1 {
		t.Fatalf("chord 'g g' typed within its timeout did not fire (ran=%d)", ran)
	}
}

// "shift+<symbol>" can never equal term.KeyEvent.String() (shift is folded into the produced
// character), so such a binding would silently never fire. It must be rejected at parse time.
func TestParseRejectsUnmatchableShiftedSymbol(t *testing.T) {
	for _, spec := range []string{"shift+?", "shift+1", "shift+/", "shift+é", "g shift+;"} {
		seq, err := keymap.ParseSequence(spec)
		if err != nil {
			continue
		}
		// Prove it is dead: no event the input parser can produce matches it.
		last := seq[len(seq)-1]
		for _, ev := range []term.KeyEvent{
			{Key: term.KeyRune, Rune: '?'}, {Key: term.KeyRune, Rune: '?', Mod: term.ModShift},
			{Key: term.KeyRune, Rune: '1', Mod: term.ModShift}, {Key: term.KeyRune, Rune: '/', Mod: term.ModShift},
			{Key: term.KeyRune, Rune: 'é', Mod: term.ModShift}, {Key: term.KeyRune, Rune: ';', Mod: term.ModShift},
		} {
			if last.Matches(ev) {
				t.Fatalf("%q unexpectedly matches %+v", spec, ev)
			}
		}
		t.Errorf("ParseSequence(%q) = %q accepted, but no key event can ever match it", spec, seq.Canonical())
	}
	// Shift remains valid with named keys, letters, and alongside other modifiers.
	for _, spec := range []string{"shift+space", "shift+tab", "shift+g", "ctrl+shift+?", "alt+shift+1"} {
		if _, err := keymap.ParseSequence(spec); err != nil {
			t.Errorf("ParseSequence(%q) unexpectedly failed: %v", spec, err)
		}
	}
}

// Without the Kitty keyboard protocol, Ctrl+I/H/M/J/[ are byte-identical to Tab/Backspace/Enter/Esc
// and Ctrl+<digit/punctuation> is not reported at all, so those bindings can never fire. Hosts also
// intercept their prefixes at any position of a chord, not only as the first stroke.
func TestHostInterceptReasonCoversLegacyEncodingAndLaterStrokes(t *testing.T) {
	legacy := keymap.HostEnv{}
	var p term.InputParser
	for _, tc := range []struct {
		spec string
		raw  []byte
	}{
		{"ctrl+i", []byte{0x09}},
		{"ctrl+h", []byte{0x08}},
		{"ctrl+m", []byte{0x0d}},
		{"ctrl+j", []byte{0x0a}},
		{"ctrl+/", []byte{0x1f}},
	} {
		seq, err := keymap.ParseSequence(tc.spec)
		if err != nil {
			t.Fatal(err)
		}
		evs := p.Feed(tc.raw, true)
		if len(evs) != 1 {
			t.Fatalf("parser produced %d events for %q", len(evs), tc.raw)
		}
		if ke, ok := evs[0].(term.KeyEvent); ok && seq[0].Matches(ke) {
			continue // reachable after all; nothing to prove
		}
		if _, blocked := keymap.HostInterceptReason(seq, legacy); !blocked {
			t.Errorf("%q cannot be received on a legacy terminal (bytes %q decode to %v) but is not flagged", tc.spec, tc.raw, evs[0])
		}
	}
	for _, spec := range []string{"ctrl+k", "ctrl+left", "ctrl+space", "alt+h", "ctrl+alt+x", "f5", "ctrl+f5"} {
		seq, _ := keymap.ParseSequence(spec)
		if reason, blocked := keymap.HostInterceptReason(seq, legacy); blocked {
			t.Errorf("%q is reachable on legacy terminals but flagged: %s", spec, reason)
		}
	}

	// Hints promote the working alias.
	reg := keymap.MustNewStrict(keymap.Binding{ID: "info", Keys: []string{"ctrl+i", "f2"}, Title: "Info"})
	warns := reg.EnvironmentWarnings(legacy)
	if len(warns) != 1 || warns[0].SafeFallback != "F2" {
		t.Fatalf("EnvironmentWarnings = %+v, want ctrl+i flagged with fallback F2", warns)
	}

	// tmux swallows Ctrl+B anywhere in a chord.
	seq, _ := keymap.ParseSequence("g ctrl+b")
	if _, blocked := keymap.HostInterceptReason(seq, keymap.HostEnv{InTmux: true, KittyKeyboard: true}); !blocked {
		t.Error(`"g ctrl+b" is unreachable inside tmux but not flagged`)
	}
}

// Esc cancels a pending chord only when it does not continue it: a chord that legitimately contains
// Esc (e.g. "g esc") must be able to complete.
func TestMatcherEscCanContinueAChord(t *testing.T) {
	ran := 0
	reg := keymap.MustNewStrict(
		keymap.Binding{ID: "g-esc", Keys: []string{"g esc"}, Run: func() { ran++ }},
		keymap.Binding{ID: "g-g", Keys: []string{"g g"}},
	)
	m := keymap.NewMatcher(reg, matrix.NewFakeClock(time.Time{}), time.Second)
	ctx := keymap.EvalContext{}
	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx)
	if res := m.Dispatch(term.KeyEvent{Key: term.KeyEscape}, ctx); res.Binding == nil || ran != 1 {
		t.Fatalf(`"g esc" never fires: Esc after "g" returned %+v`, res)
	}
	// Esc that does not continue any chord still cancels (and is swallowed).
	reg2 := keymap.MustNewStrict(keymap.Binding{ID: "g-g", Keys: []string{"g g"}})
	m2 := keymap.NewMatcher(reg2, matrix.NewFakeClock(time.Time{}), time.Second)
	m2.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx)
	if res := m2.Dispatch(term.KeyEvent{Key: term.KeyEscape}, ctx); !res.Handled || res.Binding != nil || m2.Pending() != "" {
		t.Fatalf("Esc should cancel a pending chord it does not continue: %+v pending=%q", res, m2.Pending())
	}
}
