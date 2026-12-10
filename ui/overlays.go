package ui

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// ModalProps configures an overlay dialog rendered via Portal with translucent backdrop & focus trap.
type ModalProps struct {
	Open  bool
	Title string
	Width style.Dimension
	// Height fixes the card's height; its body then is that tall too, and a child with
	// FlexGrow fills it. Left auto, the card is as tall as its content.
	Height  style.Dimension
	OnClose func()
	Footer  matrix.Node
	TestID  string // names the dialog card
	// Style is laid over the dialog card's own style (see style.Style.Merge). The card stays
	// within the terminal whatever MaxWidth / MaxHeight ask for.
	Style style.Style
}

type modalComponentProps struct {
	props    ModalProps
	children []matrix.Node
}

// Modal renders a centered elevated dialog on top of an alpha-dimmed backdrop.
func Modal(props ModalProps, children ...matrix.Node) matrix.Node {
	if !props.Open {
		return nil
	}
	return matrix.FC(modalComponent, modalComponentProps{props: props, children: children})
}

func modalComponent(c *matrix.Ctx, mp modalComponentProps) matrix.Node {
	p := mp.props
	th := matrix.UseTheme(c)
	win := matrix.UseWindowSize(c)
	scrollY, setScrollY := matrix.UseStateFunc(c, 0)
	onBodyMeasure, bodyRect := matrix.UseMeasure(c)
	onContentMeasure, contentRect := matrix.UseMeasure(c)
	dialogFocus := useOverlayFocus(c, true, true, false)

	w := p.Width
	if w.IsAuto() {
		w = style.Cells(56)
	}
	maxW := max(20, win.W-4)
	maxH := max(8, win.H-4)

	cardStyle := style.Style{
		Width:       w,
		MaxWidth:    maxW,
		Height:      p.Height,
		MaxHeight:   maxH,
		BG:          th.SurfaceOverlay,
		Border:      th.BorderPreset,
		BorderColor: th.BorderFocused,
		Shadow:      true,
		ShadowColor: th.Shadow,
		Padding:     style.PadXY(2, 1),
		Gap:         1,
	}.Merge(p.Style)
	cardStyle.MaxWidth = min(cardStyle.MaxWidth, maxW)
	cardStyle.MaxHeight = min(cardStyle.MaxHeight, maxH)

	bodyPad := style.PadXY(0, 1)
	// The scrollable viewport is the body's inner height (its rect minus vertical padding).
	maxScroll := max(0, contentRect.H-max(1, bodyRect.H-bodyPad.Vertical()))
	// A card with a height of its own gives its body one too: the content is at least that
	// tall, so a growing child fills it. (Not for a card sized by its content, which would
	// then never shrink again.)
	contentMin := 0
	if !cardStyle.Height.IsAuto() {
		contentMin = max(0, bodyRect.H-bodyPad.Vertical())
	}
	if scrollY > maxScroll {
		scrollY = maxScroll
	}
	if scrollY < 0 {
		scrollY = 0
	}

	var body []matrix.Node
	body = append(body, matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				Height:         style.Cells(1),
				JustifyContent: style.JustifySpaceBetween,
				NoShrink:       true,
			},
		},
		matrix.Text(p.Title, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
		matrix.Text("[ESC]", style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}),
	))
	body = append(body, Divider(""))
	body = append(body, matrix.Box(
		matrix.HostProps{
			ScrollY:  scrollY,
			OnLayout: onBodyMeasure,
			Style:    style.Style{FlexGrow: 1, Overflow: style.OverflowScroll, Padding: bodyPad},
			Handlers: matrix.EventHandlers{
				OnWheel: func(ev *matrix.SyntheticMouseEvent) {
					if maxScroll <= 0 {
						return
					}
					ev.StopPropagation()
					step := 2
					if ev.Action == term.MouseWheelUp {
						step = -2
					} else if ev.Action != term.MouseWheelDown {
						return
					}
					setScrollY(func(prev int) int { return max(0, min(maxScroll, min(maxScroll, prev)+step)) })
				},
			},
		},
		matrix.Col(
			matrix.HostProps{
				OnLayout: onContentMeasure,
				Style:    style.Style{NoShrink: true, Gap: 0, MinHeight: contentMin},
			},
			mp.children...,
		),
	))
	if p.Footer != nil {
		body = append(body, Divider(""))
		body = append(body, matrix.Row(
			matrix.HostProps{Style: style.Style{JustifyContent: style.JustifyEnd, Gap: 1, NoShrink: true}},
			p.Footer,
		))
	}

	return matrix.Portal(
		matrix.PortalProps{ZIndex: 500, FocusTrap: true},
		dialogFocus.Tracker,
		overlayKeys(func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyEscape {
				ev.StopPropagation()
				if p.OnClose != nil {
					p.OnClose()
				}
			}
		}),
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
					OnClick: func(_ *matrix.SyntheticMouseEvent) {
						if p.OnClose != nil {
							p.OnClose()
						}
					},
					OnMouseDown: dialogFocus.NotePress,
				},
			},
			matrix.Box(
				matrix.HostProps{
					// The dialog itself takes focus when nothing inside does, so keys never
					// reach widgets behind the backdrop and Tab stays trapped even when the
					// content has no controls.
					FocusID:   dialogFocus.ID,
					Focusable: dialogFocus.TabStop,
					TestID:    p.TestID,
					Style:     cardStyle,
					Handlers: matrix.EventHandlers{
						OnClick: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					},
				},
				body...,
			),
		),
	)
}

