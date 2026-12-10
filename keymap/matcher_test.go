package keymap_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/term"
)

func TestMatcherEdgeCasesAndThreeStrokeChord(t *testing.T) {
	reg := keymap.MustNew(
		keymap.Binding{ID: "three", Keys: []string{"a b c"}, Mode: keymap.ModeNormal},
	)
	fc := matrix.NewFakeClock(time.Time{})

	m := keymap.NewMatcher(nil, nil, 0)
	m.SetClock(nil)
	m.SetTimeout(0)
	if res := m.HandleKey(term.KeyEvent{Key: term.KeyRune, Rune: 'a'}, keymap.EvalContext{}); res.Handled {
		t.Fatal("expected nil registry not to handle key")
	}

	m.SetRegistry(reg)
	m.SetClock(fc)
	m.SetTimeout(100 * time.Millisecond)

	ctx := keymap.EvalContext{Mode: keymap.ModeNormal}
	r1 := m.HandleKey(term.KeyEvent{Key: term.KeyRune, Rune: 'a'}, ctx)
	if !r1.Handled || r1.Pending != "a …" {
		t.Fatalf("expected pending 'a …', got %+v", r1)
	}
	r2 := m.HandleKey(term.KeyEvent{Key: term.KeyRune, Rune: 'b'}, ctx)
	if !r2.Handled || r2.Pending != "a b …" {
		t.Fatalf("expected pending 'a b …', got %+v", r2)
	}
	r3 := m.HandleKey(term.KeyEvent{Key: term.KeyRune, Rune: 'c'}, ctx)
	if !r3.Handled || r3.Binding == nil || r3.Binding.ID != "three" {
		t.Fatalf("expected 3-stroke chord completion, got %+v", r3)
	}

	// Test timeout expiry and stale timer mismatch guard.
	m.HandleKey(term.KeyEvent{Key: term.KeyRune, Rune: 'a'}, ctx)
	fc.Advance(150 * time.Millisecond)
	if m.Pending() != "" {
		t.Fatalf("expected pending chord to expire, got %q", m.Pending())
	}
}

func TestMatcherChordsTimeoutCancelFallbackAndScopes(t *testing.T) {
	fc := matrix.NewFakeClock(time.Time{})
	var fired []string

	reg := keymap.MustNewStrict(
		keymap.Binding{ID: "top", Keys: []string{"g g"}, Mode: keymap.ModeNormal, Run: func() { fired = append(fired, "top") }},
		keymap.Binding{ID: "bottom", Keys: []string{"G"}, Mode: keymap.ModeNormal, Run: func() { fired = append(fired, "bottom") }},
		keymap.Binding{ID: "find-file", Keys: []string{"space f f"}, Mode: keymap.ModeNormal, Run: func() { fired = append(fired, "find-file") }},
		keymap.Binding{ID: "save", Keys: []string{"ctrl+x ctrl+s"}, Run: func() { fired = append(fired, "save") }},
		keymap.Binding{ID: "down", Keys: []string{"j"}, Mode: keymap.ModeNormal, Run: func() { fired = append(fired, "down") }},
		keymap.Binding{ID: "global-act", Keys: []string{"enter"}, Run: func() { fired = append(fired, "global-enter") }},
		keymap.Binding{ID: "scoped-act", Keys: []string{"enter"}, Scope: "panel-a", Run: func() { fired = append(fired, "panel-a-enter") }},
	)

	var pendingHistory []string
	m := keymap.NewMatcher(reg, fc, 500*time.Millisecond)
	m.OnPendingChange(func(p string) { pendingHistory = append(pendingHistory, p) })

	ctx := keymap.EvalContext{Mode: keymap.ModeNormal}

	// 1. Complete 2-key chord "g g".
	r1 := m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx)
	if !r1.Handled || r1.Binding != nil || r1.Pending != "g …" {
		t.Fatalf("expected pending 'g …', got %+v", r1)
	}
	r2 := m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx)
	if !r2.Handled || r2.Binding == nil || r2.Binding.ID != "top" || m.Pending() != "" {
		t.Fatalf("expected 'top' match and cleared pending, got %+v", r2)
	}

	// 2. Shift+G ("G") matches distinct from "g".
	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'G'}, ctx)

	// 3. 3-key chord "space f f".
	m.Dispatch(term.KeyEvent{Key: term.KeySpace, Rune: ' '}, ctx)
	rMid := m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'f'}, ctx)
	if rMid.Pending != "Space f …" {
		t.Fatalf("expected pending 'Space f …', got %+v", rMid)
	}
	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'f'}, ctx)

	// 4. Emacs chord "ctrl+x ctrl+s".
	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'x', Mod: term.ModCtrl}, ctx)
	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 's', Mod: term.ModCtrl}, ctx)

	// 5. Esc cancels pending chord cleanly.
	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx)
	escRes := m.Dispatch(term.KeyEvent{Key: term.KeyEscape}, ctx)
	if !escRes.Handled || m.Pending() != "" {
		t.Fatalf("expected Esc to cancel pending chord cleanly, got %+v pending=%q", escRes, m.Pending())
	}

	// 6. Broken chord ("g" then "j") clears prefix and executes "j"!
	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx)
	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'j'}, ctx)

	// 7. Timeout expires pending chord via deterministic FakeClock.
	m.Dispatch(term.KeyEvent{Key: term.KeyRune, Rune: 'g'}, ctx)
	if m.Pending() != "g …" {
		t.Fatalf("expected pending before timeout, got %q", m.Pending())
	}
	fc.Advance(500 * time.Millisecond)
	if m.Pending() != "" {
		t.Fatalf("expected pending chord to expire after 500ms, got %q", m.Pending())
	}

	// 8. Scoped binding takes precedence over global when focus matches.
	m.Dispatch(term.KeyEvent{Key: term.KeyEnter}, keymap.EvalContext{Mode: keymap.ModeNormal, FocusID: "panel-a"})
	m.Dispatch(term.KeyEvent{Key: term.KeyEnter}, keymap.EvalContext{Mode: keymap.ModeNormal, FocusID: "other"})

	want := []string{"top", "bottom", "find-file", "save", "down", "panel-a-enter", "global-enter"}
	if strings.Join(fired, ",") != strings.Join(want, ",") {
		t.Fatalf("unexpected fired actions:\n got: %v\nwant: %v", fired, want)
	}
	if len(pendingHistory) == 0 {
		t.Fatal("expected pending change notifications")
	}
}
