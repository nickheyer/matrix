package matrix_test

import (
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestProbeAsksOnlyWhatTheTerminalCanAnswer(t *testing.T) {
	common := []string{"synchronized output", "color scheme notifications", "color scheme", "background color", "kitty keyboard", "cell size"}
	with := func(extra ...string) []string { return append(slices.Clone(common), extra...) }
	cases := []struct {
		name string
		base ui.Capabilities
		want []string
	}{
		{"a terminal without SGR mouse reports is not asked anything", ui.Capabilities{OSC8: true}, nil},
		{"a legacy terminal", ui.Capabilities{MouseSGR: true}, with("device attributes")},
		{"a modern terminal", ui.Capabilities{MouseSGR: true, OSC8: true}, with("terminal version", "kitty graphics", "device attributes")},
		{"inside screen", ui.Capabilities{MouseSGR: true, OSC8: true, InScreen: true}, with("device attributes")},
		{"inside tmux", ui.Capabilities{MouseSGR: true, OSC8: true, InTmux: true}, with("terminal version", "device attributes")},
		{"graphics pinned by the user", ui.Capabilities{MouseSGR: true, OSC8: true, GraphicsPinned: true}, with("terminal version", "device attributes")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := startProbed(t, probeReadyApp(), tc.base, probeDA1)
			if got := probeQueriesIn(l.Terminal().Output()); !slices.Equal(got, tc.want) {
				t.Fatalf("the terminal was asked %q, want %q", got, tc.want)
			}
		})
	}
}

func TestProbeRepliesSetTheCapabilities(t *testing.T) {
	base := ui.Capabilities{ColorProfile: ui.ProfileANSI256, MouseSGR: true, OSC8: true, InSSH: true}
	l := startProbed(t, probeReadyApp(), base,
		"\x1b[?2026;2$y"+
			"\x1b[?2031;2$y"+
			"\x1b[?997;2n"+
			"\x1b]11;rgb:1616/1616/1e1e\x07"+
			"\x1b[?1u"+
			"\x1b[6;18;9t"+
			"\x1bP>|ghostty 1.1.0\x1b\\"+
			"\x1b_Gi=31;OK\x1b\\"+
			"\x1b[?62;1;2;4;22c")
	want := ui.Capabilities{
		ColorProfile:      ui.ProfileTrueColor,
		SyncOutput:        true,
		KittyKeyboard:     true,
		KittyGraphics:     true,
		Sixel:             true,
		MouseSGR:          true,
		MouseShapes:       true,
		OSC8:              true,
		ColorSchemeNotify: true,
		BackgroundColor:   ui.RGB(0x16, 0x16, 0x1e),
		HasBackground:     true,
		BackgroundIsDark:  true,
		CellWidthPx:       9,
		CellHeightPx:      18,
		TerminalName:      "ghostty 1.1.0",
		Probed:            true,
		InSSH:             true,
	}
	if got := l.Root().Capabilities(); got != want {
		t.Fatalf("probed capabilities:\n got %+v\nwant %+v", got, want)
	}
}

