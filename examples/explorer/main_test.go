package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
)

func makeFixtureWorkspace(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(root, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# Workspace\n\nHello Matrix explorer.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pkg", "hello.go"), []byte("package pkg\n\nfunc Hello() string {\n\treturn \"hi\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "blob.bin"), []byte{0x00, 0x01, 0x7f, 0xff, 'A', 'B', 0x00, 'C'}, 0o644); err != nil {
		t.Fatal(err)
	}

	// Write a valid 24x16 PNG image fixture.
	img := image.NewRGBA(image.Rect(0, 0, 24, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 24; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 10), G: uint8(y * 15), B: 200, A: 255})
		}
	}
	f, err := os.Create(filepath.Join(root, "banner.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestExplorerTextEditingSaveAndDraggableSplit(t *testing.T) {
	root := makeFixtureWorkspace(t)
	h, err := testutil.NewWithOptions(
		App(root, filepath.Join(root, "README.md")),
		100, 24,
		matrix.WithSpatialNavigation(),
	)
	if err != nil {
		t.Fatalf("testutil.NewWithOptions failed: %v", err)
	}

	// Deterministic golden snapshot of initial explorer view.
	h.AssertPlainSnapshot(t, "initial")

	// Verify tree and README.md content are visible.
	screen := h.ScreenText()
	if !strings.Contains(screen, "pkg") || !strings.Contains(screen, "banner.png") || !strings.Contains(screen, "Hello Matrix explorer.") {
		t.Fatalf("expected file tree and README.md content, got:\n%s", screen)
	}

	// Drag the split pane divider right by 14 cells and confirm pane resized!
	div := h.FindByTestID("split-divider")
	if div == nil {
		t.Fatalf("expected split-divider node")
	}
	origX := div.Rect.X
	h.Drag(origX, div.Rect.Y+2, origX+14, div.Rect.Y+2)
	divAfter := h.FindByTestID("split-divider")
	if divAfter == nil || divAfter.Rect.X <= origX+8 {
		t.Fatalf("expected split-divider to drag right from x=%d, got x=%d", origX, divAfter.Rect.X)
	}

	// Expand pkg/ and open pkg/hello.go.
	h.ClickText("pkg")
	if !strings.Contains(h.ScreenText(), "hello.go") {
		t.Fatalf("expected pkg/ expansion to reveal hello.go:\n%s", h.ScreenText())
	}
	h.ClickText("hello.go")
	if !strings.Contains(h.ScreenText(), "func Hello()") {
		t.Fatalf("expected hello.go opened in CodeEditor:\n%s", h.ScreenText())
	}

	// Click inside CodeEditor, insert a line comment, verify dirty indicator, and save via Ctrl+S!
	edNode := h.FindByTestID("code-editor")
	if edNode == nil {
		t.Fatal("expected code-editor node")
	}
	h.Click(edNode.ContentRect.X+8, edNode.ContentRect.Y+1)
	h.Type("// ")
	if !strings.Contains(h.ScreenText(), "●") {
		t.Fatalf("expected dirty indicator ● after editing hello.go:\n%s", h.ScreenText())
	}
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 's', Mod: term.ModCtrl})
	saved, err := os.ReadFile(filepath.Join(root, "pkg", "hello.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), "// ") {
		t.Fatalf("expected Ctrl+S to persist edit to disk, got:\n%s", string(saved))
	}

	// Binary file opens safely in hex preview mode.
	h.ClickText("blob.bin")
	if !strings.Contains(h.ScreenText(), "Binary file") || !strings.Contains(h.ScreenText(), "0000") {
		t.Fatalf("expected binary hex preview for blob.bin:\n%s", h.ScreenText())
	}
}