// Command describes one searchable action in a CommandPalette.
type Command struct {
	ID       string
	Category string
	Title    string
	Shortcut string
	Run      func()
}

// CommandPaletteProps configures a Raycast/VSCode-style Ctrl+K fuzzy command launcher.
type CommandPaletteProps struct {
	Open        bool
	Commands    []Command
	OnClose     func()
	Placeholder string      // Hint in the empty query input; "" means "Type a command..."
	Empty       string      // Shown when no command matches; "" means "No matching commands"
	TestID      string      // names the palette card
	Style       style.Style // laid over the palette card's own style
}

// CommandPalette renders a fuzzy-searchable command overlay via Portal.
func CommandPalette(props CommandPaletteProps) matrix.Node {
	if !props.Open {
		return nil
	}
	return matrix.FC(commandPaletteComponent, props)
}

type scoredCmd struct {
	cmd   Command
	score int
}

func commandPaletteComponent(c *matrix.Ctx, p CommandPaletteProps) matrix.Node {
	th := matrix.UseTheme(c)
	screen := matrix.UseWindowSize(c)
	query, setQuery := matrix.UseState(c, "")
	win, setWin := matrix.UseStateFunc(c, listWindow{})
	sel, scrollTop := win.sel, win.top
	setSel := func(i int) { setWin(func(w listWindow) listWindow { w.sel = i; return w }) }
	paletteFocus := useOverlayFocus(c, true, false, false) // the auto-focused query input takes focus

	// The palette fits the terminal. Around the list the card has its border and padding (two
	// rows each), the query input (three rows) and the gap below it; above the card are up to
	// three rows of backdrop, given up first when rows are short. The list gets what is left,
	// ten rows at most.
	const paletteChrome = 2 + 2 + 3 + 1
	maxVisible, topPad, paletteW := 10, 3, 66
	if screen.H > 0 {
		topPad = max(0, min(topPad, screen.H-paletteChrome-3))
		maxVisible = max(1, min(maxVisible, screen.H-paletteChrome-topPad))
	}
	if screen.W > 0 {
		paletteW = max(10, min(paletteW, screen.W-2))
	}
	cardStyle := style.Style{
		Width:       style.Cells(paletteW),
		MaxWidth:    paletteW,
		BG:          th.SurfaceOverlay,
		Border:      th.BorderPreset,
		BorderColor: th.BorderFocused,
		Shadow:      true,
		ShadowColor: th.Shadow,
		Padding:     style.PadXY(1, 1),
		Gap:         1,
	}.Merge(p.Style)
	if screen.W > 0 {
		cardStyle.MaxWidth = min(cardStyle.MaxWidth, max(10, screen.W-2))
	}

	filtered := matrix.UseMemo(c, func() []Command {
		q := strings.TrimSpace(strings.ToLower(query))
		if q == "" {
			return p.Commands
		}
		var scored []scoredCmd
		for _, cmd := range p.Commands {
			hay := strings.ToLower(cmd.Category + " " + cmd.Title)
			if sc, ok := fuzzyScore(hay, q); ok {
				scored = append(scored, scoredCmd{cmd: cmd, score: sc})
			}
		}
		slices.SortFunc(scored, func(a, b scoredCmd) int {
			return b.score - a.score
		})
		out := make([]Command, len(scored))
		for i, s := range scored {
			out[i] = s.cmd
		}
		return out
	}, query, sliceIdentity(p.Commands), len(p.Commands))

	visibleCount := min(maxVisible, len(filtered))
	maxScroll := max(0, len(filtered)-maxVisible)
	if sel >= len(filtered) {
		sel = max(0, len(filtered)-1)
	}
	if scrollTop > maxScroll {
		scrollTop = maxScroll
	}
	if scrollTop < 0 {
		scrollTop = 0
	}
	if sel < scrollTop {
		scrollTop = sel
	} else if visibleCount > 0 && sel >= scrollTop+visibleCount {
		scrollTop = sel - visibleCount + 1
	}

	// Selection and scroll live in one functional state value so relative moves (key repeats,
	// wheel notches) handled before the next render all apply.
	nCmds := len(filtered)
	moveBy := func(delta int) {
		setWin(func(w listWindow) listWindow { return w.moveBy(delta, nCmds, maxVisible) })
	}
	moveTo := func(i int) {
		setWin(func(w listWindow) listWindow { return w.moveTo(i, nCmds, maxVisible) })
	}
	// scrollBy scrolls the displayed window (which always contains the highlight) and keeps the
	// highlight bounded within it.
	scrollBy := func(delta int) {
		setWin(func(w listWindow) listWindow {
			shown := w.moveTo(w.clamp(nCmds, maxVisible).sel, nCmds, maxVisible)
			return shown.scrollTo(shown.top+delta, nCmds, maxVisible)
		})
	}

	execute := func(idx int) {
		if idx >= 0 && idx < len(filtered) {
			cmd := filtered[idx]
			if p.OnClose != nil {
				p.OnClose()
			}
			if cmd.Run != nil {
				cmd.Run()
			}
		}
	}

	paletteKeys := func(ev *matrix.SyntheticKeyEvent) {
		switch ev.Key {
		case term.KeyEscape:
			ev.StopPropagation()
			if p.OnClose != nil {
				p.OnClose()
			}
		case term.KeyUp:
			ev.StopPropagation()
			moveBy(-1)
		case term.KeyDown:
			ev.StopPropagation()
			moveBy(1)
		case term.KeyPageUp:
			ev.StopPropagation()
			moveBy(-maxVisible)
		case term.KeyPageDown:
			ev.StopPropagation()
			moveBy(maxVisible)
		case term.KeyHome:
			ev.StopPropagation()
			moveTo(0)
		case term.KeyEnd:
			ev.StopPropagation()
			moveTo(nCmds - 1)
		case term.KeyEnter:
			ev.StopPropagation()
			execute(sel)
		}
	}

	endIdx := min(len(filtered), scrollTop+maxVisible)
	rows := make([]matrix.Node, 0, max(0, endIdx-scrollTop))
	for i := scrollTop; i < endIdx; i++ {
		idx := i
		cmd := filtered[idx]
		active := idx == sel
		bg := style.NoColor
		fg := th.TextPrimary
		if active {
			bg = th.SelectionBG
			fg = th.SelectionFG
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
						if sel != idx {
							setSel(idx)
						}
					},
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						execute(idx)
					},
				},
			},
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1, FlexGrow: 1}},
				matrix.Text(cmd.Category, style.Style{FG: th.Accent, Attrs: style.AttrDim, NoShrink: true}),
				matrix.Text(cmd.Title, style.Style{
					FG:       fg,
					TextWrap: style.WrapTruncate,
					Attrs: func() style.TextAttr {
						if active {
							return style.AttrBold
						}
						return style.AttrNone
					}(),
				}),
			),
			matrix.Text(cmd.Shortcut, style.Style{FG: th.TextMuted, NoShrink: true}),
		).WithKey("cmd-"+cmd.ID))
	}
	if len(rows) == 0 {
		empty := p.Empty
		if empty == "" {
			empty = "No matching commands"
		}
		rows = append(rows, matrix.Text("  "+empty, style.Style{FG: th.TextMuted, TextWrap: style.WrapTruncate}))
	}

	var scrollbar matrix.Node
	if len(filtered) > maxVisible {
		scrollbar = Scrollbar(ScrollbarProps{
			Offset:  scrollTop,
			Visible: maxVisible,
			Total:   len(filtered),
			Focused: true,
			OnScroll: func(nextTop int) {
				setWin(func(w listWindow) listWindow { return w.scrollTo(nextTop, nCmds, maxVisible) })
			},
		})
	}

	if cardStyle.BorderTitle == "" {
		cardStyle.BorderTitle = fmt.Sprintf("Command Palette (%d/%d)", min(len(filtered), sel+1), len(filtered))
	}
	placeholder := p.Placeholder
	if placeholder == "" {
		placeholder = "Type a command..."
	}

	return matrix.Portal(
		matrix.PortalProps{ZIndex: 800, FocusTrap: true},
		paletteFocus.Tracker,
		overlayKeys(paletteKeys),
		matrix.Box(
			matrix.HostProps{
				Style: style.Style{
					Width:          style.Pct(100),
					Height:         style.Pct(100),
					BG:             th.Backdrop,
					JustifyContent: style.JustifyStart,
					AlignItems:     style.AlignCenter,
					Padding:        style.PadTRBL(topPad, 0, 0, 0),
				},
				Handlers: matrix.EventHandlers{
					OnClick: func(_ *matrix.SyntheticMouseEvent) {
						if p.OnClose != nil {
							p.OnClose()
						}
					},
					OnMouseDown: paletteFocus.NotePress,
				},
			},
			matrix.Box(
				matrix.HostProps{
					TestID: p.TestID,
					Style:  cardStyle,
					Handlers: matrix.EventHandlers{
						OnClick: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
						OnWheel: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							switch ev.Action {
							case term.MouseWheelUp:
								scrollBy(-1)
							case term.MouseWheelDown:
								scrollBy(+1)
							}
						},
					},
				},
				TextInput(TextInputProps{
					Value:       query,
					Placeholder: placeholder,
					Prefix:      "⌘",
					FocusID:     "command-palette-input",
					AutoFocus:   true,
					OnChange: func(v string) {
						setQuery(v)
						setWin(func(listWindow) listWindow { return listWindow{} })
					},
					OnSubmit: func(_ string) { execute(sel) },
				}),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Height: style.Cells(max(1, visibleCount)), NoShrink: true}},
					matrix.Col(matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}}, rows...),
					scrollbar,
				),
			),
		),
	)
}

