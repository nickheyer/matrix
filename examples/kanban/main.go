package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

type card struct {
	ID       int
	Title    string
	Tag      string
	Priority ui.Variant
}

type column struct {
	ID    string
	Title string
	Cards []card
}

type cardDrag struct {
	active  bool
	moved   bool
	card    card
	fromCol int
	fromRow int
	startX  int
	startY  int
	grabX   int
	grabY   int
	cardW   int
	cardH   int
	curX    int
	curY    int
}

func initialColumns() []column {
	return []column{
		{
			ID:    "backlog",
			Title: "Backlog",
			Cards: []card{
				{ID: 1, Title: "CSS Grid track solver", Tag: "layout", Priority: ui.VariantInfo},
				{ID: 2, Title: "Kitty graphics protocol", Tag: "term", Priority: ui.VariantPrimary},
				{ID: 3, Title: "Piece-table rope editor", Tag: "ui", Priority: ui.VariantWarning},
			},
		},
		{
			ID:    "progress",
			Title: "In Progress",
			Cards: []card{
				{ID: 4, Title: "Declarative keymap chords", Tag: "keymap", Priority: ui.VariantPrimary},
				{ID: 5, Title: "Golden snapshot assertions", Tag: "testutil", Priority: ui.VariantSuccess},
			},
		},
		{
			ID:    "done",
			Title: "Done",
			Cards: []card{
				{ID: 6, Title: "Zero-alloc ANSI diffing", Tag: "term", Priority: ui.VariantSuccess},
				{ID: 7, Title: "Fiber concurrent lanes", Tag: "fiber", Priority: ui.VariantSuccess},
			},
		},
	}
}

type cardCtxMenu struct {
	open   bool
	x, y   int
	colIdx int
	rowIdx int
	card   card
}

func main() {
	strictFlag := flag.Bool("strict", false, "enable React StrictMode double-render & effect remount checks")
	sockFlag := flag.String("devtools-sock", "", "expose remote DevTools Pro Unix domain socket at this path")
	flag.Parse()

	opts := []matrix.Option{
		matrix.WithTitle("Matrix Kanban Board"),
		matrix.WithTheme(&style.TokyoNight),
	}
	if *strictFlag {
		opts = append(opts, matrix.WithStrictMode())
	}
	if *sockFlag != "" {
		opts = append(opts, devtools.WithUnixSocket(*sockFlag))
	} else {
		opts = append(opts, devtools.Option())
	}

	if err := matrix.RunWith(App, opts...); err != nil {
		fmt.Fprintf(os.Stderr, "matrix error: %v\n", err)
		os.Exit(1)
	}
}

