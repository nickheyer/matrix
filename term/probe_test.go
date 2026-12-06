package term

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func TestParseOSC11Color(t *testing.T) {
	cases := []struct {
		spec string
		want style.Color
		ok   bool
	}{
		{"rgb:1616/1616/1e1e", style.RGB(0x16, 0x16, 0x1e), true},
		{"rgb:ffff/ffff/ffff", style.RGB(255, 255, 255), true},
		{"rgb:f6f6/f8f8/fafa", style.RGB(0xf6, 0xf8, 0xfa), true},
		{"rgb:1a/1b/26", style.RGB(0x1a, 0x1b, 0x26), true},
		{"rgb:f/0/8", style.RGB(0xff, 0x00, 0x88), true},
		{"rgb:fff/800/000", style.RGB(0xff, 0x80, 0x00), true},
		{"rgba:1010/2020/3030/ffff", style.RGB(0x10, 0x20, 0x30), true},
		{"#f6f8fa", style.RGB(0xf6, 0xf8, 0xfa), true},
		{"#fff", style.RGB(255, 255, 255), true},
		{"#1a1a1b1b2626", style.RGB(0x1a, 0x1b, 0x26), true},
		{"", style.NoColor, false},
		{"rgb:1234/5678", style.NoColor, false},
		{"rgb:zzzz/0000/0000", style.NoColor, false},
		{"not-a-color", style.NoColor, false},
	}

	for _, tc := range cases {
		got, ok := ParseOSC11Color(tc.spec)
		if ok != tc.ok {
			t.Errorf("ParseOSC11Color(%q) ok=%v, want %v", tc.spec, ok, tc.ok)
			continue
		}
		if ok && got != tc.want {
			t.Errorf("ParseOSC11Color(%q) = %+v, want %+v", tc.spec, got, tc.want)
		}
	}
}

