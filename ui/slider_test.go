package ui_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

func TestSliderKeyboardAndPointer(t *testing.T) {
	val := 0.5
	app := func(c *matrix.Ctx) matrix.Node {
		v, setV := matrix.UseState(c, val)
		val = v
		return ui.Slider(ui.SliderProps{
			Label:      "Rate",
			Value:      v,
			Step:       0.1,
			ValueLabel: "50%",
			FocusID:    "rate-slider",
			TestID:     "rate-slider",
			OnChange:   setV,
		})
	}

	h, err := harness.New(app, 50, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("Rate") || !h.Contains("50%") {
		t.Fatalf("expected slider label and readout:\n%s", h.ScreenText())
	}

	h.ClickTestID("rate-slider")
	h.Press(term.KeyRight)
	afterRight := val
	h.Press(term.KeyHome)
	if val != 0 {
		t.Fatalf("expected Home to set value=0, got %v (afterRight=%v)", val, afterRight)
	}
	h.Press(term.KeyEnd)
	if val != 1 {
		t.Fatalf("expected End to set value=1, got %v", val)
	}
}