func TestExplorerImageViewerKittyToggleForcesSixel(t *testing.T) {
	root := makeFixtureWorkspace(t)
	bannerPath := filepath.Join(root, "banner.png")

	// 1. Terminal WITHOUT Kitty Graphics: Kitty toggle must NOT be shown.
	hPlain, err := testutil.New(App(root, bannerPath), 100, 24)
	if err != nil {
		t.Fatalf("testutil.New failed: %v", err)
	}
	if hPlain.FindByTestID("kitty-toggle") != nil {
		t.Fatalf("kitty-toggle should be hidden when terminal lacks KittyGraphics capability")
	}
	if !strings.Contains(hPlain.ScreenText(), "HALFBLOCK") {
		t.Fatalf("expected HALFBLOCK renderer badge on plain terminal:\n%s", hPlain.ScreenText())
	}

	// 2. Terminal WITH Kitty Graphics + Sixel: Kitty toggle is shown; ON = Kitty, OFF = forces Sixel!
	hGfx, err := testutil.New(App(root, bannerPath), 100, 24)
	if err != nil {
		t.Fatalf("testutil.New failed: %v", err)
	}
	hGfx.Terminal().SetCapabilities(term.Capabilities{
		ColorProfile:  style.ProfileTrueColor,
		SyncOutput:    true,
		KittyGraphics: true,
		Sixel:         true,
		CellWidthPx:   8,
		CellHeightPx:  16,
		TerminalName:  "wezterm-test",
	})
	hGfx.Terminal().ResetOutput()
	hGfx.Resize(100, 24)

	toggle := hGfx.FindByTestID("kitty-toggle")
	if toggle == nil {
		t.Fatalf("expected kitty-toggle visible when KittyGraphics is supported:\n%s", hGfx.ScreenText())
	}
	if !strings.Contains(hGfx.ScreenText(), "KITTY") {
		t.Fatalf("expected KITTY badge when toggle is ON:\n%s", hGfx.ScreenText())
	}
	if out := hGfx.Terminal().Output(); !strings.Contains(out, "\x1b_Ga=t,f=32") || !strings.Contains(out, "\x1b_Ga=p,i=") {
		t.Fatalf("expected native Kitty Graphics upload + placement when toggle is ON")
	}

	// Turn Kitty toggle OFF -> deletes Kitty placement and forces DEC Sixel output!
	hGfx.Terminal().ResetOutput()
	hGfx.Click(toggle.Rect.X+1, toggle.Rect.Y)
	outOff := hGfx.Terminal().Output()
	if !strings.Contains(hGfx.ScreenText(), "SIXEL") {
		t.Fatalf("expected SIXEL badge when Kitty toggle is OFF:\n%s", hGfx.ScreenText())
	}
	if !strings.Contains(outOff, "\x1b_Ga=d,d=i,") {
		t.Fatalf("expected Kitty placement delete command when switching Kitty toggle OFF")
	}
	if !strings.Contains(outOff, "\x1bP0;1;0q\"1;1;") {
		t.Fatalf("expected DEC Sixel output when Kitty toggle is OFF")
	}

	// Turn Kitty toggle back ON -> switches right back to Kitty Graphics!
	hGfx.Terminal().ResetOutput()
	toggle = hGfx.FindByTestID("kitty-toggle")
	hGfx.Click(toggle.Rect.X+1, toggle.Rect.Y)
	outOn := hGfx.Terminal().Output()
	if !strings.Contains(hGfx.ScreenText(), "KITTY") || !strings.Contains(outOn, "\x1b_Ga=p,i=") {
		t.Fatalf("expected Kitty Graphics restored when toggle switched back ON")
	}
	// The pixels are still stored in the terminal: restoring must not retransmit them.
	if strings.Contains(outOn, "\x1b_Ga=t,") {
		t.Fatalf("expected the cached Kitty image to be re-placed without a second upload")
	}
}

