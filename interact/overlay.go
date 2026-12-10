package interact

import (
	"slices"

	"github.com/nickheyer/matrix/term"
)

// Placement controls how an anchored overlay aligns relative to its anchor rectangle.
type Placement uint8

// Placement constants enumerate overlay alignment positions.
const (
	PlacementAuto Placement = iota
	PlacementBottomStart
	PlacementBottomCenter
	PlacementBottomEnd
	PlacementTopStart
	PlacementTopCenter
	PlacementTopEnd
	PlacementRight
	PlacementLeft
)

// AnchorPosition calculates a viewport-clamped (x, y) origin for a floating overlay
// of size (popW, popH) anchored to anchor within viewport (winW, winH), flipping
// sides when clipped on the preferred edge.
func AnchorPosition(anchor term.Rect, popW, popH, winW, winH int, placement Placement, offset int) (int, int) {
	if winW <= 0 {
		winW = 80
	}
	if winH <= 0 {
		winH = 24
	}
	if popW <= 0 {
		popW = 1
	}
	if popH <= 0 {
		popH = 1
	}

	var x, y int
	switch placement {
	case PlacementAuto, PlacementBottomStart:
		x = anchor.X
		y = anchor.Y + anchor.H + offset
		if y+popH > winH && anchor.Y-popH-offset >= 0 {
			y = anchor.Y - popH - offset
		}
	case PlacementBottomCenter:
		x = anchor.X + (anchor.W-popW)/2
		y = anchor.Y + anchor.H + offset
		if y+popH > winH && anchor.Y-popH-offset >= 0 {
			y = anchor.Y - popH - offset
		}
	case PlacementBottomEnd:
		x = anchor.X + anchor.W - popW
		y = anchor.Y + anchor.H + offset
		if y+popH > winH && anchor.Y-popH-offset >= 0 {
			y = anchor.Y - popH - offset
		}
	case PlacementTopStart:
		x = anchor.X
		y = anchor.Y - popH - offset
		if y < 0 && anchor.Y+anchor.H+offset+popH <= winH {
			y = anchor.Y + anchor.H + offset
		}
	case PlacementTopCenter:
		x = anchor.X + (anchor.W-popW)/2
		y = anchor.Y - popH - offset
		if y < 0 && anchor.Y+anchor.H+offset+popH <= winH {
			y = anchor.Y + anchor.H + offset
		}
	case PlacementTopEnd:
		x = anchor.X + anchor.W - popW
		y = anchor.Y - popH - offset
		if y < 0 && anchor.Y+anchor.H+offset+popH <= winH {
			y = anchor.Y + anchor.H + offset
		}
	case PlacementRight:
		x = anchor.X + anchor.W + offset
		y = anchor.Y
		if x+popW > winW && anchor.X-popW-offset >= 0 {
			x = anchor.X - popW - offset
		}
	case PlacementLeft:
		x = anchor.X - popW - offset
		y = anchor.Y
		if x < 0 && anchor.X+anchor.W+offset+popW <= winW {
			x = anchor.X + anchor.W + offset
		}
	}

	if x+popW > winW {
		x = winW - popW
	}
	if x < 0 {
		x = 0
	}
	if y+popH > winH {
		y = winH - popH
	}
	if y < 0 {
		y = 0
	}
	return x, y
}

// OverlayEntry describes one active layer in an [OverlayStack].
type OverlayEntry struct {
	ID              string
	ZIndex          int
	CloseOnEsc      bool
	CloseOnBackdrop bool
	OnClose         func()
}

// OverlayStack tracks open modal/popover layers in z-order so Escape and
// backdrop dismissals target only the topmost eligible overlay.
type OverlayStack struct {
	entries []OverlayEntry
}

// Push inserts or replaces an entry with the same ID and keeps entries sorted
// ascending by ZIndex (preserving insertion order for ties).
func (s *OverlayStack) Push(e OverlayEntry) {
	if s == nil {
		return
	}
	s.Remove(e.ID)
	s.entries = append(s.entries, e)
	slices.SortStableFunc(s.entries, func(a, b OverlayEntry) int {
		return a.ZIndex - b.ZIndex
	})
}

// Remove deletes any entry matching id.
func (s *OverlayStack) Remove(id string) {
	if s == nil || id == "" {
		return
	}
	s.entries = slices.DeleteFunc(s.entries, func(e OverlayEntry) bool {
		return e.ID == id
	})
}

// Top returns the highest-ZIndex active overlay and true, or zero value and false.
func (s *OverlayStack) Top() (OverlayEntry, bool) {
	if s == nil || len(s.entries) == 0 {
		return OverlayEntry{}, false
	}
	return s.entries[len(s.entries)-1], true
}

// Len returns the number of active overlays in the stack.
func (s *OverlayStack) Len() int {
	if s == nil {
		return 0
	}
	return len(s.entries)
}

// HandleEsc invokes OnClose on the topmost overlay if CloseOnEsc is true,
// returning true when an overlay consumed the Escape action.
func (s *OverlayStack) HandleEsc() bool {
	top, ok := s.Top()
	if !ok || !top.CloseOnEsc {
		return false
	}
	if top.OnClose != nil {
		top.OnClose()
	}
	return true
}
