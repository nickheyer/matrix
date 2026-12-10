package ui

import (
	"github.com/nickheyer/matrix/term"
)

// Placement controls how a Popover or Tooltip aligns relative to its anchor Rect.
type Placement uint8

// Placement constants choose how a [Popover] or [Tooltip] aligns relative to its anchor.
const (
	// PlacementAuto, the zero value, leaves the choice to the widget: a Popover opens at
	// PlacementBottomStart, a Tooltip at PlacementTopCenter. Every other placement is taken
	// as asked for (and still flips to the opposite side where it would not fit).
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

// computeAnchoredPosition calculates a viewport-clamped (x, y) for a floating overlay of size
// (popW, popH) anchored to anchor within viewport (winW, winH), flipping sides if clipped.
func computeAnchoredPosition(anchor term.Rect, popW, popH, winW, winH int, placement Placement, offset int) (int, int) {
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
