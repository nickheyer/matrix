package ui

import (
	gchart "github.com/nickheyer/matrix/graphics/chart"
	gimage "github.com/nickheyer/matrix/graphics/image"
	"github.com/nickheyer/matrix/input"
	"github.com/nickheyer/matrix/interact"
	"github.com/nickheyer/matrix/style"
)

// Variant selects semantic visual styling for buttons, badges, inputs, and alerts.
type Variant = style.Variant

// Variant constants select semantic visual emphasis.
const (
	VariantDefault   = style.VariantDefault
	VariantPrimary   = style.VariantPrimary
	VariantSecondary = style.VariantSecondary
	VariantGhost     = style.VariantGhost
	VariantSuccess   = style.VariantSuccess
	VariantWarning   = style.VariantWarning
	VariantDanger    = style.VariantDanger
	VariantInfo      = style.VariantInfo
)

// Placement controls how an anchored overlay aligns relative to its anchor rectangle.
type Placement = interact.Placement

// Placement constants choose how a [Popover], [Tooltip], or [ContextMenu] aligns relative to its anchor.
const (
	PlacementAuto         = interact.PlacementAuto
	PlacementBottomStart  = interact.PlacementBottomStart
	PlacementBottomCenter = interact.PlacementBottomCenter
	PlacementBottomEnd    = interact.PlacementBottomEnd
	PlacementTopStart     = interact.PlacementTopStart
	PlacementTopCenter    = interact.PlacementTopCenter
	PlacementTopEnd       = interact.PlacementTopEnd
	PlacementRight        = interact.PlacementRight
	PlacementLeft         = interact.PlacementLeft
)

// Command describes an executable action surfaced in a [CommandPalette].
type Command = input.Command

// KeyHint describes a single shortcut entry for [StatusBar].
type KeyHint = input.KeyHint

// HelpEntry represents one formatted shortcut entry in [HelpModal].
type HelpEntry = input.HelpEntry

// HelpGroup groups [HelpEntry] items under a category heading in [HelpModal].
type HelpGroup = input.HelpGroup

// ImageFit controls how [Image] maps source image aspect ratios into its layout box.
type ImageFit = gimage.FitMode

// ImageFit constants preserve aspect ratios or stretch images into the box.
const (
	FitContain = gimage.FitContain
	FitCover   = gimage.FitCover
	FitFill    = gimage.FitFill
)

// BrailleSeries defines one plotted line series in a [BrailleChart].
type BrailleSeries = gchart.Series

// subTestID names a part of a widget for tests: "<base>-<part>", where base is the TestID the
// widget was given - so the scrollbar of the table "users" is "users-table-scrollbar" and can
// be told from that of the table next to it. A widget without a TestID has nothing to scope
// its parts with; they go by the bare part name.
func subTestID(base, part string) string {
	if base == "" {
		return part
	}
	return base + "-" + part
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
