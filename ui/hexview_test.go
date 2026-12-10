package ui_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

func TestBinaryHelpersAndHexView(t *testing.T) {
	if !ui.LooksBinary([]byte("abc\x00def")) {
		t.Fatalf("expected NUL byte to be detected as binary")
	}
	if ui.LooksBinary([]byte("hello utf-8 世界")) {
		t.Fatalf("expected valid UTF-8 text not to be binary")
	}
	if got := ui.FormatBytes(1536); got != "1.5 KB" {
		t.Fatalf("FormatBytes(1536) = %q, want 1.5 KB", got)
	}
	dump := ui.FormatHexDump([]byte("ABCD"), 4)
	if !strings.Contains(dump, "00000000") || !strings.Contains(dump, "41 42 43 44") || !strings.Contains(dump, "|ABCD|") {
		t.Fatalf("unexpected FormatHexDump: %q", dump)
	}

	app := func(*matrix.Ctx) matrix.Node {
		return ui.HexView(ui.HexViewProps{
			Data:   []byte("Hello, Matrix Hex!"),
			TestID: "hv",
			Style:  style.Style{Width: style.Pct(100), Height: style.Pct(100)},
		})
	}
	h, err := harness.New(app, 84, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("00000000") || !h.Contains("|Hello, Matrix He|") {
		t.Fatalf("expected hex view rows:\n%s", h.ScreenText())
	}
}