// overlayFocus is the focus wiring useOverlayFocus hands to an overlay.
type overlayFocus struct {
	// ID goes on the overlay's container host (FocusID). TabStop is that host's Focusable: the
	// container is a Tab stop only while it holds focus itself, so it traps Tab when nothing
	// inside can take focus but never sits between the dialog's own controls, and clicking
	// non-interactive dialog content never blurs the focused control.
	ID      string
	TabStop bool
	// Tracker must be the first child of the overlay's Portal (nil when not active).
	Tracker matrix.Node
	// NotePress goes on the Portal's outermost host as OnMouseDown (nil when not active). A
	// non-modal overlay does not need it.
	NotePress func(*matrix.SyntheticMouseEvent)
}

// overlayFocusState is shared by useOverlayFocus and the tracker mounted inside the overlay.
type overlayFocusState struct {
	svc      matrix.RuntimeServices
	id       string
	nonModal bool   // focus may rest outside the overlay while it is open
	shown    bool   // the tracker is mounted: the overlay's content is on screen
	prev     string // focus just before the overlay's content mounted, restored on close
	settled  string // focus after the overlay's latest commit
	pressed  string // focus right after the latest mouse press inside the overlay
	closing  string // non-modal: focus when the content unmounted, judged by useOverlayFocus
}

