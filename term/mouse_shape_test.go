package term

import (
	"testing"

	"github.com/nickheyer/matrix/style"
)

func TestFormatMouseShapeSpeaksBothDialects(t *testing.T) {
	cases := []struct {
		shape    style.MouseShape
		css, x11 string
	}{
		{style.MouseShapePointer, "pointer", "hand2"},
		{style.MouseShapeText, "text", "xterm"},
		{style.MouseShapeDefault, "default", "left_ptr"},
		{style.MouseShapeResizeEW, "ew-resize", "sb_h_double_arrow"},
		{style.MouseShapeResizeNS, "ns-resize", "sb_v_double_arrow"},
		{style.MouseShapeNotAllowed, "not-allowed", "X_cursor"},
		// Back to the terminal's own pointer: an empty name where that resets, and xterm's stock
		// pointer by name, because xterm ignores an empty one (checked against xterm 411).
		{style.MouseShapeAuto, "", "xterm"},
	}
	for _, tc := range cases {
		if got, want := FormatMouseShape(tc.shape, false), "\x1b]22;"+tc.css+"\x1b\\"; got != want {
			t.Errorf("%v: %q, want %q", tc.shape, got, want)
		}
		if got, want := FormatMouseShape(tc.shape, true), "\x1b]22;"+tc.x11+"\x1b\\"; got != want {
			t.Errorf("%v for xterm: %q, want %q", tc.shape, got, want)
		}
	}
	// Every shape has a name in both dialects.
	for shape := style.MouseShapeDefault; shape <= style.MouseShapeHelp; shape++ {
		if shape.String() == "auto" || x11PointerNames[shape] == "" {
			t.Errorf("shape %d has no name: css %q, x11 %q", shape, shape.String(), x11PointerNames[shape])
		}
	}
	if got := style.MouseShape(200).String(); got != "auto" {
		t.Errorf("an unknown shape is named %q", got)
	}
}

func TestMouseShapesAreOfferedOnlyWhereTheTerminalImplementsThem(t *testing.T) {
	env := func(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }
	for name, tc := range map[string]struct {
		env  map[string]string
		want bool
	}{
		"kitty":             {map[string]string{"TERM": "xterm-kitty"}, true},
		"ghostty":           {map[string]string{"TERM": "xterm-ghostty"}, true},
		"foot":              {map[string]string{"TERM": "foot"}, true},
		"kitty inside tmux": {map[string]string{"TERM": "tmux-256color", "KITTY_WINDOW_ID": "1", "TMUX": "/tmp/tmux"}, false},
		"unknown terminal":  {map[string]string{"TERM": "xterm-256color"}, false},
		"apple terminal":    {map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "Apple_Terminal"}, false},
	} {
		if got := DetectCapabilitiesFromEnv(env(tc.env)).MouseShapes; got != tc.want {
			t.Errorf("%s: MouseShapes=%v, want %v", name, got, tc.want)
		}
	}

	// Over SSH the environment says little; the terminal that answers XTVERSION decides.
	for reply, want := range map[string]bool{"XTerm(411)": true, "kitty(0.35.2)": true, "foot(1.16.2)": true, "ghostty 1.1.0": true, "tmux 3.4": false, "Konsole 24.08": false} {
		st := NewProbeState(Capabilities{ColorProfile: style.ProfileANSI256, MouseSGR: true, MouseShapes: reply == "tmux 3.4"})
		st.ApplyEvent(XTVersionEvent{Name: reply})
		caps := st.Finalize()
		if caps.MouseShapes != want {
			t.Errorf("XTVERSION %q: MouseShapes=%v, want %v", reply, caps.MouseShapes, want)
		}
		if got := caps.MouseShapeX11Names(); got != (reply == "XTerm(411)") {
			t.Errorf("XTVERSION %q: X11 names=%v", reply, got)
		}
	}
}
