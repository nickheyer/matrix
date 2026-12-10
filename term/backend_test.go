package term

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

// 24-bit colour is claimed only on evidence. A terminal that does not know the 24-bit SGR form
// takes its colour components for attributes (5 = blink, 7 = reverse), so an unknown terminal
// type gets 256 colours and the types known to stop at 16 get 16.
func TestColorProfileFromEnvClaimsTrueColorOnlyOnEvidence(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want style.ColorProfile
	}{
		{"unknown terminal type", map[string]string{"TERM": "some-new-terminal"}, style.ProfileANSI256},
		{"plain xterm", map[string]string{"TERM": "xterm"}, style.ProfileANSI256},
		{"ssh into a 256-colour terminal", map[string]string{"TERM": "xterm-256color", "SSH_TTY": "/dev/pts/3"}, style.ProfileANSI256},
		{"Apple Terminal", map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "Apple_Terminal"}, style.ProfileANSI256},
		{"linux console", map[string]string{"TERM": "linux"}, style.ProfileANSI16},
		{"vt220", map[string]string{"TERM": "vt220"}, style.ProfileANSI16},
		{"rxvt", map[string]string{"TERM": "rxvt-unicode"}, style.ProfileANSI16},
		{"rxvt with 256 colours", map[string]string{"TERM": "rxvt-unicode-256color"}, style.ProfileANSI256},
		{"plain screen", map[string]string{"TERM": "screen"}, style.ProfileANSI16},
		{"screen.xterm", map[string]string{"TERM": "screen.xterm-new"}, style.ProfileANSI16},
		{"plain tmux", map[string]string{"TERM": "tmux"}, style.ProfileANSI16},
		{"tmux-256color", map[string]string{"TERM": "tmux-256color", "TMUX": "/tmp/tmux-1000/default,1,0"}, style.ProfileANSI256},
		{"no TERM", map[string]string{}, style.ProfileANSI16},

		{"COLORTERM", map[string]string{"TERM": "xterm", "COLORTERM": "truecolor"}, style.ProfileTrueColor},
		{"COLORTERM wins inside screen", map[string]string{"TERM": "screen", "STY": "1.pts", "COLORTERM": "24bit"}, style.ProfileTrueColor},
		{"xterm-direct", map[string]string{"TERM": "xterm-direct"}, style.ProfileTrueColor},
		{"foot", map[string]string{"TERM": "foot"}, style.ProfileTrueColor},
		{"alacritty", map[string]string{"TERM": "alacritty"}, style.ProfileTrueColor},
		{"contour", map[string]string{"TERM": "contour"}, style.ProfileTrueColor},
		{"kitty by variable", map[string]string{"TERM": "xterm-256color", "KITTY_WINDOW_ID": "1"}, style.ProfileTrueColor},
		{"Windows Terminal", map[string]string{"TERM": "xterm-256color", "WT_SESSION": "x"}, style.ProfileTrueColor},
		{"Konsole", map[string]string{"TERM": "xterm-256color", "KONSOLE_VERSION": "240800"}, style.ProfileTrueColor},
		{"VTE", map[string]string{"TERM": "xterm-256color", "VTE_VERSION": "7600"}, style.ProfileTrueColor},
		{"iTerm", map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "iTerm.app"}, style.ProfileTrueColor},
		{"VS Code", map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "vscode"}, style.ProfileTrueColor},

		// Inside GNU screen the inherited variables describe the terminal outside it.
		{"kitty variable inside screen", map[string]string{"TERM": "screen-256color", "STY": "1.pts", "KITTY_WINDOW_ID": "1"}, style.ProfileANSI256},
		{"iTerm inside screen", map[string]string{"TERM": "screen", "STY": "1.pts", "TERM_PROGRAM": "iTerm.app"}, style.ProfileANSI16},

		{"NO_COLOR beats everything", map[string]string{"TERM": "xterm-kitty", "COLORTERM": "truecolor", "NO_COLOR": "1"}, style.ProfileNone},
	}
	for _, tc := range cases {
		if got := DetectColorProfileFromEnv(func(k string) string { return tc.env[k] }); got != tc.want {
			t.Errorf("%s: profile %v, want %v (env %v)", tc.name, got, tc.want, tc.env)
		}
	}
}

