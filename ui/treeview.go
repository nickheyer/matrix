package ui

import (
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// TreeItem represents one node in a hierarchical TreeView.
type TreeItem struct {
	ID       string
	Label    string
	Icon     string
	Meta     string
	Children []TreeItem
}

// TreeViewProps configures an interactive expandable TreeView.
type TreeViewProps struct {
	Items      []TreeItem
	SelectedID string
	FocusID    string
	TestID     string
	Style      style.Style
	OnSelect   func(item TreeItem)
}

type flatTreeRow struct {
	item     TreeItem
	depth    int
	hasChild bool
	expanded bool
}

// TreeView renders a keyboard & mouse navigable hierarchical tree with expand/collapse state.
func TreeView(props TreeViewProps) matrix.Node {
	return matrix.FC(treeViewComponent, props)
}

func treeViewComponent(c *matrix.Ctx, p TreeViewProps) matrix.Node {
	th := matrix.UseTheme(c)
	// The VirtualList below is the focusable element and registers p.FocusID (or an id of its
	// own); registering it here as well would only subscribe the tree to every focus move and
	// re-flatten all of it each time.
	expanded, setExpanded := matrix.UseStateFunc(c, map[string]bool{})

	// Auto-expand the top level on initial mount (merged with any ancestors already expanded to
	// reveal the initial SelectedID).
	matrix.UseEffect(c, func() matrix.Cleanup {
		if len(p.Items) > 0 {
			setExpanded(func(prev map[string]bool) map[string]bool {
				m := make(map[string]bool, len(p.Items)+len(prev))
				for k, v := range prev {
					m[k] = v
				}
				for _, it := range p.Items {
					if len(it.Children) > 0 {
						m[it.ID] = true
					}
				}
				return m
			})
		}
		return nil
	}, matrix.OnMount)

	var flat []flatTreeRow
	var walk func(items []TreeItem, depth int)
	walk = func(items []TreeItem, depth int) {
		for _, it := range items {
			hasCh := len(it.Children) > 0
			exp := expanded[it.ID]
			flat = append(flat, flatTreeRow{item: it, depth: depth, hasChild: hasCh, expanded: exp})
			if hasCh && exp {
				walk(it.Children, depth+1)
			}
		}
	}
	walk(p.Items, 0)

	// No SelectedID puts the cursor on the first row; a SelectedID that is not a visible row
	// selects nothing (-1) instead of silently highlighting and activating row 0.
	selIdx := 0
	if p.SelectedID != "" {
		selIdx = -1
		for i, r := range flat {
			if r.item.ID == p.SelectedID {
				selIdx = i
				break
			}
		}
	}

	// A controlled selection that lands inside collapsed nodes reveals it by expanding its
	// ancestors (only when SelectedID changes, so user collapses are never fought).
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		if p.SelectedID == "" || selIdx >= 0 {
			return nil
		}
		if path, ok := treePathTo(p.Items, p.SelectedID, nil); ok && len(path) > 0 {
			setExpanded(func(prev map[string]bool) map[string]bool {
				next := make(map[string]bool, len(prev)+len(path))
				for k, v := range prev {
					next[k] = v
				}
				for _, id := range path {
					next[id] = true
				}
				return next
			})
		}
		return nil
	}, p.SelectedID)

	toggleExpand := func(id string) {
		setExpanded(func(prev map[string]bool) map[string]bool {
			next := make(map[string]bool, len(prev)+1)
			for k, v := range prev {
				next[k] = v
			}
			next[id] = !next[id]
			return next
		})
	}

	return VirtualList(VirtualListProps{
		ItemCount:  len(flat),
		Selected:   selIdx,
		FocusID:    p.FocusID,
		TestID:     p.TestID,
		ShowScroll: true,
		Style:      p.Style,
		OnSelect: func(idx int) {
			if idx >= 0 && idx < len(flat) && p.OnSelect != nil {
				p.OnSelect(flat[idx].item)
			}
		},
		OnActivate: func(idx int) {
			if idx >= 0 && idx < len(flat) {
				if flat[idx].hasChild {
					toggleExpand(flat[idx].item.ID)
				}
				if p.OnSelect != nil {
					p.OnSelect(flat[idx].item)
				}
			}
		},
		RenderRow: func(index int, selected bool) matrix.Node {
			r := flat[index]
			indent := strings.Repeat("  ", r.depth)
			chevron := "  "
			if r.hasChild {
				if r.expanded {
					chevron = "▾ "
				} else {
					chevron = "▸ "
				}
			}
			icon := r.item.Icon
			if icon != "" {
				icon += " "
			}
			bg := style.NoColor
			fg := th.TextPrimary
			if selected {
				bg = th.SelectionBG
				fg = th.SelectionFG
			}
			return matrix.Row(
				matrix.HostProps{
					Style: style.Style{BG: bg, Height: style.Cells(1), Padding: style.PadXY(1, 0), JustifyContent: style.JustifySpaceBetween},
					Handlers: matrix.EventHandlers{
						OnClick: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							if r.hasChild {
								toggleExpand(r.item.ID)
							}
							if p.OnSelect != nil {
								p.OnSelect(r.item)
							}
						},
					},
				},
				matrix.Text(indent+chevron+icon+r.item.Label, style.Style{FG: fg, TextWrap: style.WrapTruncate}),
				func() matrix.Node {
					if r.item.Meta == "" {
						return nil
					}
					return matrix.Text(r.item.Meta, style.Style{FG: th.TextMuted, NoShrink: true})
				}(),
			)
		},
	})
}

// treePathTo returns the IDs of the ancestors of id (root first).
func treePathTo(items []TreeItem, id string, path []string) ([]string, bool) {
	for _, it := range items {
		if it.ID == id {
			return path, true
		}
		if len(it.Children) > 0 {
			if p, ok := treePathTo(it.Children, id, append(path, it.ID)); ok {
				return p, true
			}
		}
	}
	return nil, false
}
