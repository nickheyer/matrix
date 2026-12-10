package keymap_test

import (
	"fmt"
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

func TestParseSequenceCanonicalizationAndErrors(t *testing.T) {
	cases := []struct {
		spec      string
		wantCanon string
		wantDisp  string
	}{
		{"ctrl+k", "ctrl+k", "Ctrl+K"},
		{"Ctrl+K", "ctrl+k", "Ctrl+K"},
		{"Alt+Ctrl+K", "ctrl+alt+k", "Ctrl+Alt+K"},
		{"g g", "g g", "g g"},
		{"G", "shift+g", "G"},
		{"shift+g", "shift+g", "G"},
		{"ctrl+x ctrl+s", "ctrl+x ctrl+s", "Ctrl+X Ctrl+S"},
		{"space f f", "space f f", "Space f f"},
		{"ctrl+shift+D", "ctrl+shift+d", "Ctrl+Shift+D"},
		{"backtab", "shift+tab", "Shift+Tab"},
		{"escape", "esc", "Esc"},
		{"return", "enter", "Enter"},
		{"pageup", "pgup", "PgUp"},
		{"+", "+", "+"},
		{"ctrl++", "ctrl++", "Ctrl++"},
		{"?", "?", "?"},
		{"up", "up", "↑"},
	}

	for _, tc := range cases {
		seq, err := keymap.ParseSequence(tc.spec)
		if err != nil {
			t.Fatalf("ParseSequence(%q) unexpected error: %v", tc.spec, err)
		}
		if seq.Canonical() != tc.wantCanon {
			t.Errorf("ParseSequence(%q).Canonical() = %q, want %q", tc.spec, seq.Canonical(), tc.wantCanon)
		}
		if seq.Display() != tc.wantDisp {
			t.Errorf("ParseSequence(%q).Display() = %q, want %q", tc.spec, seq.Display(), tc.wantDisp)
		}
	}

	bad := []string{"", "   ", "ctrl+", "bogus+k", "ctrl+notakey"}
	for _, spec := range bad {
		if _, err := keymap.ParseSequence(spec); err == nil {
			t.Errorf("ParseSequence(%q) expected error, got nil", spec)
		}
	}
}

func TestRegistryConflictDetection(t *testing.T) {
	// 1. Exact duplicate (with different modifier order) + prefix shadow + duplicate ID.
	reg := keymap.MustNew(
		keymap.Binding{ID: "save", Keys: []string{"ctrl+alt+s"}, Mode: keymap.ModeNormal},
		keymap.Binding{ID: "save2", Keys: []string{"alt+ctrl+s"}, Mode: keymap.ModeNormal},
		keymap.Binding{ID: "goto-single", Keys: []string{"g"}, Mode: keymap.ModeNormal},
		keymap.Binding{ID: "goto-top", Keys: []string{"g g"}, Mode: keymap.ModeNormal},
		keymap.Binding{ID: "save", Keys: []string{"f5"}, Mode: keymap.ModeNormal},
	)
	conflicts := reg.Validate()
	var hasDup, hasPrefix, hasDupID bool
	for _, c := range conflicts {
		switch c.Kind {
		case keymap.ConflictDuplicate:
			hasDup = true
		case keymap.ConflictPrefixShadow:
			hasPrefix = true
		case keymap.ConflictDuplicateID:
			hasDupID = true
		}
	}
	if !hasDup || !hasPrefix || !hasDupID {
		t.Fatalf("expected duplicate, prefix-shadow, and duplicate-id conflicts, got %+v", conflicts)
	}

	// 2. Non-conflicting configurations: disjoint modes, scoped specialization, mutually exclusive When.
	clean, err := keymap.NewStrict(
		keymap.Binding{ID: "normal-j", Keys: []string{"j"}, Mode: keymap.ModeNormal},
		keymap.Binding{ID: "visual-j", Keys: []string{"j"}, Mode: keymap.ModeVisual},
		keymap.Binding{ID: "global-enter", Keys: []string{"enter"}},
		keymap.Binding{ID: "editor-enter", Keys: []string{"enter"}, Scope: "editor"},
		keymap.Binding{ID: "ctx-a", Keys: []string{"x"}, When: func(ctx keymap.EvalContext) bool { return ctx.Data == "a" }},
		keymap.Binding{ID: "ctx-b", Keys: []string{"x"}, When: func(ctx keymap.EvalContext) bool { return ctx.Data == "b" }},
		keymap.Binding{ID: "top", Keys: []string{"g g"}, Mode: keymap.ModeNormal},
		keymap.Binding{ID: "bottom", Keys: []string{"G"}, Mode: keymap.ModeNormal},
	)
	if err != nil {
		t.Fatalf("expected clean strict registry, got error: %v", err)
	}
	if len(clean.Validate()) != 0 {
		t.Fatalf("expected 0 conflicts, got %+v", clean.Validate())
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

func TestUseKeymapAutoWiresStatusBarCommandPaletteHelpAndInputFocus(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		lastAction, setLastAction := matrix.UseState(c, "none")
		paletteOpen, setPaletteOpen := matrix.UseState(c, false)
		helpOpen, setHelpOpen := matrix.UseState(c, false)
		inputFocused, setInputFocused := matrix.UseState(c, false)
		query, setQuery := matrix.UseState(c, "")

		var km keymap.Handle
		reg := keymap.MustNewStrict(
			keymap.Binding{
				ID:         "goto-top",
				Keys:       []string{"g g"},
				Category:   "Navigation",
				Title:      "Jump to Top",
				ShortLabel: "Top",
				Mode:       keymap.ModeNormal,
				Priority:   30,
				Run:        func() { setLastAction("top") },
			},
			keymap.Binding{
				ID:         "goto-bottom",
				Keys:       []string{"G"},
				Category:   "Navigation",
				Title:      "Jump to Bottom",
				ShortLabel: "Bottom",
				Mode:       keymap.ModeNormal,
				Priority:   20,
				Run:        func() { setLastAction("bottom") },
			},
			keymap.Binding{
				ID:         "enter-insert",
				Keys:       []string{"i"},
				Category:   "Mode",
				Title:      "Enter Insert Mode",
				ShortLabel: "Insert",
				Mode:       keymap.ModeNormal,
				Priority:   10,
				Run:        func() { km.SetMode(keymap.ModeInsert) },
			},
			keymap.Binding{
				ID:         "exit-insert",
				Keys:       []string{"esc"},
				Category:   "Mode",
				Title:      "Return to Normal Mode",
				ShortLabel: "Normal",
				Mode:       keymap.ModeInsert,
				Priority:   10,
				Run:        func() { km.SetMode(keymap.ModeNormal) },
			},
			keymap.Binding{
				ID:         "palette",
				Keys:       []string{"ctrl+k"},
				Category:   "App",
				Title:      "Open Command Palette",
				ShortLabel: "Commands",
				Priority:   50,
				Run:        func() { setPaletteOpen(!paletteOpen) },
			},
			keymap.Binding{
				ID:         "help",
				Keys:       []string{"?"},
				Category:   "App",
				Title:      "Show Keyboard Shortcuts",
				ShortLabel: "Help",
				Mode:       keymap.ModeNormal,
				Priority:   40,
				Run:        func() { setHelpOpen(!helpOpen) },
			},
		)

		km = keymap.UseKeymap(c, reg,
			keymap.WithInitialMode(keymap.ModeNormal),
			keymap.WithChordTimeout(600*time.Millisecond),
		)

		var left []matrix.Node
		left = append(left, ui.Badge(ui.BadgeProps{Label: strings.ToUpper(km.Mode), Variant: ui.VariantPrimary}))
		if km.PendingChord != "" {
			left = append(left, matrix.Text("chord:"+km.PendingChord))
		}

		var inputNode matrix.Node
		if inputFocused {
			inputNode = ui.TextInput(ui.TextInputProps{
				Value:     query,
				FocusID:   "search-box",
				AutoFocus: true,
				OnChange:  setQuery,
			})
		}

		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), JustifyContent: style.JustifySpaceBetween}},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(1)}},
				matrix.Text(fmt.Sprintf("action=%s mode=%s query=%s", lastAction, km.Mode, query)),
				ui.Button(ui.ButtonProps{
					Label:   "Focus Input",
					TestID:  "focus-input-btn",
					OnClick: func() { setInputFocused(true) },
				}),
				inputNode,
			),
			ui.StatusBar(ui.StatusBarProps{
				Left:  left,
				Hints: km.Hints(5),
			}),
			ui.CommandPalette(ui.CommandPaletteProps{
				Open:     paletteOpen,
				Commands: km.Commands(),
				OnClose:  func() { setPaletteOpen(false) },
			}),
			keymap.HelpModal(keymap.HelpModalProps{
				Open:    helpOpen,
				Handle:  km,
				OnClose: func() { setHelpOpen(false) },
			}),
		)
	}

	h, err := matrixtest.New(app, 110, 26)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Verify StatusBar auto-populated from keymap registry in Normal mode!
	if !h.Contains("NORMAL") || !h.Contains("Ctrl+K") || !h.Contains("g g") || !h.Contains("Top") {
		t.Fatalf("expected StatusBar hints from keymap, got:\n%s", h.ScreenText())
	}

	// Press 'g' -> StatusBar shows live pending chord "chord:g …", then timeout clears it!
	h.Type("g")
	if !h.Contains("chord:g …") {
		t.Fatalf("expected pending chord indicator after first 'g', got:\n%s", h.ScreenText())
	}
	h.AdvanceClock(650 * time.Millisecond)
	if h.Contains("chord:g …") {
		t.Fatalf("expected pending chord to clear after 600ms timeout, got:\n%s", h.ScreenText())
	}

	// Press "gg" quickly -> executes goto-top!
	h.Type("gg")
	if !h.Contains("action=top") {
		t.Fatalf("expected action=top after 'gg', got:\n%s", h.ScreenText())
	}

	// Press 'G' -> executes goto-bottom!
	h.Type("G")
	if !h.Contains("action=bottom") {
		t.Fatalf("expected action=bottom after 'G', got:\n%s", h.ScreenText())
	}

	// Press '?' -> opens auto-generated HelpModal with grouped shortcuts!
	h.Type("?")
	if !h.Contains("Keyboard Shortcuts") || !h.Contains("NAVIGATION") || !h.Contains("Jump to Top") {
		t.Fatalf("expected HelpModal open with Navigation group, got:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEscape)
	if h.Contains("Keyboard Shortcuts") {
		t.Fatalf("expected Esc to close HelpModal, got:\n%s", h.ScreenText())
	}

	// Press 'i' -> switches to INSERT mode; StatusBar hints dynamically switch to Insert mode!
	h.Type("i")
	if !h.Contains("mode=insert") || h.Contains("Top") {
		t.Fatalf("expected Insert mode to update StatusBar hints, got:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEscape)
	if !h.Contains("mode=normal") {
		t.Fatalf("expected Esc to return to Normal mode, got:\n%s", h.ScreenText())
	}

	// Open Ctrl+K CommandPalette auto-wired from km.Commands() and execute "Jump to Top"!
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'k', Mod: term.ModCtrl})
	if !h.Contains("Command Palette") || !h.Contains("Jump to Top") {
		t.Fatalf("expected CommandPalette populated from keymap, got:\n%s", h.ScreenText())
	}
	h.Type("Jump to Top")
	h.Press(term.KeyEnter)
	if !h.Contains("action=top") {
		t.Fatalf("expected CommandPalette to run Jump to Top, got:\n%s", h.ScreenText())
	}

	// Mount focused TextInput: typing "gg" goes into the input, NOT the Vim chord!
	if !h.ClickTestID("focus-input-btn") {
		t.Fatal("focus-input-btn not found")
	}
	h.Type("G")
	h.Type("gg")
	if !h.Contains("query=Ggg") || !h.Contains("action=top") {
		t.Fatalf("expected focused TextInput to capture 'Ggg' without firing keymap, got:\n%s", h.ScreenText())
	}
}

func TestHostEnvPromotesSafeFallbackAndSupportsUserOverrides(t *testing.T) {
	paletteRan := false
	reg := keymap.MustNewStrict(
		keymap.Binding{
			ID:         "palette",
			Keys:       keymap.KeysCommandPalette(), // ["ctrl+k", ":", "alt+p"]
			Category:   "App",
			Title:      "Command Palette",
			ShortLabel: "Palette",
			Priority:   100,
			Run:        func() { paletteRan = true },
		},
		keymap.Binding{
			ID:         "sidebar",
			Keys:       []string{"ctrl+b"},
			Category:   "View",
			Title:      "Toggle Sidebar",
			ShortLabel: "Sidebar",
		},
	)

	// 1. Audit warnings inside VS Code: ctrl+k has safe fallback ":", ctrl+b has NO fallback.
	vscodeEnv := keymap.HostEnv{InVSCode: true}
	warnings := reg.EnvironmentWarnings(vscodeEnv)
	if len(warnings) != 2 {
		t.Fatalf("expected 2 VS Code warnings (ctrl+k, ctrl+b), got %+v", warnings)
	}
	var paletteWarn, sidebarWarn *keymap.EnvWarning
	for i := range warnings {
		if warnings[i].BindingID == "palette" {
			paletteWarn = &warnings[i]
		}
		if warnings[i].BindingID == "sidebar" {
			sidebarWarn = &warnings[i]
		}
	}
	if paletteWarn == nil || !paletteWarn.HasSafeFallback || paletteWarn.SafeFallback != ":" {
		t.Fatalf("expected palette warning with safe fallback ':', got %+v", paletteWarn)
	}
	if sidebarWarn == nil || sidebarWarn.HasSafeFallback {
		t.Fatalf("expected sidebar warning with no safe fallback, got %+v", sidebarWarn)
	}

	// 2. Inside simulated VS Code terminal, StatusBar automatically promotes ":" instead of "Ctrl+K"
	//    AND pressing ":" executes the command palette immediately!
	app := func(c *matrix.Ctx) matrix.Node {
		km := keymap.UseKeymap(c, reg)
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), JustifyContent: style.JustifyEnd}},
			ui.StatusBar(ui.StatusBarProps{Hints: km.Hints(4)}),
		)
	}
	h, err := matrixtest.New(app, 80, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Standard terminal: shows Ctrl+K.
	if !h.Contains("Ctrl+K") {
		t.Fatalf("expected standard terminal to show Ctrl+K hint:\n%s", h.ScreenText())
	}

	// Switch simulated terminal capabilities to VS Code and re-render -> promotes ":"!
	caps := h.Terminal().Capabilities()
	caps.InVSCode = true
	h.Terminal().SetCapabilities(caps)
	h.Resize(80, 10)
	if !h.Contains(":  Palette") || h.Contains("Ctrl+K") {
		t.Fatalf("expected VS Code terminal to auto-promote ':' fallback hint for Palette:\n%s", h.ScreenText())
	}
	h.Type(":")
	if !paletteRan {
		t.Fatal("expected pressing ':' fallback to open Command Palette")
	}

	// 3. User JSON overrides remap "palette" -> "ctrl+g" and unbind "sidebar"!
	ov, err := keymap.ParseOverridesJSON([]byte(`{"palette": ["ctrl+g"], "sidebar": []}`))
	if err != nil {
		t.Fatal(err)
	}
	customReg, err := reg.WithOverrides(ov)
	if err != nil {
		t.Fatal(err)
	}
	if len(customReg.Bindings()) != 1 || customReg.Bindings()[0].Keys[0] != "ctrl+g" {
		t.Fatalf("unexpected overridden bindings: %+v", customReg.Bindings())
	}
}