// App renders a responsive, drag-and-drop modal Kanban board showcasing pointer-captured
// card dragging with live snap zones, host-aware keymap chords & command palette,
// HelpModal, and UseMediaQuery responsive columns.
func App(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	win := matrix.UseWindowSize(c)
	isCompact := matrix.UseMediaQuery(c, matrix.MediaQuery{MaxWidth: 96})

	cols, setCols := matrix.UseState(c, initialColumns())
	activeCol, setActiveCol := matrix.UseState(c, 0)
	selectedRow, setSelectedRow := matrix.UseState(c, 0)
	colScroll, setColScroll := matrix.UseStateFunc(c, [3]int{})
	nextID, setNextID := matrix.UseState(c, 8)
	drag, setDrag := matrix.UseState(c, cardDrag{})

	newModalOpen, setNewModalOpen := matrix.UseState(c, false)
	newTitle, setNewTitle := matrix.UseState(c, "")
	newTag, setNewTag := matrix.UseState(c, "task")
	viewMode, setViewMode := matrix.UseState(c, "board") // "board" or "table" (preserved via matrix.Activity)
	tableSel, setTableSel := matrix.UseState(c, 0)
	ctxMenu, setCtxMenu := matrix.UseState(c, cardCtxMenu{})
	paletteOpen, setPaletteOpen := matrix.UseState(c, false)
	helpOpen, setHelpOpen := matrix.UseState(c, false)
	toasts, setToasts := matrix.UseState(c, []ui.Toast{})

	onBoardMeasure, boardRect := matrix.UseMeasure(c)

	// Track live column & card bounding rects without triggering re-renders during layout.
	colRectsRef := matrix.UseRef(c, make([]term.Rect, 3))
	cardRectsRef := matrix.UseRef(c, map[int]term.Rect{})

	if activeCol >= len(cols) {
		activeCol = max(0, len(cols)-1)
	}
	curCards := cols[activeCol].Cards
	if selectedRow >= len(curCards) {
		selectedRow = max(0, len(curCards)-1)
	}

	const cardStride = 5 // 4-row card + 1-row gap
	colViewHeight := func() int {
		bh := boardRect.H
		if bh <= 0 {
			bh = max(4, win.H-2)
		}
		if isCompact {
			return max(1, bh-5) // 2-row Tabs + 1-row gap + 2-row panel border
		}
		return max(1, bh-2) // 2-row panel border
	}
	colContentHeight := func(cardCount int, hasDropBar bool) int {
		if cardCount <= 0 {
			if hasDropBar {
				return 1
			}
			return 1
		}
		h := cardCount*4 + (cardCount-1)*1
		if hasDropBar {
			h += 2 // 1-row drop bar + 1-row gap
		}
		return h
	}
	setScrollForCol := func(ci, next int, cardCount int, hasDropBar bool) {
		if ci < 0 || ci >= 3 {
			return
		}
		maxS := max(0, colContentHeight(cardCount, hasDropBar)-colViewHeight())
		clamped := max(0, min(maxS, next))
		setColScroll(func(prev [3]int) [3]int {
			if prev[ci] == clamped {
				return prev
			}
			prev[ci] = clamped
			return prev
		})
	}
	ensureVisible := func(ci, rowIdx, cardCount int) {
		if ci < 0 || ci >= 3 || cardCount <= 0 {
			return
		}
		vh := colViewHeight()
		cardTop := rowIdx * cardStride
		cardBot := cardTop + 4
		maxS := max(0, colContentHeight(cardCount, false)-vh)
		setColScroll(func(prev [3]int) [3]int {
			cur := min(prev[ci], maxS)
			next := cur
			if cardTop < cur {
				next = cardTop
			} else if cardBot > cur+vh {
				next = cardBot - vh
			}
			next = max(0, min(maxS, next))
			if next == prev[ci] {
				return prev
			}
			prev[ci] = next
			return prev
		})
	}

	toastTimerRef := matrix.UseRef(c, (matrix.Cleanup)(nil))
	matrix.UseEffect(c, func() matrix.Cleanup {
		return func() {
			if stop := toastTimerRef.Current; stop != nil {
				stop()
			}
		}
	}, matrix.OnMount)

	pushToast := func(title, msg string, v ui.Variant) {
		if stop := toastTimerRef.Current; stop != nil {
			stop()
		}
		id := fmt.Sprintf("t-%d-%s", nextID, title)
		setToasts([]ui.Toast{{
			ID:      id,
			Title:   title,
			Message: msg,
			Variant: v,
			OnDismiss: func() {
				setToasts(nil)
			},
		}})
		if s := c.Services(); s != nil && s.Clock() != nil {
			toastTimerRef.Current = s.Clock().AfterFunc(2500*time.Millisecond, func() {
				setToasts(nil)
			})
		}
	}

	cloneCols := func() []column {
		cp := make([]column, len(cols))
		for i, col := range cols {
			cardsCopy := make([]card, len(col.Cards))
			copy(cardsCopy, col.Cards)
			cp[i] = column{ID: col.ID, Title: col.Title, Cards: cardsCopy}
		}
		return cp
	}

	moveCardTo := func(fromCol, fromRow, toCol, toRow int) {
		if fromCol < 0 || fromCol >= len(cols) || toCol < 0 || toCol >= len(cols) {
			return
		}
		if fromRow < 0 || fromRow >= len(cols[fromCol].Cards) {
			return
		}
		cp := cloneCols()
		moved := cp[fromCol].Cards[fromRow]
		cp[fromCol].Cards = append(cp[fromCol].Cards[:fromRow], cp[fromCol].Cards[fromRow+1:]...)

		insertAt := toRow
		if fromCol == toCol && insertAt > fromRow {
			insertAt--
		}
		if insertAt < 0 {
			insertAt = 0
		}
		if insertAt > len(cp[toCol].Cards) {
			insertAt = len(cp[toCol].Cards)
		}

		dst := cp[toCol].Cards
		dst = append(dst, card{})
		copy(dst[insertAt+1:], dst[insertAt:])
		dst[insertAt] = moved
		cp[toCol].Cards = dst

		setCols(cp)
		setActiveCol(toCol)
		setSelectedRow(insertAt)
		ensureVisible(toCol, insertAt, len(cp[toCol].Cards))
		if fromCol != toCol {
			pushToast("Card Moved", fmt.Sprintf("%q → %s", moved.Title, cp[toCol].Title), ui.VariantSuccess)
		} else if fromRow != insertAt {
			pushToast("Card Reordered", moved.Title, ui.VariantInfo)
		}
	}

	moveCardDelta := func(deltaCol int) {
		targetCol := activeCol + deltaCol
		if targetCol < 0 || targetCol >= len(cols) || len(cols[activeCol].Cards) == 0 {
			return
		}
		moveCardTo(activeCol, selectedRow, targetCol, len(cols[targetCol].Cards))
	}

	deleteCardAt := func(ci, ri int) {
		if ci < 0 || ci >= len(cols) || ri < 0 || ri >= len(cols[ci].Cards) {
			return
		}
		cp := cloneCols()
		removed := cp[ci].Cards[ri]
		cp[ci].Cards = append(cp[ci].Cards[:ri], cp[ci].Cards[ri+1:]...)
		setCols(cp)
		if ci == activeCol {
			setSelectedRow(max(0, min(selectedRow, len(cp[ci].Cards)-1)))
		}
		pushToast("Card Archived", removed.Title, ui.VariantWarning)
	}

	deleteCard := func() {
		deleteCardAt(activeCol, selectedRow)
	}

	cyclePriorityAt := func(ci, ri int) {
		if ci < 0 || ci >= len(cols) || ri < 0 || ri >= len(cols[ci].Cards) {
			return
		}
		cp := cloneCols()
		order := []ui.Variant{ui.VariantInfo, ui.VariantPrimary, ui.VariantWarning, ui.VariantDanger, ui.VariantSuccess}
		cur := cp[ci].Cards[ri].Priority
		next := order[0]
		for i, v := range order {
			if v == cur {
				next = order[(i+1)%len(order)]
				break
			}
		}
		cp[ci].Cards[ri].Priority = next
		setCols(cp)
		pushToast("Priority Updated", cp[ci].Cards[ri].Title, next)
	}

	updateCardTitleByID := func(id int, nextTitle string) {
		trimmed := strings.TrimSpace(nextTitle)
		if trimmed == "" {
			return
		}
		cp := cloneCols()
		for ci := range cp {
			for ri := range cp[ci].Cards {
				if cp[ci].Cards[ri].ID == id {
					cp[ci].Cards[ri].Title = trimmed
					setCols(cp)
					pushToast("Card Renamed", trimmed, ui.VariantInfo)
					return
				}
			}
		}
	}

	createCard := func() {
		title := strings.TrimSpace(newTitle)
		if title == "" {
			return
		}
		tag := strings.TrimSpace(newTag)
		if tag == "" {
			tag = "task"
		}
		cp := cloneCols()
		cp[activeCol].Cards = append(cp[activeCol].Cards, card{
			ID:       nextID,
			Title:    title,
			Tag:      tag,
			Priority: ui.VariantInfo,
		})
		setCols(cp)
		setNextID(nextID + 1)
		newIdx := len(cp[activeCol].Cards) - 1
		setSelectedRow(newIdx)
		ensureVisible(activeCol, newIdx, len(cp[activeCol].Cards))
		setNewTitle("")
		setNewTag("task")
		setNewModalOpen(false)
		pushToast("Card Created", title, ui.VariantSuccess)
	}

	// Resolve which (colIdx, insertIdx) a drag coordinate (mx, my) snaps to.
	resolveDropTarget := func(mx, my int) (int, int) {
		rects := colRectsRef.Current
		targetCol := drag.fromCol
		if isCompact {
			targetCol = activeCol
		} else {
			bestDist := 1 << 30
			for i, r := range rects {
				if r.Empty() {
					continue
				}
				if mx >= r.X && mx < r.X+r.W {
					targetCol = i
					break
				}
				mid := r.X + r.W/2
				d := absInt(mx - mid)
				if d < bestDist {
					bestDist = d
					targetCol = i
				}
			}
		}

		// Compute insertion slot inside targetCol using actual card midpoints.
		cardsInCol := cols[targetCol].Cards
		insertRow := len(cardsInCol)
		for ri, item := range cardsInCol {
			if r, ok := cardRectsRef.Current[item.ID]; ok && !r.Empty() {
				if my < r.Y+r.H/2 {
					insertRow = ri
					break
				}
			}
		}
		return targetCol, insertRow
	}

	hoverCol, hoverRow := -1, -1
	if drag.active && drag.moved {
		hoverCol, hoverRow = resolveDropTarget(drag.curX, drag.curY)
	}

	overlayOpen := newModalOpen || paletteOpen || helpOpen || ctxMenu.open

	reg := keymap.MustNewStrict(
		keymap.Binding{
			ID:         "col-left",
			Keys:       []string{"h", "left"},
			Category:   "Navigation",
			Title:      "Previous Column",
			ShortLabel: "Col ←",
			Priority:   70,
			Run: func() {
				if activeCol > 0 {
					nextCol := activeCol - 1
					setActiveCol(nextCol)
					setSelectedRow(min(selectedRow, max(0, len(cols[nextCol].Cards)-1)))
				}
			},
		},
		keymap.Binding{
			ID:         "col-right",
			Keys:       []string{"l", "right"},
			Category:   "Navigation",
			Title:      "Next Column",
			ShortLabel: "Col →",
			Priority:   65,
			Run: func() {
				if activeCol < len(cols)-1 {
					nextCol := activeCol + 1
					setActiveCol(nextCol)
					setSelectedRow(min(selectedRow, max(0, len(cols[nextCol].Cards)-1)))
				}
			},
		},
		keymap.Binding{
			ID:            "card-down",
			Keys:          []string{"j", "down"},
			Category:      "Navigation",
			Title:         "Next Card",
			ShortLabel:    "Down",
			HideFromHints: true,
			Priority:      60,
			Run: func() {
				if selectedRow < len(curCards)-1 {
					next := selectedRow + 1
					setSelectedRow(next)
					ensureVisible(activeCol, next, len(curCards))
				}
			},
		},
		keymap.Binding{
			ID:            "card-up",
			Keys:          []string{"k", "up"},
			Category:      "Navigation",
			Title:         "Previous Card",
			ShortLabel:    "Up",
			HideFromHints: true,
			Priority:      55,
			Run: func() {
				if selectedRow > 0 {
					next := selectedRow - 1
					setSelectedRow(next)
					ensureVisible(activeCol, next, len(curCards))
				}
			},
		},
		keymap.Binding{
			ID:         "top",
			Keys:       []string{"g g"},
			Category:   "Navigation",
			Title:      "First Card in Column",
			ShortLabel: "Top",
			Priority:   50,
			Run: func() {
				setSelectedRow(0)
				ensureVisible(activeCol, 0, len(curCards))
			},
		},
		keymap.Binding{
			ID:         "bottom",
			Keys:       []string{"G"},
			Category:   "Navigation",
			Title:      "Last Card in Column",
			ShortLabel: "Bottom",
			Priority:   45,
			Run: func() {
				last := max(0, len(curCards)-1)
				setSelectedRow(last)
				ensureVisible(activeCol, last, len(curCards))
			},
		},
		keymap.Binding{
			ID:         "move-right",
			Keys:       []string{"L"},
			Category:   "Cards",
			Title:      "Move Card Right",
			ShortLabel: "Move →",
			Priority:   80,
			Run:        func() { moveCardDelta(+1) },
		},
		keymap.Binding{
			ID:         "move-left",
			Keys:       []string{"H"},
			Category:   "Cards",
			Title:      "Move Card Left",
			ShortLabel: "Move ←",
			Priority:   75,
			Run:        func() { moveCardDelta(-1) },
		},
		keymap.Binding{
			ID:         "new-card",
			Keys:       []string{"n"},
			Category:   "Cards",
			Title:      "New Card",
			ShortLabel: "New",
			Priority:   90,
			Run:        func() { setNewModalOpen(true) },
		},
		keymap.Binding{
			ID:            "delete-card",
			Keys:          []string{"d"},
			Category:      "Cards",
			Title:         "Archive Selected Card",
			ShortLabel:    "Archive",
			HideFromHints: true,
			Priority:      40,
			Run:           deleteCard,
		},
		keymap.Binding{
			ID:            "toggle-view",
			Keys:          []string{"v"},
			Category:      "View",
			Title:         "Toggle Board / DataGrid Pro View",
			ShortLabel:    "View",
			HideFromHints: true,
			Priority:      82,
			Run: func() {
				if viewMode == "board" {
					setViewMode("table")
				} else {
					setViewMode("board")
				}
			},
		},
		keymap.Binding{
			ID:         "palette",
			Keys:       keymap.KeysCommandPalette(),
			Category:   "App",
			Title:      "Command Palette",
			ShortLabel: "Palette",
			Priority:   100,
			Run:        func() { setPaletteOpen(!paletteOpen) },
		},
		keymap.Binding{
			ID:         "help",
			Keys:       keymap.KeysHelp(),
			Category:   "App",
			Title:      "Shortcut Help",
			ShortLabel: "Help",
			Priority:   85,
			Run:        func() { setHelpOpen(!helpOpen) },
		},
		keymap.Binding{
			ID:         "quit",
			Keys:       keymap.KeysQuit(),
			Category:   "App",
			Title:      "Quit",
			ShortLabel: "Quit",
			Priority:   10,
			Run:        app.Quit,
		},
	)

	km := keymap.UseKeymap(c, reg, keymap.WithEnabled(!overlayOpen))

	dropIndicator := func(key string) matrix.Node {
		return matrix.Row(
			matrix.HostProps{
				Style: style.Style{
					Height:         style.Cells(1),
					BG:             th.AccentSubtle,
					JustifyContent: style.JustifyCenter,
					NoShrink:       true,
				},
			},
			matrix.Text("━━ Drop here ━━", style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
		).WithKey(key)
	}

	renderColumn := func(ci int, col column) matrix.Node {
		colIdx := ci
		isActive := ci == activeCol
		isDropCol := drag.active && drag.moved && hoverCol == ci

		cardNodes := make([]matrix.Node, 0, len(col.Cards)+2)
		for ri, item := range col.Cards {
			if isDropCol && hoverRow == ri {
				cardNodes = append(cardNodes, dropIndicator(fmt.Sprintf("drop-%d-%d", ci, ri)))
			}
			rowIdx := ri
			cardCopy := item
			selected := isActive && ri == selectedRow
			isDraggingSelf := drag.active && drag.moved && drag.card.ID == cardCopy.ID

			borderCol := th.BorderSubtle
			borderKind := style.BorderRounded
			bg := th.SurfaceElevated
			titleFG := th.TextPrimary
			titleAttrs := style.AttrBold
			if isDraggingSelf {
				borderCol = th.TextMuted
				borderKind = style.BorderDashed
				bg = th.Surface
				titleFG = th.TextMuted
				titleAttrs = style.AttrDim
			} else if selected {
				borderCol = th.BorderFocused
				bg = th.SelectionBG
				titleFG = th.SelectionFG
			}

			cardNodes = append(cardNodes, matrix.Box(
				matrix.HostProps{
					TestID: fmt.Sprintf("card-%d", cardCopy.ID),
					OnLayout: func(r term.Rect) {
						cardRectsRef.Current[cardCopy.ID] = r
					},
					Style: style.Style{
						BG:          bg,
						Border:      borderKind,
						BorderColor: borderCol,
						Padding:     style.PadXY(1, 0),
						NoShrink:    true,
					},
					Handlers: matrix.EventHandlers{
						OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
							if ev.Button == term.MouseRight {
								ev.StopPropagation()
								setActiveCol(colIdx)
								setSelectedRow(rowIdx)
								setCtxMenu(cardCtxMenu{
									open:   true,
									x:      ev.X,
									y:      ev.Y,
									colIdx: colIdx,
									rowIdx: rowIdx,
									card:   cardCopy,
								})
								return
							}
							if ev.Button != term.MouseLeft {
								return
							}
							ev.StopPropagation()
							setActiveCol(colIdx)
							setSelectedRow(rowIdx)
							grabX, grabY := 4, 1
							cardW, cardH := 32, 4
							if cr, ok := cardRectsRef.Current[cardCopy.ID]; ok && !cr.Empty() {
								cardW = cr.W
								cardH = cr.H
								grabX = max(0, min(cr.W-1, ev.X-cr.X))
								grabY = max(0, min(cr.H-1, ev.Y-cr.Y))
							}
							setDrag(cardDrag{
								active:  true,
								card:    cardCopy,
								fromCol: colIdx,
								fromRow: rowIdx,
								startX:  ev.X,
								startY:  ev.Y,
								grabX:   grabX,
								grabY:   grabY,
								cardW:   cardW,
								cardH:   cardH,
								curX:    ev.X,
								curY:    ev.Y,
							})
						},
						OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
							if !drag.active || ev.Action != term.MouseDrag {
								return
							}
							ev.StopPropagation()
							moved := drag.moved || absInt(ev.X-drag.startX)+absInt(ev.Y-drag.startY) >= 1
							next := drag
							next.moved = moved
							next.curX = ev.X
							next.curY = ev.Y
							setDrag(next)
						},
						OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
							if !drag.active {
								return
							}
							ev.StopPropagation()
							if drag.moved {
								dstCol, dstRow := resolveDropTarget(ev.X, ev.Y)
								moveCardTo(drag.fromCol, drag.fromRow, dstCol, dstRow)
							}
							setDrag(cardDrag{})
						},
					},
				},
				matrix.Text(cardCopy.Title, style.Style{
					FG:       titleFG,
					Attrs:    titleAttrs,
					TextWrap: style.WrapTruncate,
				}),
				matrix.Row(
					matrix.HostProps{Style: style.Style{JustifyContent: style.JustifySpaceBetween}},
					ui.Badge(ui.BadgeProps{Label: cardCopy.Tag, Variant: cardCopy.Priority}),
					matrix.Text(fmt.Sprintf("#%d", cardCopy.ID), style.Style{FG: th.TextMuted, TextWrap: style.WrapNone}),
				),
			).WithKey(fmt.Sprintf("card-%d", cardCopy.ID)))
		}
		if isDropCol && hoverRow >= len(col.Cards) {
			cardNodes = append(cardNodes, dropIndicator(fmt.Sprintf("drop-%d-end", ci)))
		}
		if len(cardNodes) == 0 {
			cardNodes = append(cardNodes, matrix.Text("  (empty — drag a card here or press n)", style.Style{FG: th.TextMuted}))
		}

		viewH := colViewHeight()
		totalH := colContentHeight(len(col.Cards), isDropCol)
		maxScroll := max(0, totalH-viewH)
		scrollY := 0
		if colIdx < len(colScroll) {
			scrollY = max(0, min(maxScroll, colScroll[colIdx]))
		}

		var scrollbar matrix.Node
		if totalH > viewH {
			scrollbar = ui.Scrollbar(ui.ScrollbarProps{
				Offset:  scrollY,
				Visible: viewH,
				Total:   totalH,
				Focused: isActive,
				TestID:  fmt.Sprintf("col-%s-scrollbar", col.ID),
				OnScroll: func(next int) {
					setScrollForCol(colIdx, next, len(col.Cards), isDropCol)
				},
			})
		}

		panelStyle := style.Style{
			FlexGrow:  1,
			FlexBasis: style.Cells(0),
			Padding:   style.PadXY(1, 0),
			Overflow:  style.OverflowHidden,
		}
		if isDropCol {
			panelStyle.BorderColor = th.Success
		}

		return matrix.Box(
			matrix.HostProps{
				TestID: fmt.Sprintf("col-%s", col.ID),
				OnLayout: func(r term.Rect) {
					if colIdx < len(colRectsRef.Current) {
						colRectsRef.Current[colIdx] = r
					}
				},
				Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Overflow: style.OverflowHidden},
				Handlers: matrix.EventHandlers{
					OnWheel: func(ev *matrix.SyntheticMouseEvent) {
						if maxScroll <= 0 {
							return
						}
						ev.StopPropagation()
						if ev.Action == term.MouseWheelUp {
							setScrollForCol(colIdx, scrollY-2, len(col.Cards), isDropCol)
						} else if ev.Action == term.MouseWheelDown {
							setScrollForCol(colIdx, scrollY+2, len(col.Cards), isDropCol)
						}
					},
				},
			},
			ui.Panel(
				ui.PanelProps{
					Title:   fmt.Sprintf("%s (%d)", col.Title, len(col.Cards)),
					Focused: isActive || isDropCol,
					Style:   panelStyle,
				},
				matrix.Row(
					matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1, Overflow: style.OverflowHidden}},
					matrix.Box(
						matrix.HostProps{
							ScrollY: scrollY,
							Style:   style.Style{FlexGrow: 1, Overflow: style.OverflowScroll},
						},
						matrix.Col(
							matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
							cardNodes...,
						),
					),
					scrollbar,
				),
			),
		).WithKey("col-" + col.ID)
	}

	var board matrix.Node
	if isCompact {
		tabItems := make([]ui.TabItem, len(cols))
		for i, col := range cols {
			tabItems[i] = ui.TabItem{
				ID:    col.ID,
				Label: col.Title,
				Badge: fmt.Sprintf("%d", len(col.Cards)),
			}
		}
		compactPanes := make([]matrix.Node, len(cols))
		for i, col := range cols {
			mode := matrix.ActivityHidden
			if i == activeCol {
				mode = matrix.ActivityVisible
			}
			compactPanes[i] = matrix.Activity(mode, renderColumn(i, col)).WithKey("compact-act-" + col.ID)
		}
		board = matrix.Col(
			matrix.HostProps{
				OnLayout: onBoardMeasure,
				Style:    style.Style{FlexGrow: 1, Gap: 1, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden},
			},
			ui.Tabs(ui.TabsProps{
				ActiveID: cols[activeCol].ID,
				Items:    tabItems,
				OnChange: func(id string) {
					for i, col := range cols {
						if col.ID == id {
							setActiveCol(i)
							setSelectedRow(0)
							break
						}
					}
				},
			}),
			matrix.Box(matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}}, compactPanes...),
		)
	} else {
		colNodes := make([]matrix.Node, len(cols))
		for i, col := range cols {
			colNodes[i] = renderColumn(i, col)
		}
		board = matrix.Row(
			matrix.HostProps{
				OnLayout: onBoardMeasure,
				Style:    style.Style{FlexGrow: 1, Gap: 1, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden},
			},
			colNodes...,
		)
	}

	// Floating drag ghost Portal matching the picked-up card's exact dimensions so the pointer
	// stays locked 1:1 to the grab point with zero visual jump or detachment.
	var dragGhost matrix.Node
	if drag.active && drag.moved {
		ghostW := drag.cardW
		if ghostW <= 0 {
			ghostW = 32
		}
		if win.W > 4 && ghostW > win.W-2 {
			ghostW = win.W - 2
		}
		ghostH := drag.cardH
		if ghostH <= 0 {
			ghostH = 4
		}
		if win.H > 2 && ghostH > win.H-1 {
			ghostH = win.H - 1
		}
		grabX := drag.grabX
		if drag.cardW > 0 && ghostW != drag.cardW {
			grabX = (drag.grabX * ghostW) / drag.cardW
		}
		grabX = max(0, min(ghostW-1, grabX))
		grabY := max(0, min(ghostH-1, drag.grabY))

		gx := max(0, min(max(0, win.W-ghostW), drag.curX-grabX))
		gy := max(0, min(max(0, win.H-ghostH), drag.curY-grabY))
		dragGhost = matrix.Portal(
			matrix.PortalProps{ZIndex: 600},
			matrix.Box(
				matrix.HostProps{
					TestID: "drag-ghost",
					Style: style.Style{
						Position:      style.PositionAbsolute,
						Left:          style.IntPtr(gx),
						Top:           style.IntPtr(gy),
						Width:         style.Cells(ghostW),
						Height:        style.Cells(ghostH),
						BG:            th.SurfaceOverlay,
						Border:        style.BorderRounded,
						BorderColor:   th.Accent,
						Shadow:        true,
						ShadowColor:   th.Shadow,
						Padding:       style.PadXY(1, 0),
						PointerEvents: style.PointerNone,
						Layer:         true,
					},
				},
				matrix.Text("⠿ "+drag.card.Title, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
				matrix.Row(
					matrix.HostProps{Style: style.Style{JustifyContent: style.JustifySpaceBetween}},
					ui.Badge(ui.BadgeProps{Label: drag.card.Tag, Variant: drag.card.Priority}),
					matrix.Text(fmt.Sprintf("→ %s", cols[max(0, hoverCol)].Title), style.Style{FG: th.Success, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
				),
			),
		)
	}

	var statusLeft []matrix.Node
	if drag.active && drag.moved {
		statusLeft = append(statusLeft, ui.Badge(ui.BadgeProps{Label: "DRAGGING", Variant: ui.VariantSuccess}))
	} else if km.PendingChord != "" {
		statusLeft = append(statusLeft, ui.Badge(ui.BadgeProps{Label: km.PendingChord, Variant: ui.VariantInfo}))
	}

	// Flatten cards for the VirtualTable Pro view (toggle with 'v'; preserved via matrix.Activity).
	type flatCard struct {
		card   card
		status string
	}
	var allCards []flatCard
	for _, col := range cols {
		for _, item := range col.Cards {
			allCards = append(allCards, flatCard{card: item, status: col.Title})
		}
	}
	if tableSel >= len(allCards) {
		tableSel = max(0, len(allCards)-1)
	}

	tableView := matrix.Box(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden}},
		ui.VirtualTable(ui.VirtualTableProps{
			Columns: []ui.Column{
				{Key: "id", Title: "ID", Width: style.Cells(6), Pin: ui.PinLeft},
				{Key: "title", Title: "Title (F2/Enter to edit)", Width: style.Cells(34), Resizable: true, Editable: true},
				{Key: "tag", Title: "Tag", Width: style.Cells(14), Resizable: true},
				{Key: "status", Title: "Status", Width: style.Cells(14), Pin: ui.PinRight},
			},
			RowCount:           len(allCards),
			Selected:           tableSel,
			FocusID:            "kanban-table",
			TestID:             "kanban-table",
			Zebra:              true,
			ResizableColumns:   true,
			ReorderableColumns: true,
			Editable:           true,
			Style:              style.Style{FlexGrow: 1, Width: style.Pct(100), Border: th.BorderPreset, BorderTitle: "Kanban DataGrid Pro (v to return to Board)"},
			CellValue: func(row int, colKey string) (string, style.Color, style.TextAttr) {
				if row < 0 || row >= len(allCards) {
					return "", style.NoColor, style.AttrNone
				}
				fc := allCards[row]
				switch colKey {
				case "id":
					return fmt.Sprintf("#%d", fc.card.ID), th.TextMuted, style.AttrNone
				case "title":
					return fc.card.Title, th.TextPrimary, style.AttrBold
				case "tag":
					return fc.card.Tag, th.Accent, style.AttrNone
				case "status":
					return fc.status, th.Success, style.AttrNone
				}
				return "", style.NoColor, style.AttrNone
			},
			OnSelect: setTableSel,
			OnCellEdit: func(row int, colKey, val string) {
				if row >= 0 && row < len(allCards) && colKey == "title" {
					updateCardTitleByID(allCards[row].card.ID, val)
				}
			},
		}),
	)

	boardMode := matrix.ActivityVisible
	tableMode := matrix.ActivityHidden
	if viewMode == "table" {
		boardMode = matrix.ActivityHidden
		tableMode = matrix.ActivityVisible
	}

	var ctxItems []ui.MenuItem
	if ctxMenu.open {
		ci, ri := ctxMenu.colIdx, ctxMenu.rowIdx
		ctxItems = []ui.MenuItem{
			{
				ID: "move-left", Label: "Move Left", Icon: "←", Shortcut: "H",
				Disabled: ci <= 0,
				OnSelect: func() { moveCardTo(ci, ri, ci-1, len(cols[ci-1].Cards)) },
			},
			{
				ID: "move-right", Label: "Move Right", Icon: "→", Shortcut: "L",
				Disabled: ci >= len(cols)-1,
				OnSelect: func() { moveCardTo(ci, ri, ci+1, len(cols[ci+1].Cards)) },
			},
			{
				ID: "priority", Label: "Cycle Priority", Icon: "★",
				OnSelect: func() { cyclePriorityAt(ci, ri) },
			},
			{Separator: true},
			{
				ID: "archive", Label: "Archive Card", Icon: "×", Danger: true, Shortcut: "d",
				OnSelect: func() { deleteCardAt(ci, ri) },
			},
		}
	}

	tagOptions := []ui.ComboboxOption{
		{Value: "task", Label: "task", Description: "general"},
		{Value: "layout", Label: "layout", Description: "flex/grid"},
		{Value: "term", Label: "term", Description: "terminal/ansi"},
		{Value: "ui", Label: "ui", Description: "widgets"},
		{Value: "fiber", Label: "fiber", Description: "reconciler"},
		{Value: "keymap", Label: "keymap", Description: "shortcuts"},
		{Value: "testutil", Label: "testutil", Description: "testing"},
	}

	return matrix.Col(
		matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas}},
		matrix.Row(
			matrix.HostProps{
				Style: style.Style{
					Height:         style.Cells(1),
					BG:             th.SurfaceElevated,
					Padding:        style.PadXY(1, 0),
					JustifyContent: style.JustifySpaceBetween,
					NoShrink:       true,
				},
			},
			matrix.Text("◆ MATRIX KANBAN", style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
		),
		matrix.Activity(boardMode, board).WithKey("view-board"),
		matrix.Activity(tableMode, tableView).WithKey("view-table"),
		ui.StatusBar(ui.StatusBarProps{
			Left:  statusLeft,
			Hints: km.Hints(6),
		}),
		dragGhost,
		ui.ContextMenu(ui.ContextMenuProps{
			Open:    ctxMenu.open,
			X:       ctxMenu.x,
			Y:       ctxMenu.y,
			Items:   ctxItems,
			TestID:  "kanban-ctx-menu",
			OnClose: func() { setCtxMenu(cardCtxMenu{}) },
		}),
		ui.Modal(
			ui.ModalProps{
				Open:    newModalOpen,
				Title:   "Add Card to " + cols[activeCol].Title,
				Width:   style.Cells(52),
				OnClose: func() { setNewModalOpen(false) },
				Footer: matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1}},
					ui.Button(ui.ButtonProps{Label: "Cancel", Variant: ui.VariantGhost, OnClick: func() { setNewModalOpen(false) }}),
					ui.Button(ui.ButtonProps{Label: "Add Card", TestID: "add-card-btn", Variant: ui.VariantPrimary, OnClick: createCard}),
				),
			},
			ui.TextInput(ui.TextInputProps{
				Value:       newTitle,
				Placeholder: "Card title...",
				FocusID:     "new-card-input",
				AutoFocus:   true,
				OnChange:    setNewTitle,
				OnSubmit:    func(_ string) { createCard() },
			}),
			ui.Combobox(ui.ComboboxProps{
				Options:     tagOptions,
				Value:       newTag,
				AllowCustom: true,
				Placeholder: "Tag...",
				FocusID:     "new-card-tag",
				TestID:      "new-card-tag",
				OnChange:    setNewTag,
			}),
		),
		ui.CommandPalette(ui.CommandPaletteProps{
			Open:     paletteOpen,
			Commands: km.Commands(),
			OnClose:  func() { setPaletteOpen(false) },
		}),
		keymap.HelpModal(keymap.HelpModalProps{
			Open:    helpOpen,
			Handle:  km,
			OnClose: func() { setHelpOpen(false) },
		}),
		ui.ToastStack(toasts),
	)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
