package ui_test

import (
	"math"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/ui"
)

// ProgressBar must treat a NaN fraction (0/0 progress) as 0%, not print "NaN%".
func TestProgressBarNaN(t *testing.T) {
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return ui.ProgressBar(ui.ProgressBarProps{Value: math.NaN(), ShowPercent: true})
	}, 30, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	txt := h.ScreenText()
	if strings.Contains(txt, "NaN") || !strings.Contains(txt, "0%") {
		t.Fatalf("NaN progress rendered %q", txt)
	}
}
