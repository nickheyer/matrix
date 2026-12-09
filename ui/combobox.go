package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// ComboboxOption defines one filterable item in a Combobox.
type ComboboxOption struct {
	Value       string
	Label       string
	Description string
	Disabled    bool
}

// ComboboxProps configures a searchable single- or multi-select Combobox with an anchor-positioned dropdown.
type ComboboxProps struct {
	Options       []ComboboxOption
	Value         string   // Active value in single-select mode
	Values        []string // Active values in multi-select mode
	Multi         bool
	Placeholder   string
	AllowCustom   bool // Allow submitting typed text that does not match an option
	MaxVisible    int  // Max visible rows in dropdown (default 8)
	FocusID       string
	AutoFocus     bool
	TestID        string
	Style         style.Style
	OnChange      func(value string)
	OnChangeMulti func(values []string)
}

// Combobox renders a type-to-filter autocomplete selector with fuzzy matching, single/multi-select,
// keyboard navigation, scrollbar, and viewport-clamped Portal dropdown.
func Combobox(props ComboboxProps) matrix.Node {
	return matrix.FC(comboboxComponent, props)
}

type scoredComboOpt struct {
	opt   ComboboxOption
	score int
}

func comboboxComponent(c *matrix.Ctx, p ComboboxProps) matrix.Node {
	th := matrix.UseTheme(c)
	win := matrix.UseWindowSize(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID, AutoFocus: p.AutoFocus})

	open, setOpen := matrix.UseState(c, false)
	query, setQuery := matrix.UseState(c, "")
	lw, setWin := matrix.UseStateFunc(c, listWindow{})
	idx, scrollTop := lw.sel, lw.top
	setIdx := func(i int) { setWin(func(w listWindow) listWindow { w.sel = i; return w }) }
	setScrollTop := func(t int) { setWin(func(w listWindow) listWindow { w.top = t; return w }) }
	onMeasure, anchor := matrix.UseMeasure(c)

	// Collapse when keyboard focus leaves the combobox (Tab / programmatic focus moves), like a
	// WAI-ARIA combobox; clicks inside the dropdown never move focus.
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		if !focus.Focused && open {
			setOpen(false)
			setQuery("")
		}
		return nil
	}, focus.Focused)

	maxVisible := p.MaxVisible
	if maxVisible <= 0 {
		maxVisible = 8
	}

	selectedSet := make(map[string]bool, len(p.Values)+1)
	if p.Multi {
		for _, v := range p.Values {
			selectedSet[v] = true
		}
	} else if p.Value != "" {
		selectedSet[p.Value] = true
	}

	filtered := matrix.UseMemo(c, func() []ComboboxOption {
		q := strings.TrimSpace(strings.ToLower(query))
		if q == "" {
			return p.Options
		}
		var scored []scoredComboOpt
		for _, opt := range p.Options {
			hay := strings.ToLower(opt.Label + " " + opt.Value + " " + opt.Description)
			if sc, ok := fuzzyScore(hay, q); ok {
				scored = append(scored, scoredComboOpt{opt: opt, score: sc})
			}
		}
		slices.SortFunc(scored, func(a, b scoredComboOpt) int {
			return b.score - a.score
		})
		out := make([]ComboboxOption, len(scored))
		for i, s := range scored {
			out[i] = s.opt
		}
		return out
	}, query, sliceIdentity(p.Options), len(p.Options))

	visibleCount := min(maxVisible, len(filtered))
	maxScroll := max(0, len(filtered)-maxVisible)
	if idx >= len(filtered) {
		idx = max(0, len(filtered)-1)
	}
	if scrollTop > maxScroll {
		scrollTop = maxScroll
	}
	if scrollTop < 0 {
		scrollTop = 0
	}

	// Relative highlight moves compose functionally (several wheel notches / key repeats can be
	// handled before the next render).
	moveBy := func(delta int) {
		if len(filtered) == 0 {
			return
		}
		n := len(filtered)
		setWin(func(w listWindow) listWindow { return w.moveBy(delta, n, visibleCount) })
	}

	toggleMulti := func(val string) {
		next := make([]string, 0, len(p.Values)+1)
		found := false
		for _, existing := range p.Values {
			if existing == val {
				found = true
				continue
			}
			next = append(next, existing)
		}
		if !found {
			next = append(next, val)
		}
		if p.OnChangeMulti != nil {
			p.OnChangeMulti(next)
		}
	}

	selectOption := func(opt ComboboxOption) {
		if opt.Disabled {
			return
		}
		if p.Multi {
			toggleMulti(opt.Value)
			setQuery("")
			setIdx(0)
			setScrollTop(0)
		} else {
			if p.OnChange != nil {
				p.OnChange(opt.Value)
			}
			setQuery("")
			setOpen(false)
		}
	}

	commitCurrent := func() {
		if idx >= 0 && idx < len(filtered) {
			selectOption(filtered[idx])
			return
		}
		if p.AllowCustom && strings.TrimSpace(query) != "" {
			custom := strings.TrimSpace(query)
			if p.Multi {
				toggleMulti(custom)
				setQuery("")
			} else {
				if p.OnChange != nil {
					p.OnChange(custom)
				}
				setQuery("")
				setOpen(false)
			}
		}
	}

	handleKey := func(ev *matrix.SyntheticKeyEvent) {
		switch {
		case ev.Key == term.KeyEscape:
			if open {
				ev.StopPropagation()
				setOpen(false)
				setQuery("")
			}
		case ev.Key == term.KeyDown:
			ev.StopPropagation()
			if !open {
				setOpen(true)
				setIdx(0)
				setScrollTop(0)
			} else {
				moveBy(1)
			}
		case ev.Key == term.KeyUp:
			ev.StopPropagation()
			if !open {
				setOpen(true)
			} else {
				moveBy(-1)
			}
		case ev.Key == term.KeyPageDown && open:
			ev.StopPropagation()
			moveBy(maxVisible)
		case ev.Key == term.KeyPageUp && open:
			ev.StopPropagation()
			moveBy(-maxVisible)
		case ev.Key == term.KeyEnter:
			ev.StopPropagation()
			if !open {
				setOpen(true)
			} else {
				commitCurrent()
			}
		case ev.Key == term.KeyBackspace:
			ev.StopPropagation()
			if query != "" {
				segs := segmentClusters(query)
				setQuery(query[:segs.off[segs.count()-1]])
				setIdx(0)
				setScrollTop(0)
			} else if p.Multi && len(p.Values) > 0 && p.OnChangeMulti != nil {
				p.OnChangeMulti(append([]string{}, p.Values[:len(p.Values)-1]...))
			}
		case ev.Key == term.KeySpace && ev.Mod == term.ModNone:
			ev.StopPropagation()
			if !open {
				setOpen(true)
			} else {
				setQuery(query + " ")
				setIdx(0)
				setScrollTop(0)
			}
		case ev.Key == term.KeyRune && !ev.Mod.Has(term.ModCtrl) && !ev.Mod.Has(term.ModAlt):
			ev.StopPropagation()
			if !open {
				setOpen(true)
			}
			setQuery(query + string(ev.Rune))
			setIdx(0)
			setScrollTop(0)
		}
	}

	// Build display string for trigger box.
	displayText := ""
	displayFG := th.TextPrimary
	if query != "" {
		displayText = query
	} else if p.Multi {
		if len(p.Values) == 0 {
			displayText = p.Placeholder
			displayFG = th.TextMuted
		} else {
			labels := make([]string, 0, len(p.Values))
			for _, v := range p.Values {
				lbl := v
				for _, opt := range p.Options {
					if opt.Value == v {
						lbl = opt.Label
						break
					}
				}
				labels = append(labels, "["+lbl+"]")
			}
			displayText = strings.Join(labels, " ")
		}
	} else {
		if p.Value == "" {
			displayText = p.Placeholder
			displayFG = th.TextMuted
		} else {
			displayText = p.Value
			for _, opt := range p.Options {
				if opt.Value == p.Value {
					displayText = opt.Label
					break
				}
			}
		}
	}
	if displayText == "" {
		displayText = "Select..."
		displayFG = th.TextMuted
	}

	st := p.Style
	if !st.BG.IsSet() {
		st.BG = th.SurfaceElevated
	}
	if st.Border == style.BorderNone {
		st.Border = th.BorderPreset
	}
	if focus.Focused || open {
		st.BorderColor = th.BorderFocused
	} else if !st.BorderColor.IsSet() {
		st.BorderColor = th.Border
	}
	if st.Height.IsAuto() {
		st.Height = style.Cells(3)
	}
	st.FlexDirection = style.Row
	st.Padding = style.PadXY(1, 0)
	st.JustifyContent = style.JustifySpaceBetween
	st.NoShrink = true

	// Show the tail of a query longer than the field (like a scrolled text input) so the caret
	// stays inside the trigger, right after the last typed character.
	caretX := term.StringWidth(query)
	if query != "" && anchor.W > 0 {
		availW := max(1, anchor.W-st.BorderInsets().Horizontal()-st.Padding.Horizontal()-1) // minus caret glyph
		segs := segmentClusters(query)
		n := segs.count()
		start := 0
		for start < n && segs.col[n]-segs.col[start] > availW-1 {
			start++
		}
		displayText = query[segs.off[start]:]
		caretX = segs.col[n] - segs.col[start]
	}

	var cursorReq matrix.CursorRequest
	if focus.Focused && open {
		cursorReq = matrix.CursorRequest{
			Active: true,
			X:      caretX,
			Y:      0,
			Shape:  term.CursorBar,
		}
	}

	caret := "▾"
	if open {
		caret = "▴"
	}

	trigger := matrix.Row(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: true,
			TestID:    p.TestID,
			Style:     st,
			Cursor:    cursorReq,
			OnLayout:  onMeasure,
			Handlers: matrix.EventHandlers{
				OnKeyDown: handleKey,
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					focus.Focus()
					setOpen(!open)
				},
			},
		},
		matrix.Text(displayText, style.Style{FG: displayFG, FlexGrow: 1, TextWrap: style.WrapTruncate}),
		matrix.Text(caret, style.Style{FG: th.Accent, TextWrap: style.WrapNone, NoShrink: true}),
	)

	if !open {
		return matrix.Fragment(trigger, nil)
	}

	endIdx := min(len(filtered), scrollTop+maxVisible)
	rows := make([]matrix.Node, 0, max(1, endIdx-scrollTop))
	for i := scrollTop; i < endIdx; i++ {
		optIdx := i
		opt := filtered[optIdx]
		isSelected := selectedSet[opt.Value]
		isHighlighted := optIdx == idx

		bg := style.NoColor
		fg := th.TextPrimary
		descFG := th.TextMuted
		attrs := style.AttrNone
		if opt.Disabled {
			fg = th.TextMuted
			attrs = style.AttrDim
		} else if isHighlighted {
			bg = th.SelectionBG
			fg = th.SelectionFG
			descFG = th.SelectionFG
			attrs = style.AttrBold
		} else if isSelected {
			fg = th.Accent
		}

		marker := "  "
		if p.Multi {
			if isSelected {
				marker = "[✓] "
			} else {
				marker = "[ ] "
			}
		} else if isSelected {
			marker = "✓ "
		}

		rows = append(rows, matrix.Row(
			matrix.HostProps{
				Style: style.Style{
					BG:             bg,
					Height:         style.Cells(1),
					Padding:        style.PadXY(1, 0),
					JustifyContent: style.JustifySpaceBetween,
					NoShrink:       true,
				},
				Handlers: matrix.EventHandlers{
					// Highlight follows real pointer motion only: an enter caused by the list
					// scrolling under a still pointer (wheel) must not fight the wheel.
					OnMouseMove: func(_ *matrix.SyntheticMouseEvent) {
						if !opt.Disabled && idx != optIdx {
							setIdx(optIdx)
						}
					},
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if ev.Button == term.MouseLeft {
							selectOption(opt)
						}
					},
				},
			},
			matrix.Row(
				matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}},
				matrix.Text(marker, style.Style{FG: fg, TextWrap: style.WrapNone, NoShrink: true}),
				matrix.Text(opt.Label, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapTruncate}),
			),
			func() matrix.Node {
				if opt.Description == "" {
					return nil
				}
				return matrix.Text(opt.Description, style.Style{FG: descFG, TextWrap: style.WrapNone, NoShrink: true})
			}(),
		).WithKey(fmt.Sprintf("cb-%d-%s", optIdx, opt.Value)))
	}
	if len(rows) == 0 {
		msg := " No matches"
		if p.AllowCustom && strings.TrimSpace(query) != "" {
			msg = fmt.Sprintf(" Press Enter to use %q", strings.TrimSpace(query))
		}
		rows = append(rows, matrix.Text(msg, style.Style{FG: th.TextMuted, Height: style.Cells(1)}))
	}

	var sb matrix.Node
	if len(filtered) > maxVisible {
		sb = Scrollbar(ScrollbarProps{
			Offset:   scrollTop,
			Visible:  maxVisible,
			Total:    len(filtered),
			Focused:  true,
			OnScroll: setScrollTop,
		})
	}

	dropW := max(24, anchor.W)
	dropW = min(dropW, max(20, win.W-2))
	listH := max(1, len(rows))
	dropH := min(listH+2, max(3, win.H-2))
	x, y := computeAnchoredPosition(anchor, dropW, dropH, win.W, win.H, PlacementBottomStart, 0)

	dropdown := matrix.Portal(
		matrix.PortalProps{ZIndex: 650},
		// Subscribed only while open so a dropdown inside another overlay gets Escape first.
		overlayKeys(func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyEscape {
				ev.StopPropagation()
				setOpen(false)
				setQuery("")
			}
		}),
		matrix.Box(
			matrix.HostProps{
				Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)},
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(_ *matrix.SyntheticMouseEvent) {
						setOpen(false)
						setQuery("")
					},
				},
			},
			matrix.Box(
				matrix.HostProps{
					TestID: p.TestID + "-dropdown",
					Style: style.Style{
						Position:    style.PositionAbsolute,
						Left:        style.IntPtr(x),
						Top:         style.IntPtr(y),
						Width:       style.Cells(dropW),
						Height:      style.Cells(dropH),
						BG:          th.SurfaceOverlay,
						Border:      th.BorderPreset,
						BorderColor: th.BorderFocused,
						Shadow:      true,
						ShadowColor: th.Shadow,
						Overflow:    style.OverflowHidden,
						Layer:       true,
					},
					Handlers: matrix.EventHandlers{
						OnMouseDown: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
						OnWheel: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							switch ev.Action {
							case term.MouseWheelUp:
								moveBy(-1)
							case term.MouseWheelDown:
								moveBy(1)
							}
						},
					},
				},
				matrix.Row(
					matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}},
					matrix.Col(matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}}, rows...),
					sb,
				),
			),
		),
	)

	return matrix.Fragment(trigger, dropdown)
}

// sliceIdentity returns a comparable identity for s's backing array, so memoized derivations
// recompute whenever the caller passes a different slice (React referential-equality deps),
// not only when its length changes.
func sliceIdentity[T any](s []T) *T {
	if len(s) == 0 {
		return nil
	}
	return &s[0]
}
