package input_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix/input"
	"github.com/nickheyer/matrix/term"
)

func TestRegistryStrictWithActiveAndConflicts(t *testing.T) {
	if (input.ConflictKind(1)).String() != "duplicate" ||
		(input.ConflictKind(2)).String() != "prefix-shadow" ||
		(input.ConflictKind(3)).String() != "duplicate-id" ||
		(input.ConflictKind(99)).String() != "unknown" {
		t.Fatal("unexpected ConflictKind.String values")
	}
	c := input.Conflict{Message: "conflict msg"}
	if c.Error() != "conflict msg" {
		t.Fatalf("Conflict.Error() = %q", c.Error())
	}

	// NewStrict conflict error & parse error.
	_, err := input.NewStrict(
		input.Binding{ID: "a", Keys: []string{"g g"}},
		input.Binding{ID: "b", Keys: []string{"g"}},
	)
	if err == nil || !strings.Contains(err.Error(), "shadows chord") {
		t.Fatalf("expected NewStrict shadow error, got %v", err)
	}
	if _, err := input.NewStrict(input.Binding{Title: "bad-title", Keys: []string{"bad+key"}}); err == nil {
		t.Fatal("expected NewStrict parse error")
	}

	// MustNew & MustNewStrict panic paths.
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("MustNew expected panic")
			}
		}()
		input.MustNew(input.Binding{Keys: []string{"ctrl+"}})
	}()
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("MustNewStrict expected panic")
			}
		}()
		input.MustNewStrict(
			input.Binding{ID: "d1", Keys: []string{"a"}},
			input.Binding{ID: "d1", Keys: []string{"b"}},
		)
	}()

	// Nil Registry edge cases.
	var nilReg *input.Registry
	if nilReg.Bindings() != nil || len(nilReg.Active(input.EvalContext{})) != 0 || nilReg.Validate() != nil {
		t.Fatal("expected nil Registry methods to return nil")
	}

	// Registry.With (from nil and non-nil), Modes with ModeAny, and Active.
	base, err := nilReg.With(input.Binding{ID: "base", Keys: []string{"a"}, Modes: []string{input.ModeNormal, input.ModeAny}})
	if err != nil {
		t.Fatal(err)
	}
	extended, err := base.With(
		input.Binding{ID: "scoped", Keys: []string{"b"}, Scope: "ed", Priority: 10},
		input.Binding{ID: "high", Keys: []string{"c"}, Priority: 5},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := extended.With(input.Binding{Keys: []string{"bad+x"}}); err == nil {
		t.Fatal("expected Registry.With parse error")
	}
	active := extended.Active(input.EvalContext{Mode: input.ModeVisual, FocusID: "ed"})
	if len(active) != 3 || active[0].ID != "scoped" || active[1].ID != "high" || active[2].ID != "base" {
		t.Fatalf("unexpected Active order: %+v", active)
	}
	if len(extended.Bindings()) != 3 {
		t.Fatalf("expected 3 bindings, got %d", len(extended.Bindings()))
	}
}

// A global single-key binding fires before a scoped chord that starts with the same key can ever
// complete, so the scoped chord is unreachable. Validate must report it (and NewStrict reject it).
func TestValidateReportsGlobalPrefixShadowingScopedChord(t *testing.T) {
	var fired []string
	bindings := []input.Binding{
		{ID: "global-g", Keys: []string{"g"}, Run: func() { fired = append(fired, "global-g") }},
		{ID: "editor-top", Keys: []string{"g g"}, Scope: "editor", Run: func() { fired = append(fired, "editor-top") }},
	}
	reg := input.MustNew(bindings...)

	// Demonstrate the shadowing at runtime: inside the "editor" scope "g g" never runs editor-top.
	m := input.NewMatcher(reg, newFakeClock(time.Time{}), time.Second)
	ctx := input.EvalContext{FocusID: "editor"}
	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx)
	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx)
	if strings.Join(fired, ",") != "global-g,global-g" {
		t.Fatalf("unexpected dispatch %v", fired)
	}

	found := false
	for _, c := range reg.Validate() {
		if c.Kind == input.ConflictPrefixShadow && c.FirstID == "global-g" && c.SecondID == "editor-top" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Validate missed the unreachable scoped chord: %+v", reg.Validate())
	}
	if _, err := input.NewStrict(bindings...); err == nil {
		t.Fatal("NewStrict accepted a registry whose scoped chord can never fire")
	}

	// A scoped single key overriding a global chord inside its own scope stays allowed (same as a
	// scoped override of a global duplicate), and unrelated scopes never conflict.
	if _, err := input.NewStrict(
		input.Binding{ID: "global-top", Keys: []string{"g g"}},
		input.Binding{ID: "panel-g", Keys: []string{"g"}, Scope: "panel"},
		input.Binding{ID: "a-x", Keys: []string{"x"}, Scope: "a"},
		input.Binding{ID: "b-xy", Keys: []string{"x y"}, Scope: "b"},
	); err != nil {
		t.Fatalf("unexpected conflict: %v", err)
	}
}

