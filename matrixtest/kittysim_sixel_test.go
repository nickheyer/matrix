package matrixtest

import "testing"

// Only a DCS that is a Sixel image counts as one. Terminal queries and other control strings
// use the same envelope.
func TestKittySimCountsOnlySixelDCSAsImages(t *testing.T) {
	for _, tc := range []struct {
		name, stream string
		want         int
	}{
		{"sixel with parameters", "\x1bP0;1;0q\"1;1;2;2#0;2;0;0;0#0~~\x1b\\", 1},
		{"sixel without parameters", "\x1bPq#0~~\x1b\\", 1},
		{"two sixels around text", "\x1bPq~\x1b\\hello\x1bP9q~\x1b\\", 2},
		{"DECRQSS request", "\x1bP$qm\x1b\\", 0},
		{"XTGETTCAP query", "\x1bP+q544e\x1b\\", 0},
		{"XTGETTCAP reply", "\x1bP1+r544e=787465726d\x1b\\", 0},
		{"legacy synchronized update", "\x1bP=1s\x1b\\text\x1bP=2s\x1b\\", 0},
		{"tmux passthrough", "\x1bPtmux;\x1b\x1b]52;c;aGk=\x07\x1b\\", 0},
		{"empty DCS", "\x1bP\x1b\\", 0},
		{"parameters only", "\x1bP0;1\x1b\\", 0},
		{"OSC is not DCS", "\x1b]0;q title\x07", 0},
		{"query then sixel", "\x1bP+q544e\x1b\\\x1bP0;0;0q~\x1b\\", 1},
	} {
		sim := NewKittySim(KittyDialectKitty)
		sim.Feed(tc.stream)
		if got := sim.Stats.SixelImages; got != tc.want {
			t.Errorf("%s: SixelImages = %d, want %d", tc.name, got, tc.want)
		}
	}
}
