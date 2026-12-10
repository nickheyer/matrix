package neo_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

// widgetRenderModes are the two ways a widget is drawn: text cells, and pixel strips on a
// Kitty terminal.
var widgetRenderModes = []neo.RenderMode{neo.RenderText, neo.RenderPixels}

// widgetLook renders node alone and returns everything it looks like: the screen's text and
// cell styles plus the layout and pixel hash of every image strip placed.
func widgetLook(t *testing.T, rm neo.RenderMode, mode neo.Mode, node matrix.Node) string {
	t.Helper()
	const w, h = 48, 10
	mem := term.NewMemoryTerminal(w, h)
	if rm == neo.RenderPixels {
		caps := mem.Capabilities()
		caps.KittyGraphics = true
		caps.CellWidthPx = 10
		caps.CellHeightPx = 20
		mem.SetCapabilities(caps)
	}
	hr, err := matrixtest.NewWithOptions(func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: mode, InitialRenderMode: rm},
			matrix.Box(matrix.HostProps{Style: style.Style{Padding: style.Pad(1)}}, node))
	}, w, h, matrix.WithTerminal(mem))
	if err != nil {
		t.Fatal(err)
	}
	defer hr.Close()
	hr.Flush()
	var sb strings.Builder
	sb.WriteString(hr.SnapshotString())
	for _, img := range hr.Engine().ScreenBuffer().Images {
		fmt.Fprintf(&sb, "image %d at %+v pixels %x\n", img.ID, img.Rect, img.Hash)
	}
	return sb.String()
}
