package keymap_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

func TestNormalizeKeyTokenAliasesFKeysAndModifiers(t *testing.T) {
	cases := []struct {
		spec      string
		wantCanon string
		wantDisp  string
	}{
		{"f1", "f1", "F1"},
		{"f2", "f2", "F2"},
		{"f3", "f3", "F3"},
		{"f4", "f4", "F4"},
		{"f5", "f5", "F5"},
		{"f6", "f6", "F6"},
		{"f7", "f7", "F7"},
		{"f8", "f8", "F8"},
		{"f9", "f9", "F9"},
		{"f10", "f10", "F10"},
		{"f11", "f11", "F11"},
		{"f12", "f12", "F12"},
		{"esc", "esc", "Esc"},
		{"ret", "enter", "Enter"},
		{"cr", "enter", "Enter"},
		{"enter", "enter", "Enter"},
		{"tab", "tab", "Tab"},
		{"bs", "backspace", "Backspace"},
		{"bksp", "backspace", "Backspace"},
		{"backspace", "backspace", "Backspace"},
		{"spc", "space", "Space"},
		{"down", "down", "↓"},
		{"left", "left", "←"},
		{"right", "right", "→"},
		{"home", "home", "Home"},
		{"end", "end", "End"},
		{"pgup", "pgup", "PgUp"},
		{"page_up", "pgup", "PgUp"},
		{"pgdn", "pgdown", "PgDn"},
		{"pgdown", "pgdown", "PgDn"},
		{"pagedown", "pgdown", "PgDn"},
		{"page_down", "pgdown", "PgDn"},
		{"ins", "insert", "Ins"},
		{"insert", "insert", "Ins"},
		{"del", "delete", "Del"},
		{"delete", "delete", "Del"},
		{"control+meta+win+a", "ctrl+alt+super+a", "Ctrl+Alt+Super+A"},
		{"opt+cmd+b", "alt+super+b", "Alt+Super+B"},
		{"option+command+c", "alt+super+c", "Alt+Super+C"},
		{"alt+Ω", "alt+Ω", "Alt+Ω"},
		{"ä", "ä", "ä"},
	}

	for _, tc := range cases {
		seq, err := keymap.ParseSequence(tc.spec)
		if err != nil {
			t.Fatalf("ParseSequence(%q) error: %v", tc.spec, err)
		}
		if seq.Canonical() != tc.wantCanon {
			t.Errorf("ParseSequence(%q).Canonical() = %q, want %q", tc.spec, seq.Canonical(), tc.wantCanon)
		}
		if seq.Display() != tc.wantDisp {
			t.Errorf("ParseSequence(%q).Display() = %q, want %q", tc.spec, seq.Display(), tc.wantDisp)
		}
	}

	if (keymap.Sequence{}).Canonical() != "" || (keymap.Sequence{}).Display() != "" {
		t.Fatal("empty Sequence Canonical/Display should be empty")
	}

	st, err := keymap.ParseStroke("ctrl+k")
	if err != nil {
		t.Fatal(err)
	}
	if !st.Matches(term.KeyEvent{Key: term.KeyRune, Rune: 'k', Mod: term.ModCtrl}) {
		t.Fatal("Stroke.Matches should match ctrl+k")
	}
	if st.Matches(term.KeyEvent{Key: term.KeyRune, Rune: 'x', Mod: term.ModCtrl}) {
		t.Fatal("Stroke.Matches should not match ctrl+x")
	}

	// StrokeFromEvent fallback when event string is unparseable (e.g. KeyRune space).
	fb := keymap.StrokeFromEvent(term.KeyEvent{Key: term.KeyRune, Rune: ' '})
	if fb.Canonical != " " || fb.Display != " " {
		t.Fatalf("unexpected StrokeFromEvent fallback: %+v", fb)
	}

	bad := []string{"", "   ", "ctrl+", "ctrl+++", "unknown+x", "ctrl+invalidkeyname"}
	for _, tok := range bad {
		if _, err := keymap.ParseStroke(tok); err == nil {
			t.Errorf("ParseStroke(%q) expected error", tok)
		}
	}
}

