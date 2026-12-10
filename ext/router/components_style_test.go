package router_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/router"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

func mountRouted(t *testing.T, at string, layout func(c *matrix.Ctx) matrix.Node, children ...router.Route) (*matrixtest.Harness, *router.History) {
	t.Helper()
	hist := router.NewHistory(at)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.RouterProps{
			History: hist,
			Routes:  []router.Route{{Path: "/", Component: layout, Children: children}},
		})
	}, 80, 12)
	if err != nil {
		t.Fatal(err)
	}
	return h, hist
}

// A Link's label is drawn with the foreground and text attributes its caller's Style asks
// for - not only its box.
func TestLinkLabelHonorsCallerStyleFGAndAttrs(t *testing.T) {
	custom := style.RGB(250, 10, 200)
	active := style.RGB(10, 250, 20)
	layout := func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{},
			router.Link(router.LinkProps{To: "/other", Label: "Styled", TestID: "styled", FocusID: "styled",
				Style: style.Style{FG: custom, Attrs: style.AttrItalic}}),
			router.Link(router.LinkProps{To: "/other", Label: "Plain", TestID: "plain", FocusID: "plain"}),
			router.Link(router.LinkProps{To: "/other", Label: "Active", TestID: "active", FocusID: "active",
				Style: style.Style{FG: custom, Attrs: style.AttrItalic}, ActiveStyle: &style.Style{FG: active}}),
			router.Link(router.LinkProps{To: "/other", Label: "Off", TestID: "off", Disabled: true,
				Style: style.Style{FG: custom, Attrs: style.AttrItalic}}),
			router.Outlet(c),
		)
	}
	h, hist := mountRouted(t, "/", layout,
		router.Route{Path: "", Component: testDummy},
		router.Route{Path: "other", Component: testDummy},
	)
	defer h.Close()
	h.Engine().SetFocus("plain")
	h.Flush()
	label := func(id string) term.Cell {
		t.Helper()
		n := h.FindByTestID(id)
		if n == nil {
			t.Fatalf("no %s link:\n%s", id, h.ScreenText())
		}
		return h.CellAt(n.Rect.X+1, n.Rect.Y) // past the left padding
	}

	if c := label("styled"); c.FG != custom || c.Attrs&style.AttrItalic == 0 {
		t.Errorf("label of a Link with Style{FG, Attrs}: fg %v attrs %v, want the caller's color in italics", c.FG, c.Attrs)
	}
	if c := label("plain"); c.FG == custom || c.Attrs&style.AttrItalic != 0 {
		t.Errorf("a Link without a Style took another's: fg %v attrs %v", c.FG, c.Attrs)
	}
	if c := label("off"); c.FG != custom || c.Attrs&style.AttrItalic == 0 {
		t.Errorf("disabled Link with Style{FG, Attrs}: fg %v attrs %v", c.FG, c.Attrs)
	}
	// Focus adds its underline to the caller's attributes.
	h.Engine().SetFocus("styled")
	h.Flush()
	if c := label("styled"); c.FG != custom || c.Attrs&style.AttrItalic == 0 || c.Attrs&style.AttrUnderline == 0 {
		t.Errorf("focused Link with Style{FG, Attrs}: fg %v attrs %v, want the caller's color, italic and underlined", c.FG, c.Attrs)
	}
	// Active: bold is added; ActiveStyle, where given, still decides.
	hist.Push("/other")
	h.Flush()
	if c := label("styled"); c.FG != custom || c.Attrs&style.AttrItalic == 0 || c.Attrs&style.AttrBold == 0 {
		t.Errorf("active Link with Style{FG, Attrs}: fg %v attrs %v, want the caller's color, italic and bold", c.FG, c.Attrs)
	}
	if c := label("active"); c.FG != active {
		t.Errorf("active Link with ActiveStyle.FG: fg %v, want %v", c.FG, active)
	}
}

// Of two tabs for the same path, the one whose query parameters the location also has is the
// more specific match and is the active one.
func TestTabRouterPrefersTheTabMatchingMoreOfTheQuery(t *testing.T) {
	layout := func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{},
			router.TabRouter(router.TabRouterProps{Tabs: []router.TabRoute{
				{To: "/list", Label: "All"},
				{To: "/list?filter=open", Label: "Open"},
				{To: "/list?filter=open&mine=1", Label: "MineOpen"},
				{To: "/other", Label: "Other"},
			}}),
			router.Outlet(c),
		)
	}
	h, hist := mountRouted(t, "/list", layout,
		router.Route{Path: "list", Component: testDummy},
		router.Route{Path: "other", Component: testDummy},
	)
	defer h.Close()
	activeTab := func() string {
		t.Helper()
		var active []string
		for _, id := range []string{"/list", "/list?filter=open", "/list?filter=open&mine=1", "/other"} {
			n := h.FindByTestID("tab-" + id)
			if n == nil {
				t.Fatalf("tab %q not found:\n%s", id, h.ScreenText())
			}
			if h.CellAt(n.Rect.X+1, n.Rect.Y).Attrs&style.AttrBold != 0 {
				active = append(active, id)
			}
		}
		if len(active) != 1 {
			t.Fatalf("active tabs: %v, want exactly one:\n%s", active, h.ScreenText())
		}
		return active[0]
	}
	for _, tc := range []struct{ at, want string }{
		{"/list", "/list"},
		{"/list?filter=open", "/list?filter=open"},
		{"/list?filter=open&mine=1", "/list?filter=open&mine=1"},
		{"/list?mine=1&filter=open&page=2", "/list?filter=open&mine=1"},
		{"/list?filter=closed", "/list"},
		{"/other", "/other"},
	} {
		hist.Push(tc.at)
		h.Flush()
		if got := activeTab(); got != tc.want {
			t.Errorf("at %s the active tab is %q, want %q", tc.at, got, tc.want)
		}
	}
}