func TestExplorerSwitchFromScrolledTallFileToShortFileStartsAtTop(t *testing.T) {
	root := t.TempDir()
	var tall strings.Builder
	for i := 1; i <= 160; i++ {
		fmt.Fprintf(&tall, "TALL_ROW_%03d := %d\n", i, i)
	}
	var short strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&short, "SHORT_ROW_%02d\n", i)
	}
	tallPath := filepath.Join(root, "a_tall.go")
	shortPath := filepath.Join(root, "b_short.txt")
	if err := os.WriteFile(tallPath, []byte(tall.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shortPath, []byte(short.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	h, err := testutil.New(App(root, tallPath), 100, 22)
	if err != nil {
		t.Fatalf("testutil.New failed: %v", err)
	}

	ed := h.FindByTestID("code-editor")
	if ed == nil {
		t.Fatalf("expected code-editor node")
	}
	// Scroll far down in a_tall.go.
	for i := 0; i < 45; i++ {
		h.WheelDown(ed.Rect.X+5, ed.Rect.Y+4)
	}
	if strings.Contains(h.ScreenText(), "TALL_ROW_001") {
		t.Fatalf("expected a_tall.go scrolled past line 1:\n%s", h.ScreenText())
	}

	// Switch to b_short.txt -> MUST start at line 1 (SHORT_ROW_01 visible, NOT jumped to bottom!).
	h.ClickText("b_short.txt")
	scr := h.ScreenText()
	if !strings.Contains(scr, "SHORT_ROW_01") {
		t.Fatalf("expected b_short.txt to open scrolled at top (SHORT_ROW_01 visible):\n%s", scr)
	}
}

func TestExplorerActivityTabsPreserveScrollAndContextMenuPopoverCombobox(t *testing.T) {
	root := t.TempDir()
	var tall strings.Builder
	for i := 1; i <= 160; i++ {
		fmt.Fprintf(&tall, "TALL_ROW_%03d := %d\n", i, i)
	}
	tallPath := filepath.Join(root, "a_tall.go")
	shortPath := filepath.Join(root, "b_short.txt")
	if err := os.WriteFile(tallPath, []byte(tall.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shortPath, []byte("SHORT_ONE\nSHORT_TWO\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Run under StrictMode to verify double-render & effect remount cleanliness end-to-end!
	h, err := testutil.NewWithOptions(App(root, tallPath), 100, 24, matrix.WithStrictMode())
	if err != nil {
		t.Fatalf("testutil.NewWithOptions failed: %v", err)
	}
	defer h.Close()

	// Scroll a_tall.go far down so TALL_ROW_001 is offscreen and TALL_ROW_045 is visible.
	ed := h.FindByTestID("code-editor")
	if ed == nil {
		t.Fatal("expected code-editor node")
	}
	for i := 0; i < 40; i++ {
		h.WheelDown(ed.Rect.X+5, ed.Rect.Y+4)
	}
	if strings.Contains(h.ScreenText(), "TALL_ROW_001") {
		t.Fatalf("expected a_tall.go scrolled past row 1")
	}

	// Open b_short.txt in a second Activity tab; a_tall.go stays mounted offscreen!
	h.ClickText("b_short.txt")
	if !h.Contains("SHORT_ONE") || h.FindByTestID("explorer-tabs") == nil {
		t.Fatalf("expected second tab b_short.txt open with tab bar:\n%s", h.ScreenText())
	}

	// Click back to a_tall.go tab -> Activity must restore exact scrolled position (NOT reset to row 1!).
	if !h.ClickTestID("tab-a_tall.go") {
		t.Fatalf("failed to click tab-a_tall.go")
	}
	if strings.Contains(h.ScreenText(), "TALL_ROW_001") || !strings.Contains(h.ScreenText(), "TALL_ROW_") {
		t.Fatalf("expected Activity tab to preserve scrolled viewport in a_tall.go:\n%s", h.ScreenText())
	}

	// Right-click b_short.txt in tree -> ContextMenu -> select File Info… -> anchored Popover opens!
	shortNode := h.FindByText("b_short.txt")
	if shortNode == nil {
		t.Fatal("expected b_short.txt in file tree")
	}
	h.Engine().InjectEvent(term.MouseEvent{X: shortNode.Rect.X + 1, Y: shortNode.Rect.Y, Button: term.MouseRight, Action: term.MousePress})
	h.Flush()
	if !h.Contains("File Info…") || !h.Contains("Copy Relative Path") {
		t.Fatalf("expected right-click ContextMenu on file entry:\n%s", h.ScreenText())
	}
	// Down once from "Open in Tab" to "File Info…" and press Enter.
	h.Press(term.KeyDown)
	h.Press(term.KeyEnter)
	if !h.Contains("preserved via Activity") {
		t.Fatalf("expected File Info Popover after ContextMenu selection:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEscape)

	// Open Quick Open Combobox with Ctrl+P and fuzzy-jump back to a_tall.go!
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'p', Mod: term.ModCtrl})
	if !h.Contains("Quick Open File") {
		t.Fatalf("expected Quick Open Combobox modal:\n%s", h.ScreenText())
	}
	h.Type("tall")
	h.Press(term.KeyEnter)
	if strings.Contains(h.ScreenText(), "Quick Open File") || !strings.Contains(h.ScreenText(), "TALL_ROW_") {
		t.Fatalf("expected Combobox jump to reveal a_tall.go:\n%s", h.ScreenText())
	}
}
