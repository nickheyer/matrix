package ui_test

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

func TestUseToastsLifecycleAndClickDismiss(t *testing.T) {
	var mgr ui.ToastManager
	app := func(c *matrix.Ctx) matrix.Node {
		mgr = ui.UseToasts(c, 3*time.Second)
		return matrix.Box(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			ui.Button(ui.ButtonProps{
				Label:  "Notify",
				TestID: "notify-btn",
				OnClick: func() {
					mgr.Push(ui.VariantSuccess, "Saved", "file.go")
				},
			}),
			mgr.Node(),
		)
	}

	h, err := harness.New(app, 60, 14)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	h.ClickTestID("notify-btn")
	if !h.Contains("Saved") || !h.Contains("file.go") {
		t.Fatalf("expected toast rendered, got:\n%s", h.ScreenText())
	}

	// Still visible before TTL expires.
	h.AdvanceClock(2 * time.Second)
	if !h.Contains("Saved") {
		t.Fatalf("toast dismissed too early:\n%s", h.ScreenText())
	}

	// Auto-dismisses once TTL elapses.
	h.AdvanceClock(2 * time.Second)
	if h.Contains("Saved") {
		t.Fatalf("expected toast auto-dismissed after TTL:\n%s", h.ScreenText())
	}

	// Push named toast and dismiss via click.
	h.ClickTestID("notify-btn")
	if !h.Contains("Saved") || len(mgr.Items) != 1 {
		t.Fatalf("expected toast visible after second push")
	}
	h.ClickTestID(mgr.Items[0].ID + "-card")
	if h.Contains("Saved") {
		t.Fatalf("expected click to dismiss toast:\n%s", h.ScreenText())
	}
}
