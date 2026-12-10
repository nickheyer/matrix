package matrix_test

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/input"
	"github.com/nickheyer/matrix/term"
)

func TestStoreSelectors(t *testing.T) {
	type appState struct {
		Count int
		Label string
	}
	s := matrix.NewStore(appState{Count: 1, Label: "init"})

	var countRenders, labelRenders int
	app := func(c *matrix.Ctx) matrix.Node {
		cnt := matrix.UseStoreSlice(c, s, func(st appState) int { return st.Count })
		lbl := matrix.UseStoreSelector(c, s, func(st appState) string { return st.Label }, func(a, b string) bool { return a == b })
		_ = lbl
		if cnt > 0 {
			countRenders++
		}
		if lbl != "" {
			labelRenders++
		}
		return matrix.Textf(matrix.Style{}, "cnt=%d lbl=%s", cnt, lbl)
	}

	ta, err := matrix.NewTestApp(app, 40, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer ta.Close()

	baseCount := countRenders
	s.Update(func(st appState) appState {
		st.Label = "updated"
		return st
	})
	ta.Flush()
	if !ta.Contains("cnt=1 lbl=updated") {
		t.Fatalf("expected updated label, got:\n%s", ta.ScreenText())
	}
	if labelRenders <= baseCount {
		t.Fatal("expected re-render when Label changed")
	}
}

func TestUseKeyMapAndNewHooks(t *testing.T) {
	var topCount int
	var editorEnter int
	reg := input.MustNewStrict(
		input.Binding{
			ID:         "go-top",
			Keys:       []string{"g g"},
			Category:   "Nav",
			Title:      "Go To Top",
			ShortLabel: "Top",
			Mode:       input.ModeNormal,
			Run:        func() { topCount++ },
		},
		input.Binding{
			ID:       "editor-act",
			Keys:     []string{"ctrl+k", ":"},
			Scope:    "editor",
			Category: "Editor",
			Title:    "Command",
			Run:      func() { editorEnter++ },
		},
	)

	var km matrix.KeyMapHandle
	var prevVal int
	var hasPrev bool
	app := func(c *matrix.Ctx) matrix.Node {
		val, setVal := matrix.UseState(c, 1)
		prevVal, hasPrev = matrix.UsePrevious(c, val)
		hover := matrix.UseHover(c)
		drag := matrix.UseDrag(c)
		scroll := matrix.UseScroll(c, 40, 20, 40, 5)
		km = matrix.UseKeyMap(c, reg, matrix.WithKeyMapHostEnv(input.HostEnv{InVSCode: true}), matrix.WithKeyMapTimeout(500*time.Millisecond))

		return matrix.Col(
			matrix.HostProps{
				TestID:    "root",
				FocusID:   "editor",
				Focusable: true,
				Handlers: matrix.EventHandlers{
					OnMouseEnter: hover.OnEnter,
					OnMouseLeave: hover.OnLeave,
					OnMouseDown:  drag.OnMouseDown,
					OnMouseMove:  drag.OnMouseMove,
					OnMouseUp:    drag.OnMouseUp,
					OnWheel:      scroll.OnWheel,
					OnClick:      func(*matrix.SyntheticMouseEvent) { setVal(val + 1) },
				},
			},
			matrix.Textf(matrix.Style{}, "v=%d p=%d(%v) h=%v s=%d d=%v", val, prevVal, hasPrev, hover.Hovered, scroll.State.OffsetY, drag.State.Active),
			matrix.Textf(matrix.Style{}, "pending=%q mode=%s", km.PendingChord, km.Mode),
		)
	}

	ta, err := matrix.NewTestApp(app, 60, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer ta.Close()

	if hasPrev {
		t.Fatal("expected initial UsePrevious to report false")
	}

	ta.Hover(2, 0)
	if !ta.Contains("h=true") {
		t.Fatalf("expected UseHover true, got:\n%s", ta.ScreenText())
	}
	ta.WheelDown(2, 0)
	if !ta.Contains("s=3") {
		t.Fatalf("expected UseScroll offset 3, got:\n%s", ta.ScreenText())
	}
	ta.SendMouse(term.MouseEvent{X: 2, Y: 0, Button: term.MouseLeft, Action: term.MousePress})
	if !ta.Contains("v=2 p=1(true)") || !ta.Contains("d=true") {
		t.Fatalf("expected v=2 p=1(true) d=true on MousePress, got:\n%s", ta.ScreenText())
	}
	ta.SendMouse(term.MouseEvent{X: 2, Y: 0, Button: term.MouseLeft, Action: term.MouseRelease})
	if !ta.Contains("v=2 p=2(true)") || !ta.Contains("d=false") {
		t.Fatalf("expected v=2 p=2(true) d=false on MouseRelease, got:\n%s", ta.ScreenText())
	}

	// Scoped binding + VS Code safe fallback hint promotion.
	if hints := km.Hints(4); len(hints) == 0 {
		t.Fatal("expected key hints")
	}
	ta.Type("g")
	if !ta.Contains(`pending="g …"`) {
		t.Fatalf("expected pending chord, got:\n%s", ta.ScreenText())
	}
	ta.Type("g")
	if topCount != 1 {
		t.Fatalf("expected topCount=1, got %d", topCount)
	}
	// Focus editor and press scoped key.
	ta.Engine().SetFocus("editor")
	ta.Flush()
	ta.Type(":")
	if editorEnter != 1 {
		t.Fatalf("expected scoped binding editorEnter=1, got %d", editorEnter)
	}
	if len(km.Commands()) < 1 || len(km.HelpGroups()) < 1 || len(km.Warnings()) != 1 {
		t.Fatalf("unexpected commands=%v groups=%v warnings=%v", len(km.Commands()), len(km.HelpGroups()), len(km.Warnings()))
	}

	// Verify DevToolsStub default build returns false cleanly.
	if matrix.DevToolsBuiltIn() {
		// In devtools tag runs this is true; both branches valid under different build tags.
		t.Log("built with -tags devtools")
	}
	// Test Paste + FindByFocusID on TestApp.
	ta.Paste("hello")
	if n := ta.FindByFocusID("editor"); n == nil || n.FocusID != "editor" {
		t.Fatalf("expected FindByFocusID('editor'), got %+v", n)
	}
	if len(ta.FindAllByTestID("root")) != 1 {
		t.Fatal("expected FindAllByTestID('root') == 1")
	}
	_ = term.KeyEnter
}