// manualClock models a real OS timer: a callback that has already started cannot be recalled by its
// stop function (time.Timer.Stop returns false; the callback still runs).
type manualClock struct {
	mu  sync.Mutex
	fns []func()
}

func (c *manualClock) AfterFunc(_ time.Duration, fn func()) func() {
	c.mu.Lock()
	c.fns = append(c.fns, fn)
	c.mu.Unlock()
	return func() {}
}

// A chord timeout that fires concurrently with the next keystrokes must only expire the chord it was
// armed for, never a newer pending chord that happens to have the same keys.
func TestMatcherStaleTimeoutDoesNotCancelNewerChord(t *testing.T) {
	ran := 0
	reg := input.MustNewStrict(input.Binding{ID: "top", Keys: []string{"g g"}, Run: func() { ran++ }})
	clk := &manualClock{}
	m := input.NewMatcher(reg, clk, time.Second)
	ctx := input.EvalContext{}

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

func TestRegistryConflictDetection(t *testing.T) {
	// 1. Exact duplicate (with different modifier order) + prefix shadow + duplicate ID.
	reg := input.MustNew(
		input.Binding{ID: "save", Keys: []string{"ctrl+alt+s"}, Mode: input.ModeNormal},
		input.Binding{ID: "save2", Keys: []string{"alt+ctrl+s"}, Mode: input.ModeNormal},
		input.Binding{ID: "goto-single", Keys: []string{"g"}, Mode: input.ModeNormal},
		input.Binding{ID: "goto-top", Keys: []string{"g g"}, Mode: input.ModeNormal},
		input.Binding{ID: "save", Keys: []string{"f5"}, Mode: input.ModeNormal},
	)
	conflicts := reg.Validate()
	var hasDup, hasPrefix, hasDupID bool
	for _, c := range conflicts {
		switch c.Kind {
		case input.ConflictDuplicate:
			hasDup = true
		case input.ConflictPrefixShadow:
			hasPrefix = true
		case input.ConflictDuplicateID:
			hasDupID = true
		}
	}
	if !hasDup || !hasPrefix || !hasDupID {
		t.Fatalf("expected duplicate, prefix-shadow, and duplicate-id conflicts, got %+v", conflicts)
	}

	// 2. Non-conflicting configurations: disjoint modes, scoped specialization, mutually exclusive When.
	clean, err := input.NewStrict(
		input.Binding{ID: "normal-j", Keys: []string{"j"}, Mode: input.ModeNormal},
		input.Binding{ID: "visual-j", Keys: []string{"j"}, Mode: input.ModeVisual},
		input.Binding{ID: "global-enter", Keys: []string{"enter"}},
		input.Binding{ID: "editor-enter", Keys: []string{"enter"}, Scope: "editor"},
		input.Binding{ID: "ctx-a", Keys: []string{"x"}, When: func(ctx input.EvalContext) bool { return ctx.Data == "a" }},
		input.Binding{ID: "ctx-b", Keys: []string{"x"}, When: func(ctx input.EvalContext) bool { return ctx.Data == "b" }},
		input.Binding{ID: "top", Keys: []string{"g g"}, Mode: input.ModeNormal},
		input.Binding{ID: "bottom", Keys: []string{"G"}, Mode: input.ModeNormal},
	)
	if err != nil {
		t.Fatalf("expected clean strict registry, got error: %v", err)
	}
	if len(clean.Validate()) != 0 {
		t.Fatalf("expected 0 conflicts, got %+v", clean.Validate())
	}
}