func TestProbeRulesOutWhatTheTerminalDidNotConfirm(t *testing.T) {
	optimistic := ui.Capabilities{
		ColorProfile: ui.ProfileNone, SyncOutput: true, KittyKeyboard: true, KittyGraphics: true, Sixel: true, MouseSGR: true, OSC8: true,
	}
	cases := []struct {
		name    string
		replies string
		want    ui.Capabilities
	}{
		{
			"device attributes without Sixel, and no other confirmation",
			"\x1b[?2026;0$y" + "\x1bP>|kitty(0.35.0)\x1b\\" + "\x1b[?1;2c",
			ui.Capabilities{ColorProfile: ui.ProfileNone, MouseSGR: true, MouseShapes: true, OSC8: true, TerminalName: "kitty(0.35.0)", Probed: true},
		},
		{
			"a refused graphics query",
			"\x1b[?2026;1$y" + "\x1b[?0u" + "\x1b_Gi=31;ENOTSUPPORTED:no\x1b\\" + "\x1b[?62;4c",
			ui.Capabilities{ColorProfile: ui.ProfileNone, SyncOutput: true, KittyKeyboard: true, Sixel: true, MouseSGR: true, OSC8: true, Probed: true},
		},
		{
			// Without the device attributes reply the probe cannot tell an unsupported feature
			// from a reply that is still on its way.
			"replies that end before the device attributes",
			"\x1b[?2026;0$y" + "\x1b[?1u",
			ui.Capabilities{ColorProfile: ui.ProfileNone, KittyKeyboard: true, KittyGraphics: true, Sixel: true, MouseSGR: true, OSC8: true, Probed: true},
		},
		{"no reply at all", "", optimistic},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := startProbed(t, probeReadyApp(), optimistic, tc.replies, ui.WithProbeTimeout(30*time.Millisecond))
			if got := l.Root().Capabilities(); got != tc.want {
				t.Fatalf("probed capabilities:\n got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

func TestModeReportsCountAsSupportUnlessTheModeIsUnknownOrPermanentlyOff(t *testing.T) {
	// DECRPM status: 0 not recognized, 1 set, 2 reset, 3 permanently set, 4 permanently reset.
	for status, want := range map[string]bool{"0": false, "1": true, "2": true, "3": true, "4": false} {
		base := ui.Capabilities{MouseSGR: true, SyncOutput: !want, ColorSchemeNotify: !want}
		l := startProbed(t, probeReadyApp(), base, "\x1b[?2026;"+status+"$y"+"\x1b[?2031;"+status+"$y"+probeDA1)
		if caps := l.Root().Capabilities(); caps.SyncOutput != want || caps.ColorSchemeNotify != want {
			t.Errorf("mode reports with status %s: synchronized output=%v color scheme notifications=%v, want both %v",
				status, caps.SyncOutput, caps.ColorSchemeNotify, want)
		}
	}
}

func TestUnansweredProbeEndsAtItsTimeout(t *testing.T) {
	const timeout = 60 * time.Millisecond
	start := time.Now()
	startProbed(t, probeReadyApp(), ui.Capabilities{MouseSGR: true}, "", ui.WithProbeTimeout(timeout))
	if waited := time.Since(start); waited < timeout {
		t.Fatalf("the first frame appeared after %v, before the %v the terminal was given to answer", waited, timeout)
	}
}

func TestBackgroundColorReplyDecidesDarkOrLight(t *testing.T) {
	cases := []struct {
		reply string
		color ui.Color
		dark  bool
	}{
		{"rgb:1616/1616/1e1e", ui.RGB(0x16, 0x16, 0x1e), true},
		{"rgb:ffff/0000/8080", ui.RGB(0xff, 0x00, 0x80), true},
		{"rgb:1a/1b/26", ui.RGB(0x1a, 0x1b, 0x26), true},
		{"rgb:f/0/8", ui.RGB(0xff, 0x00, 0x88), true},
		{"rgb:fff/800/000", ui.RGB(0xff, 0x80, 0x00), false},
		{"rgba:1010/2020/3030/ffff", ui.RGB(0x10, 0x20, 0x30), true},
		{"RGB:0000/ffff/1234", ui.RGB(0x00, 0xff, 0x12), false},
		{"#f6f8fa", ui.RGB(0xf6, 0xf8, 0xfa), false},
		{"#fff", ui.RGB(0xff, 0xff, 0xff), false},
		{"#1a1a1b1b2626", ui.RGB(0x1a, 0x1b, 0x26), true},
		{" #000 ", ui.RGB(0x00, 0x00, 0x00), true},
	}
	for _, tc := range cases {
		t.Run(tc.reply, func(t *testing.T) {
			l := startProbed(t, probeReadyApp(), ui.Capabilities{MouseSGR: true}, "\x1b]11;"+tc.reply+"\x1b\\"+probeDA1)
			caps := l.Root().Capabilities()
			if !caps.HasBackground || caps.BackgroundColor != tc.color || caps.BackgroundIsDark != tc.dark {
				t.Fatalf("background: known=%v color=%v dark=%v, want %v (dark=%v)",
					caps.HasBackground, caps.BackgroundColor, caps.BackgroundIsDark, tc.color, tc.dark)
			}
		})
	}
}

func TestMalformedBackgroundColorReplyLeavesTheBackgroundUnknown(t *testing.T) {
	for _, reply := range []string{"", "rgb:1234/5678", "rgb:zzzz/0000/0000", "rgb:12345/0/0", "#12345", "#ggg", "white"} {
		t.Run(reply, func(t *testing.T) {
			l := startProbed(t, probeReadyApp(), ui.Capabilities{MouseSGR: true}, "\x1b]11;"+reply+"\x07"+probeDA1)
			if caps := l.Root().Capabilities(); caps.HasBackground || caps.BackgroundColor != ui.NoColor {
				t.Fatalf("background: known=%v color=%v, want it unknown", caps.HasBackground, caps.BackgroundColor)
			}
		})
	}
}

func TestBackgroundColorReplyOutranksTheColorSchemeReportDuringTheProbe(t *testing.T) {
	const darkBackground, lightScheme = "\x1b]11;#16161e\x07", "\x1b[?997;2n"
	for name, replies := range map[string]string{
		"scheme first":     lightScheme + darkBackground,
		"background first": darkBackground + lightScheme,
	} {
		t.Run(name, func(t *testing.T) {
			l := startProbed(t, probeReadyApp(), ui.Capabilities{MouseSGR: true}, replies+probeDA1)
			if caps := l.Root().Capabilities(); !caps.HasBackground || !caps.BackgroundIsDark {
				t.Fatalf("background: known=%v dark=%v, want the dark color the terminal reported", caps.HasBackground, caps.BackgroundIsDark)
			}
		})
	}
}

func TestColorSchemeReportAloneDecidesDarkOrLight(t *testing.T) {
	for reply, dark := range map[string]bool{"\x1b[?997;1n": true, "\x1b[?997;2n": false} {
		l := startProbed(t, probeReadyApp(), ui.Capabilities{MouseSGR: true}, reply+probeDA1)
		if caps := l.Root().Capabilities(); !caps.HasBackground || caps.BackgroundIsDark != dark || caps.BackgroundColor != ui.NoColor {
			t.Errorf("after %q: known=%v dark=%v color=%v, want a known background with dark=%v and no color",
				reply, caps.HasBackground, caps.BackgroundIsDark, caps.BackgroundColor, dark)
		}
	}
}

func TestColorSchemeChangeAfterTheProbeFlipsTheBackground(t *testing.T) {
	l := startProbed(t, probeReadyApp(), ui.Capabilities{MouseSGR: true}, "\x1b]11;#16161e\x07"+probeDA1)
	if caps := l.Root().Capabilities(); !caps.BackgroundIsDark {
		t.Fatalf("the probed background is not dark: %+v", caps)
	}
	l.Input("\x1b[?997;2n")
	l.WaitFor(func() bool { return !l.Root().Capabilities().BackgroundIsDark }, 0)
	l.Input("\x1b[?997;1n")
	l.WaitFor(func() bool { return l.Root().Capabilities().BackgroundIsDark }, 0)
}

func TestReplyArrivingAfterTheProbeStillCounts(t *testing.T) {
	base := ui.Capabilities{KittyKeyboard: true, MouseSGR: true}
	l := startProbed(t, probeReadyApp(), base, probeDA1)
	if caps := l.Root().Capabilities(); caps.KittyKeyboard || !caps.Probed {
		t.Fatalf("after a probe without a keyboard reply: %+v, want the kitty keyboard ruled out", caps)
	}
	l.Input("\x1b[?1u" + "\x1b[6;20;10t")
	l.WaitFor(func() bool {
		caps := l.Root().Capabilities()
		return caps.KittyKeyboard && caps.CellWidthPx == 10 && caps.CellHeightPx == 20
	}, 0)
}

func TestPinnedGraphicsSurviveTheProbe(t *testing.T) {
	const graphicsOK, sixelDevice, plainDevice = "\x1b_Gi=31;OK\x1b\\", "\x1b[?62;4;22c", "\x1b[?62;22c"
	cases := []struct {
		name          string
		term, pin     string
		replies       string
		kitty, sixel  bool
		pinned, asked bool
	}{
		{"off stays off whatever the terminal offers", "xterm-kitty", "off", graphicsOK + sixelDevice, false, false, true, false},
		{"kitty stays on without a reply", "xterm-256color", "kitty", plainDevice, true, false, true, false},
		{"sixel stays on without the device attribute", "xterm-256color", "sixel", plainDevice, false, true, true, false},
		{"unpinned graphics follow the terminal", "xterm-256color", "", graphicsOK + sixelDevice, true, true, false, true},
		{"unpinned graphics are ruled out without replies", "xterm-kitty", "", plainDevice, false, false, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"TERM": tc.term, "MATRIX_GRAPHICS": tc.pin}
			base := ui.DetectCapabilitiesFromEnv(func(k string) string { return env[k] })
			l := startProbed(t, probeReadyApp(), base, tc.replies)
			caps := l.Root().Capabilities()
			if caps.KittyGraphics != tc.kitty || caps.Sixel != tc.sixel || caps.GraphicsPinned != tc.pinned || !caps.Probed {
				t.Fatalf("after the probe: kitty=%v sixel=%v pinned=%v probed=%v, want %v %v %v true",
					caps.KittyGraphics, caps.Sixel, caps.GraphicsPinned, caps.Probed, tc.kitty, tc.sixel, tc.pinned)
			}
			if asked := slices.Contains(probeQueriesIn(l.Terminal().Output()), "kitty graphics"); asked != tc.asked {
				t.Fatalf("kitty graphics query sent: %v, want %v", asked, tc.asked)
			}
		})
	}
}

func TestTerminalVersionReplyRefinesTheCapabilities(t *testing.T) {
	type refined struct {
		Profile                             ui.ColorProfile
		MouseShapes, SyncHold, Tmux, Screen bool
	}
	cases := []struct {
		name        string
		mouseShapes bool
		want        refined
	}{
		{"XTerm(411)", false, refined{Profile: ui.ProfileTrueColor, MouseShapes: true}},
		{"XTerm(331)", false, refined{Profile: ui.ProfileTrueColor, MouseShapes: true}},
		{"XTerm(330)", false, refined{Profile: ui.ProfileANSI256, MouseShapes: true}},
		{"kitty(0.35.2)", false, refined{Profile: ui.ProfileTrueColor, MouseShapes: true}},
		{"foot(1.16.2)", false, refined{Profile: ui.ProfileTrueColor, MouseShapes: true}},
		{"ghostty 1.1.0", false, refined{Profile: ui.ProfileTrueColor, MouseShapes: true}},
		{"WezTerm 20240203", false, refined{Profile: ui.ProfileTrueColor}},
		{"Konsole 24.08", false, refined{Profile: ui.ProfileTrueColor, SyncHold: true}},
		{"Konsole 24.08", true, refined{Profile: ui.ProfileTrueColor, MouseShapes: true, SyncHold: true}},
		{"tmux 3.4", true, refined{Profile: ui.ProfileTrueColor, Tmux: true}},
		{"tmux 3.4 (Konsole)", true, refined{Profile: ui.ProfileTrueColor, Tmux: true}},
		{"GNU screen 4.9", true, refined{Profile: ui.ProfileANSI256, Screen: true}},
		{"SomeTerm 1.0", true, refined{Profile: ui.ProfileANSI256, MouseShapes: true}},
		{"SomeTerm 1.0", false, refined{Profile: ui.ProfileANSI256}},
	}
	for _, tc := range cases {
		base := ui.Capabilities{ColorProfile: ui.ProfileANSI256, MouseSGR: true, OSC8: true, MouseShapes: tc.mouseShapes}
		l := startProbed(t, probeReadyApp(), base, "\x1bP>|"+tc.name+"\x1b\\"+probeDA1)
		caps := l.Root().Capabilities()
		got := refined{caps.ColorProfile, caps.MouseShapes, caps.SyncHold, caps.InTmux, caps.InScreen}
		if got != tc.want || caps.TerminalName != tc.name {
			t.Errorf("%q (mouse shapes assumed: %v): name %q, %+v, want %+v", tc.name, tc.mouseShapes, caps.TerminalName, got, tc.want)
		}
	}
}

func TestTerminalVersionDoesNotBringColorBackWhenColorIsOff(t *testing.T) {
	base := ui.Capabilities{ColorProfile: ui.ProfileNone, MouseSGR: true, OSC8: true}
	l := startProbed(t, probeReadyApp(), base, "\x1bP>|kitty(0.35.0)\x1b\\"+probeDA1)
	if got := l.Root().Capabilities().ColorProfile; got != ui.ProfileNone {
		t.Fatalf("color profile after the probe = %d, want it to stay off", got)
	}
}

func TestKeysTypedDuringTheProbeAreDeliveredAfterIt(t *testing.T) {
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		typed, setTyped := ui.UseStateFunc(c, "")
		ui.UseKey(c, func(ev *ui.KeyEvent) {
			if ev.Key == ui.KeyRune {
				r := ev.Rune
				setTyped(func(s string) string { return s + string(r) })
			}
		})
		return ui.Text("typed:" + typed)
	})
	l := startProbed(t, app(), ui.Capabilities{MouseSGR: true}, "a"+"\x1b[?2026;2$y"+"b"+"\x1b[?1u"+probeDA1+"c")
	l.WaitText("typed:abc")
	if caps := l.Root().Capabilities(); !caps.SyncOutput || !caps.KittyKeyboard {
		t.Fatalf("the replies between the keys were lost: %+v", caps)
	}
}

