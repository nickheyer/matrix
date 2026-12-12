package matrix_test

import (
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
)

func TestDetectColorProfileFromEnvClaimsTrueColorOnlyOnEvidence(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want ui.ColorProfile
	}{
		{"unknown terminal type", map[string]string{"TERM": "some-new-terminal"}, ui.ProfileANSI256},
		{"plain xterm", map[string]string{"TERM": "xterm"}, ui.ProfileANSI256},
		{"ssh into a 256-colour terminal", map[string]string{"TERM": "xterm-256color", "SSH_TTY": "/dev/pts/3"}, ui.ProfileANSI256},
		{"Apple Terminal", map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "Apple_Terminal"}, ui.ProfileANSI256},
		{"linux console", map[string]string{"TERM": "linux"}, ui.ProfileANSI16},
		{"vt220", map[string]string{"TERM": "vt220"}, ui.ProfileANSI16},
		{"rxvt", map[string]string{"TERM": "rxvt-unicode"}, ui.ProfileANSI16},
		{"rxvt with 256 colours", map[string]string{"TERM": "rxvt-unicode-256color"}, ui.ProfileANSI256},
		{"plain screen", map[string]string{"TERM": "screen"}, ui.ProfileANSI16},
		{"screen.xterm", map[string]string{"TERM": "screen.xterm-new"}, ui.ProfileANSI16},
		{"plain tmux", map[string]string{"TERM": "tmux"}, ui.ProfileANSI16},
		{"tmux-256color", map[string]string{"TERM": "tmux-256color", "TMUX": "/tmp/tmux-1000/default,1,0"}, ui.ProfileANSI256},
		{"no TERM", map[string]string{}, ui.ProfileANSI16},

		{"COLORTERM", map[string]string{"TERM": "xterm", "COLORTERM": "truecolor"}, ui.ProfileTrueColor},
		{"COLORTERM wins inside screen", map[string]string{"TERM": "screen", "STY": "1.pts", "COLORTERM": "24bit"}, ui.ProfileTrueColor},
		{"xterm-direct", map[string]string{"TERM": "xterm-direct"}, ui.ProfileTrueColor},
		{"foot", map[string]string{"TERM": "foot"}, ui.ProfileTrueColor},
		{"alacritty", map[string]string{"TERM": "alacritty"}, ui.ProfileTrueColor},
		{"contour", map[string]string{"TERM": "contour"}, ui.ProfileTrueColor},
		{"kitty by variable", map[string]string{"TERM": "xterm-256color", "KITTY_WINDOW_ID": "1"}, ui.ProfileTrueColor},
		{"Windows Terminal", map[string]string{"TERM": "xterm-256color", "WT_SESSION": "x"}, ui.ProfileTrueColor},
		{"Konsole", map[string]string{"TERM": "xterm-256color", "KONSOLE_VERSION": "240800"}, ui.ProfileTrueColor},
		{"VTE", map[string]string{"TERM": "xterm-256color", "VTE_VERSION": "7600"}, ui.ProfileTrueColor},
		{"iTerm", map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "iTerm.app"}, ui.ProfileTrueColor},
		{"VS Code", map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "vscode"}, ui.ProfileTrueColor},

		{"kitty variable inside screen", map[string]string{"TERM": "screen-256color", "STY": "1.pts", "KITTY_WINDOW_ID": "1"}, ui.ProfileANSI256},
		{"iTerm inside screen", map[string]string{"TERM": "screen", "STY": "1.pts", "TERM_PROGRAM": "iTerm.app"}, ui.ProfileANSI16},

		{"NO_COLOR beats everything", map[string]string{"TERM": "xterm-kitty", "COLORTERM": "truecolor", "NO_COLOR": "1"}, ui.ProfileNone},
	}
	for _, tc := range cases {
		if got := ui.DetectColorProfileFromEnv(terminalGetenv(tc.env)); got != tc.want {
			t.Errorf("%s: profile %s, want %s (env %v)", tc.name, terminalProfileName(got), terminalProfileName(tc.want), tc.env)
		}
	}
}