func TestRegistryStrictWithActiveAndConflicts(t *testing.T) {
	if (keymap.ConflictKind(1)).String() != "duplicate" ||
		(keymap.ConflictKind(2)).String() != "prefix-shadow" ||
		(keymap.ConflictKind(3)).String() != "duplicate-id" ||
		(keymap.ConflictKind(99)).String() != "unknown" {
		t.Fatal("unexpected ConflictKind.String values")
	}
	c := keymap.Conflict{Message: "conflict msg"}
	if c.Error() != "conflict msg" {
		t.Fatalf("Conflict.Error() = %q", c.Error())
	}

	// NewStrict conflict error & parse error.
	_, err := keymap.NewStrict(
		keymap.Binding{ID: "a", Keys: []string{"g g"}},
		keymap.Binding{ID: "b", Keys: []string{"g"}},
	)
	if err == nil || !strings.Contains(err.Error(), "shadows chord") {
		t.Fatalf("expected NewStrict shadow error, got %v", err)
	}
	if _, err := keymap.NewStrict(keymap.Binding{Title: "bad-title", Keys: []string{"bad+key"}}); err == nil {
		t.Fatal("expected NewStrict parse error")
	}

	// MustNew & MustNewStrict panic paths.
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("MustNew expected panic")
			}
		}()
		keymap.MustNew(keymap.Binding{Keys: []string{"ctrl+"}})
	}()
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("MustNewStrict expected panic")
			}
		}()
		keymap.MustNewStrict(
			keymap.Binding{ID: "d1", Keys: []string{"a"}},
			keymap.Binding{ID: "d1", Keys: []string{"b"}},
		)
	}()

	// Nil Registry edge cases.
	var nilReg *keymap.Registry
	if nilReg.Bindings() != nil || len(nilReg.Active(keymap.EvalContext{})) != 0 || nilReg.Validate() != nil {
		t.Fatal("expected nil Registry methods to return nil")
	}

	// Registry.With (from nil and non-nil), Modes with ModeAny, and Active.
	base, err := nilReg.With(keymap.Binding{ID: "base", Keys: []string{"a"}, Modes: []string{keymap.ModeNormal, keymap.ModeAny}})
	if err != nil {
		t.Fatal(err)
	}
	extended, err := base.With(
		keymap.Binding{ID: "scoped", Keys: []string{"b"}, Scope: "ed", Priority: 10},
		keymap.Binding{ID: "high", Keys: []string{"c"}, Priority: 5},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := extended.With(keymap.Binding{Keys: []string{"bad+x"}}); err == nil {
		t.Fatal("expected Registry.With parse error")
	}
	active := extended.Active(keymap.EvalContext{Mode: keymap.ModeVisual, FocusID: "ed"})
	if len(active) != 3 || active[0].ID != "scoped" || active[1].ID != "high" || active[2].ID != "base" {
		t.Fatalf("unexpected Active order: %+v", active)
	}
	if len(extended.Bindings()) != 3 {
		t.Fatalf("expected 3 bindings, got %d", len(extended.Bindings()))
	}
}

func TestEnvWarningsInterceptReasonsAndKeyHelpers(t *testing.T) {
	_ = keymap.DetectHostEnv()
	if len(keymap.KeysHelp()) == 0 ||
		len(keymap.KeysSearch()) == 0 ||
		len(keymap.KeysQuit()) == 0 ||
		len(keymap.KeysQuitCtrl()) == 0 ||
		len(keymap.KeysSave()) == 0 ||
		len(keymap.KeysRefresh()) == 0 ||
		len(keymap.KeysCancel()) == 0 {
		t.Fatal("expected portable key helpers to return non-empty slices")
	}

	vscodeEnv := keymap.HostEnv{InVSCode: true, KittyKeyboard: false}
	for _, k := range []string{"ctrl+k", "ctrl+p", "ctrl+b", "ctrl+shift+p", "f1", "ctrl+enter", "shift+enter", "ctrl+tab", "ctrl+shift+d"} {
		seq, err := keymap.ParseSequence(k)
		if err != nil {
			t.Fatal(err)
		}
		if _, blocked := keymap.HostInterceptReason(seq, vscodeEnv); !blocked {
			t.Errorf("expected %q to be intercepted in VS Code non-Kitty env", k)
		}
	}
	if _, blocked := keymap.HostInterceptReason(nil, vscodeEnv); blocked {
		t.Fatal("empty sequence should not be blocked")
	}
	tmuxSeq, _ := keymap.ParseSequence("ctrl+b")
	if reason, blocked := keymap.HostInterceptReason(tmuxSeq, keymap.HostEnv{InTmux: true}); !blocked || !strings.Contains(reason, "tmux") {
		t.Fatalf("expected tmux interception, got %v %q", blocked, reason)
	}
	screenSeq, _ := keymap.ParseSequence("ctrl+a")
	if reason, blocked := keymap.HostInterceptReason(screenSeq, keymap.HostEnv{InScreen: true}); !blocked || !strings.Contains(reason, "screen") {
		t.Fatalf("expected screen interception, got %v %q", blocked, reason)
	}

	w1 := keymap.EnvWarning{BindingID: "b1", Sequence: "Ctrl+K", Reason: "vscode", HasSafeFallback: true, SafeFallback: ":"}
	if !strings.Contains(w1.String(), "using fallback :") {
		t.Fatalf("unexpected EnvWarning.String: %q", w1.String())
	}
	w2 := keymap.EnvWarning{BindingID: "b2", Sequence: "F1", Reason: "vscode"}
	if !strings.Contains(w2.String(), "no safe fallback") {
		t.Fatalf("unexpected EnvWarning.String: %q", w2.String())
	}

	var nilReg *keymap.Registry
	if nilReg.EnvironmentWarnings(vscodeEnv) != nil {
		t.Fatal("expected nil EnvironmentWarnings on nil Registry")
	}
	if r, err := nilReg.WithOverrides(keymap.Overrides{"x": {"a"}}); err != nil || r != nil {
		t.Fatal("expected nil Registry WithOverrides to return nil")
	}
	if _, err := keymap.ParseOverridesJSON([]byte("{invalid")); err == nil {
		t.Fatal("expected ParseOverridesJSON error")
	}

	reg := keymap.MustNew(
		keymap.Binding{ID: "keep", Keys: []string{"ctrl+k"}},
		keymap.Binding{ID: "drop", Keys: []string{"q"}},
	)
	overridden, err := reg.WithOverrides(keymap.Overrides{"drop": {}})
	if err != nil || len(overridden.Bindings()) != 1 {
		t.Fatalf("expected dropped binding, err=%v len=%d", err, len(overridden.Bindings()))
	}
}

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