func TestInputParserTerminalResponses(t *testing.T) {
	stream := strings.Join([]string{
		"\x1b[?2026;2$y",                       // DECRPM sync output supported (reset)
		"\x1b[?2031;1$y",                       // DECRPM color scheme notify supported (set)
		"\x1b[?997;2n",                         // Mode 2031 light scheme
		"\x1b]11;rgb:f6f6/f8f8/fafa\x1b\\",     // OSC 11 (ST terminated)
		"\x1b]11;rgb:1616/1616/1e1e\x07",       // OSC 11 (BEL terminated)
		"\x1b]52;c;ignored\x07",                // Unknown/other OSC silently swallowed
		"\x1b[?1u",                             // Kitty keyboard query response
		"\x1b[6;20;10t",                        // XTWINOPS cell size (h=20, w=10)
		"\x1bP>|ghostty 1.1.0\x1b\\",           // XTVERSION DCS
		"\x1bPother-dcs\x1b\\",                 // Unknown DCS swallowed
		"\x1b_Gi=31;OK\x1b\\",                  // Kitty graphics OK APC
		"\x1b_Gi=99;EINVAL:bad\x1b\\",          // Kitty graphics error APC
		"\x1b_other-apc\x1b\\",                 // Unknown APC swallowed
		"\x1b[?62;1;2;4;6;9;15;22c",            // DA1 with Sixel (4)
	}, "")

	// Feed 1 byte at a time to stress chunk boundaries across every sequence type!
	var p InputParser
	var evs []Event
	for i := 0; i < len(stream); i++ {
		evs = append(evs, p.Feed([]byte{stream[i]}, false)...)
	}

	if len(evs) != 11 {
		t.Fatalf("expected 11 parsed response events, got %d: %#v", len(evs), evs)
	}

	if e, ok := evs[0].(DECRPMEvent); !ok || e.Mode != 2026 || e.Status != 2 || !e.Supported() {
		t.Fatalf("evs[0] = %#v, want DECRPMEvent{2026, 2}", evs[0])
	}
	if e, ok := evs[1].(DECRPMEvent); !ok || e.Mode != 2031 || e.Status != 1 || !e.Supported() {
		t.Fatalf("evs[1] = %#v, want DECRPMEvent{2031, 1}", evs[1])
	}
	if e, ok := evs[2].(ColorSchemeEvent); !ok || e.Dark {
		t.Fatalf("evs[2] = %#v, want ColorSchemeEvent{Dark:false}", evs[2])
	}
	if e, ok := evs[3].(BackgroundColorEvent); !ok || e.Color != style.RGB(0xf6, 0xf8, 0xfa) {
		t.Fatalf("evs[3] = %#v, want light RGB", evs[3])
	}
	if e, ok := evs[4].(BackgroundColorEvent); !ok || e.Color != style.RGB(0x16, 0x16, 0x1e) {
		t.Fatalf("evs[4] = %#v, want dark RGB", evs[4])
	}
	if e, ok := evs[5].(KittyKeyboardEvent); !ok || e.Flags != 1 {
		t.Fatalf("evs[5] = %#v, want KittyKeyboardEvent{1}", evs[5])
	}
	if e, ok := evs[6].(CellSizeEvent); !ok || e.WidthPx != 10 || e.HeightPx != 20 {
		t.Fatalf("evs[6] = %#v, want CellSizeEvent{10, 20}", evs[6])
	}
	if e, ok := evs[7].(XTVersionEvent); !ok || e.Name != "ghostty 1.1.0" {
		t.Fatalf("evs[7] = %#v, want XTVersionEvent{ghostty 1.1.0}", evs[7])
	}
	if e, ok := evs[8].(KittyGraphicsEvent); !ok || e.ID != 31 || !e.OK {
		t.Fatalf("evs[8] = %#v, want KittyGraphicsEvent{31, OK}", evs[8])
	}
	if e, ok := evs[9].(KittyGraphicsEvent); !ok || e.ID != 99 || e.OK {
		t.Fatalf("evs[9] = %#v, want KittyGraphicsEvent{99, !OK}", evs[9])
	}
	if e, ok := evs[10].(DA1Event); !ok || e.DeviceClass != 62 || !e.HasParam(4) || !e.HasParam(22) {
		t.Fatalf("evs[10] = %#v, want DA1Event{62, has 4}", evs[10])
	}
}

func TestInputParserTwoByteAltDisambiguation(t *testing.T) {
	var p InputParser

	// Lowercase Alt+p is unambiguous and emits immediately without waiting for flush.
	evs := p.Feed([]byte("\x1bp"), false)
	if len(evs) != 1 || p.HasPendingEscape() {
		t.Fatalf("expected immediate Alt+p, got evs=%#v pending=%v", evs, p.HasPendingEscape())
	}
	if ke, ok := evs[0].(KeyEvent); !ok || !ke.Matches("alt+p") {
		t.Fatalf("expected alt+p, got %#v", evs[0])
	}

	// Ambiguous 2-byte introducers wait for follow-up bytes, then flush cleanly as Alt+<rune>.
	ambiguous := []struct {
		seq  string
		want rune
	}{
		{"\x1b]", ']'},
		{"\x1bP", 'P'},
		{"\x1b_", '_'},
		{"\x1b[", '['},
		{"\x1bO", 'O'},
	}
	for _, tc := range ambiguous {
		evs = p.Feed([]byte(tc.seq), false)
		if len(evs) != 0 || !p.HasPendingEscape() {
			t.Fatalf("%q: expected pending escape before flush, got evs=%#v pending=%v", tc.seq, evs, p.HasPendingEscape())
		}
		evs = p.Feed(nil, true)
		if len(evs) != 1 {
			t.Fatalf("%q: expected 1 Alt key on flush, got %#v", tc.seq, evs)
		}
		ke, ok := evs[0].(KeyEvent)
		if !ok || ke.Key != KeyRune || ke.Rune != tc.want || ke.Mod != ModAlt {
			t.Fatalf("%q: got %+v, want Alt+%q", tc.seq, ke, tc.want)
		}
	}
}