func TestDetectCapabilitiesFromEnvDescribesTheTerminal(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want ui.Capabilities
	}{
		{"foot over ssh on a dark background", map[string]string{"TERM": "foot", "COLORFGBG": "15;0", "SSH_TTY": "/dev/pts/0"}, ui.Capabilities{
			ColorProfile: ui.ProfileTrueColor, SyncOutput: true, MouseSGR: true, MouseShapes: true, OSC52: true, OSC8: true,
			KittyKeyboard: true, Sixel: true, InSSH: true, HasBackground: true, BackgroundIsDark: true,
		}},
		{"Apple Terminal in screen in tmux on a light background", map[string]string{
			"TERM_PROGRAM": "Apple_Terminal", "COLORFGBG": "0;15", "STY": "1234.pts", "TMUX": "/tmp/tmux",
		}, ui.Capabilities{
			ColorProfile: ui.ProfileANSI16, MouseSGR: true, InTmux: true, InScreen: true, HasBackground: true,
		}},
		{"kitty", map[string]string{"TERM": "xterm-kitty"}, ui.Capabilities{
			ColorProfile: ui.ProfileTrueColor, SyncOutput: true, MouseSGR: true, MouseShapes: true, OSC52: true, OSC8: true,
			KittyKeyboard: true, KittyGraphics: true,
		}},
		{"kitty inside tmux", map[string]string{"TERM": "tmux-256color", "KITTY_WINDOW_ID": "1", "TMUX": "/tmp/tmux"}, ui.Capabilities{
			ColorProfile: ui.ProfileTrueColor, SyncOutput: true, MouseSGR: true, OSC52: true, OSC8: true, InTmux: true,
		}},
		{"Ghostty", map[string]string{"TERM": "xterm-ghostty"}, ui.Capabilities{
			ColorProfile: ui.ProfileTrueColor, SyncOutput: true, MouseSGR: true, MouseShapes: true, OSC52: true, OSC8: true,
			KittyKeyboard: true, KittyGraphics: true,
		}},
		{"WezTerm", map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "WezTerm"}, ui.Capabilities{
			ColorProfile: ui.ProfileTrueColor, SyncOutput: true, MouseSGR: true, OSC52: true, OSC8: true,
			KittyKeyboard: true, KittyGraphics: true,
		}},
		{"Konsole holds synchronized output open", map[string]string{"TERM": "xterm-256color", "KONSOLE_VERSION": "240800"}, ui.Capabilities{
			ColorProfile: ui.ProfileTrueColor, SyncOutput: true, SyncHold: true, MouseSGR: true, OSC52: true, OSC8: true,
		}},
		{"VS Code", map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "vscode"}, ui.Capabilities{
			ColorProfile: ui.ProfileTrueColor, SyncOutput: true, MouseSGR: true, OSC52: true, OSC8: true, InVSCode: true,
		}},
		{"Windows Terminal over ssh", map[string]string{"TERM": "xterm-256color", "WT_SESSION": "x", "SSH_CONNECTION": "1.2.3.4 5 6.7.8.9 22"}, ui.Capabilities{
			ColorProfile: ui.ProfileTrueColor, SyncOutput: true, MouseSGR: true, OSC52: true, OSC8: true, KittyKeyboard: true, InSSH: true,
		}},
		{"dumb terminal", map[string]string{"TERM": "dumb"}, ui.Capabilities{ColorProfile: ui.ProfileANSI16}},
		{"empty environment", map[string]string{}, ui.Capabilities{
			ColorProfile: ui.ProfileANSI16, SyncOutput: true, MouseSGR: true, OSC52: true, OSC8: true,
		}},
	}
	for _, tc := range cases {
		if got := ui.DetectCapabilitiesFromEnv(terminalGetenv(tc.env)); got != tc.want {
			t.Errorf("%s:\n got %+v\nwant %+v", tc.name, got, tc.want)
		}
	}
}

func TestDetectFromANilGetenvTreatsEveryVariableAsUnset(t *testing.T) {
	if got := ui.DetectColorProfileFromEnv(nil); got != ui.ProfileANSI16 {
		t.Errorf("DetectColorProfileFromEnv(nil) = %s, want ANSI16", terminalProfileName(got))
	}
	if got, want := ui.DetectCapabilitiesFromEnv(nil), ui.DetectCapabilitiesFromEnv(terminalGetenv(nil)); got != want {
		t.Errorf("DetectCapabilitiesFromEnv(nil) = %+v, want %+v", got, want)
	}
}

