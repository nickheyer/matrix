package term

import (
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

// The startup probe raises the profile when the terminal that answers XTVERSION is one that
// draws 24-bit colour, which is how a plain "xterm-256color" session over SSH gets it.
func TestProbeRaisesColorProfileForTerminalsIdentifiedByXTVersion(t *testing.T) {
	cases := []struct {
		reply string
		want  style.ColorProfile
	}{
		{"XTerm(390)", style.ProfileTrueColor},
		{"XTerm(331)", style.ProfileTrueColor},
		{"XTerm(330)", style.ProfileANSI256},
		{"XTerm(garbage)", style.ProfileANSI256},
		{"tmux 3.4", style.ProfileTrueColor},
		{"mintty 3.7.1", style.ProfileTrueColor},
		{"kitty(0.35.2)", style.ProfileTrueColor},
		{"WezTerm 20240203", style.ProfileTrueColor},
		{"some terminal 1.0", style.ProfileANSI256},
	}
	for _, tc := range cases {
		st := NewProbeState(Capabilities{ColorProfile: style.ProfileANSI256, MouseSGR: true})
		st.ApplyEvent(XTVersionEvent{Name: tc.reply})
		if got := st.Finalize().ColorProfile; got != tc.want {
			t.Errorf("XTVERSION %q: profile %v, want %v", tc.reply, got, tc.want)
		}
	}
	// NO_COLOR is not overridden by what the terminal could do.
	st := NewProbeState(Capabilities{ColorProfile: style.ProfileNone})
	st.ApplyEvent(XTVersionEvent{Name: "kitty(0.35.2)"})
	if got := st.Finalize().ColorProfile; got != style.ProfileNone {
		t.Errorf("NO_COLOR profile was raised to %v by the probe", got)
	}
}
