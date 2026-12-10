package main

import (
	"testing"

	"github.com/nickheyer/matrix/internal/harness"
)

func TestNeoExampleRendersMorphonicUI(t *testing.T) {
	h, err := harness.New(appRoot, 120, 40)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	for _, want := range []string{"matrix-neo", "Raised +3", "Inset -3", "Convex +4", "Glass +2"} {
		if !h.Contains(want) {
			t.Fatalf("missing %q in neo showcase:\n%s", want, h.ScreenText())
		}
	}
}
