package input_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/input"
	"github.com/nickheyer/matrix/term"
)

func TestEnvWarningsInterceptReasonsAndKeyHelpers(t *testing.T) {
	_ = input.DetectHostEnv()
	if len(input.KeysHelp()) == 0 ||
		len(input.KeysSearch()) == 0 ||
		len(input.KeysQuit()) == 0 ||
		len(input.KeysQuitCtrl()) == 0 ||
		len(input.KeysSave()) == 0 ||
		len(input.KeysRefresh()) == 0 ||
		len(input.KeysCancel()) == 0 {
		t.Fatal("expected portable key helpers to return non-empty slices")
	}

	vscodeEnv := input.HostEnv{InVSCode: true, KittyKeyboard: false}
	for _, k := range []string{"ctrl+k", "ctrl+p", "ctrl+b", "ctrl+shift+p", "f1", "ctrl+enter", "shift+enter", "ctrl+tab", "ctrl+shift+d"} {
		seq, err := input.ParseSequence(k)
		if err != nil {
			t.Fatal(err)
		}
		if _, blocked := input.HostInterceptReason(seq, vscodeEnv); !blocked {
			t.Errorf("expected %q to be intercepted in VS Code non-Kitty env", k)
		}
	}
	if _, blocked := input.HostInterceptReason(nil, vscodeEnv); blocked {
		t.Fatal("empty sequence should not be blocked")
	}
	tmuxSeq, _ := input.ParseSequence("ctrl+b")
	if reason, blocked := input.HostInterceptReason(tmuxSeq, input.HostEnv{InTmux: true}); !blocked || !strings.Contains(reason, "tmux") {
		t.Fatalf("expected tmux interception, got %v %q", blocked, reason)
	}
	screenSeq, _ := input.ParseSequence("ctrl+a")
	if reason, blocked := input.HostInterceptReason(screenSeq, input.HostEnv{InScreen: true}); !blocked || !strings.Contains(reason, "screen") {
		t.Fatalf("expected screen interception, got %v %q", blocked, reason)
	}

	w1 := input.EnvWarning{BindingID: "b1", Sequence: "Ctrl+K", Reason: "vscode", HasSafeFallback: true, SafeFallback: ":"}
	if !strings.Contains(w1.String(), "using fallback :") {
		t.Fatalf("unexpected EnvWarning.String: %q", w1.String())
	}
	w2 := input.EnvWarning{BindingID: "b2", Sequence: "F1", Reason: "vscode"}
	if !strings.Contains(w2.String(), "no safe fallback") {
		t.Fatalf("unexpected EnvWarning.String: %q", w2.String())
	}

	var nilReg *input.Registry
	if nilReg.EnvironmentWarnings(vscodeEnv) != nil {
		t.Fatal("expected nil EnvironmentWarnings on nil Registry")
	}
	if r, err := nilReg.WithOverrides(input.Overrides{"x": {"a"}}); err != nil || r != nil {
		t.Fatal("expected nil Registry WithOverrides to return nil")
	}
	if _, err := input.ParseOverridesJSON([]byte("{invalid")); err == nil {
		t.Fatal("expected ParseOverridesJSON error")
	}

	reg := input.MustNew(
		input.Binding{ID: "keep", Keys: []string{"ctrl+k"}},
		input.Binding{ID: "drop", Keys: []string{"q"}},
	)
	overridden, err := reg.WithOverrides(input.Overrides{"drop": {}})
	if err != nil || len(overridden.Bindings()) != 1 {
		t.Fatalf("expected dropped binding, err=%v len=%d", err, len(overridden.Bindings()))
	}
}

