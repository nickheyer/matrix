package ui

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// BadgeProps configures a compact semantic pill badge.
type BadgeProps struct {
	Label   string
	Variant Variant
	TestID  string
	Style   style.Style // laid over the badge's own style
}

// Badge renders a crisp semantic status pill.
func Badge(props BadgeProps) matrix.Node {
	return matrix.FC(badgeComponent, props)
}

func badgeComponent(c *matrix.Ctx, p BadgeProps) matrix.Node {
	th := matrix.UseTheme(c)
	bg := th.SurfaceElevated
	fg := th.TextSecondary
	switch p.Variant {
	case VariantPrimary:
		bg, fg = th.AccentSubtle, th.Accent
	case VariantSuccess:
		bg, fg = th.SuccessSubtle, th.Success
	case VariantWarning:
		bg, fg = th.WarningSubtle, th.Warning
	case VariantDanger:
		bg, fg = th.DangerSubtle, th.Danger
	case VariantInfo:
		bg, fg = th.InfoSubtle, th.Info
	}
	return matrix.Box(
		matrix.HostProps{
			TestID: p.TestID,
			Style: style.Style{
				BG:           bg,
				Padding:      style.PadXY(1, 0),
				Height:       style.Cells(1),
				NoShrink:     true,
				AlignSelf:    style.AlignStart,
				HasAlignSelf: true,
			}.Merge(p.Style),
		},
		matrix.Text(p.Label, style.Style{FG: fg, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
	)
}
