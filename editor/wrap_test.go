package editor

import "testing"

func TestSoftWrapAndTabStops(t *testing.T) {
	segs := WrapLine(0, "alpha beta gamma delta", 10, 4)
	if len(segs) < 3 {
		t.Fatalf("expected >=3 wrapped segments at width 10, got %+v", segs)
	}
	for _, s := range segs {
		if s.VisualWidth > 10 {
			t.Fatalf("segment exceeded maxWidth 10: %+v", s)
		}
	}

	// Tab stops: "\tab" -> col 0 '\t' expands to 4, 'a' at 4, 'b' at 5.
	if vc := VisualColOfRune("\tab", 1, 4); vc != 4 {
		t.Fatalf("expected visual col 4 after tab, got %d", vc)
	}
	if rc := RuneColAtVisualCol("\tab", 4, 4); rc != 1 {
		t.Fatalf("expected rune col 1 at visual col 4, got %d", rc)
	}
	// Wide CJK: "世界x" -> 世(0..1), 界(2..3), x(4).
	if vc := VisualColOfRune("世界x", 2, 4); vc != 4 {
		t.Fatalf("expected visual col 4 after two wide CJK runes, got %d", vc)
	}
}