func TestDetectReadsTheProcessEnvironment(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	t.Setenv("MATRIX_GRAPHICS", "sixel")
	if got := ui.DetectColorProfile(); got != ui.ProfileNone {
		t.Errorf("DetectColorProfile() with NO_COLOR set = %s, want None", terminalProfileName(got))
	}
	if caps := ui.DetectCapabilities(); caps.ColorProfile != ui.ProfileNone || !caps.Sixel || !caps.GraphicsPinned {
		t.Errorf("DetectCapabilities() ignored NO_COLOR or MATRIX_GRAPHICS: %+v", caps)
	}
}

func TestDetectCapabilitiesReadsTheBackgroundFromCOLORFGBG(t *testing.T) {
	cases := []struct {
		value     string
		known     bool
		wantsDark bool
	}{
		{"15;0", true, true},
		{"0;15", true, false},
		{"7;8", true, true},
		{"0;7", true, false},
		{"15;6", true, true},
		{"15;default;0", true, true},
		{" 0;15 ", true, false},
		{"", false, false},
		{"15", false, false},
		{"x;y", false, false},
		{"0;99", false, false},
		{"0;-1", false, false},
	}
	for _, tc := range cases {
		caps := ui.DetectCapabilitiesFromEnv(terminalGetenv(map[string]string{"COLORFGBG": tc.value}))
		if caps.HasBackground != tc.known || caps.BackgroundIsDark != tc.wantsDark {
			t.Errorf("COLORFGBG=%q: HasBackground=%v BackgroundIsDark=%v, want %v %v",
				tc.value, caps.HasBackground, caps.BackgroundIsDark, tc.known, tc.wantsDark)
		}
	}
}

func TestMatrixGraphicsPinsTheImageProtocol(t *testing.T) {
	cases := []struct {
		term, value         string
		kitty, sixel, pined bool
	}{
		{"foot", "off", false, false, true},
		{"xterm-kitty", "off", false, false, true},
		{"foot", "kitty", true, false, true},
		{"xterm-256color", "sixel", false, true, true},
		{"xterm-256color", " Kitty ", true, false, true},
		{"foot", "garbage", false, true, false},
		{"xterm-kitty", "", true, false, false},
	}
	for _, tc := range cases {
		caps := ui.DetectCapabilitiesFromEnv(terminalGetenv(map[string]string{"TERM": tc.term, "MATRIX_GRAPHICS": tc.value}))
		if caps.KittyGraphics != tc.kitty || caps.Sixel != tc.sixel || caps.GraphicsPinned != tc.pined {
			t.Errorf("TERM=%s MATRIX_GRAPHICS=%q: kitty=%v sixel=%v pinned=%v, want %v %v %v",
				tc.term, tc.value, caps.KittyGraphics, caps.Sixel, caps.GraphicsPinned, tc.kitty, tc.sixel, tc.pined)
		}
	}
}

