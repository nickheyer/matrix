package ui

import (
	"fmt"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// TabItem defines one tab in a Tabs strip.
type TabItem struct {
	ID    string
	Label string
	Badge string
}

// TabsProps configures an interactive horizontal tab bar.
type TabsProps struct {
	Items    []TabItem
	ActiveID string
	OnChange func(id string)
}

// Tabs renders a sleek modern tab strip with active accent underline and click support.
func Tabs(props TabsProps) matrix.Node {
	return matrix.FC(tabsComponent, props)
}

func tabsComponent(c *matrix.Ctx, p TabsProps) matrix.Node {
	th := matrix.UseTheme(c)
	nodes := make([]matrix.Node, 0, len(p.Items))
	for _, item := range p.Items {
		it := item
		active := it.ID == p.ActiveID
		fg := th.TextSecondary
		bg := style.NoColor
		attrs := style.AttrNone
		indicator := " "
		indColor := th.BorderSubtle
		if active {
			fg = th.Accent
			bg = th.SurfaceElevated
			attrs = style.AttrBold
			indicator = "━"
			indColor = th.Accent
		}
		label := it.Label
		if it.Badge != "" {
			label += " (" + it.Badge + ")"
		}
		indLine := strings.Repeat(indicator, max(1, term.StringWidth(label)+2))

		nodes = append(nodes, matrix.Col(
			matrix.HostProps{
				Style: style.Style{BG: bg, NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if p.OnChange != nil {
							p.OnChange(it.ID)
						}
					},
				},
			},
			matrix.Box(
				matrix.HostProps{Style: style.Style{Padding: style.PadXY(1, 0), Height: style.Cells(1)}},
				matrix.Text(label, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapNone, NoShrink: true}),
			),
			matrix.Text(indLine, style.Style{FG: indColor, Height: style.Cells(1), TextWrap: style.WrapNone, NoShrink: true}),
		).WithKey("tab-"+it.ID))
	}
	return matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				Height:   style.Cells(2),
				Gap:      1,
				BG:       th.Surface,
				NoShrink: true,
			},
		},
		nodes...,
	)
}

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
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	expanded, setExpanded := matrix.UseState(c, map[string]bool{})

	// Auto-expand top level on initial mount if nothing expanded yet.
	matrix.UseEffect(c, func() matrix.Cleanup {
		if len(expanded) == 0 && len(p.Items) > 0 {
			m := make(map[string]bool, len(p.Items))
			for _, it := range p.Items {
				if len(it.Children) > 0 {
					m[it.ID] = true
				}
			}
			setExpanded(m)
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

	selIdx := 0
	for i, r := range flat {
		if r.item.ID == p.SelectedID {
			selIdx = i
			break
		}
	}

	toggleExpand := func(id string) {
		next := make(map[string]bool, len(expanded)+1)
		for k, v := range expanded {
			next[k] = v
		}
		next[id] = !next[id]
		setExpanded(next)
	}

	return VirtualList(VirtualListProps{
		ItemCount:  len(flat),
		Selected:   selIdx,
		FocusID:    focus.ID,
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

// SplitPaneProps configures a mouse-draggable horizontal or vertical split container.
type SplitPaneProps struct {
	Direction     style.FlexDirection // style.Row (left/right) or style.Column (top/bottom)
	InitialRatio  float64             // 0.1 .. 0.9 (default 0.35)
	Ratio         float64             // Optional controlled ratio (0 < Ratio < 1)
	OnRatioChange func(float64)       // Optional callback fired when divider moves
	MinRatio      float64
	MaxRatio      float64
	First         matrix.Node
	Second        matrix.Node
	Style         style.Style
}

// SplitPane renders two panes separated by a mouse-draggable divider bar.
func SplitPane(props SplitPaneProps) matrix.Node {
	return matrix.FC(splitPaneComponent, props)
}

func splitPaneComponent(c *matrix.Ctx, p SplitPaneProps) matrix.Node {
	th := matrix.UseTheme(c)
	initR := p.InitialRatio
	if initR <= 0 || initR >= 1 {
		initR = 0.35
	}
	minR := p.MinRatio
	if minR <= 0 {
		minR = 0.15
	}
	maxR := p.MaxRatio
	if maxR <= 0 || maxR >= 1 {
		maxR = 0.85
	}

	ratio, setRatio := matrix.UseState(c, initR)
	dragging, setDragging := matrix.UseState(c, false)
	draggingRef := matrix.UseRef(c, false)
	type splitDragPos struct {
		extent int
		cell   int
	}
	lastPosRef := matrix.UseRef(c, splitDragPos{extent: -1, cell: -1})
	rectRef := matrix.UseRef(c, term.Rect{})
	onMeasure := func(r term.Rect) {
		rectRef.Current = r
	}

	isRow := p.Direction == style.Row || p.Direction == style.RowReverse
	if !isRow && p.Direction != style.Column && p.Direction != style.ColumnReverse {
		isRow = true
	}

	curRatio := ratio
	if p.Ratio > 0 && p.Ratio < 1 {
		curRatio = max(minR, min(maxR, p.Ratio))
	}

	updateFromPos := func(mx, my int) {
		rect := rectRef.Current
		var extent, rel int
		if isRow && rect.W > 2 {
			extent = rect.W
			rel = mx - rect.X
		} else if !isRow && rect.H > 2 {
			extent = rect.H
			rel = my - rect.Y
		} else {
			return
		}
		r := max(minR, min(maxR, float64(rel)/float64(extent)))
		cell := int(r*float64(extent) + 0.5)
		if lastPosRef.Current.extent == extent && lastPosRef.Current.cell == cell {
			return
		}
		lastPosRef.Current = splitDragPos{extent: extent, cell: cell}
		setRatio(r)
		if p.OnRatioChange != nil {
			p.OnRatioChange(r)
		}
	}

	firstPct := curRatio * 100.0
	var firstStyle, secondStyle, divStyle style.Style
	divChar := '│'
	if isRow {
		firstStyle = style.Style{Width: style.Pct(firstPct), NoShrink: true, Overflow: style.OverflowHidden}
		secondStyle = style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Overflow: style.OverflowHidden}
		divStyle = style.Style{Width: style.Cells(1), NoShrink: true}
	} else {
		divChar = '─'
		firstStyle = style.Style{Height: style.Pct(firstPct), NoShrink: true, Overflow: style.OverflowHidden}
		secondStyle = style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Overflow: style.OverflowHidden}
		divStyle = style.Style{Height: style.Cells(1), NoShrink: true}
	}

	divColor := th.Border
	if dragging {
		divColor = th.Accent
	}

	divider := matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		for y := r.Y; y < r.Y+r.H; y++ {
			for x := r.X; x < r.X+r.W; x++ {
				buf.SetCell(x, y, term.Cell{Rune: divChar, Width: 1, FG: divColor})
			}
		}
	}, matrix.HostProps{
		Style:  divStyle,
		TestID: "split-divider",
		Handlers: matrix.EventHandlers{
			OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
				ev.StopPropagation()
				draggingRef.Current = true
				rect := rectRef.Current
				extent := rect.H
				if isRow {
					extent = rect.W
				}
				lastPosRef.Current = splitDragPos{extent: extent, cell: int(curRatio*float64(extent) + 0.5)}
				setDragging(true)
			},
			OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
				if draggingRef.Current && ev.Action == term.MouseDrag {
					ev.StopPropagation()
					updateFromPos(ev.X, ev.Y)
				}
			},
			OnMouseUp: func(_ *matrix.SyntheticMouseEvent) {
				draggingRef.Current = false
				setDragging(false)
			},
		},
	})

	st := p.Style
	if isRow {
		st.FlexDirection = style.Row
	} else {
		st.FlexDirection = style.Column
	}
	st.Overflow = style.OverflowHidden

	return matrix.Box(
		matrix.HostProps{
			Style:    st,
			OnLayout: onMeasure,
			Handlers: matrix.EventHandlers{
				OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
					if draggingRef.Current && ev.Action == term.MouseDrag {
						updateFromPos(ev.X, ev.Y)
					}
				},
				OnMouseUp: func(_ *matrix.SyntheticMouseEvent) {
					if draggingRef.Current {
						draggingRef.Current = false
						setDragging(false)
					}
				},
			},
		},
		matrix.Box(matrix.HostProps{Style: firstStyle}, p.First),
		divider,
		matrix.Box(matrix.HostProps{Style: secondStyle}, p.Second),
	)
}

