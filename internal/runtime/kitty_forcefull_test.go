package runtime

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/internal/vdom"
)

// TestForcedFullRedrawsNeverReuploadKittyImages pins the contract that a forced full cell redraw
// (theme change, DevTools toggles, paint flashing, highlight rect) leaves native Kitty graphics
// alone: the cells are rewritten and each placement is re-put, but pixels are uploaded exactly
// once and nothing is ever deleted and re-created.
func TestForcedFullRedrawsNeverReuploadKittyImages(t *testing.T) {
	mem := term.NewMemoryTerminal(40, 12)
	caps := mem.Capabilities()
	caps.KittyGraphics = true
	caps.CellWidthPx = 8
	caps.CellHeightPx = 16
	mem.SetCapabilities(caps)

	pb := term.NewPixelBuffer(48, 32) // 6x2 cells
	pb.Clear(style.RGB(40, 120, 220))

	opts := DefaultOptions()
	opts.Terminal = mem
	opts.Headless = true
	opts.EnableDevTools = true
	root := func(c *fiber.Ctx) vdom.Node {
		return vdom.Canvas(func(buf *term.Buffer, rect term.Rect) {
			buf.DrawImageWithID(77, term.Rect{X: rect.X + 2, Y: rect.Y + 1, W: 6, H: 2}, pb, term.GraphicsAuto)
		}, vdom.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}})
	}

	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Quit()
	eng.FlushSync()

	mount := mem.Output()
	if strings.Count(mount, "\x1b_Ga=t,") != 1 || !strings.Contains(mount, "\x1b_Ga=p,") {
		t.Fatalf("mount must upload the image once and place it, got %d uploads in %d bytes", strings.Count(mount, "\x1b_Ga=t,"), len(mount))
	}
	if strings.Contains(mount, "\x1b_Ga=d,") {
		t.Fatalf("mount must not delete anything")
	}
	if len(eng.ScreenBuffer().Images) != 1 {
		t.Fatalf("front buffer should mirror the live placement, got %d", len(eng.ScreenBuffer().Images))
	}

	hl := term.Rect{X: 1, Y: 1, W: 4, H: 2}
	steps := []struct {
		name       string
		maxUploads int
		run        func()
	}{
		{"SetTheme", 0, func() { eng.SetTheme(&style.GitHubLight) }},
		{"SetPaintFlashing(on)", 0, func() { eng.SetPaintFlashing(true) }},
		{"SetPaintFlashing(off)", 0, func() { eng.SetPaintFlashing(false) }},
		// The translucent highlight box genuinely changes the pixels it overlaps: one tinted
		// variant is uploaded the first time, and clearing it re-places the stored original.
		{"SetHighlightRect", 1, func() { eng.SetHighlightRect(&hl) }},
		{"ClearHighlightRect", 0, func() { eng.SetHighlightRect(nil) }},
		{"SetHighlightRect(again)", 0, func() { eng.SetHighlightRect(&hl) }},
		{"ClearHighlightRect(again)", 0, func() { eng.SetHighlightRect(nil) }},
		{"ToggleDevTools(open)", 1, func() { eng.ToggleDevTools() }},
		{"ToggleDevTools(close)", 0, func() { eng.ToggleDevTools() }},
	}
	for _, st := range steps {
		mem.ResetOutput()
		st.run()
		eng.FlushSync()
		out := mem.Output()
		if out == "" {
			t.Fatalf("%s: expected a repaint", st.name)
		}
		if n := strings.Count(out, "\x1b_Ga=t,"); n > st.maxUploads {
			t.Fatalf("%s: uploaded %d image(s) on a forced redraw, want <= %d", st.name, n, st.maxUploads)
		}
		if strings.Contains(out, "d=A") || strings.Contains(out, "d=a") {
			t.Fatalf("%s: wiped every placement on a forced redraw", st.name)
		}
		// The image must stay live as one piece or as overlay-clipped pieces of the same upload.
		if len(eng.ScreenBuffer().Images) == 0 {
			t.Fatalf("%s: the placement vanished", st.name)
		}
	}
}
