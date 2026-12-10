package ui_test

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

func TestLogViewTailFollowAndScroll(t *testing.T) {
	entries := make([]ui.LogEntry, 12)
	for i := range entries {
		entries[i] = ui.LogEntry{
			Key:       fmt.Sprint(i),
			Timestamp: "12:00",
			Prefix:    "sys",
			Text:      fmt.Sprintf("line-%02d", i),
		}
	}

	lastBack := -1
	app := func(*matrix.Ctx) matrix.Node {
		return matrix.Box(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			ui.LogView(ui.LogViewProps{
				Entries:        entries,
				FocusID:        "lv",
				TestID:         "lv",
				Style:          style.Style{Height: style.Pct(100)},
				OnScrollChange: func(b int) { lastBack = b },
			}),
		)
	}

	h, err := harness.New(app, 40, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Tail-anchored: latest lines visible, oldest hidden.
	if !h.Contains("line-11") || h.Contains("line-00") {
		t.Fatalf("expected tail-anchored view:\n%s", h.ScreenText())
	}

	h.ClickTestID("lv")
	h.Press(term.KeyHome)
	if !h.Contains("line-00") || lastBack <= 0 {
		t.Fatalf("expected Home to scroll to oldest entry (lastBack=%d):\n%s", lastBack, h.ScreenText())
	}
	h.Press(term.KeyEnd)
	if !h.Contains("line-11") || lastBack != 0 {
		t.Fatalf("expected End to jump back to tail (lastBack=%d):\n%s", lastBack, h.ScreenText())
	}
}
