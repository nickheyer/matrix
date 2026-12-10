package neo_test

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/matrixtest"
)

// An Accordion follows its OpenID when the parent changes it after mount (to another item
// or to none), and stays usable from clicks whether or not the parent tracks OnChange.
func TestAccordionFollowsOpenIDAfterMount(t *testing.T) {
	var openID string
	var setOpenID func(string)
	var bump func(func(int) int)
	track := true
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		id, set := matrix.UseState(c, "a1")
		openID, setOpenID = id, set
		n, b := matrix.UseStateFunc(c, 0)
		bump = b
		_ = n
		onChange := func(string) {}
		if track {
			onChange = set
		}
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.Accordion(neo.AccordionProps{
				OpenID:   id,
				TestID:   "acc",
				OnChange: onChange,
				Items: []neo.AccordionItem{
					{ID: "a1", Label: "AccOne", Content: matrix.Text("BodyOne")},
					{ID: "a2", Label: "AccTwo", Content: matrix.Text("BodyTwo")},
				},
			}))
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	expect := func(step string, one, two bool) {
		t.Helper()
		h.Flush()
		h.AdvanceClock(400 * time.Millisecond) // 300ms reference collapse transition
		if h.Contains("BodyOne") != one || h.Contains("BodyTwo") != two {
			t.Fatalf("%s: want BodyOne shown=%v, BodyTwo shown=%v:\n%s", step, one, two, h.ScreenText())
		}
	}
	expect("mount with OpenID a1", true, false)

	setOpenID("a2")
	expect("OpenID changed to a2", false, true)
	setOpenID("")
	expect("OpenID changed to none", false, false)
	setOpenID("a1")
	expect("OpenID changed to a1", true, false)

	// Clicks report through OnChange; the parent feeding the value back keeps them in step.
	h.ClickTestID("acc-a2-trigger")
	expect("click a2", false, true)
	if openID != "a2" {
		t.Fatalf("OnChange after clicking a2 reported %q", openID)
	}
	h.ClickTestID("acc-a2-trigger")
	expect("click a2 again to close it", false, false)
	if openID != "" {
		t.Fatalf("OnChange after closing a2 reported %q", openID)
	}

	// A parent that does not track OnChange: clicks still switch the open item, and a
	// re-render with the same OpenID does not undo them.
	track = false
	setOpenID("a1")
	expect("untracked: OpenID a1", true, false)
	h.ClickTestID("acc-a2-trigger")
	expect("untracked: click a2", false, true)
	bump(func(v int) int { return v + 1 })
	expect("untracked: parent re-render with OpenID still a1", false, true)
	setOpenID("")
	expect("untracked: OpenID changed to none", false, false)
	setOpenID("a1")
	expect("untracked: OpenID changed back to a1", true, false)
}