func TestMouseShapesAreOfferedOnlyWhereTheTerminalImplementsThem(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"kitty", map[string]string{"TERM": "xterm-kitty"}, true},
		{"ghostty", map[string]string{"TERM": "xterm-ghostty"}, true},
		{"foot", map[string]string{"TERM": "foot"}, true},
		{"kitty inside tmux", map[string]string{"TERM": "tmux-256color", "KITTY_WINDOW_ID": "1", "TMUX": "/tmp/tmux"}, false},
		{"foot inside screen", map[string]string{"TERM": "foot", "STY": "1.pts"}, false},
		{"unknown terminal", map[string]string{"TERM": "xterm-256color"}, false},
		{"apple terminal", map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "Apple_Terminal"}, false},
	}
	for _, tc := range cases {
		if got := ui.DetectCapabilitiesFromEnv(terminalGetenv(tc.env)).MouseShapes; got != tc.want {
			t.Errorf("%s: MouseShapes=%v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestStreamTerminalEnterRawEnablesTheModesItsCapabilitiesSupport(t *testing.T) {
	for _, tc := range streamModeCases() {
		t.Run(tc.name, func(t *testing.T) {
			st, out := newStreamTerminalRecorder(tc.caps)
			st.SetAltScreen(!tc.inline)
			if err := st.EnterRaw(); err != nil {
				t.Fatal(err)
			}
			if got := out.take(); got != tc.enter {
				t.Fatalf("EnterRaw wrote %q, want %q", got, tc.enter)
			}
		})
	}
}

func TestStreamTerminalRestoreDisablesExactlyWhatEnterRawEnabled(t *testing.T) {
	for _, tc := range streamModeCases() {
		t.Run(tc.name, func(t *testing.T) {
			st, out := newStreamTerminalRecorder(tc.caps)
			st.SetAltScreen(!tc.inline)
			if err := st.EnterRaw(); err != nil {
				t.Fatal(err)
			}
			out.take()
			if err := st.Restore(); err != nil {
				t.Fatal(err)
			}
			if got := out.take(); got != tc.restore {
				t.Fatalf("Restore wrote %q, want %q", got, tc.restore)
			}
		})
	}
}

func TestStreamTerminalEnterRawAndRestoreAreIdempotent(t *testing.T) {
	st, out := newStreamTerminalRecorder(ui.Capabilities{MouseSGR: true})
	if err := st.Restore(); err != nil || out.take() != "" {
		t.Fatalf("Restore before EnterRaw returned %v or wrote output", err)
	}
	if err := st.EnterRaw(); err != nil {
		t.Fatal(err)
	}
	out.take()
	if err := st.EnterRaw(); err != nil {
		t.Fatal(err)
	}
	if got := out.take(); got != "" {
		t.Fatalf("a second EnterRaw wrote %q", got)
	}
	if err := st.Restore(); err != nil {
		t.Fatal(err)
	}
	out.take()
	if err := st.Restore(); err != nil {
		t.Fatal(err)
	}
	if got := out.take(); got != "" {
		t.Fatalf("a second Restore wrote %q", got)
	}
}

func TestStreamTerminalCapabilityChangesWhileRawToggleModes(t *testing.T) {
	st, out := newStreamTerminalRecorder(ui.Capabilities{KittyKeyboard: true, ColorSchemeNotify: true})
	if err := st.EnterRaw(); err != nil {
		t.Fatal(err)
	}
	out.take()

	steps := []struct {
		caps ui.Capabilities
		want string
	}{
		{ui.Capabilities{}, streamKittyPop + streamSchemeOff},
		{ui.Capabilities{}, ""},
		{ui.Capabilities{KittyKeyboard: true}, streamKittyPush},
		{ui.Capabilities{ColorSchemeNotify: true}, streamKittyPop + streamSchemeOn},
	}
	for i, step := range steps {
		st.ApplyCapabilities(step.caps)
		if got := out.take(); got != step.want {
			t.Fatalf("step %d: ApplyCapabilities(%+v) wrote %q, want %q", i, step.caps, got, step.want)
		}
	}

	if err := st.Restore(); err != nil {
		t.Fatal(err)
	}
	want := streamSchemeOff + streamFocusOff + streamPasteOff + streamResetSGR + streamCursorShow + streamAltOff
	if got := out.take(); got != want {
		t.Fatalf("Restore after the capability changes wrote %q, want %q", got, want)
	}
}

func TestStreamTerminalCapabilityChangesOutsideRawModeWriteNothing(t *testing.T) {
	st, out := newStreamTerminalRecorder(ui.Capabilities{})
	next := ui.Capabilities{ColorProfile: ui.ProfileANSI256, KittyKeyboard: true}
	st.ApplyCapabilities(next)
	if got := out.take(); got != "" {
		t.Fatalf("ApplyCapabilities outside raw mode wrote %q", got)
	}
	if got := st.Capabilities(); got != next {
		t.Fatalf("Capabilities() = %+v, want %+v", got, next)
	}
	if got := st.ColorProfile(); got != ui.ProfileANSI256 {
		t.Fatalf("ColorProfile() = %s, want ANSI256", terminalProfileName(got))
	}
	if err := st.EnterRaw(); err != nil {
		t.Fatal(err)
	}
	if got := out.take(); !strings.HasSuffix(got, streamKittyPush) {
		t.Fatalf("EnterRaw after the change wrote %q, want it to push the kitty keyboard mode", got)
	}
}

func TestStreamTerminalApplyCapabilitiesKeepsTheKnownCellSizeAndName(t *testing.T) {
	st, _ := newStreamTerminalRecorder(ui.Capabilities{CellWidthPx: 9, CellHeightPx: 18, TerminalName: "foot"})
	st.ApplyCapabilities(ui.Capabilities{ColorProfile: ui.ProfileANSI256})
	want := ui.Capabilities{ColorProfile: ui.ProfileANSI256, CellWidthPx: 9, CellHeightPx: 18, TerminalName: "foot"}
	if got := st.Capabilities(); got != want {
		t.Fatalf("after an update without geometry: %+v, want %+v", got, want)
	}
	replaced := ui.Capabilities{CellWidthPx: 10, CellHeightPx: 20, TerminalName: "kitty"}
	st.ApplyCapabilities(replaced)
	if got := st.Capabilities(); got != replaced {
		t.Fatalf("after an update with geometry: %+v, want %+v", got, replaced)
	}
}

func TestStreamTerminalEnterRawRollsBackWhenTheWriteFails(t *testing.T) {
	st, out := newStreamTerminalRecorder(ui.Capabilities{MouseSGR: true, KittyKeyboard: true})
	broken := errors.New("broken pipe")
	out.failWith(broken)
	if err := st.EnterRaw(); !errors.Is(err, broken) {
		t.Fatalf("EnterRaw returned %v, want the write error", err)
	}
	out.failWith(nil)

	if err := st.Restore(); err != nil {
		t.Fatal(err)
	}
	st.ApplyCapabilities(ui.Capabilities{})
	if got := out.take(); got != "" {
		t.Fatalf("after a failed EnterRaw, Restore and ApplyCapabilities wrote %q", got)
	}

	st.ApplyCapabilities(ui.Capabilities{MouseSGR: true, KittyKeyboard: true})
	if err := st.EnterRaw(); err != nil {
		t.Fatal(err)
	}
	want := streamAltOn + streamCursorHide + streamPasteOn + streamFocusOn + streamMouseOn + streamKittyPush
	if got := out.take(); got != want {
		t.Fatalf("EnterRaw after a failed attempt wrote %q, want %q", got, want)
	}
}

func TestStreamTerminalSetTitleWritesASanitizedOSC2(t *testing.T) {
	cases := []struct {
		title, want string
	}{
		{"hello", "\x1b]2;hello\x07"},
		{"a\x1bb\x07c\nd\re", "\x1b]2;abc de\x07"},
		{"tab\there", "\x1b]2;tab here\x07"},
		{"del\x7f and c1\u0085\u009b end", "\x1b]2;del and c1 end\x07"},
		{"日本語 ✓", "\x1b]2;日本語 ✓\x07"},
	}
	for _, tc := range cases {
		st, out := newStreamTerminalRecorder(ui.Capabilities{})
		if err := st.SetTitle(tc.title); err != nil {
			t.Fatal(err)
		}
		if got := out.take(); got != tc.want {
			t.Errorf("SetTitle(%q) wrote %q, want %q", tc.title, got, tc.want)
		}
	}
}

func TestStreamTerminalCopyClipboardWritesOSC52OnlyWhenSupported(t *testing.T) {
	cases := []struct {
		osc52      bool
		text, want string
	}{
		{true, "clip", "\x1b]52;c;Y2xpcA==\x07"},
		{true, "héllo ✓", "\x1b]52;c;aMOpbGxvIOKckw==\x07"},
		{true, "", "\x1b]52;c;\x07"},
		{false, "clip", ""},
	}
	for _, tc := range cases {
		st, out := newStreamTerminalRecorder(ui.Capabilities{OSC52: tc.osc52})
		if err := st.CopyClipboard(tc.text); err != nil {
			t.Fatal(err)
		}
		if got := out.take(); got != tc.want {
			t.Errorf("OSC52=%v CopyClipboard(%q) wrote %q, want %q", tc.osc52, tc.text, got, tc.want)
		}
	}
}

func TestStreamTerminalWriteForwardsBytesAndErrors(t *testing.T) {
	st, out := newStreamTerminalRecorder(ui.Capabilities{})
	if n, err := st.Write([]byte("frame")); n != 5 || err != nil {
		t.Fatalf("Write = (%d, %v), want (5, nil)", n, err)
	}
	if got := out.take(); got != "frame" {
		t.Fatalf("writeFn received %q, want %q", got, "frame")
	}
	broken := errors.New("broken pipe")
	out.failWith(broken)
	if n, err := st.Write([]byte("frame")); n != 0 || !errors.Is(err, broken) {
		t.Fatalf("Write with a failing writeFn = (%d, %v), want (0, the write error)", n, err)
	}
}

func TestStreamTerminalWithoutWriteFnDiscardsOutput(t *testing.T) {
	st := ui.NewStreamTerminal(80, 24, ui.Capabilities{OSC52: true}, nil, nil)
	if n, err := st.Write([]byte("frame")); n != 5 || err != nil {
		t.Fatalf("Write = (%d, %v), want (5, nil)", n, err)
	}
	for name, err := range map[string]error{
		"EnterRaw":      st.EnterRaw(),
		"SetTitle":      st.SetTitle("t"),
		"CopyClipboard": st.CopyClipboard("c"),
		"Restore":       st.Restore(),
		"Close":         st.Close(),
	} {
		if err != nil {
			t.Errorf("%s returned %v", name, err)
		}
	}
}

func TestStreamTerminalSizeIsClampedToSaneBounds(t *testing.T) {
	cases := []struct {
		w, h         int
		wantW, wantH int
	}{
		{120, 40, 120, 40},
		{9999, -5, 1024, 24},
		{0, 0, 80, 24},
		{-1, 600, 80, 512},
		{1024, 512, 1024, 512},
		{1, 1, 1, 1},
	}
	for _, tc := range cases {
		st := ui.NewStreamTerminal(tc.w, tc.h, ui.Capabilities{}, nil, nil)
		if w, h, err := st.Size(); w != tc.wantW || h != tc.wantH || err != nil {
			t.Errorf("NewStreamTerminal(%d, %d).Size() = (%d, %d, %v), want (%d, %d, nil)", tc.w, tc.h, w, h, err, tc.wantW, tc.wantH)
		}

		st = ui.NewStreamTerminal(10, 10, ui.Capabilities{}, nil, nil)
		st.SetSize(tc.w, tc.h)
		ev := <-st.ResizeCh()
		w, h, _ := st.Size()
		if ev.Width != tc.wantW || ev.Height != tc.wantH || w != tc.wantW || h != tc.wantH {
			t.Errorf("SetSize(%d, %d) sent %dx%d and Size() is %dx%d, want %dx%d", tc.w, tc.h, ev.Width, ev.Height, w, h, tc.wantW, tc.wantH)
		}
	}
}

func TestStreamTerminalKeepsOnlyTheLatestUnreadResizes(t *testing.T) {
	st := ui.NewStreamTerminal(80, 24, ui.Capabilities{}, nil, nil)
	for i := 1; i <= 20; i++ {
		st.SetSize(100+i, 30)
	}
	var widths []int
	for len(st.ResizeCh()) > 0 {
		widths = append(widths, (<-st.ResizeCh()).Width)
	}
	want := []int{113, 114, 115, 116, 117, 118, 119, 120}
	if !slices.Equal(widths, want) {
		t.Fatalf("unread resizes delivered widths %v, want the latest eight %v", widths, want)
	}
}

func TestStreamTerminalReadReturnsFedInputInOrder(t *testing.T) {
	st := ui.NewStreamTerminal(80, 24, ui.Capabilities{}, nil, nil)
	if !st.FeedInput([]byte("abcdef")) || !st.FeedInput([]byte("gh")) || !st.FeedInput(nil) {
		t.Fatal("FeedInput refused input on an open terminal")
	}
	var got []string
	buf := make([]byte, 4)
	for _, size := range []int{3, 4, 4} {
		n, err := st.Read(buf[:size])
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, string(buf[:n]))
	}
	if strings.Join(got, "|") != "abc|def|gh" {
		t.Fatalf("reads returned %q, want abc, def, gh: a short read keeps the rest of its chunk", got)
	}
	if n, err := st.Read(nil); n != 0 || err != nil {
		t.Fatalf("an empty Read = (%d, %v), want (0, nil)", n, err)
	}
}

func TestStreamTerminalReadDrainsQueuedInputBeforeReportingEOF(t *testing.T) {
	st := ui.NewStreamTerminal(80, 24, ui.Capabilities{}, nil, nil)
	st.FeedInput([]byte("ab"))
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if n, err := st.Read(nil); n != 0 || err != nil {
		t.Fatalf("an empty Read with input queued = (%d, %v), want (0, nil)", n, err)
	}
	buf := make([]byte, 8)
	if n, err := st.Read(buf); err != nil || string(buf[:n]) != "ab" {
		t.Fatalf("Read after Close = (%q, %v), want the queued %q", buf[:n], err, "ab")
	}
	if _, err := st.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("Read of a drained, closed terminal = %v, want io.EOF", err)
	}
	if _, err := st.Read(nil); !errors.Is(err, io.EOF) {
		t.Fatalf("an empty Read of a drained, closed terminal = %v, want io.EOF", err)
	}
}