func TestProbeSequenceSafety(t *testing.T) {
	// Dumb terminal must not receive any escape sequences.
	if seq := ProbeSequence(Capabilities{MouseSGR: false}); seq != "" {
		t.Fatalf("expected empty probe sequence for dumb terminal, got %q", seq)
	}

	// Legacy terminal (Apple_Terminal / linux console: MouseSGR=true, OSC8=false) omits DCS/APC.
	legacySeq := ProbeSequence(Capabilities{MouseSGR: true, OSC8: false})
	if strings.Contains(legacySeq, SeqQueryKittyGraphics) || strings.Contains(legacySeq, SeqQueryXTVersion) {
		t.Fatalf("legacy probe should omit APC/DCS, got %q", legacySeq)
	}
	if !strings.HasSuffix(legacySeq, SeqQueryDA1) {
		t.Fatalf("probe must end with DA1 fence, got %q", legacySeq)
	}

	// tmux omits Kitty Graphics APC (avoids un-wrapped passthrough) but keeps XTVERSION + DA1.
	tmuxSeq := ProbeSequence(Capabilities{MouseSGR: true, OSC8: true, InTmux: true})
	if strings.Contains(tmuxSeq, SeqQueryKittyGraphics) {
		t.Fatalf("tmux probe should omit APC KittyGraphics")
	}
	if !strings.Contains(tmuxSeq, SeqQueryXTVersion) || !strings.HasSuffix(tmuxSeq, SeqQueryDA1) {
		t.Fatalf("tmux probe missing XTVERSION or DA1 fence: %q", tmuxSeq)
	}

	// Modern terminal gets full suite ending with DA1.
	modernSeq := ProbeSequence(Capabilities{MouseSGR: true, OSC8: true})
	for _, want := range []string{
		SeqQuerySyncOutput, SeqQueryColorSchemeNotify, SeqQueryColorScheme,
		SeqQueryOSC11Background, SeqQueryKittyKeyboard, SeqQueryCellSize,
		SeqQueryXTVersion, SeqQueryKittyGraphics, SeqQueryDA1,
	} {
		if !strings.Contains(modernSeq, want) {
			t.Errorf("modern probe missing %q", want)
		}
	}
	if !strings.HasSuffix(modernSeq, SeqQueryDA1) {
		t.Fatalf("modern probe must terminate with DA1")
	}
}