func TestEnvDetectionAndSequences(t *testing.T) {
	// DetectColorProfile wrappers (just ensure callable without panic)
	_ = DetectColorProfile()
	_ = DetectCapabilities()

	if got := DetectColorProfileFromEnv(nil); got != style.ProfileANSI16 {
		t.Fatalf("nil getenv profile = %v, want ANSI16", got)
	}
	envCases := []struct {
		env  map[string]string
		want style.ColorProfile
	}{
		{map[string]string{"NO_COLOR": "1", "COLORTERM": "truecolor"}, style.ProfileNone},
		{map[string]string{"COLORTERM": "24bit"}, style.ProfileTrueColor},
		{map[string]string{"TERM": "xterm-kitty"}, style.ProfileTrueColor},
		{map[string]string{"TERM": "xterm-256color"}, style.ProfileANSI256},
		{map[string]string{"TERM": "dumb"}, style.ProfileANSI16},
		{map[string]string{"TERM": "xterm"}, style.ProfileANSI256},
	}
	for _, tc := range envCases {
		getenv := func(k string) string { return tc.env[k] }
		if got := DetectColorProfileFromEnv(getenv); got != tc.want {
			t.Fatalf("DetectColorProfileFromEnv(%v) = %v, want %v", tc.env, got, tc.want)
		}
	}

	_ = DetectCapabilitiesFromEnv(nil)
	capsDark := DetectCapabilitiesFromEnv(func(k string) string {
		switch k {
		case "TERM":
			return "foot"
		case "COLORFGBG":
			return "15;0"
		case "SSH_TTY":
			return "/dev/pts/0"
		}
		return ""
	})
	if !capsDark.Sixel || !capsDark.KittyKeyboard || !capsDark.InSSH || !capsDark.HasBackground || !capsDark.BackgroundIsDark {
		t.Fatalf("unexpected foot+COLORFGBG caps: %+v", capsDark)
	}

	capsLight := DetectCapabilitiesFromEnv(func(k string) string {
		switch k {
		case "TERM_PROGRAM":
			return "Apple_Terminal"
		case "COLORFGBG":
			return "0;15"
		case "STY":
			return "1234.pts"
		case "TMUX":
			return "/tmp/tmux"
		}
		return ""
	})
	if capsLight.SyncOutput || capsLight.OSC8 || !capsLight.InScreen || !capsLight.InTmux || !capsLight.HasBackground || capsLight.BackgroundIsDark {
		t.Fatalf("unexpected legacy+screen+light caps: %+v", capsLight)
	}

	for _, bad := range []string{"", "15", "x;y", "0;99"} {
		if _, ok := detectColorFGBGDark(bad); ok {
			t.Fatalf("detectColorFGBGDark(%q) should be ok=false", bad)
		}
	}

	osc := FormatOSC52Clipboard("hi")
	if !strings.HasPrefix(osc, "\x1b]52;c;") || !strings.HasSuffix(osc, "\x07") {
		t.Fatalf("unexpected OSC52 sequence: %q", osc)
	}
	title := FormatWindowTitle("a\x1bb\x07c\nd\re")
	if title != "\x1b]2;abc de\x07" {
		t.Fatalf("unexpected FormatWindowTitle: %q", title)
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

// On xterm an empty pointer name is ignored, so every shape - also one without an X11 name -
// must name a pointer; elsewhere the empty name is what resets the pointer.
func TestFormatMouseShapeAlwaysNamesAPointerForXterm(t *testing.T) {
	const unknown = style.MouseShape(200)
	if got := FormatMouseShape(unknown, true); got != "\x1b]22;xterm\x1b\\" {
		t.Fatalf("unknown shape for xterm: %q, want its stock pointer by name", got)
	}
	if got := FormatMouseShape(style.MouseShapeAuto, true); got != "\x1b]22;xterm\x1b\\" {
		t.Fatalf("auto shape for xterm: %q", got)
	}
	if got := FormatMouseShape(style.MouseShapePointer, true); got != "\x1b]22;hand2\x1b\\" {
		t.Fatalf("pointer shape for xterm: %q", got)
	}
	for shape := style.MouseShapeAuto; shape <= style.MouseShapeHelp; shape++ {
		if got := FormatMouseShape(shape, true); got == "\x1b]22;\x1b\\" {
			t.Fatalf("shape %v has no X11 name: xterm would keep the previous pointer", shape)
		}
	}
	if got := FormatMouseShape(unknown, false); got != "\x1b]22;\x1b\\" {
		t.Fatalf("unknown shape elsewhere: %q, want a reset", got)
	}
	if got := FormatMouseShape(style.MouseShapeAuto, false); got != "\x1b]22;\x1b\\" {
		t.Fatalf("auto shape elsewhere: %q", got)
	}
}