// useOverlayFocus implements WAI-ARIA dialog focus management for an overlay. When the
// overlay's content mounts it remembers the focused element and, if takeFocus is set and no
// control inside auto-focused itself, moves focus onto the overlay's container. When the
// overlay closes or unmounts while focus is still inside it, focus returns to the remembered
// element instead of falling back to an arbitrary registered widget; a focus move made by the
// action that closed the overlay (a command focusing a field, an auto-focused inline editor)
// is kept. A nonModal overlay (no backdrop holding presses, Tab may leave it) can be closed
// while focus rests outside it, on a widget the user moved to; that focus is kept as well.
func useOverlayFocus(c *matrix.Ctx, active, takeFocus, nonModal bool) overlayFocus {
	id := "overlay-" + matrix.UseId(c)
	svc := c.Services()
	stRef := matrix.UseRef[*overlayFocusState](c, nil)
	if stRef.Current == nil {
		stRef.Current = &overlayFocusState{}
	}
	st := stRef.Current
	st.svc, st.id, st.nonModal = svc, id, nonModal
	// A non-modal overlay decides once the controls inside have unregistered: a commit runs the
	// unmount cleanups of the overlay's content (children first) before this effect's cleanup
	// and callback, also when the owner unmounts with it. Focus that was on one of those
	// controls has been moved by the focus manager; focus outside the overlay has not.
	settleClose := func() {
		if closing := st.closing; closing != "" && svc != nil {
			st.closing = ""
			if svc.ActiveFocusID() != closing {
				svc.SetFocus(st.prev)
			}
		}
	}
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		settleClose()
		return settleClose
	}, active)
	// Re-render when focus enters or leaves the container (only while active: a closed
	// ContextMenu stays mounted and must not listen to every focus move).
	subscribe := subscribeFocus(svc)
	if !active {
		subscribe = func(func()) matrix.Cleanup { return nil }
	}
	onContainer := matrix.UseSyncExternalStore(c, subscribe, func() bool {
		return active && svc != nil && svc.ActiveFocusID() == id
	}, active)
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		// Runs after the tracker recorded the previous focus and after every control inside
		// the overlay registered (auto-focus included).
		if !active || svc == nil || !st.shown {
			return nil
		}
		if takeFocus && svc.ActiveFocusID() == st.prev {
			svc.SetFocus(id)
		}
		st.settled = svc.ActiveFocusID()
		return nil
	}, active)
	of := overlayFocus{ID: id, TabStop: onContainer}
	if active && svc != nil {
		of.Tracker = matrix.FC(overlayFocusTrackerComponent, st)
		of.NotePress = func(*matrix.SyntheticMouseEvent) { st.pressed = svc.ActiveFocusID() }
	}
	return of
}