func TestProbeStateResolutionAndNegativeEvidence(t *testing.T) {
	// Case 1: SSH session where env vars only knew ANSI256 and guessed KittyKeyboard=false,
	// but active probing discovers full Ghostty capabilities.
	sshBase := Capabilities{
		ColorProfile: style.ProfileANSI256,
		MouseSGR:     true,
		OSC8:         true,
		InSSH:        true,
	}
	ps := NewProbeState(sshBase)

	// Non-response user key must not be consumed.
	if consumed, done := ps.ApplyEvent(KeyEvent{Key: KeyRune, Rune: 'j'}); consumed || done {
		t.Fatalf("user KeyEvent must not be consumed by ProbeState")
	}

	ps.ApplyEvent(DECRPMEvent{Mode: 2026, Status: 2})
	ps.ApplyEvent(DECRPMEvent{Mode: 2031, Status: 2})
	ps.ApplyEvent(ColorSchemeEvent{Dark: false}) // OS reports light
	ps.ApplyEvent(BackgroundColorEvent{Color: style.RGB(0x16, 0x16, 0x1e)}) // Terminal bg is dark -> wins!
	ps.ApplyEvent(KittyKeyboardEvent{Flags: 1})
	ps.ApplyEvent(CellSizeEvent{WidthPx: 9, HeightPx: 18})
	ps.ApplyEvent(XTVersionEvent{Name: "ghostty 1.1.0"})
	ps.ApplyEvent(KittyGraphicsEvent{ID: 31, Message: "OK", OK: true})
	consumed, done := ps.ApplyEvent(DA1Event{DeviceClass: 62, Params: []int{1, 2, 4, 22}})
	if !consumed || !done {
		t.Fatalf("expected DA1 to be consumed and mark probe done, got consumed=%v done=%v", consumed, done)
	}

	caps := ps.Finalize()
	if !caps.Probed || !caps.SyncOutput || !caps.ColorSchemeNotify || !caps.KittyKeyboard || !caps.KittyGraphics || !caps.Sixel {
		t.Fatalf("unexpected modern probed capabilities: %+v", caps)
	}
	if caps.ColorProfile != style.ProfileTrueColor {
		t.Fatalf("expected XTVERSION ghostty to upgrade ColorProfile to TrueColor, got %v", caps.ColorProfile)
	}
	if !caps.HasBackground || !caps.BackgroundIsDark || caps.BackgroundColor != style.RGB(0x16, 0x16, 0x1e) {
		t.Fatalf("expected dark OSC 11 background to win over initial ColorSchemeEvent, got %+v", caps)
	}
	if caps.CellWidthPx != 9 || caps.CellHeightPx != 18 || caps.TerminalName != "ghostty 1.1.0" {
		t.Fatalf("unexpected geometry/name: %+v", caps)
	}

	// Post-DA1 live Mode 2031 notification SHOULD flip BackgroundIsDark at runtime!
	ps.ApplyEvent(ColorSchemeEvent{Dark: false})
	caps2 := ps.Finalize()
	if caps2.BackgroundIsDark {
		t.Fatalf("expected post-DA1 live ColorSchemeEvent{Dark:false} to switch BackgroundIsDark=false")
	}

	// Case 2: Env guessed KittyKeyboard=true, KittyGraphics=true, Sixel=true, SyncOutput=true,
	// but terminal responds DECRPM 2026=0 and bare DA1 without answering Kitty probes.
	optimistic := Capabilities{
		ColorProfile:  style.ProfileNone, // NO_COLOR must remain respected even after XTVERSION
		SyncOutput:    true,
		KittyKeyboard: true,
		KittyGraphics: true,
		Sixel:         true,
		MouseSGR:      true,
		OSC8:          true,
	}
	ps2 := NewProbeState(optimistic)
	ps2.ApplyEvent(DECRPMEvent{Mode: 2026, Status: 0})
	ps2.ApplyEvent(XTVersionEvent{Name: "kitty(0.35.0)"})
	ps2.ApplyEvent(DA1Event{DeviceClass: 1, Params: []int{2}})
	neg := ps2.Finalize()
	if neg.SyncOutput || neg.KittyKeyboard || neg.KittyGraphics || neg.Sixel {
		t.Fatalf("expected DA1 negative evidence to clear unsupported features, got %+v", neg)
	}
	if neg.ColorProfile != style.ProfileNone {
		t.Fatalf("NO_COLOR ProfileNone must not be overridden by XTVERSION, got %v", neg.ColorProfile)
	}
}

func TestDetectColorFGBGDark(t *testing.T) {
	cases := []struct {
		in   string
		dark bool
		ok   bool
	}{
		{"15;0", true, true},
		{"0;15", false, true},
		{"15;default;0", true, true},
		{"0;7", false, true},
		{"7;8", true, true},
		{"", false, false},
		{"15", false, false},
		{"foo;bar", false, false},
	}
	for _, tc := range cases {
		d, ok := detectColorFGBGDark(tc.in)
		if ok != tc.ok || (ok && d != tc.dark) {
			t.Errorf("detectColorFGBGDark(%q) = (%v, %v), want (%v, %v)", tc.in, d, ok, tc.dark, tc.ok)
		}
	}
}
