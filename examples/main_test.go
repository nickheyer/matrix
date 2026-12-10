package main

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/term"
)

func TestGalleryRendersAndNavigatesDemos(t *testing.T) {
	demos := defaultDemos()
	if len(demos) != 10 {
		t.Fatalf("expected 10 demos, got %d", len(demos))
	}

	var launched string
	h, err := harness.New(func(*matrix.Ctx) matrix.Node {
		return matrix.FC(galleryApp, galleryProps{
			Demos: demos,
			Built: map[string]bool{},
			OnLaunch: func(_, _ int, d Demo) {
				launched = d.ID
			},
		})
	}, 110, 32)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("MATRIX EXAMPLES") || !h.Contains("1M-Row VDOM Engine") {
		t.Fatalf("expected gallery initial render:\n%s", h.ScreenText())
	}

	h.Press(term.KeyDown)
	if !h.Contains("Dock IDE Workbench") {
		t.Fatalf("expected Down to select workbench:\n%s", h.ScreenText())
	}

	h.Press(term.KeyEnter)
	if launched != "workbench" {
		t.Fatalf("launched = %q, want workbench", launched)
	}
}
