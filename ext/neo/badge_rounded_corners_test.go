package neo_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
)

// Rounded shapes the corners of a Badge's pixel orb: the default is the reference pill
// (RadiusPill draws the same), and the smaller presets square it off step by step. The
// text-mode badge is the bare value, which has no corners to shape.
func TestBadgeRoundedShapesTheOrb(t *testing.T) {
	for _, mode := range []neo.Mode{neo.ModeLight, neo.ModeDark} {
		for _, filled := range []bool{false, true} {
			look := func(rm neo.RenderMode, r neo.Radius) string {
				return widgetLook(t, rm, mode, neo.Badge(neo.BadgeProps{Value: "9+", Color: neo.ColorError, Filled: filled, Rounded: r}, matrix.Text("Inbox")))
			}
			pill := look(neo.RenderPixels, 0)
			if look(neo.RenderPixels, neo.RadiusPill) != pill {
				t.Errorf("%s filled=%v: RadiusPill must draw the default orb", mode, filled)
			}
			seen := map[string]neo.Radius{pill: neo.RadiusPill}
			for _, r := range []neo.Radius{neo.RadiusNone, neo.RadiusSM, neo.RadiusLG} {
				got := look(neo.RenderPixels, r)
				if prev, dup := seen[got]; dup {
					t.Errorf("%s filled=%v: Rounded %s draws the same orb as %s", mode, filled, r, prev)
				}
				seen[got] = r
			}
			if look(neo.RenderText, neo.RadiusNone) != look(neo.RenderText, 0) {
				t.Errorf("%s filled=%v: Rounded changed the text-mode badge", mode, filled)
			}
		}
	}
}
