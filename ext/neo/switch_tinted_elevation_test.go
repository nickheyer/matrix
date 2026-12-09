package neo_test

import (
	"testing"

	"github.com/nickheyer/matrix/ext/neo"
)

// Tinted and Elevation change how a Switch is drawn, in text and pixel mode alike. Elevation 0
// is the default depth (2), a negative elevation carves as deep as its positive, and depths
// beyond the shallow range are clamped to it.
func TestSwitchTintedAndElevationAreDrawn(t *testing.T) {
	for _, rm := range widgetRenderModes {
		for _, mode := range []neo.Mode{neo.ModeLight, neo.ModeDark} {
			look := func(p neo.SwitchProps) string {
				p.Label = "Sw"
				return widgetLook(t, rm, mode, neo.Switch(p))
			}
			base := look(neo.SwitchProps{})
			if look(neo.SwitchProps{Tinted: true}) == base {
				t.Errorf("%s/%s: Tinted does not change the switch", rm, mode)
			}
			if look(neo.SwitchProps{Tinted: true, Color: neo.ColorError}) == look(neo.SwitchProps{Tinted: true}) {
				t.Errorf("%s/%s: the tint does not follow Color", rm, mode)
			}
			shallow, deep := look(neo.SwitchProps{Elevation: 1}), look(neo.SwitchProps{Elevation: 3})
			if shallow == base || deep == base || shallow == deep {
				t.Errorf("%s/%s: Elevation 1, 2 (default) and 3 do not draw three depths", rm, mode)
			}
			if look(neo.SwitchProps{Elevation: 2}) != base || look(neo.SwitchProps{Elevation: -2}) != base {
				t.Errorf("%s/%s: Elevation 2 and -2 must draw the default switch", rm, mode)
			}
			if look(neo.SwitchProps{Elevation: 7}) != deep {
				t.Errorf("%s/%s: Elevation 7 is not clamped to 3", rm, mode)
			}
			// A disabled switch keeps the tinted material under its flat rail.
			if look(neo.SwitchProps{Disabled: true, Tinted: true}) == look(neo.SwitchProps{Disabled: true}) {
				t.Errorf("%s/%s: Tinted does not change a disabled switch", rm, mode)
			}
		}
	}
}
