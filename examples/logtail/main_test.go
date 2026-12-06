package main

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
)

func TestLogTailFilterChordsStreamAndClipboard(t *testing.T) {
	ch := make(chan LogEntry, 16)
	initial := []LogEntry{
		{Seq: 1, Timestamp: "10:00:00.001", Level: LevelInfo, Service: "api-gateway", Message: "boot complete"},
		{Seq: 2, Timestamp: "10:00:00.050", Level: LevelWarn, Service: "ledger-db", Message: "slow query 42ms"},
		{Seq: 3, Timestamp: "10:00:00.120", Level: LevelError, Service: "edge-proxy", Message: "upstream reset"},
	}

	h, err := testutil.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.FC(LogTail, LogTailProps{Initial: initial, Stream: ch})
	}, 100, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("boot complete") || !h.Contains("upstream reset") {
		t.Fatalf("expected initial log lines rendered:\n%s", h.ScreenText())
	}
	if h.Contains("Tab to search") {
		t.Fatalf("expected redundant top-right hint to be removed:\n%s", h.ScreenText())
	}
	h.AssertSnapshot(t, "initial")

	// Jump to bottom with 'G' and copy selected error line via 'y' -> UseClipboard!
	h.Type("G")
	h.Type("y")
	if got := h.Clipboard(); got != "[10:00:00.120] ERROR edge-proxy   upstream reset" {
		t.Fatalf("expected clipboard to contain copied error line, got %q", got)
	}
	if !h.Contains("Copied #3") {
		t.Fatalf("expected Copied #3 banner:\n%s", h.ScreenText())
	}

	// Single 'g' MUST enter pending chord "g …" and NOT jump to top yet!
	h.Type("g")
	if !h.Contains("g …") {
		t.Fatalf("expected single 'g' to enter pending chord 'g …' (not jump on single g):\n%s", h.ScreenText())
	}
	// Second 'g' completes "g g" and jumps cleanly to row 0!
	h.Type("g")
	if h.Contains("g …") {
		t.Fatalf("expected second 'g' to complete chord:\n%s", h.ScreenText())
	}
	h.Type("y")
	if got := h.Clipboard(); got != "[10:00:00.001] INFO  api-gateway  boot complete" {
		t.Fatalf("expected clipboard to contain top line after 'g g', got %q", got)
	}

	// Pressing '/' focuses the search input directly; typing filters; Esc returns to log list!
	h.Type("/")
	h.Type("ledger")
	if h.Contains("boot complete") || !h.Contains("slow query 42ms") {
		t.Fatalf("expected '/' search to focus filter and narrow to ledger-db:\n%s", h.ScreenText())
	}
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'u', Mod: term.ModCtrl})
	h.Press(term.KeyEscape)

	// Filter to Errors only ('3') now that focus returned to list!
	h.Type("3")
	if h.Contains("boot complete") || !h.Contains("upstream reset") {
		t.Fatalf("expected only ERROR entries after pressing '3':\n%s", h.ScreenText())
	}

	// Stream a live ERROR entry over the channel and wait for UseStream delivery!
	ch <- LogEntry{Seq: 4, Timestamp: "10:00:01.000", Level: LevelError, Service: "auth-svc", Message: "token expired"}
	if !h.WaitFor(time.Second, func() bool { return h.Contains("token expired") }) {
		t.Fatalf("expected streamed log entry to appear:\n%s", h.ScreenText())
	}

	// Pause stream ('p') and confirm PAUSED badge appears.
	h.Type("p")
	if !h.Contains("PAUSED") {
		t.Fatalf("expected PAUSED status after pressing 'p':\n%s", h.ScreenText())
	}
}