// A legacy (pre-Kitty) terminal sends the same bytes for a chord with and without Ctrl/Shift on
// Enter, Ctrl on Tab, and Shift on Alt+<digit/punctuation> (ESC followed by the shifted
// character), so bindings on those chords can never fire there and must be flagged, while the
// modified keys that the legacy encoding does carry stay unflagged.
func TestHostInterceptReasonFlagsModifiedKeysLegacyTerminalsCannotSend(t *testing.T) {
	legacy := keymap.HostEnv{}
	var p term.InputParser
	for _, tc := range []struct {
		spec string
		raw  string // what a legacy terminal sends for the chord
	}{
		{"ctrl+shift+enter", "\r"},
		{"ctrl+alt+enter", "\x1b\r"},
		{"alt+shift+enter", "\x1b\r"},
		{"ctrl+shift+tab", "\x1b[Z"},
		{"ctrl+alt+tab", "\x1b\t"},
		{"alt+shift+1", "\x1b!"},
		{"alt+shift+/", "\x1b?"},
		{"ctrl+alt+shift+g", "\x1b\x07"},
		{"ctrl+shift+\\", "\x1c"},
	} {
		seq, err := keymap.ParseSequence(tc.spec)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range p.Feed([]byte(tc.raw), true) {
			if ke, ok := ev.(term.KeyEvent); ok && seq[0].Matches(ke) {
				t.Fatalf("%q is received from legacy bytes %q after all", tc.spec, tc.raw)
			}
		}
		if _, blocked := keymap.HostInterceptReason(seq, legacy); !blocked {
			t.Errorf("%q cannot be received on a legacy terminal (it sends %q) but is not flagged", tc.spec, tc.raw)
		}
	}
	for _, tc := range []struct{ spec, raw string }{
		{"alt+enter", "\x1b\r"},
		{"shift+tab", "\x1b[Z"},
		{"alt+tab", "\x1b\t"},
		{"alt+shift+tab", "\x1b\x1b[Z"},
		{"alt+shift+g", "\x1bG"},
		{"alt+!", "\x1b!"},
	} {
		seq, err := keymap.ParseSequence(tc.spec)
		if err != nil {
			t.Fatal(err)
		}
		evs := p.Feed([]byte(tc.raw), true)
		if ke, ok := evs[0].(term.KeyEvent); len(evs) != 1 || !ok || !seq[0].Matches(ke) {
			t.Fatalf("%q is not decoded from legacy bytes %q: %v", tc.spec, tc.raw, evs)
		}
		if reason, blocked := keymap.HostInterceptReason(seq, legacy); blocked {
			t.Errorf("%q is reachable on legacy terminals but flagged: %s", tc.spec, reason)
		}
	}
}