func TestStreamTerminalPendingReadEndsWhenClosed(t *testing.T) {
	st := ui.NewStreamTerminal(80, 24, ui.Capabilities{}, nil, nil)
	done := make(chan error, 1)
	go func() {
		_, err := st.Read(make([]byte, 8))
		done <- err
	}()
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("the pending Read returned %v, want io.EOF", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a pending Read did not return after Close")
	}
}

func TestStreamTerminalCloseRestoresTheTerminalAndClosesOnce(t *testing.T) {
	var out streamTerminalRecorder
	closes := 0
	closeErr := errors.New("transport gone")
	st := ui.NewStreamTerminal(80, 24, ui.Capabilities{MouseSGR: true}, out.write, func() error {
		closes++
		return closeErr
	})
	if err := st.EnterRaw(); err != nil {
		t.Fatal(err)
	}
	out.take()

	if err := st.Close(); !errors.Is(err, closeErr) {
		t.Fatalf("Close returned %v, want closeFn's error", err)
	}
	want := streamFocusOff + streamPasteOff + streamMouseOff + streamResetSGR + streamCursorShow + streamAltOff
	if got := out.take(); got != want {
		t.Fatalf("Close wrote %q, want the restore sequence %q", got, want)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("a second Close returned %v", err)
	}
	if closes != 1 || out.take() != "" {
		t.Fatalf("closeFn ran %d times and a second Close wrote output; want once and nothing", closes)
	}
}

