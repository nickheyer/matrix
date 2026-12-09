package neo_test

import (
	"testing"

	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
)

// Track and Elevation change how a Progress bar is drawn, in text and pixel mode alike. A nil
// Track is the default track and Track false draws the bars alone (with no track there is
// nothing to raise or carve). Elevation 0 is the default carved track (-2); a negative
// elevation carves the track that deep and a positive one raises it, clamped to the shallow
// range. ProgressBar passes its Elevation on.
func TestProgressTrackAndElevationAreDrawn(t *testing.T) {
	on, off := true, false
	for _, rm := range widgetRenderModes {
		for _, mode := range []neo.Mode{neo.ModeLight, neo.ModeDark} {
			look := func(p neo.ProgressProps) string {
				p.Value, p.Buffer, p.Width = 40, 70, style.Cells(20)
				return widgetLook(t, rm, mode, neo.Progress(p))
			}
			base := look(neo.ProgressProps{})
			if look(neo.ProgressProps{Track: &on}) != base {
				t.Errorf("%s/%s: Track true must draw the default bar", rm, mode)
			}
			bare := look(neo.ProgressProps{Track: &off})
			if bare == base {
				t.Errorf("%s/%s: Track false does not change the bar", rm, mode)
			}
			if look(neo.ProgressProps{Track: &off, Elevation: 3}) != bare {
				t.Errorf("%s/%s: Elevation changed a bar without a track", rm, mode)
			}
			looks := map[string]int{base: 2}
			for _, e := range []int{-3, -1, 1, 2, 3} {
				got := look(neo.ProgressProps{Elevation: e})
				if prev, dup := looks[got]; dup {
					t.Errorf("%s/%s: Elevation %d draws the same bar as elevation %d", rm, mode, e, -prev)
				}
				looks[got] = -e
			}
			if look(neo.ProgressProps{Elevation: -2}) != base {
				t.Errorf("%s/%s: Elevation -2 must draw the default bar", rm, mode)
			}
			if look(neo.ProgressProps{Elevation: -8}) != look(neo.ProgressProps{Elevation: -3}) ||
				look(neo.ProgressProps{Elevation: 8}) != look(neo.ProgressProps{Elevation: 3}) {
				t.Errorf("%s/%s: elevations beyond the shallow range are not clamped", rm, mode)
			}
			bar := func(e int) string {
				return widgetLook(t, rm, mode, neo.ProgressBar(neo.ProgressBarProps{Value: 40, Elevation: e, Width: style.Cells(20)}))
			}
			if bar(3) == bar(0) {
				t.Errorf("%s/%s: ProgressBar Elevation does not change the bar", rm, mode)
			}
		}
	}
}
