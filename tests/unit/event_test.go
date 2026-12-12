package matrix_test

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	ui "github.com/nickheyer/matrix"
)

func TestKeyEventStringNamesEveryKey(t *testing.T) {
	names := map[ui.Key]string{
		ui.KeyUnknown:   "unknown",
		ui.KeyEnter:     "enter",
		ui.KeyTab:       "tab",
		ui.KeyBackTab:   "shift+tab",
		ui.KeyBackspace: "backspace",
		ui.KeyEscape:    "esc",
		ui.KeySpace:     "space",
		ui.KeyUp:        "up",
		ui.KeyDown:      "down",
		ui.KeyLeft:      "left",
		ui.KeyRight:     "right",
		ui.KeyHome:      "home",
		ui.KeyEnd:       "end",
		ui.KeyPageUp:    "pgup",
		ui.KeyPageDown:  "pgdown",
		ui.KeyInsert:    "insert",
		ui.KeyDelete:    "delete",
		ui.KeyF1:        "f1",
		ui.KeyF2:        "f2",
		ui.KeyF3:        "f3",
		ui.KeyF4:        "f4",
		ui.KeyF5:        "f5",
		ui.KeyF6:        "f6",
		ui.KeyF7:        "f7",
		ui.KeyF8:        "f8",
		ui.KeyF9:        "f9",
		ui.KeyF10:       "f10",
		ui.KeyF11:       "f11",
		ui.KeyF12:       "f12",
		ui.Key(999):     "unknown",
	}
	for key, want := range names {
		if got := (ui.KeyEvent{Key: key}).String(); got != want {
			t.Errorf("KeyEvent{Key: %d}.String() = %q, want %q", key, got, want)
		}
	}
}

func TestKeyEventStringWritesShortcutsInCanonicalForm(t *testing.T) {
	const everyMod = ui.ModShift | ui.ModAlt | ui.ModCtrl | ui.ModSuper
	cases := []struct {
		ev   ui.KeyEvent
		want string
	}{
		{ui.KeyEvent{Key: ui.KeyEnter, Mod: everyMod}, "ctrl+alt+super+shift+enter"},
		{ui.KeyEvent{Key: ui.KeyUp, Mod: ui.ModCtrl}, "ctrl+up"},
		{ui.KeyEvent{Key: ui.KeyUp, Mod: ui.ModAlt}, "alt+up"},
		{ui.KeyEvent{Key: ui.KeyUp, Mod: ui.ModSuper}, "super+up"},
		{ui.KeyEvent{Key: ui.KeyUp, Mod: ui.ModShift}, "shift+up"},
		{ui.KeyEvent{Key: ui.KeyUp, Mod: ui.ModShift | ui.ModSuper}, "super+shift+up"},

		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'g'}, "g"},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'g', Mod: ui.ModCtrl}, "ctrl+g"},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'g', Mod: ui.ModShift}, "shift+g"},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'G'}, "shift+g"},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'G', Mod: ui.ModShift}, "shift+g"},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'D', Mod: ui.ModCtrl | ui.ModShift}, "ctrl+shift+d"},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'D', Mod: ui.ModCtrl}, "ctrl+shift+d"},

		// Shift is how a symbol or an accented capital is typed, not part of the shortcut,
		// unless another modifier is held with it.
		{ui.KeyEvent{Key: ui.KeyRune, Rune: '?', Mod: ui.ModShift}, "?"},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'É', Mod: ui.ModShift}, "É"},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: '?', Mod: ui.ModShift | ui.ModCtrl}, "ctrl+shift+?"},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: '世'}, "世"},

		{ui.KeyEvent{Key: ui.KeyBackTab, Mod: ui.ModShift}, "shift+tab"},
		{ui.KeyEvent{Key: ui.KeyBackTab, Mod: ui.ModCtrl}, "ctrl+shift+tab"},
		{ui.KeyEvent{Key: ui.KeyTab, Mod: ui.ModShift}, "shift+tab"},

		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'k', Mod: ui.ModCtrl, Repeat: true}, "ctrl+k"},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'k', Mod: ui.ModCtrl, Release: true}, "ctrl+k"},
	}
	for _, tc := range cases {
		if got := tc.ev.String(); got != tc.want {
			t.Errorf("KeyEvent{Key: %d, Rune: %q, Mod: %#b}.String() = %q, want %q", tc.ev.Key, tc.ev.Rune, tc.ev.Mod, got, tc.want)
		}
	}
}

func TestKeyEventMatchesShortcutPatterns(t *testing.T) {
	cases := []struct {
		ev      ui.KeyEvent
		pattern string
		want    bool
	}{
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'g'}, "g", true},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'g'}, "G", false},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'g'}, "shift+g", false},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'G'}, "G", true},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'G'}, "shift+g", true},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'G'}, "Shift+G", true},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'G'}, "g", false},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'g', Mod: ui.ModShift}, "G", true},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'g', Mod: ui.ModShift}, "g", false},

		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'D', Mod: ui.ModCtrl | ui.ModShift}, "ctrl+shift+d", true},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'D', Mod: ui.ModCtrl | ui.ModShift}, "Ctrl+Shift+D", true},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'D', Mod: ui.ModCtrl | ui.ModShift}, "ctrl+d", false},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'D', Mod: ui.ModCtrl | ui.ModShift}, "shift+ctrl+d", false},

		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'k', Mod: ui.ModCtrl}, "  ctrl+k\t", true},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'k', Mod: ui.ModCtrl}, "ctrl + k", false},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'k', Mod: ui.ModCtrl}, "k", false},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: 'k', Mod: ui.ModCtrl}, "", false},

		{ui.KeyEvent{Key: ui.KeyRune, Rune: '?', Mod: ui.ModShift}, "?", true},
		{ui.KeyEvent{Key: ui.KeyRune, Rune: '?', Mod: ui.ModShift}, "shift+?", false},

		{ui.KeyEvent{Key: ui.KeyBackTab}, "shift+tab", true},
		{ui.KeyEvent{Key: ui.KeyBackTab}, "Shift+Tab", true},
		{ui.KeyEvent{Key: ui.KeyBackTab}, "tab", false},
		{ui.KeyEvent{Key: ui.KeyEscape}, "ESC", true},
		{ui.KeyEvent{Key: ui.KeyF12, Mod: ui.ModAlt}, "alt+f12", true},
	}
	for _, tc := range cases {
		if got := tc.ev.Matches(tc.pattern); got != tc.want {
			t.Errorf("%q.Matches(%q) = %v, want %v", tc.ev.String(), tc.pattern, got, tc.want)
		}
	}
}