func TestStreamTerminalRejectsUseAfterClose(t *testing.T) {
	st, out := newStreamTerminalRecorder(ui.Capabilities{OSC52: true, KittyKeyboard: true})
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Write([]byte("x")); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Write after Close = %v, want net.ErrClosed", err)
	}
	if err := st.EnterRaw(); !errors.Is(err, net.ErrClosed) {
		t.Errorf("EnterRaw after Close = %v, want net.ErrClosed", err)
	}
	if err := st.SetTitle("t"); !errors.Is(err, net.ErrClosed) {
		t.Errorf("SetTitle after Close = %v, want net.ErrClosed", err)
	}
	if err := st.CopyClipboard("c"); !errors.Is(err, net.ErrClosed) {
		t.Errorf("CopyClipboard after Close = %v, want net.ErrClosed", err)
	}
	if err := st.Restore(); err != nil {
		t.Errorf("Restore after Close = %v, want nil", err)
	}
	st.ApplyCapabilities(ui.Capabilities{})
	if st.FeedInput([]byte("late")) {
		t.Error("FeedInput accepted input after Close")
	}
	st.SetSize(100, 40)
	if n := len(st.ResizeCh()); n != 0 {
		t.Errorf("SetSize after Close sent %d resize events", n)
	}
	if got := out.take(); got != "" {
		t.Errorf("a closed terminal wrote %q", got)
	}
}