// overlayFocusTrackerComponent records where focus stands while an overlay is shown. Mounted
// as the first child of the overlay's Portal, its layout effect runs before the controls inside
// register (so it sees the focus from before the overlay) and its cleanup runs before they
// unregister (so it still sees which of them holds focus). It re-renders on every focus move
// and records the focus after each commit; a move made in the same event that closes the
// overlay therefore never becomes "settled" and is respected.
func overlayFocusTrackerComponent(c *matrix.Ctx, st *overlayFocusState) matrix.Node {
	svc := st.svc
	now := matrix.UseSyncExternalStore(c, subscribeFocus(svc), svc.ActiveFocusID)
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		st.prev = svc.ActiveFocusID()
		st.settled, st.pressed, st.closing, st.shown = st.prev, "", "", true
		return func() {
			st.shown = false
			switch cur := svc.ActiveFocusID(); {
			case cur == "" || cur == st.id:
				svc.SetFocus(st.prev)
			case st.nonModal:
				st.closing = cur
			case cur == st.settled || cur == st.pressed:
				svc.SetFocus(st.prev)
			}
		}
	}, matrix.OnMount)
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		st.settled, st.pressed = svc.ActiveFocusID(), ""
		return nil
	}, now)
	return nil
}

type focusSubscriber interface {
	SubscribeFocus(fn func(activeID string)) matrix.Cleanup
}

// subscribeFocus adapts the runtime's focus-change notifications for UseSyncExternalStore.
func subscribeFocus(svc matrix.RuntimeServices) func(func()) matrix.Cleanup {
	return func(onChange func()) matrix.Cleanup {
		if fs, ok := svc.(focusSubscriber); ok {
			return fs.SubscribeFocus(func(string) { onChange() })
		}
		return nil
	}
}

type keyCaptureProps struct {
	fn func(*matrix.SyntheticKeyEvent)
}

func keyCaptureComponent(c *matrix.Ctx, p keyCaptureProps) matrix.Node {
	matrix.UseKey(c, p.fn)
	return nil
}

