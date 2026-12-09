package style

import "testing"

func TestMouseShapeNamesAreCSSCursorKeywords(t *testing.T) {
	want := map[MouseShape]string{
		MouseShapeAuto: "auto", MouseShapeDefault: "default", MouseShapePointer: "pointer", MouseShapeText: "text",
		MouseShapeCrosshair: "crosshair", MouseShapeMove: "move", MouseShapeGrab: "grab", MouseShapeGrabbing: "grabbing",
		MouseShapeResizeEW: "ew-resize", MouseShapeResizeNS: "ns-resize", MouseShapeNotAllowed: "not-allowed",
		MouseShapeWait: "wait", MouseShapeProgress: "progress", MouseShapeHelp: "help",
	}
	for shape, name := range want {
		if got := shape.String(); got != name {
			t.Errorf("shape %d is named %q, want %q", shape, got, name)
		}
	}
	if got := MouseShape(250).String(); got != "auto" {
		t.Errorf("an unknown shape is named %q, want auto", got)
	}
	// The shape is part of a node's style: two styles that differ only in it are not equal.
	if (Style{MouseShape: MouseShapePointer}).Equal(Style{}) {
		t.Error("styles that differ in MouseShape compare equal")
	}
}
