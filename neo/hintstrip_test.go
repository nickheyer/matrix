package neo_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/neo"
)

func TestHintStripRendersHints(t *testing.T) {
	h, err := harness.New(func(*matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeDark},
			neo.HintStrip(neo.HintStripProps{
				TestID: "hints",
				Hints: []neo.KeyHint{
					{Key: "space", Label: "pause"},
					{Key: "q", Label: "quit"},
				},
			}),
		)
	}, 60, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	for _, want := range []string{"space", "pause", "q", "quit"} {
		if !h.Contains(want) {
			t.Fatalf("missing %q in HintStrip:\n%s", want, h.ScreenText())
		}
	}
}