func TestGraphicsReplyAboutAnAppImageIsNotTheProbeAnswer(t *testing.T) {
	// 1297612801 is an image id of the kind the renderer assigns to uploaded images, not the id
	// (31) the probe queries with.
	l := startProbed(t, probeReadyApp(), ui.Capabilities{MouseSGR: true, OSC8: true}, "\x1b_Gi=1297612801;OK\x1b\\"+probeDA1)
	if caps := l.Root().Capabilities(); caps.KittyGraphics {
		t.Fatalf("a reply about an uploaded image turned kitty graphics on: %+v", caps)
	}
}

const probeDA1 = "\x1b[?62;22c"

var probeQueries = []struct{ name, seq string }{
	{"synchronized output", "\x1b[?2026$p"},
	{"color scheme notifications", "\x1b[?2031$p"},
	{"color scheme", "\x1b[?996n"},
	{"background color", "\x1b]11;?\x07"},
	{"kitty keyboard", "\x1b[?u"},
	{"cell size", "\x1b[16t"},
	{"terminal version", "\x1b[>0q"},
	{"kitty graphics", "\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\"},
	{"device attributes", "\x1b[c"},
}

// probeQueriesIn names the capability queries in what an application wrote, in the order it
// wrote them.
func probeQueriesIn(out string) []string {
	type found struct {
		at   int
		name string
	}
	var all []found
	for _, q := range probeQueries {
		if at := strings.Index(out, q.seq); at >= 0 {
			all = append(all, found{at, q.name})
		}
	}
	slices.SortFunc(all, func(a, b found) int { return a.at - b.at })
	var names []string
	for _, f := range all {
		names = append(names, f.name)
	}
	return names
}

func probeReadyApp() ui.Node { return ui.Text("ready") }

// startProbed runs app on a terminal that starts with the base capabilities and answers the
// device attributes query, which is always the last of the startup queries, with replies. It
// returns once the probe is over and the first frame is on screen.
func startProbed(t *testing.T, app ui.Node, base ui.Capabilities, replies string, opts ...ui.Option) *utils.Live {
	t.Helper()
	term := utils.NewTerminal(40, 4)
	var answered atomic.Bool
	term.Respond(func(written []byte) []byte {
		if !strings.Contains(string(written), "\x1b[c") || answered.Swap(true) {
			return nil
		}
		return []byte(replies)
	})
	l := utils.Run(t, app, utils.WithTerminal(term), utils.WithCapabilities(base), utils.WithProbe(), utils.WithRootOptions(opts...))
	l.WaitFor(func() bool { return strings.TrimSpace(l.Screen().Text()) != "" }, 0)
	return l
}