func TestUseKeymapOptionsAdaptersAndDisabled(t *testing.T) {
	reg := keymap.MustNew(
		keymap.Binding{
			ID: "cmd1", Keys: []string{"ctrl+k", "g g"}, Category: "Nav",
			Title: "Go Top", ShortLabel: "Top", Mode: keymap.ModeNormal,
			When: func(ctx keymap.EvalContext) bool { return ctx.Data == "allow" },
			Run:  func() {},
		},
		keymap.Binding{
			ID: "", Keys: []string{"?"}, Category: "",
			ShortLabel: "Quick", HideFromHints: true,
		},
		keymap.Binding{
			ID: "secret", Keys: []string{"x"}, HideFromPalette: true, Hidden: true,
		},
		keymap.Binding{
			ID: "id-only", Keys: []string{"z"},
		},
	)

	var gotHandle keymap.Handle

	app := func(c *matrix.Ctx) matrix.Node {
		enabled, setEnabled := matrix.UseState(c, true)

		h := keymap.UseKeymap(c, reg,
			nil,
			keymap.WithInitialMode(keymap.ModeNormal),
			keymap.WithChordTimeout(300*time.Millisecond),
			keymap.WithContextData("allow"),
			keymap.WithEnabled(enabled),
			keymap.WithHostEnv(keymap.HostEnv{InVSCode: true}),
		)
		gotHandle = h

		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Matches("ctrl+d") {
				setEnabled(false)
			}
		})

		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			ui.StatusBar(ui.StatusBarProps{Left: []matrix.Node{matrix.Text(h.Mode)}, Hints: h.Hints(1)}),
			keymap.HelpModal(keymap.HelpModalProps{Open: true, Handle: h}),
		)
	}

	h, err := matrixtest.New(app, 90, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Handle methods on a nil Registry.
	emptyHandle := keymap.Handle{}
	if emptyHandle.Warnings() != nil || emptyHandle.Hints(0) != nil || emptyHandle.Commands() != nil || emptyHandle.HelpGroups() != nil {
		t.Fatal("expected nil-registry Handle methods to return nil")
	}

	if warns := gotHandle.Warnings(); len(warns) == 0 {
		t.Fatal("expected VSCode warning for ctrl+k")
	}
	if hints := gotHandle.Hints(1); len(hints) != 1 || hints[0].Key != "g g" || hints[0].Label != "Top" {
		t.Fatalf("unexpected Hints(1): %+v", hints)
	}
	cmds := gotHandle.Commands()
	if len(cmds) != 3 || cmds[0].Shortcut != "g g" {
		t.Fatalf("unexpected Commands: %+v", cmds)
	}
	groups := gotHandle.HelpGroups()
	if len(groups) < 2 {
		t.Fatalf("expected grouped help entries, got %+v", groups)
	}

	// Disable UseKeymap via ctrl+d and ensure chord is ignored.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'd', Mod: term.ModCtrl})
	h.Type("g")
	if gotHandle.PendingChord != "" {
		t.Fatalf("expected disabled UseKeymap not to start chord, got %q", gotHandle.PendingChord)
	}
}
