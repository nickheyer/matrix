package term

import (
	"strings"
	"testing"
)

func envOf(kv ...string) func(string) string {
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return func(k string) string { return m[k] }
}

// MATRIX_GRAPHICS decides the native graphics protocols instead of detection, in the
// environment the capabilities are read from (a session's own, over SSH).
func TestGraphicsOverridePinsNativeProtocols(t *testing.T) {
	cases := []struct {
		name               string
		env                []string
		kitty, sixel, pins bool
	}{
		{"kitty terminal, unset", []string{"TERM", "xterm-kitty"}, true, false, false},
		{"kitty terminal, off", []string{"TERM", "xterm-kitty", "MATRIX_GRAPHICS", "off"}, false, false, true},
		{"foot terminal, off", []string{"TERM", "foot", "MATRIX_GRAPHICS", "off"}, false, false, true},
		{"plain terminal, kitty", []string{"TERM", "xterm-256color", "MATRIX_GRAPHICS", "kitty"}, true, false, true},
		{"kitty terminal, sixel", []string{"TERM", "xterm-kitty", "MATRIX_GRAPHICS", "sixel"}, false, true, true},
		{"case and space", []string{"TERM", "xterm-kitty", "MATRIX_GRAPHICS", " OFF "}, false, false, true},
		{"unknown value is ignored", []string{"TERM", "xterm-kitty", "MATRIX_GRAPHICS", "maybe"}, true, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			caps := DetectCapabilitiesFromEnv(envOf(tc.env...))
			if caps.KittyGraphics != tc.kitty || caps.Sixel != tc.sixel || caps.GraphicsPinned != tc.pins {
				t.Fatalf("kitty=%v sixel=%v pinned=%v, want %v %v %v",
					caps.KittyGraphics, caps.Sixel, caps.GraphicsPinned, tc.kitty, tc.sixel, tc.pins)
			}
		})
	}
}

// A terminal that answers the probe cannot switch a pinned protocol back on, or off: a session
// recorded through VHS answers DA1 with Sixel, and the recording shows none of the images.
func TestGraphicsOverrideSurvivesProbing(t *testing.T) {
	t.Run("off stays off", func(t *testing.T) {
		base := DetectCapabilitiesFromEnv(envOf("TERM", "xterm-kitty", "MATRIX_GRAPHICS", "off"))
		if seq := ProbeSequence(base); strings.Contains(seq, SeqQueryKittyGraphics) {
			t.Fatalf("the Kitty graphics query is sent although the protocol is pinned off: %q", seq)
		}
		ps := NewProbeState(base)
		ps.ApplyEvent(KittyGraphicsEvent{ID: 31, OK: true})
		ps.ApplyEvent(DA1Event{DeviceClass: 62, Params: []int{4, 22}})
		caps := ps.Finalize()
		if caps.KittyGraphics || caps.Sixel || !caps.GraphicsPinned {
			t.Fatalf("after probing: kitty=%v sixel=%v pinned=%v, want false false true",
				caps.KittyGraphics, caps.Sixel, caps.GraphicsPinned)
		}
		if !caps.Probed {
			t.Fatal("the probe replies were not recorded")
		}
	})

	t.Run("kitty stays on without a reply", func(t *testing.T) {
		base := DetectCapabilitiesFromEnv(envOf("TERM", "xterm-256color", "MATRIX_GRAPHICS", "kitty"))
		ps := NewProbeState(base)
		ps.ApplyEvent(DA1Event{DeviceClass: 62, Params: []int{22}})
		if caps := ps.Finalize(); !caps.KittyGraphics || caps.Sixel {
			t.Fatalf("after probing: kitty=%v sixel=%v, want true false", caps.KittyGraphics, caps.Sixel)
		}
	})

	t.Run("sixel stays on without the DA1 attribute", func(t *testing.T) {
		base := DetectCapabilitiesFromEnv(envOf("TERM", "xterm-256color", "MATRIX_GRAPHICS", "sixel"))
		ps := NewProbeState(base)
		ps.ApplyEvent(DA1Event{DeviceClass: 62, Params: []int{22}})
		if caps := ps.Finalize(); !caps.Sixel || caps.KittyGraphics {
			t.Fatalf("after probing: kitty=%v sixel=%v, want false true", caps.KittyGraphics, caps.Sixel)
		}
	})

	t.Run("unpinned still follows the terminal", func(t *testing.T) {
		base := DetectCapabilitiesFromEnv(envOf("TERM", "xterm-256color"))
		ps := NewProbeState(base)
		ps.ApplyEvent(KittyGraphicsEvent{ID: 31, OK: true})
		ps.ApplyEvent(DA1Event{DeviceClass: 62, Params: []int{4}})
		if caps := ps.Finalize(); !caps.KittyGraphics || !caps.Sixel || caps.GraphicsPinned {
			t.Fatalf("after probing: kitty=%v sixel=%v pinned=%v, want true true false",
				caps.KittyGraphics, caps.Sixel, caps.GraphicsPinned)
		}
	})
}
