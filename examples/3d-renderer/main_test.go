package main

import (
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix/testutil"
)

func Test3DBrailleRendererShapesSpringZoomAndOrbit(t *testing.T) {
	h, err := testutil.New(App, 100, 28)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Verify initial Torus renders Braille runes cleanly.
	if !h.Contains("Torus") || !containsBraille(h.ScreenText()) {
		t.Fatalf("expected Braille-rendered Torus:\n%s", h.ScreenText())
	}
	h.AssertSnapshot(t, "torus")

	// Advance deterministic clock -> 60Hz spin rotates smoothly without sleeps!
	beforeRot := h.ScreenText()
	h.AdvanceClock(200 * time.Millisecond)
	if h.ScreenText() == beforeRot {
		t.Fatalf("expected 60Hz spin interval to rotate Torus over 200ms")
	}

	// Pause spin (' '), switch to Cube ('2'), zoom in ('+') and converge spring via AdvanceClock!
	h.Type(" ")
	if !h.Contains("PAUSED") {
		t.Fatalf("expected PAUSED badge after Space:\n%s", h.ScreenText())
	}
	h.Type("2")
	if !h.Contains("Cube") || !containsBraille(h.ScreenText()) {
		t.Fatalf("expected Cube mesh:\n%s", h.ScreenText())
	}
	h.Type("+")
	h.AdvanceClock(1200 * time.Millisecond)
	if !h.Contains("zoom=1.20x") {
		t.Fatalf("expected UseSpring zoom to converge to 1.20x:\n%s", h.ScreenText())
	}

	// Mouse-drag orbit changes camera angles smoothly.
	vp := h.FindByTestID("viewport-3d")
	if vp == nil {
		t.Fatal("viewport-3d not found")
	}
	beforeDrag := h.ScreenText()
	h.Drag(vp.Rect.X+10, vp.Rect.Y+6, vp.Rect.X+22, vp.Rect.Y+10)
	if h.ScreenText() == beforeDrag {
		t.Fatal("expected mouse drag orbit to rotate 3D viewport")
	}

	// Switch to Octahedron ('3') and point-cloud mode ('w').
	h.Type("3")
	h.Type("w")
	if !h.Contains("Octahedron") || !h.Contains("POINTS") || !containsBraille(h.ScreenText()) {
		t.Fatalf("expected Octahedron point cloud:\n%s", h.ScreenText())
	}

	// Switch to Bunny ('4') and wireframe mode ('w').
	h.Type("w")
	h.Type("4")
	if !h.Contains("Bunny") || !h.Contains("WIREFRAME") || !containsBraille(h.ScreenText()) {
		t.Fatalf("expected Bunny wireframe:\n%s", h.ScreenText())
	}
}

func containsBraille(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return r >= 0x2801 && r <= 0x28FF
	})
}