// Without the Kitty keyboard protocol, Ctrl+I/H/M/J/[ are byte-identical to Tab/Backspace/Enter/Esc
// and Ctrl+<digit/punctuation> is not reported at all, so those bindings can never fire. Hosts also
// intercept their prefixes at any position of a chord, not only as the first stroke.
func TestHostInterceptReasonCoversLegacyEncodingAndLaterStrokes(t *testing.T) {
	legacy := input.HostEnv{}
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
		seq, err := input.ParseSequence(tc.spec)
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
		if _, blocked := input.HostInterceptReason(seq, legacy); !blocked {
			t.Errorf("%q cannot be received on a legacy terminal (bytes %q decode to %v) but is not flagged", tc.spec, tc.raw, evs[0])
		}
	}
	for _, spec := range []string{"ctrl+k", "ctrl+left", "ctrl+space", "alt+h", "ctrl+alt+x", "f5", "ctrl+f5"} {
		seq, _ := input.ParseSequence(spec)
		if reason, blocked := input.HostInterceptReason(seq, legacy); blocked {
			t.Errorf("%q is reachable on legacy terminals but flagged: %s", spec, reason)
		}
	}

	// Hints promote the working alias.
	reg := input.MustNewStrict(input.Binding{ID: "info", Keys: []string{"ctrl+i", "f2"}, Title: "Info"})
	warns := reg.EnvironmentWarnings(legacy)
	if len(warns) != 1 || warns[0].SafeFallback != "F2" {
		t.Fatalf("EnvironmentWarnings = %+v, want ctrl+i flagged with fallback F2", warns)
	}

	// tmux swallows Ctrl+B anywhere in a chord.
	seq, _ := input.ParseSequence("g ctrl+b")
	if _, blocked := input.HostInterceptReason(seq, input.HostEnv{InTmux: true, KittyKeyboard: true}); !blocked {
		t.Error(`"g ctrl+b" is unreachable inside tmux but not flagged`)
	}
}

func TestHostEnvPromotesSafeFallbackAndSupportsUserOverrides(t *testing.T) {
	paletteRan := false
	reg := input.MustNewStrict(
		input.Binding{
			ID:         "palette",
			Keys:       input.KeysCommandPalette(), // ["ctrl+k", ":", "alt+p"]
			Category:   "App",
			Title:      "Command Palette",
			ShortLabel: "Palette",
			Priority:   100,
			Run:        func() { paletteRan = true },
		},
		input.Binding{
			ID:         "sidebar",
			Keys:       []string{"ctrl+b"},
			Category:   "View",
			Title:      "Toggle Sidebar",
			ShortLabel: "Sidebar",
		},
	)

	// 1. Audit warnings inside VS Code: ctrl+k has safe fallback ":", ctrl+b has NO fallback.
	vscodeEnv := input.HostEnv{InVSCode: true}
	warnings := reg.EnvironmentWarnings(vscodeEnv)
	if len(warnings) != 2 {
		t.Fatalf("expected 2 VS Code warnings (ctrl+k, ctrl+b), got %+v", warnings)
	}
	var paletteWarn, sidebarWarn *input.EnvWarning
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

	// 2. Inside simulated VS Code terminal, Hints automatically promote ":" instead of "Ctrl+K"
	//    while standard terminals keep "Ctrl+K".
	stdHints := reg.Hints(input.EvalContext{}, input.HostEnv{}, 4)
	if len(stdHints) == 0 || stdHints[0].Key != "Ctrl+K" {
		t.Fatalf("expected standard terminal to show Ctrl+K hint, got %+v", stdHints)
	}
	vsHints := reg.Hints(input.EvalContext{}, vscodeEnv, 4)
	if len(vsHints) == 0 || vsHints[0].Key != ":" || vsHints[0].Label != "Palette" {
		t.Fatalf("expected VS Code env to auto-promote ':' fallback hint, got %+v", vsHints)
	}
	_ = paletteRan

	// 3. User JSON overrides remap "palette" -> "ctrl+g" and unbind "sidebar"!
	ov, err := input.ParseOverridesJSON([]byte(`{"palette": ["ctrl+g"], "sidebar": []}`))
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
	legacy := input.HostEnv{}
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
		seq, err := input.ParseSequence(tc.spec)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range p.Feed([]byte(tc.raw), true) {
			if ke, ok := ev.(term.KeyEvent); ok && seq[0].Matches(ke) {
				t.Fatalf("%q is received from legacy bytes %q after all", tc.spec, tc.raw)
			}
		}
		if _, blocked := input.HostInterceptReason(seq, legacy); !blocked {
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
		seq, err := input.ParseSequence(tc.spec)
		if err != nil {
			t.Fatal(err)
		}
		evs := p.Feed([]byte(tc.raw), true)
		if ke, ok := evs[0].(term.KeyEvent); len(evs) != 1 || !ok || !seq[0].Matches(ke) {
			t.Fatalf("%q is not decoded from legacy bytes %q: %v", tc.spec, tc.raw, evs)
		}
		if reason, blocked := input.HostInterceptReason(seq, legacy); blocked {
			t.Errorf("%q is reachable on legacy terminals but flagged: %s", tc.spec, reason)
		}
	}
}