// ScrollViewProps configures a clipped, wheel- and keyboard-scrollable container.
type ScrollViewProps struct {
	FocusID string
	Style   style.Style
}

type scrollViewComponentProps struct {
	props    ScrollViewProps
	children []matrix.Node
}

// ScrollView wraps arbitrary children in a clipped scrollable viewport with an interactive scrollbar.
func ScrollView(props ScrollViewProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(scrollViewComponent, scrollViewComponentProps{props: props, children: children})
}

func scrollViewComponent(c *matrix.Ctx, sp scrollViewComponentProps) matrix.Node {
	p := sp.props
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	scrollY, setScrollY := matrix.UseState(c, 0)
	onViewMeasure, viewRect := matrix.UseMeasure(c)
	onContentMeasure, contentRect := matrix.UseMeasure(c)

	insetH := p.Style.BorderInsets().Vertical() + p.Style.Padding.Vertical()
	viewH := max(1, viewRect.H-insetH)
	totalH := max(viewH, contentRect.H)
	maxScroll := max(0, totalH-viewH)
	if scrollY > maxScroll {
		scrollY = maxScroll
	}

	st := p.Style
	st.FlexDirection = style.Row
	st.Overflow = style.OverflowHidden
	if focus.Focused && st.Border != style.BorderNone {
		st.BorderColor = th.BorderFocused
	}

	var scrollbar matrix.Node
	if totalH > viewH {
		scrollbar = Scrollbar(ScrollbarProps{
			Offset:   scrollY,
			Visible:  viewH,
			Total:    totalH,
			Focused:  focus.Focused,
			OnScroll: setScrollY,
		})
	}

	return matrix.Box(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: true,
			Style:     st,
			OnLayout:  onViewMeasure,
			Handlers: matrix.EventHandlers{
				OnWheel: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					switch ev.Action {
					case term.MouseWheelUp:
						setScrollY(max(0, scrollY-3))
					case term.MouseWheelDown:
						setScrollY(min(maxScroll, scrollY+3))
					}
				},
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					switch ev.Key {
					case term.KeyUp:
						ev.StopPropagation()
						setScrollY(max(0, scrollY-1))
					case term.KeyDown:
						ev.StopPropagation()
						setScrollY(min(maxScroll, scrollY+1))
					case term.KeyPageUp:
						ev.StopPropagation()
						setScrollY(max(0, scrollY-viewH))
					case term.KeyPageDown:
						ev.StopPropagation()
						setScrollY(min(maxScroll, scrollY+viewH))
					case term.KeyHome:
						ev.StopPropagation()
						setScrollY(0)
					case term.KeyEnd:
						ev.StopPropagation()
						setScrollY(maxScroll)
					}
				},
			},
		},
		matrix.Box(
			matrix.HostProps{
				ScrollY: scrollY,
				Style:   style.Style{FlexGrow: 1, Overflow: style.OverflowScroll},
			},
			matrix.Col(
				matrix.HostProps{
					OnLayout: onContentMeasure,
					Style:    style.Style{NoShrink: true},
				},
				sp.children...,
			),
		),
		scrollbar,
	)
}