const (
	streamAltOn      = "\x1b[?1049h"
	streamAltOff     = "\x1b[?1049l"
	streamCursorHide = "\x1b[?25l"
	streamCursorShow = "\x1b[?25h"
	streamPasteOn    = "\x1b[?2004h"
	streamPasteOff   = "\x1b[?2004l"
	streamFocusOn    = "\x1b[?1004h"
	streamFocusOff   = "\x1b[?1004l"
	streamMouseOn    = "\x1b[?1000h\x1b[?1002h\x1b[?1003h\x1b[?1006h"
	streamMouseOff   = "\x1b[?1006l\x1b[?1003l\x1b[?1002l\x1b[?1000l"
	streamKittyPush  = "\x1b[>3u"
	streamKittyPop   = "\x1b[<u"
	streamSchemeOn   = "\x1b[?2031h"
	streamSchemeOff  = "\x1b[?2031l"
	streamSyncEnd    = "\x1b[?2026l"
	streamResetSGR   = "\x1b[0m"
)

type streamModeCase struct {
	name           string
	caps           ui.Capabilities
	inline         bool
	enter, restore string
}

func streamModeCases() []streamModeCase {
	base := streamCursorHide + streamPasteOn + streamFocusOn
	unbase := streamFocusOff + streamPasteOff
	shown := streamResetSGR + streamCursorShow
	return []streamModeCase{
		{"no optional modes", ui.Capabilities{}, false,
			streamAltOn + base,
			unbase + shown + streamAltOff},
		{"mouse", ui.Capabilities{MouseSGR: true}, false,
			streamAltOn + base + streamMouseOn,
			unbase + streamMouseOff + shown + streamAltOff},
		{"kitty keyboard", ui.Capabilities{KittyKeyboard: true}, false,
			streamAltOn + base + streamKittyPush,
			streamKittyPop + unbase + shown + streamAltOff},
		{"color scheme notifications", ui.Capabilities{ColorSchemeNotify: true}, false,
			streamAltOn + base + streamSchemeOn,
			streamSchemeOff + unbase + shown + streamAltOff},
		{"synchronized output held open", ui.Capabilities{SyncHold: true}, false,
			streamAltOn + base,
			streamSyncEnd + unbase + shown + streamAltOff},
		{"everything", ui.Capabilities{MouseSGR: true, KittyKeyboard: true, ColorSchemeNotify: true, SyncHold: true}, false,
			streamAltOn + base + streamMouseOn + streamKittyPush + streamSchemeOn,
			streamSyncEnd + streamSchemeOff + streamKittyPop + unbase + streamMouseOff + shown + streamAltOff},
		{"inline keeps the main screen and the mouse off", ui.Capabilities{MouseSGR: true, KittyKeyboard: true}, true,
			base + streamKittyPush,
			streamKittyPop + unbase + shown},
	}
}

