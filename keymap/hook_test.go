package keymap_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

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

	h, err := harness.New(app, 90, 24)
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
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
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
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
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

	h, err := harness.New(app, 110, 26)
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

func TestHelpModalExtraGroupsAndOrder(t *testing.T) {
	reg := keymap.MustNew(
		keymap.Binding{ID: "quit", Keys: []string{"q"}, Category: "App", Title: "Quit", Run: func() {}},
		keymap.Binding{ID: "save", Keys: []string{"s"}, Category: "File", Title: "Save", Run: func() {}},
	)
	app := func(c *matrix.Ctx) matrix.Node {
		km := keymap.UseKeymap(c, reg)
		return keymap.HelpModal(keymap.HelpModalProps{
			Open:          true,
			Title:         "Controls",
			Handle:        km,
			CategoryOrder: []string{"File", "App"},
			TestID:        "help-modal",
			ExtraGroups: []keymap.HelpGroup{
				{
					Category: "Mouse",
					Entries: []keymap.HelpEntry{
						{Title: "Drag card", Keys: "drag"},
					},
				},
			},
		})
	}

	h, err := harness.New(app, 120, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	txt := h.ScreenText()
	for _, want := range []string{"Controls", "FILE", "APP", "MOUSE", "Drag card"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("missing %q in HelpModal:\n%s", want, txt)
		}
	}
}