// SelectOption defines one choice in a Select dropdown.
type SelectOption struct {
	Value string
	Label string
}

// SelectProps configures a compact dropdown selector powered by a Portal.
type SelectProps struct {
	Options  []SelectOption
	Value    string
	FocusID  string
	TestID   string
	OnChange func(value string)
}

// Select renders a clean dropdown button that opens a floating Portal menu.
// Opening pre-highlights the current Value; supports Up/Down/Enter/Esc, mouse wheel
// scrolling to move selection, and pointer hover/click.
func Select(props SelectProps) matrix.Node {
	return matrix.FC(selectComponent, props)
}

func selectComponent(c *matrix.Ctx, p SelectProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	open, setOpen := matrix.UseState(c, false)
	idx, setIdx := matrix.UseState(c, 0)
	scrollTop, setScrollTop := matrix.UseState(c, 0)

	const maxVisible = 10

	selectedOptionIdx := 0
	currentLabel := p.Value
	for i, opt := range p.Options {
		if opt.Value == p.Value {
			currentLabel = opt.Label
			selectedOptionIdx = i
			break
		}
	}

	visibleCount := min(maxVisible, len(p.Options))
	maxScroll := max(0, len(p.Options)-maxVisible)
	if idx >= len(p.Options) {
		idx = max(0, len(p.Options)-1)
	}
	if scrollTop > maxScroll {
		scrollTop = maxScroll
	}
	if scrollTop < 0 {
		scrollTop = 0
	}

	syncScrollForIdx := func(nextIdx int) {
		if nextIdx < scrollTop {
			setScrollTop(nextIdx)
		} else if visibleCount > 0 && nextIdx >= scrollTop+visibleCount {
			setScrollTop(nextIdx - visibleCount + 1)
		}
	}

	moveIdx := func(next int) {
		if len(p.Options) == 0 {
			return
		}
		next = max(0, min(len(p.Options)-1, next))
		setIdx(next)
		syncScrollForIdx(next)
	}

	openMenu := func() {
		startIdx := selectedOptionIdx
		setIdx(startIdx)
		if startIdx >= maxVisible {
			setScrollTop(min(maxScroll, startIdx-maxVisible+1))
		} else {
			setScrollTop(0)
		}
		setOpen(true)
	}

	commitIdx := func(targetIdx int) {
		if targetIdx >= 0 && targetIdx < len(p.Options) && p.OnChange != nil {
			p.OnChange(p.Options[targetIdx].Value)
		}
		setOpen(false)
	}

	// Capture navigation keys globally while the dropdown Portal is open so keyboard + wheel
	// selection + Enter work seamlessly regardless of how the dropdown was opened.
	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		if !open {
			return
		}
		switch ev.Key {
		case term.KeyEscape:
			ev.StopPropagation()
			setOpen(false)
		case term.KeyUp:
			ev.StopPropagation()
			moveIdx(idx - 1)
		case term.KeyDown:
			ev.StopPropagation()
			moveIdx(idx + 1)
		case term.KeyPageUp:
			ev.StopPropagation()
			moveIdx(idx - maxVisible)
		case term.KeyPageDown:
			ev.StopPropagation()
			moveIdx(idx + maxVisible)
		case term.KeyHome:
			ev.StopPropagation()
			moveIdx(0)
		case term.KeyEnd:
			ev.StopPropagation()
			moveIdx(len(p.Options) - 1)
		case term.KeyEnter, term.KeySpace:
			ev.StopPropagation()
			commitIdx(idx)
		}
	})

	var popup matrix.Node
	if open {
		endIdx := min(len(p.Options), scrollTop+maxVisible)
		items := make([]matrix.Node, 0, max(0, endIdx-scrollTop))
		for i := scrollTop; i < endIdx; i++ {
			optIdx := i
			o := p.Options[optIdx]
			isCurrent := o.Value == p.Value
			isHighlighted := optIdx == idx
			bg := style.NoColor
			fg := th.TextPrimary
			attrs := style.AttrNone
			if isHighlighted {
				bg = th.SelectionBG
				fg = th.SelectionFG
				attrs = style.AttrBold
			} else if isCurrent {
				fg = th.Accent
			}
			marker := "  "
			if isCurrent {
				marker = "✓ "
			}
			items = append(items, matrix.Row(
				matrix.HostProps{
					Style: style.Style{BG: bg, Height: style.Cells(1), Padding: style.PadXY(1, 0), NoShrink: true},
					Handlers: matrix.EventHandlers{
						OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) {
							if idx != optIdx {
								setIdx(optIdx)
							}
						},
						OnMouseMove: func(_ *matrix.SyntheticMouseEvent) {
							if idx != optIdx {
								setIdx(optIdx)
							}
						},
						OnClick: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							commitIdx(optIdx)
						},
					},
				},
				matrix.Text(marker, style.Style{FG: func() style.Color {
					if isHighlighted {
						return th.SelectionFG
					}
					return th.Accent
				}(), TextWrap: style.WrapNone, NoShrink: true}),
				matrix.Text(o.Label, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapTruncate}),
			).WithKey(fmt.Sprintf("sel-%d", optIdx)))
		}
		var sb matrix.Node
		if len(p.Options) > maxVisible {
			sb = Scrollbar(ScrollbarProps{
				Offset:   scrollTop,
				Visible:  maxVisible,
				Total:    len(p.Options),
				Focused:  true,
				OnScroll: setScrollTop,
			})
		}
		popup = matrix.Portal(
			matrix.PortalProps{ZIndex: 400, FocusTrap: true},
			matrix.Box(
				matrix.HostProps{
					Style: style.Style{
						Width:          style.Pct(100),
						Height:         style.Pct(100),
						BG:             th.Backdrop,
						JustifyContent: style.JustifyCenter,
						AlignItems:     style.AlignCenter,
					},
					Handlers: matrix.EventHandlers{
						OnClick: func(_ *matrix.SyntheticMouseEvent) { setOpen(false) },
						OnWheel: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							switch ev.Action {
							case term.MouseWheelUp:
								moveIdx(idx - 1)
							case term.MouseWheelDown:
								moveIdx(idx + 1)
							}
						},
					},
				},
				matrix.Box(
					matrix.HostProps{
						TestID: "select-popup",
						Style: style.Style{
							Width:       style.Cells(40),
							BG:          th.SurfaceOverlay,
							Border:      th.BorderPreset,
							BorderColor: th.BorderFocused,
							BorderTitle: "Select Option",
							Shadow:      true,
							ShadowColor: th.Shadow,
							Padding:     style.PadXY(1, 1),
						},
						Handlers: matrix.EventHandlers{
							OnClick: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
							OnWheel: func(ev *matrix.SyntheticMouseEvent) {
								ev.StopPropagation()
								switch ev.Action {
								case term.MouseWheelUp:
									moveIdx(idx - 1)
								case term.MouseWheelDown:
									moveIdx(idx + 1)
								}
							},
						},
					},
					matrix.Row(
						matrix.HostProps{Style: style.Style{Height: style.Cells(max(1, visibleCount)), NoShrink: true}},
						matrix.Col(matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}}, items...),
						sb,
					),
				),
			),
		)
	}

	return matrix.Fragment(
		matrix.Row(
			matrix.HostProps{
				FocusID:   focus.ID,
				Focusable: true,
				TestID:    p.TestID,
				Style: style.Style{
					BG:     th.SurfaceElevated,
					Border: th.BorderPreset,
					BorderColor: func() style.Color {
						if focus.Focused {
							return th.BorderFocused
						}
						return th.Border
					}(),
					Padding:        style.PadXY(1, 0),
					Height:         style.Cells(3),
					JustifyContent: style.JustifySpaceBetween,
					NoShrink:       true,
				},
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if open {
							setOpen(false)
						} else {
							openMenu()
						}
					},
					OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
						if !open && (ev.Key == term.KeyEnter || ev.Key == term.KeySpace) {
							ev.StopPropagation()
							openMenu()
						}
					},
				},
			},
			matrix.Text(currentLabel, style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate}),
			matrix.Text("▾", style.Style{FG: th.Accent, TextWrap: style.WrapNone, NoShrink: true}),
		),
		popup,
	)
}