func TestModMaskHasNeedsEveryRequestedModifier(t *testing.T) {
	held := ui.ModCtrl | ui.ModShift
	cases := []struct {
		asked ui.ModMask
		want  bool
	}{
		{ui.ModCtrl, true},
		{ui.ModShift, true},
		{ui.ModCtrl | ui.ModShift, true},
		{ui.ModNone, true},
		{ui.ModAlt, false},
		{ui.ModSuper, false},
		{ui.ModCtrl | ui.ModAlt, false},
	}
	for _, tc := range cases {
		if got := held.Has(tc.asked); got != tc.want {
			t.Errorf("(ctrl|shift).Has(%#b) = %v, want %v", tc.asked, got, tc.want)
		}
	}
}

func TestEventsRememberStopPropagationAndPreventDefaultSeparately(t *testing.T) {
	type flagged interface {
		StopPropagation()
		PropagationStopped() bool
		PreventDefault()
		DefaultPrevented() bool
	}
	events := map[string]func() flagged{
		"KeyEvent":   func() flagged { return &ui.KeyEvent{} },
		"MouseEvent": func() flagged { return &ui.MouseEvent{} },
		"FocusEvent": func() flagged { return &ui.FocusEvent{} },
		"PasteEvent": func() flagged { return &ui.PasteEvent{} },
	}
	for name, create := range events {
		ev := create()
		if ev.PropagationStopped() || ev.DefaultPrevented() {
			t.Errorf("a new %s is already stopped or prevented", name)
		}
		ev.StopPropagation()
		if !ev.PropagationStopped() || ev.DefaultPrevented() {
			t.Errorf("%s after StopPropagation: stopped=%v prevented=%v, want true false", name, ev.PropagationStopped(), ev.DefaultPrevented())
		}

		ev = create()
		ev.PreventDefault()
		if ev.PropagationStopped() || !ev.DefaultPrevented() {
			t.Errorf("%s after PreventDefault: stopped=%v prevented=%v, want false true", name, ev.PropagationStopped(), ev.DefaultPrevented())
		}
	}
}

func TestParseDroppedPathsReadsEachWayATerminalWritesAPath(t *testing.T) {
	dir := t.TempDir()
	plain := eventDroppedFile(t, dir, "mesh.obj")
	spaced := eventDroppedFile(t, dir, "model one.stl")
	type droppedCase struct {
		name string
		text string
		want []string
	}
	cases := []droppedCase{
		{"a bare path", plain, []string{plain}},
		{"single quotes", "'" + spaced + "'", []string{spaced}},
		{"double quotes", `"` + spaced + `"`, []string{spaced}},
		{"a quote left open", "'" + spaced, []string{spaced}},
		{"a file URI", eventFileURI(spaced), []string{spaced}},
		{"a quoted file URI", "'" + eventFileURI(plain) + "'", []string{plain}},
		{
			"several paths separated by blanks, tabs and newlines",
			plain + "  '" + spaced + "'\t" + plain + "\r\n" + eventFileURI(spaced),
			[]string{plain, spaced, plain, spaced},
		},
		{"a directory is left out", dir + " " + plain, []string{plain}},
		{"a missing file is left out", filepath.Join(dir, "missing.glb") + " " + plain, []string{plain}},
		{"text that is not a path", "hello, world", nil},
		{"empty quotes", "'' \"\"", nil},
		{"nothing", " \t\n", nil},
	}
	// Where the backslash separates path elements, terminals quote a path instead of escaping it.
	if filepath.Separator != '\\' {
		escaped := strings.ReplaceAll(spaced, " ", `\ `)
		cases = append(cases,
			droppedCase{"an escaped space", escaped, []string{spaced}},
			droppedCase{"an escaped quote is part of the name", escaped + `\"`, nil},
			droppedCase{"a backslash inside single quotes is part of the name", "'" + escaped + "'", nil},
		)
	}
	for _, tc := range cases {
		if got := ui.ParseDroppedPaths(tc.text); !slices.Equal(got, tc.want) {
			t.Errorf("%s: ParseDroppedPaths(%q) = %q, want %q", tc.name, tc.text, got, tc.want)
		}
	}
}

func TestParseDroppedPathsExpandsALeadingTildeToTheHomeDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	eventDroppedFile(t, home, "notes.txt")
	eventDroppedFile(t, home, "~backup")

	cases := []struct {
		text string
		want []string
	}{
		{"~/notes.txt", []string{home + "/notes.txt"}},
		{"'~/notes.txt'", []string{home + "/notes.txt"}},
		{"~", nil},
		{"~someone/notes.txt", nil},
		{filepath.Join(home, "~backup"), []string{filepath.Join(home, "~backup")}},
	}
	for _, tc := range cases {
		if got := ui.ParseDroppedPaths(tc.text); !slices.Equal(got, tc.want) {
			t.Errorf("ParseDroppedPaths(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func eventDroppedFile(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func eventFileURI(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}