// streamTerminalRecorder is a StreamTerminal writeFn that records what is written and can be
// made to fail.
type streamTerminalRecorder struct {
	mu   sync.Mutex
	out  strings.Builder
	fail error
}

func newStreamTerminalRecorder(caps ui.Capabilities) (*ui.StreamTerminal, *streamTerminalRecorder) {
	rec := &streamTerminalRecorder{}
	return ui.NewStreamTerminal(80, 24, caps, rec.write, nil), rec
}

func (r *streamTerminalRecorder) write(p []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail != nil {
		return r.fail
	}
	r.out.Write(p)
	return nil
}

func (r *streamTerminalRecorder) failWith(err error) {
	r.mu.Lock()
	r.fail = err
	r.mu.Unlock()
}

func (r *streamTerminalRecorder) take() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.out.String()
	r.out.Reset()
	return s
}

func terminalGetenv(env map[string]string) func(string) string {
	return func(k string) string { return env[k] }
}

func terminalProfileName(p ui.ColorProfile) string {
	switch p {
	case ui.ProfileTrueColor:
		return "TrueColor"
	case ui.ProfileANSI256:
		return "ANSI256"
	case ui.ProfileANSI16:
		return "ANSI16"
	case ui.ProfileNone:
		return "None"
	}
	return "unknown"
}