// overlayKeys subscribes fn to global keys for as long as the returned node is mounted. Mount
// it only while an overlay is open, inside the overlay's Portal and before its content: global
// handlers run newest-first, and effects of one commit run children-first in tree order, so an
// overlay inside another one (a Select dropdown inside a Modal) handles Escape before its
// container, whether it opened later or in the same commit.
func overlayKeys(fn func(*matrix.SyntheticKeyEvent)) matrix.Node {
	return matrix.FC(keyCaptureComponent, keyCaptureProps{fn: fn})
}

// fuzzyScore reports whether needle matches hay - as a substring, or else as a subsequence of
// its characters in order - and how well: higher is better, a substring beats any subsequence,
// and runs of consecutive characters beat scattered ones.
//
// Characters are code points, not bytes: "é" is one character to find, and is not found in
// "ñ©" merely because its two bytes each occur somewhere in it. (Compared as encoded, so
// invalid UTF-8 only ever matches the same invalid bytes.)
func fuzzyScore(hay, needle string) (int, bool) {
	if strings.Contains(hay, needle) {
		return 1000 - utf8.RuneCountInString(hay) + utf8.RuneCountInString(needle)*10, true
	}
	score := 0
	streak := 0
	for needle != "" {
		_, nSize := utf8.DecodeRuneInString(needle)
		ch := needle[:nSize]
		needle = needle[nSize:]
		found := false
		for hay != "" {
			_, hSize := utf8.DecodeRuneInString(hay)
			cur := hay[:hSize]
			hay = hay[hSize:]
			if cur == ch {
				found = true
				streak++
				score += 10 + streak*5
				break
			}
			streak = 0
		}
		if !found {
			return 0, false
		}
	}
	return score, true
}

// Toast represents one floating notification banner.
type Toast struct {
	ID        string
	Title     string
	Message   string
	Variant   Variant
	OnDismiss func()
}

// ToastStack renders floating toast notifications in the top-right corner via a pass-through Portal.
func ToastStack(toasts []Toast) matrix.Node {
	if len(toasts) == 0 {
		return nil
	}
	return matrix.FC(toastStackComponent, toasts)
}

func toastStackComponent(c *matrix.Ctx, items []Toast) matrix.Node {
	th := matrix.UseTheme(c)
	cards := make([]matrix.Node, 0, len(items))
	for i, t := range items {
		toast := t
		accent := th.Info
		icon := "ℹ"
		switch toast.Variant {
		case VariantSuccess:
			accent, icon = th.Success, "✓"
		case VariantWarning:
			accent, icon = th.Warning, "▲"
		case VariantDanger:
			accent, icon = th.Danger, "✕"
		}
		cards = append(cards, matrix.Box(
			matrix.HostProps{
				Style: style.Style{
					Width:       style.Cells(38),
					BG:          th.SurfaceOverlay,
					Border:      th.BorderPreset,
					BorderColor: accent,
					Shadow:      true,
					ShadowColor: th.Shadow,
					Padding:     style.PadXY(1, 0),
					NoShrink:    true,
				},
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if toast.OnDismiss != nil {
							toast.OnDismiss()
						}
					},
				},
			},
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1, JustifyContent: style.JustifySpaceBetween}},
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1, FlexGrow: 1}},
					matrix.Text(icon, style.Style{FG: accent, Attrs: style.AttrBold, NoShrink: true}),
					matrix.Text(toast.Title, style.Style{FG: th.TextPrimary, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
				),
				matrix.Text("×", style.Style{FG: th.TextMuted, NoShrink: true}),
			),
			func() matrix.Node {
				if toast.Message == "" {
					return nil
				}
				return matrix.Text("  "+toast.Message, style.Style{FG: th.TextSecondary, TextWrap: style.WrapTruncate})
			}(),
		).WithKey(fmt.Sprintf("toast-%s-%d", toast.ID, i)))
	}
	return matrix.Portal(
		matrix.PortalProps{ZIndex: 900},
		matrix.Box(
			matrix.HostProps{
				Style: style.Style{
					Position:      style.PositionAbsolute,
					Top:           style.IntPtr(1),
					Right:         style.IntPtr(2),
					Gap:           1,
					PointerEvents: style.PointerNone,
				},
			},
			cards...,
		),
	)
}
