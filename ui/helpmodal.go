package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// HelpModalProps configures the auto-generated keymap help overlay.
type HelpModalProps struct {
	Open          bool
	Title         string
	Handle        matrix.KeyMapHandle
	ExtraGroups   []HelpGroup // optional non-keymap sections (e.g. mouse gestures)
	CategoryOrder []string    // optional display order for keymap categories
	TestID        string
	OnClose       func()
}

// HelpModal renders a themed [Modal] displaying all active keybindings grouped by category.
func HelpModal(props HelpModalProps) matrix.Node {
	if !props.Open {
		return nil
	}
	return matrix.FC(helpModalComponent, props)
}

func renderHelpGroup(th *style.Theme, gi int, g HelpGroup) matrix.Node {
	rows := make([]matrix.Node, 0, len(g.Entries)+1)
	rows = append(rows, matrix.Text(strings.ToUpper(g.Category), style.Style{
		FG:    th.Accent,
		Attrs: style.AttrBold,
	}))
	for ei, entry := range g.Entries {
		rows = append(rows, matrix.Row(
			matrix.HostProps{
				Style: style.Style{
					Height:         style.Cells(1),
					JustifyContent: style.JustifySpaceBetween,
					Gap:            2,
					NoShrink:       true,
				},
			},
			matrix.Text(entry.Title, style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate}),
			matrix.Box(
				matrix.HostProps{
					Style: style.Style{
						BG:       th.SurfaceElevated,
						Padding:  style.PadXY(1, 0),
						Height:   style.Cells(1),
						NoShrink: true,
					},
				},
				matrix.Text(entry.Keys, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
			),
		).WithKey(fmt.Sprintf("hk-%d-%d", gi, ei)))
	}
	return matrix.Col(
		matrix.HostProps{Style: style.Style{Gap: 0, Padding: style.PadTRBL(0, 0, 1, 0), NoShrink: true}},
		rows...,
	).WithKey(fmt.Sprintf("hg-%d-%s", gi, g.Category))
}

func helpModalComponent(c *matrix.Ctx, p HelpModalProps) matrix.Node {
	th := matrix.UseTheme(c)
	win := matrix.UseWindowSize(c)
	title := p.Title
	if title == "" {
		title = "Keyboard Shortcuts"
		if p.Handle.Mode != "" {
			title = fmt.Sprintf("Keyboard Shortcuts — %s mode", strings.ToUpper(p.Handle.Mode))
		}
	}

	groups := p.Handle.HelpGroups()
	if len(p.CategoryOrder) > 0 {
		rank := make(map[string]int, len(p.CategoryOrder))
		for i, cat := range p.CategoryOrder {
			rank[cat] = i
		}
		slices.SortStableFunc(groups, func(a, b HelpGroup) int {
			ra, oka := rank[a.Category]
			if !oka {
				ra = len(p.CategoryOrder)
			}
			rb, okb := rank[b.Category]
			if !okb {
				rb = len(p.CategoryOrder)
			}
			return ra - rb
		})
	}

	keySections := make([]matrix.Node, 0, len(groups))
	for gi, g := range groups {
		keySections = append(keySections, renderHelpGroup(th, gi, g))
	}
	extraSections := make([]matrix.Node, 0, len(p.ExtraGroups))
	for ei, g := range p.ExtraGroups {
		extraSections = append(extraSections, renderHelpGroup(th, len(groups)+ei, g))
	}

	width := 64
	var body matrix.Node
	switch {
	case len(keySections) == 0 && len(extraSections) == 0:
		body = matrix.Text("No active shortcuts in current context.", style.Style{FG: th.TextMuted})
	case win.W >= 112 && len(extraSections) > 0 && len(keySections) > 0:
		width = 104
		col := style.Style{FlexGrow: 1, FlexBasis: style.Cells(0)}
		body = matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 4}},
			matrix.Col(matrix.HostProps{Style: col}, keySections...),
			matrix.Col(matrix.HostProps{Style: col}, extraSections...),
		)
	case win.W >= 112 && len(keySections) >= 4:
		width = 104
		mid := (len(keySections) + 1) / 2
		col := style.Style{FlexGrow: 1, FlexBasis: style.Cells(0)}
		body = matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 4}},
			matrix.Col(matrix.HostProps{Style: col}, keySections[:mid]...),
			matrix.Col(matrix.HostProps{Style: col}, keySections[mid:]...),
		)
	default:
		all := make([]matrix.Node, 0, len(keySections)+len(extraSections))
		all = append(all, keySections...)
		all = append(all, extraSections...)
		body = matrix.Col(matrix.HostProps{Style: style.Style{Gap: 0}}, all...)
	}

	return Modal(
		ModalProps{
			Open:    p.Open,
			Title:   title,
			Width:   style.Cells(width),
			TestID:  p.TestID,
			OnClose: p.OnClose,
		},
		body,
	)
}
