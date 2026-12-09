package neo

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Placement controls anchor or viewport alignment for dialogs, drawers, tooltips,
// menus, and notification stacks.
type Placement uint8

// Placement constants select alignment relative to the viewport or an anchor rect.
const (
	PlacementCenter Placement = iota
	PlacementTop
	PlacementTopStart
	PlacementTopEnd
	PlacementBottom
	PlacementBottomStart
	PlacementBottomEnd
	PlacementLeft
	PlacementRight
)

// DialogProps configures a Portal-mounted modal [Dialog].
type DialogProps struct {
	Open                bool
	Title               string
	Width               style.Dimension
	Height              style.Dimension
	Placement           Placement
	Backdrop            *bool
	CloseOnOutsideClick *bool
	CloseOnEsc          *bool
	Closable            *bool

	Elevation int
	Glass     bool
	Tinted    bool
	Filled    bool
	Rounded   Radius
	Color     ColorRole
	Footer    matrix.Node
	TestID    string
	OnClose   func()
}

type dialogComponentProps struct {
	props    DialogProps
	children []matrix.Node
}

// Dialog renders a Portal-mounted morphonic modal dialog with backdrop, Escape &
// outside-click dismissal, close control, and focus trapping.
func Dialog(props DialogProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(dialogComponent, dialogComponentProps{
		props:    props,
		children: children,
	})
}

type overlayBodyProps[T any] struct {
	inner T
	level float64
	// leaving is set while a closed overlay plays its exit: it renders but is inert.
	leaving bool
}

func dialogComponent(c *matrix.Ctx, dp dialogComponentProps) matrix.Node {
	th := UseTheme(c)
	// Reference NeoDialog: the backdrop fades in and out over quickDuration (200ms). The card
	// itself scales 1.05 -> 1 while fading (300ms); a 5% scale is below one cell, so the card
	// appears at once and only the backdrop is animated.
	mounted, level := usePresence(c, dp.props.Open, quickMotion, quickMotion)
	if !mounted {
		return nil
	}
	if !dp.props.Open {
		// What is left of a closing dialog is its fading backdrop, if it had one.
		if dp.props.Backdrop != nil && !*dp.props.Backdrop {
			return nil
		}
		return backdropOnly(th, level, 500)
	}
	return matrix.FC(dialogBodyComponent, overlayBodyProps[dialogComponentProps]{inner: dp, level: level})
}

func dialogBodyComponent(c *matrix.Ctx, bp overlayBodyProps[dialogComponentProps]) matrix.Node {
	th := UseTheme(c)
	win := matrix.UseWindowSize(c)
	dp := bp.inner
	p := dp.props
	level := bp.level

	closeEsc := p.CloseOnEsc == nil || *p.CloseOnEsc
	closeOutside := p.CloseOnOutsideClick == nil || *p.CloseOnOutsideClick
	showBackdrop := p.Backdrop == nil || *p.Backdrop
	closable := p.Closable == nil || *p.Closable
	fallbackFocus := matrix.UseFocus(c, matrix.FocusOpts{AutoFocus: !closable})

	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		if closeEsc && ev.Key == term.KeyEscape {
			ev.StopPropagation()
			if p.OnClose != nil {
				p.OnClose()
			}
		}
	})

	w := p.Width
	if w.IsAuto() {
		w = style.Cells(min(56, max(24, win.W-6)))
	}
	elev := p.Elevation
	if elev == 0 {
		elev = 2 // nebu app dialogs (lib/ui/Dialog.svelte): filled, elevation 2
	}

	jc, ai := placementToFlex(p.Placement)
	bg := style.NoColor
	if showBackdrop {
		bg = fadedBackdrop(th, level)
	}

	// Reference NeoDialog/NeoConfirm: header, content and controls with no separators.
	card := Card(CardProps{
		Title:          p.Title,
		Closable:       closable,
		AutoFocusClose: closable,
		OnClose:        p.OnClose,
		Footer:         p.Footer,
		Elevation:      elev,
		Shadow:         true,
		Glass:          p.Glass,
		Tinted:         p.Tinted,
		Opaque:         p.Filled, // reference NeoDialog `filled`: opaque page-colour panel
		Rounded:        p.Rounded,
		Color:          p.Color,
		Width:          w,
		Height:         p.Height,
		MaxWidth:       max(20, win.W-4),
		TestID:         p.TestID,
	}, dp.children...)

	var wrapFocusID string
	if !closable {
		wrapFocusID = fallbackFocus.ID
	}

	return matrix.Portal(
		matrix.PortalProps{ZIndex: 500, FocusTrap: true},
		overlayFocusReturn(),
		matrix.Box(
			matrix.HostProps{
				TestID: testIDWithSuffix(p.TestID, "backdrop"),
				Style: style.Style{
					Width:          style.Pct(100),
					Height:         style.Pct(100),
					BG:             bg,
					JustifyContent: jc,
					AlignItems:     ai,
					Padding:        style.Pad(1),
				},
				Handlers: matrix.EventHandlers{
					OnClick: func(_ *matrix.SyntheticMouseEvent) {
						if closeOutside && p.OnClose != nil {
							p.OnClose()
						}
					},
				},
			},
			matrix.Box(
				matrix.HostProps{
					FocusID:   wrapFocusID,
					Focusable: !closable,
					Handlers: matrix.EventHandlers{
						OnClick:     func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
						OnMouseDown: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					},
				},
				card,
			),
		),
	)
}

// DialogConfirmProps configures a confirmation [DialogConfirm] modal.
type DialogConfirmProps struct {
	Open         bool
	Title        string
	Message      string
	ConfirmLabel string
	CancelLabel  string
	ConfirmColor ColorRole
	Destructive  bool
	Loading      bool
	Glass        bool
	Rounded      Radius
	TestID       string
	OnConfirm    func()
	OnCancel     func()
	OnClose      func()
}

// DialogConfirm renders a confirmation [Dialog] with Cancel and Confirm buttons. It opens and
// closes as Dialog does, backdrop fade included.
func DialogConfirm(props DialogConfirmProps) matrix.Node {
	return matrix.FC(dialogConfirmComponent, props)
}

func dialogConfirmComponent(c *matrix.Ctx, props DialogConfirmProps) matrix.Node {
	th := UseTheme(c)
	confirmLabel := props.ConfirmLabel
	if confirmLabel == "" {
		confirmLabel = "Confirm"
	}
	cancelLabel := props.CancelLabel
	if cancelLabel == "" {
		cancelLabel = "Cancel"
	}
	// Reference NeoConfirm: a flat error "Cancel" with the cancel icon and a flat success
	// "Confirm" with a trailing arrow.
	col := props.ConfirmColor
	if props.Destructive {
		col = ColorError
	} else if col == ColorDefault {
		col = ColorSuccess
	}

	onClose := props.OnClose
	if onClose == nil {
		onClose = props.OnCancel
	}
	onCancel := props.OnCancel
	if onCancel == nil {
		onCancel = props.OnClose
	}

	centerSelf := style.Style{AlignSelf: style.AlignCenter, HasAlignSelf: true}
	footer := matrix.Row(
		matrix.HostProps{Style: style.Style{Width: style.Pct(100), Gap: 1, JustifyContent: style.JustifyEnd, AlignItems: style.AlignCenter, NoShrink: true}},
		Button(ButtonProps{
			Label:    cancelLabel,
			Icon:     IconGlyph(IconCancel),
			Flat:     true,
			Color:    ColorError,
			Disabled: props.Loading,
			Rounded:  props.Rounded,
			Style:    centerSelf,
			TestID:   testIDWithSuffix(props.TestID, "cancel"),
			OnClick:  onCancel,
		}),
		Button(ButtonProps{
			Label:   confirmLabel,
			Icon:    "›", // NeoArrowButton: right chevron after the label
			Reverse: true,
			Flat:    true,
			Color:   col,
			Loading: props.Loading,
			Rounded: props.Rounded,
			Style:   centerSelf,
			TestID:  testIDWithSuffix(props.TestID, "confirm"),
			OnClick: props.OnConfirm,
		}),
	)

	// The Dialog stays mounted while closed, so that it can play its exit.
	return Dialog(DialogProps{
		Open:    props.Open,
		Title:   props.Title,
		Glass:   props.Glass,
		Rounded: props.Rounded,
		Footer:  footer,
		TestID:  props.TestID,
		OnClose: onClose,
	}, matrix.Text(props.Message, style.Style{FG: th.Palette.FG.ToStyleColor(), TextWrap: style.WrapWord}))
}

// DrawerProps configures an edge-docked Portal [Drawer].
type DrawerProps struct {
	Open                bool
	Title               string
	Placement           Placement // PlacementRight (default), PlacementLeft, PlacementTop, PlacementBottom
	Width               style.Dimension
	Height              style.Dimension
	Backdrop            *bool
	CloseOnOutsideClick *bool
	CloseOnEsc          *bool
	Elevation           int
	Glass               bool
	Tinted              bool
	Rounded             Radius
	Footer              matrix.Node
	TestID              string
	OnClose             func()
}

type drawerComponentProps struct {
	props    DrawerProps
	children []matrix.Node
}

// Drawer renders an edge-docked morphonic panel (Top, Right, Bottom, or Left) via Portal.
func Drawer(props DrawerProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(drawerComponent, drawerComponentProps{
		props:    props,
		children: children,
	})
}

func drawerComponent(c *matrix.Ctx, dp drawerComponentProps) matrix.Node {
	// Reference NeoDrawer (modal NeoDialog at an edge): the panel flies in from its edge over
	// defaultDuration (400ms) while the backdrop fades over quickDuration (200ms), and both
	// leave the same way over quickDuration. While leaving, the drawer is inert: it takes no
	// pointer events, releases its focus trap and ignores Escape, so the page underneath is
	// usable again the moment the drawer is closed.
	mounted, level := usePresence(c, dp.props.Open, slideMotion, quickMotion)
	if !mounted {
		return nil
	}
	return matrix.FC(drawerBodyComponent, overlayBodyProps[drawerComponentProps]{inner: dp, level: level, leaving: !dp.props.Open})
}

func drawerBodyComponent(c *matrix.Ctx, bp overlayBodyProps[drawerComponentProps]) matrix.Node {
	th := UseTheme(c)
	win := matrix.UseWindowSize(c)
	dp := bp.inner
	p := dp.props
	level := bp.level

	place := p.Placement
	if place == PlacementCenter {
		place = PlacementRight
	}
	closeEsc := p.CloseOnEsc == nil || *p.CloseOnEsc
	closeOutside := p.CloseOnOutsideClick == nil || *p.CloseOnOutsideClick
	showBackdrop := p.Backdrop == nil || *p.Backdrop

	leaving := bp.leaving
	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		if !leaving && closeEsc && ev.Key == term.KeyEscape {
			ev.StopPropagation()
			if p.OnClose != nil {
				p.OnClose()
			}
		}
	})

	w := p.Width
	h := p.Height
	jc := style.JustifyEnd
	ai := style.AlignStretch
	switch place {
	case PlacementLeft:
		jc, ai = style.JustifyStart, style.AlignStretch
		if w.IsAuto() {
			w = style.Cells(min(40, max(24, win.W/2)))
		}
		if h.IsAuto() {
			h = style.Pct(100)
		}
	case PlacementTop:
		jc, ai = style.JustifyStart, style.AlignStretch
		if w.IsAuto() {
			w = style.Pct(100)
		}
		if h.IsAuto() {
			h = style.Cells(min(12, max(6, win.H/2)))
		}
	case PlacementBottom:
		jc, ai = style.JustifyEnd, style.AlignStretch
		if w.IsAuto() {
			w = style.Pct(100)
		}
		if h.IsAuto() {
			h = style.Cells(min(12, max(6, win.H/2)))
		}
	default: // PlacementRight
		jc, ai = style.JustifyEnd, style.AlignStretch
		if w.IsAuto() {
			w = style.Cells(min(40, max(24, win.W/2)))
		}
		if h.IsAuto() {
			h = style.Pct(100)
		}
	}

	dir := style.Row
	if place == PlacementTop || place == PlacementBottom {
		dir = style.Column
	}
	elev := p.Elevation
	if elev == 0 {
		elev = 1 // reference NeoDrawer elevation = 1
	}
	bg := style.NoColor
	if showBackdrop {
		fade := min(1, level*float64(slideMotion)/float64(quickMotion))
		if leaving {
			fade = level // the exit runs over quickMotion already
		}
		bg = fadedBackdrop(th, fade)
	}
	pointer := style.PointerAuto
	if leaving {
		pointer = style.PointerNone
	}
	// Reference NeoDrawer is full-size, so every corner is square (border-radius: 0).
	rounded := p.Rounded
	if rounded == RadiusNM {
		rounded = RadiusNone
	}

	panel := Card(CardProps{
		Title:          p.Title,
		Closable:       true,
		AutoFocusClose: !leaving,
		OnClose:        p.OnClose,
		Footer:         p.Footer,
		Segmented:      true,
		Elevation:      elev,
		Shadow:         false,
		Glass:          p.Glass,
		Tinted:         p.Tinted,
		Rounded:        rounded,
		Width:          w,
		Height:         h,
		TestID:         p.TestID,
	}, dp.children...)

	// Slide offset in whole cells along the drawer's axis (ease-out, one step per frame). The
	// panel is placed absolutely while it moves; sizes that are not in cells skip the slide.
	panelStyle := drawerSlideStyle(place, w, h, win.W, win.H, 1-easeOutCubic(level))
	panelStyle.PointerEvents = pointer

	// Focus goes back to the page as soon as the drawer starts leaving.
	var focusReturn matrix.Node
	if !leaving {
		focusReturn = overlayFocusReturn()
	}
	return matrix.Portal(
		matrix.PortalProps{ZIndex: 510, FocusTrap: !leaving},
		focusReturn,
		matrix.Box(
			matrix.HostProps{
				TestID: testIDWithSuffix(p.TestID, "backdrop"),
				Style: style.Style{
					Width:          style.Pct(100),
					Height:         style.Pct(100),
					BG:             bg,
					FlexDirection:  dir,
					JustifyContent: jc,
					AlignItems:     ai,
					PointerEvents:  pointer,
				},
				Handlers: matrix.EventHandlers{
					OnClick: func(_ *matrix.SyntheticMouseEvent) {
						if !leaving && closeOutside && p.OnClose != nil {
							p.OnClose()
						}
					},
				},
			},
			matrix.Box(
				matrix.HostProps{
					Style: panelStyle,
					Handlers: matrix.EventHandlers{
						OnClick:     func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
						OnMouseDown: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					},
				},
				panel,
			),
		),
	)
}

// NotificationType classifies the semantic severity of a toast notification.
type NotificationType uint8

// NotificationType constants select default, info, success, warning, or error notifications.
const (
	NotificationDefault NotificationType = iota
	NotificationInfo
	NotificationSuccess
	NotificationWarning
	NotificationError
)

// NotificationItem defines a toast notification queued inside [NotificationProvider].
type NotificationItem struct {
	ID          string
	Type        NotificationType
	Title       string
	Subtitle    string
	Content     string
	Duration    time.Duration // 0 uses DefaultDur (unless Sticky is true); < 0 stays open until dismissed
	Sticky      bool          // Sticky keeps the notification open until explicitly dismissed
	Closable    *bool
	ActionLabel string
	OnAction    func()
	OnDismiss   func(id string)
}

type notifTimer struct {
	seq  uint64
	stop matrix.Cleanup
	// deadline is when a running timer fires; remaining is what is left of a paused one.
	deadline  time.Time
	remaining time.Duration
}

type notifManager struct {
	mu     sync.Mutex
	seq    uint64
	timers map[string]notifTimer
	items  map[string]NotificationItem
	// paused is true while the pointer rests on the stack (reference pauseOnHover).
	paused bool
}

// toastState is the provider's ordered toast list: live toasts and toasts playing their exit.
type toastState struct {
	entries []toastEntry
}

type toastEntry struct {
	item    NotificationItem
	leaving bool
}

func (s toastState) live() []NotificationItem {
	out := make([]NotificationItem, 0, len(s.entries))
	for _, e := range s.entries {
		if !e.leaving {
			out = append(out, e.item)
		}
	}
	return out
}

// NotificationHandle provides imperative toast methods via [UseNotifications].
type NotificationHandle struct {
	Items   []NotificationItem
	Push    func(NotificationItem) string
	Info    func(title, content string) string
	Success func(title, content string) string
	Warning func(title, content string) string
	Error   func(title, content string) string
	Dismiss func(id string)
	Clear   func()
}

var notificationContext = matrix.NewContext("NeoNotifications", NotificationHandle{
	Push:    func(NotificationItem) string { return "" },
	Info:    func(_, _ string) string { return "" },
	Success: func(_, _ string) string { return "" },
	Warning: func(_, _ string) string { return "" },
	Error:   func(_, _ string) string { return "" },
	Dismiss: func(string) {},
	Clear:   func() {},
})

// UseNotifications reads the nearest [NotificationProvider] handle.
func UseNotifications(c *matrix.Ctx) NotificationHandle {
	return matrix.UseContext(c, notificationContext)
}

// NotificationProviderProps configures a [NotificationProvider] and its overlaid [NotificationStack].
type NotificationProviderProps struct {
	Placement   Placement
	MaxVisible  int
	DefaultDur  time.Duration
	Glass       bool
	Rounded     Radius
	Elevation   int
	StackTestID string
}

type notificationProviderComponentProps struct {
	props    NotificationProviderProps
	children []matrix.Node
}

var nextNotifID atomic.Uint64

// NotificationProvider manages a queue of toast notifications and renders a Portal
// [NotificationStack] above application content with Clock-backed auto-expiration.
func NotificationProvider(props NotificationProviderProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(notificationProviderComponent, notificationProviderComponentProps{
		props:    props,
		children: children,
	})
}

func notificationProviderComponent(c *matrix.Ctx, np notificationProviderComponentProps) matrix.Node {
	p := np.props
	st, setSt := matrix.UseStateFunc(c, toastState{})
	items := st.live()
	mgrRef := matrix.UseRef(c, (*notifManager)(nil))
	if mgrRef.Current == nil {
		mgrRef.Current = &notifManager{
			timers: make(map[string]notifTimer),
			items:  make(map[string]NotificationItem),
		}
	}
	mgr := mgrRef.Current

	matrix.UseEffect(c, func() matrix.Cleanup {
		return func() {
			mgr.mu.Lock()
			stops := make([]matrix.Cleanup, 0, len(mgr.timers))
			for _, t := range mgr.timers {
				if t.stop != nil {
					stops = append(stops, t.stop)
				}
			}
			mgr.timers = make(map[string]notifTimer)
			mgr.items = make(map[string]NotificationItem)
			mgr.mu.Unlock()
			for _, stop := range stops {
				stop()
			}
		}
	}, matrix.OnMount)

	clock := func() matrix.Clock {
		if svc := c.Services(); svc != nil {
			return svc.Clock()
		}
		return nil
	}

	// startExit moves live toasts into their exit; the stack removes them once it has played.
	startExit := func(ids map[string]bool) {
		setSt(func(s toastState) toastState {
			out := make([]toastEntry, len(s.entries))
			for i, e := range s.entries {
				if ids[e.item.ID] {
					e.leaving = true
				}
				out[i] = e
			}
			return toastState{entries: out}
		})
	}

	exited := func(id string) {
		setSt(func(s toastState) toastState {
			out := make([]toastEntry, 0, len(s.entries))
			for _, e := range s.entries {
				if e.leaving && e.item.ID == id {
					continue
				}
				out = append(out, e)
			}
			return toastState{entries: out}
		})
	}

	// dismissInternal retires a live toast exactly once: it leaves the manager under the lock,
	// so a second dismiss (or its timer firing meanwhile) finds nothing; the card then plays the
	// reference exit while its OnDismiss has already fired.
	dismissInternal := func(id string, checkSeq bool, expectedSeq uint64) {
		mgr.mu.Lock()
		if checkSeq {
			t, ok := mgr.timers[id]
			if !ok || t.seq != expectedSeq {
				mgr.mu.Unlock()
				return
			}
		}
		t := mgr.timers[id]
		delete(mgr.timers, id)
		item, hadItem := mgr.items[id]
		if hadItem {
			delete(mgr.items, id)
		}
		mgr.mu.Unlock()

		if t.stop != nil {
			t.stop()
		}
		if !hadItem {
			return
		}
		startExit(map[string]bool{id: true})
		if item.OnDismiss != nil {
			item.OnDismiss(id)
		}
	}

	dismiss := func(id string) {
		dismissInternal(id, false, 0)
	}

	clearAll := func() {
		mgr.mu.Lock()
		stops := make([]matrix.Cleanup, 0, len(mgr.timers))
		for _, t := range mgr.timers {
			if t.stop != nil {
				stops = append(stops, t.stop)
			}
		}
		ids := make(map[string]bool, len(mgr.items))
		for id := range mgr.items {
			ids[id] = true
		}
		mgr.timers = make(map[string]notifTimer)
		mgr.items = make(map[string]NotificationItem)
		mgr.mu.Unlock()
		for _, stop := range stops {
			stop()
		}
		startExit(ids)
	}

	// arm schedules the auto-dismiss of id after d and records the stop handle unless the timer
	// was replaced or paused meanwhile (all under the manager lock; callbacks run outside it).
	arm := func(clk matrix.Clock, id string, seq uint64, d time.Duration) {
		stop := clk.AfterFunc(d, func() {
			dismissInternal(id, true, seq)
		})
		stale := false
		mgr.mu.Lock()
		if cur, ok := mgr.timers[id]; ok && cur.seq == seq {
			cur.stop = stop
			mgr.timers[id] = cur
		} else {
			stale = true
		}
		mgr.mu.Unlock()
		if stale && stop != nil {
			stop()
		}
	}

	// setPaused implements the reference pauseOnHover: pausing stops every running timer and
	// keeps its remaining time; resuming re-arms each with what was left. Stale callbacks of
	// stopped timers are ignored through the sequence check.
	setPaused := func(on bool) {
		clk := clock()
		if clk == nil {
			return
		}
		now := clk.Now()
		type rearm struct {
			id  string
			seq uint64
			d   time.Duration
		}
		var stops []matrix.Cleanup
		var resume []rearm
		mgr.mu.Lock()
		if mgr.paused == on {
			mgr.mu.Unlock()
			return
		}
		mgr.paused = on
		for id, t := range mgr.timers {
			mgr.seq++
			t.seq = mgr.seq
			if on {
				if t.stop != nil {
					stops = append(stops, t.stop)
				}
				t.stop = nil
				t.remaining = max(0, t.deadline.Sub(now))
			} else {
				t.deadline = now.Add(t.remaining)
				resume = append(resume, rearm{id: id, seq: t.seq, d: t.remaining})
			}
			mgr.timers[id] = t
		}
		mgr.mu.Unlock()
		for _, stop := range stops {
			stop()
		}
		for _, r := range resume {
			arm(clk, r.id, r.seq, r.d)
		}
	}

	push := func(item NotificationItem) string {
		if item.ID == "" {
			item.ID = fmt.Sprintf("notif-%d", nextNotifID.Add(1))
		}
		dur := item.Duration
		if item.Sticky || dur < 0 {
			dur = 0
		} else if dur == 0 {
			dur = p.DefaultDur
			if dur <= 0 {
				dur = 10 * time.Second // reference NeoNotificationStack duration
			}
		}

		clk := clock()
		hasTimer := dur > 0 && clk != nil

		var oldStop matrix.Cleanup
		var mySeq uint64
		running := false
		mgr.mu.Lock()
		if old, ok := mgr.timers[item.ID]; ok {
			oldStop = old.stop
			delete(mgr.timers, item.ID)
		}
		mgr.items[item.ID] = item
		if hasTimer {
			mgr.seq++
			mySeq = mgr.seq
			t := notifTimer{seq: mySeq, remaining: dur}
			if !mgr.paused {
				t.deadline = clk.Now().Add(dur)
				running = true
			}
			mgr.timers[item.ID] = t
		}
		mgr.mu.Unlock()

		if oldStop != nil {
			oldStop()
		}

		setSt(func(s toastState) toastState {
			out := make([]toastEntry, 0, len(s.entries)+1)
			for _, e := range s.entries {
				if e.item.ID != item.ID {
					out = append(out, e)
				}
			}
			return toastState{entries: append(out, toastEntry{item: item})}
		})

		if running {
			arm(clk, item.ID, mySeq, dur)
		}
		return item.ID
	}

	handle := NotificationHandle{
		Items: items,
		Push:  push,
		Info: func(title, content string) string {
			return push(NotificationItem{Type: NotificationInfo, Title: title, Content: content})
		},
		Success: func(title, content string) string {
			return push(NotificationItem{Type: NotificationSuccess, Title: title, Content: content})
		},
		Warning: func(title, content string) string {
			return push(NotificationItem{Type: NotificationWarning, Title: title, Content: content})
		},
		Error: func(title, content string) string {
			return push(NotificationItem{Type: NotificationError, Title: title, Content: content})
		},
		Dismiss: dismiss,
		Clear:   clearAll,
	}

	stack := NotificationStack(NotificationStackProps{
		Items:      items,
		Placement:  p.Placement,
		MaxVisible: p.MaxVisible,
		Glass:      p.Glass,
		Rounded:    p.Rounded,
		Elevation:  p.Elevation,
		TestID:     p.StackTestID,
		OnDismiss:  dismiss,
		OnHover:    setPaused,
		entries:    st.entries,
		onExited:   exited,
	})

	return matrix.Provider(
		notificationContext,
		handle,
		matrix.Fragment(append(slices.Clone(np.children), stack)...),
	)
}

// NotificationStackProps configures an overlaid [NotificationStack].
type NotificationStackProps struct {
	Items      []NotificationItem
	Placement  Placement
	MaxVisible int
	Glass      bool
	Rounded    Radius
	Elevation  int
	TestID     string
	OnDismiss  func(id string)
	// OnHover reports the pointer entering (true) and, after the reference 900ms delay,
	// leaving (false) the stack; NotificationProvider pauses its auto-dismiss timers with it.
	OnHover func(hovered bool)

	// entries (set by NotificationProvider) lists live and leaving toasts in push order;
	// onExited is called once a leaving toast has finished its exit motion.
	entries  []toastEntry
	onExited func(id string)
}

// NotificationStack renders stacked morphonic toast cards inside a non-blocking Portal.
// It unmounts (and its portal with it) once no toast is shown or leaving.
func NotificationStack(props NotificationStackProps) matrix.Node {
	if len(props.Items) == 0 && len(props.entries) == 0 {
		return nil
	}
	return matrix.FC(notificationStackComponent, props)
}

func notificationStackComponent(c *matrix.Ctx, p NotificationStackProps) matrix.Node {
	th := UseTheme(c)
	win := matrix.UseWindowSize(c)
	maxVis := p.MaxVisible
	if maxVis <= 0 {
		maxVis = 3 // reference NeoNotificationStack max (collapsed)
	}
	items := p.Items
	var leavingItems []NotificationItem
	if p.entries != nil {
		items = items[:0:0]
		for _, e := range p.entries {
			if e.leaving {
				leavingItems = append(leavingItems, e.item)
			} else {
				items = append(items, e.item)
			}
		}
	}
	if len(items) > maxVis {
		items = items[len(items)-maxVis:]
	}
	place := p.Placement
	if place == PlacementCenter {
		place = PlacementBottomEnd // reference default placement
	}
	jc, ai := placementToFlex(place)
	elev := p.Elevation
	if elev == 0 {
		elev = 1 // reference NeoNotificationStack elevation
	}
	fromTop := place == PlacementTop || place == PlacementTopStart || place == PlacementTopEnd

	// Reference stack: collapsed into a pile (each older toast 16px behind and 5% smaller),
	// expanded while hovered and for 900ms after the pointer leaves.
	expanded, setExpanded := matrix.UseState(c, false)
	collapseStop := matrix.UseRef[matrix.Cleanup](c, nil)
	cancelCollapse := func() {
		if collapseStop.Current != nil {
			collapseStop.Current()
			collapseStop.Current = nil
		}
	}
	// hovering mirrors the reference pauseOnHover state reported through OnHover; an unmount
	// while hovered resumes the timers so later toasts are not held forever.
	hovering := matrix.UseRef(c, false)
	onHoverRef := matrix.UseRef(c, p.OnHover)
	onHoverRef.Current = p.OnHover
	setHovering := func(on bool) {
		if hovering.Current == on {
			return
		}
		hovering.Current = on
		if onHoverRef.Current != nil {
			onHoverRef.Current(on)
		}
	}
	matrix.UseEffect(c, func() matrix.Cleanup {
		return func() {
			cancelCollapse()
			setHovering(false)
		}
	}, matrix.OnMount)
	// Entrance frames per toast id, kept at the stack so re-parenting a card between the pile
	// and the expanded column never replays its entrance.
	enterSteps := motionSteps(toastMotion)
	entered := matrix.UseRef(c, map[string]int{})
	_, bump := matrix.UseStateFunc(c, 0)
	// Measured height of every card that has been laid out: the pile places and clips each card
	// from its own height, so cards of different sizes cover one another exactly.
	heights := matrix.UseRef(c, map[string]int{})
	measureFor := func(id string) func(term.Rect) {
		return func(r term.Rect) {
			if r.H > 0 && heights.Current[id] != r.H {
				heights.Current[id] = r.H
				bump(func(n int) int { return n + 1 })
			}
		}
	}
	heightOf := func(id string) int {
		if h := heights.Current[id]; h > 0 {
			return h
		}
		return 4
	}
	// asCard remembers which toasts the collapsed pile currently draws as full cards.
	asCard := matrix.UseRef(c, map[string]bool{})
	moving := false
	for _, it := range items {
		k, seen := entered.Current[it.ID]
		if !seen {
			entered.Current[it.ID] = 0
			k = 0
		}
		if k < enterSteps {
			moving = true
		}
	}
	isLeaving := func(id string) bool {
		return slices.ContainsFunc(leavingItems, func(it NotificationItem) bool { return it.ID == id })
	}
	for id := range entered.Current {
		if !slices.ContainsFunc(items, func(it NotificationItem) bool { return it.ID == id }) && !slices.ContainsFunc(p.Items, func(it NotificationItem) bool { return it.ID == id }) && !isLeaving(id) {
			delete(entered.Current, id)
			delete(heights.Current, id)
			delete(asCard.Current, id)
		}
	}
	// Exit frames per leaving toast (reference out transition: 600ms). onExited fires once per
	// toast when its exit has played, which lets the provider drop it.
	exitK := matrix.UseRef(c, map[string]int{})
	for _, it := range leavingItems {
		if _, ok := exitK.Current[it.ID]; !ok {
			// A toast that never finished entering leaves from where it is.
			// (at least one frame, so onExited always fires).
			exitK.Current[it.ID] = min(enterSteps-1, enterSteps-min(enterSteps, entered.Current[it.ID]))
		}
		if exitK.Current[it.ID] < enterSteps {
			moving = true
		}
	}
	for id := range exitK.Current {
		if !isLeaving(id) {
			delete(exitK.Current, id)
		}
	}
	onExitedRef := matrix.UseRef(c, p.onExited)
	onExitedRef.Current = p.onExited
	iv := time.Duration(0)
	if moving {
		iv = motionFrame
	}
	matrix.UseInterval(c, iv, func() {
		for id, k := range entered.Current {
			if k < enterSteps {
				entered.Current[id] = k + 1
			}
		}
		var done []string
		for id, k := range exitK.Current {
			if k < enterSteps {
				exitK.Current[id] = k + 1
				if k+1 == enterSteps {
					done = append(done, id)
				}
			}
		}
		bump(func(n int) int { return n + 1 })
		for _, id := range done {
			if onExitedRef.Current != nil {
				onExitedRef.Current(id)
			}
		}
	})
	if len(items) == 0 && len(leavingItems) == 0 {
		return nil
	}
	exitOffset := func(id string, h int) int {
		// Reverse of the entrance: back out to 150% of the card height beyond the stack edge.
		t := float64(exitK.Current[id]) / float64(enterSteps)
		return int(math.Round(1.5 * float64(h) * (1 - easeOutCubic(1-t))))
	}

	const cardW = 36
	card := func(item NotificationItem, measure func(term.Rect), inert bool) matrix.Node {
		onDismiss := p.OnDismiss
		if inert {
			onDismiss = nil // a leaving toast cannot be dismissed again
		}
		return matrix.FC(toastCardComponent, toastCardProps{
			item: item, elev: elev, glass: p.Glass, rounded: p.Rounded, width: cardW,
			fromTop: fromTop, onDismiss: onDismiss, onMeasure: measure, th: th,
		}).WithKey("toast-" + item.ID)
	}

	var pile matrix.Node
	if expanded {
		// Expanded list in push order; a leaving toast holds its slot until its exit has
		// played, then the list closes up.
		var ordered []NotificationItem
		var leavingSet map[string]bool
		if p.entries != nil {
			leavingSet = map[string]bool{}
			for _, e := range p.entries {
				if e.leaving {
					leavingSet[e.item.ID] = true
					ordered = append(ordered, e.item)
				} else if slices.ContainsFunc(items, func(it NotificationItem) bool { return it.ID == e.item.ID }) {
					ordered = append(ordered, e.item)
				}
			}
		} else {
			ordered = items
		}
		cards := make([]matrix.Node, 0, len(ordered))
		for i := range ordered {
			idx := i
			if fromTop {
				idx = len(ordered) - 1 - i
			}
			it := ordered[idx]
			// Every card sits in the same chain (a wrapper keyed by its id, then a holder) in
			// both layouts, so expanding, collapsing or dismissing never remounts the card under
			// the pointer (which would drop the pointer-leave that ends the hover pause).
			cards = append(cards, matrix.Box(
				matrix.HostProps{Style: style.Style{Width: style.Cells(cardW), NoShrink: true}},
				matrix.Box(
					matrix.HostProps{Style: style.Style{Width: style.Cells(cardW), NoShrink: true}},
					card(it, measureFor(it.ID), leavingSet[it.ID]),
				),
			).WithKey("toast-wrap-"+it.ID))
		}
		pile = matrix.Col(matrix.HostProps{Style: style.Style{NoShrink: true}}, cards...)
	} else {
		// Collapsed pile. Pile order (oldest first): the visible live toasts and every leaving
		// toast. The front is the newest live toast, or the newest leaving one once none is live.
		var order []toastEntry
		if p.entries != nil {
			for _, e := range p.entries {
				if e.leaving || slices.ContainsFunc(items, func(it NotificationItem) bool { return it.ID == e.item.ID }) {
					order = append(order, e)
				}
			}
		} else {
			for _, it := range items {
				order = append(order, toastEntry{item: it})
			}
			for _, it := range leavingItems {
				order = append(order, toastEntry{item: it, leaving: true})
			}
		}
		frontIdx := -1
		for i := len(order) - 1; i >= 0; i-- {
			if !order[i].leaving {
				frontIdx = i
				break
			}
		}
		if frontIdx < 0 {
			frontIdx = len(order) - 1
		}

		// flight is how far a toast still is from its resting place, in rows toward the stack
		// edge: the entrance flies in from 150% of the card height beyond the edge (600ms cubic
		// ease-out) and the exit is the same motion backwards.
		flight := func(e toastEntry) int {
			h := heightOf(e.item.ID)
			if e.leaving {
				return exitOffset(e.item.ID, h)
			}
			lvl := float64(entered.Current[e.item.ID]) / float64(enterSteps)
			return int(math.Round(1.5 * float64(h) * (1 - easeOutCubic(lvl))))
		}
		inFlight := func(e toastEntry) bool {
			return e.leaving || entered.Current[e.item.ID] < enterSteps
		}

		// A toast that has been the front stays a full card for as long as everything in front of
		// it is still in flight: it keeps its place (or its own flight) and is covered row by row
		// by the card flying in over it, instead of collapsing to a sliver while that card is
		// still on its way. Once the cards in front have landed it collapses for good, until it
		// is the front again. Toasts behind the oldest card peek out one row each.
		restIdx := frontIdx
		for restIdx > 0 && inFlight(order[restIdx]) {
			restIdx--
		}
		firstCard := frontIdx
		for i := frontIdx - 1; i >= restIdx && asCard.Current[order[i].item.ID]; i-- {
			firstCard = i
		}
		for i, e := range order {
			asCard.Current[e.item.ID] = i >= firstCard
		}
		behind := order[:firstCard]
		if len(behind) > maxVis-1 {
			behind = behind[len(behind)-(maxVis-1):]
		}
		cardsOnTop := order[firstCard:]

		// Rows are measured as a distance from the stack edge (the bottom of a bottom stack, the
		// top of a top stack), which makes both placements the same arithmetic. A card of height
		// h with flight f spans [-f, h-f); toLocal turns a span into pile-local rows, the pile
		// being as tall as the front card at rest.
		frontH := heightOf(order[frontIdx].item.ID)
		toLocal := func(d0, d1 int) (top, rows int) {
			if fromTop {
				return d0, d1 - d0
			}
			return frontH - d1, d1 - d0
		}
		// The slivers sit behind the oldest card: at its resting place, or riding along while it
		// flies in (toasts pushed together arrive as one pile).
		anchor := order[firstCard]
		restH := heightOf(anchor.item.ID)
		if !anchor.leaving {
			restH -= flight(anchor)
		}
		nb := len(behind)
		reach := frontH
		layers := make([]matrix.Node, 0, nb+1+len(cardsOnTop))
		for i, e := range behind {
			// A peeking toast is a sliver: one row per level beyond the resting card, inset one
			// cell per level inside that card's visible body, reaching two rows under its edge
			// (its shadow halo and its border row) so the sliver reads as a card behind it.
			depth := nb - i
			top, rows := toLocal(restH-2, restH+depth-1)
			reach = max(reach, restH+depth-1)
			layers = append(layers, Surface(SurfaceProps{
				Elevation: elev,
				Glass:     p.Glass,
				Rounded:   p.Rounded,
				Position:  style.PositionAbsolute,
				Left:      style.IntPtr(depth + 1),
				Top:       style.IntPtr(top),
				Width:     style.Cells(cardW - 2*(depth+1)),
				Height:    style.Cells(rows),
				TestID:    testIDWithSuffix(e.item.ID, "behind"),
			}).(*matrix.Element).WithKey("toast-behind-"+e.item.ID))
		}
		// A spacer of the front card's height holds the pile in place; the cards themselves are
		// placed absolutely so a flight never drags the others along.
		layers = append(layers,
			matrix.Box(matrix.HostProps{Style: style.Style{Width: style.Cells(cardW), Height: style.Cells(frontH), NoShrink: true}}))
		// cover[i] is how far the cards in front of card i reach from the stack edge. Pixel
		// surfaces draw above text, so a card is clipped where a newer one lies over it; it
		// keeps one row under that card's translucent shadow halo, which blends over it.
		cover := make([]int, len(cardsOnTop))
		reachFront := math.MinInt
		for i := len(cardsOnTop) - 1; i >= 0; i-- {
			cover[i] = reachFront
			e := cardsOnTop[i]
			reachFront = max(reachFront, heightOf(e.item.ID)-flight(e))
		}
		for i, e := range cardsOnTop {
			h := heightOf(e.item.ID)
			f := flight(e)
			d0, d1 := -f, h-f
			if cover[i] != math.MinInt {
				d0 = max(d0, cover[i]-1)
			}
			if d1 <= d0 {
				continue // entirely behind a newer card
			}
			reach = max(reach, d1)
			top, rows := toLocal(d0, d1)
			cardTop, _ := toLocal(-f, h-f)
			layers = append(layers, matrix.Box(
				matrix.HostProps{Style: style.Style{
					Position: style.PositionAbsolute,
					Left:     style.IntPtr(0),
					Top:      style.IntPtr(top),
					Width:    style.Cells(cardW),
					Height:   style.Cells(rows),
					Overflow: style.OverflowHidden,
				}},
				matrix.Box(
					matrix.HostProps{Style: style.Style{
						Position: style.PositionAbsolute,
						Left:     style.IntPtr(0),
						Top:      style.IntPtr(cardTop - top),
						Width:    style.Cells(cardW),
					}},
					card(e.item, measureFor(e.item.ID), e.leaving),
				),
			).WithKey("toast-wrap-"+e.item.ID))
		}
		var pileStyle style.Style
		pileStyle.Width = style.Cells(cardW)
		pileStyle.NoShrink = true
		// Reserve the rows the pile shows beyond the front card's own height.
		if fromTop {
			pileStyle.Margin.Bottom = max(0, reach-frontH)
		} else {
			pileStyle.Margin.Top = max(0, reach-frontH)
		}
		pile = matrix.Col(matrix.HostProps{Style: pileStyle}, layers...)
	}

	return matrix.Portal(
		matrix.PortalProps{ZIndex: 700},
		matrix.Box(
			matrix.HostProps{
				TestID: p.TestID,
				Style: style.Style{
					Width:          style.Pct(100),
					Height:         style.Pct(100),
					PointerEvents:  style.PointerNone,
					JustifyContent: jc,
					AlignItems:     ai,
					Padding:        style.Pad(1),
				},
			},
			matrix.Box(
				matrix.HostProps{
					Style: style.Style{NoShrink: true, MaxHeight: max(1, win.H-2)},
					Handlers: matrix.EventHandlers{
						// Reference pauseOnHover: the hover that expands the pile also pauses
						// auto-dismiss; both end 900ms after the pointer leaves.
						OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) {
							cancelCollapse()
							setHovering(true)
							if !expanded {
								setExpanded(true)
							}
						},
						OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) {
							cancelCollapse()
							settle := func() {
								setExpanded(false)
								setHovering(false)
							}
							if svc := c.Services(); svc != nil && svc.Clock() != nil {
								collapseStop.Current = svc.Clock().AfterFunc(900*time.Millisecond, settle)
							} else {
								settle()
							}
						},
					},
				},
				pile,
			),
		),
	)
}

type toastCardProps struct {
	item      NotificationItem
	elev      int
	glass     bool
	rounded   Radius
	width     int
	fromTop   bool
	onDismiss func(string)
	onMeasure func(term.Rect)
	th        ThemeHandle
}

// toastCardComponent renders one reference NeoSimpleNotification: type icon, bold title,
// subtitle and content in the toast's type colour on an untinted surface, a close button, and
// the reference entrance (flies in from 150% of its height over 600ms).
func toastCardComponent(c *matrix.Ctx, tp toastCardProps) matrix.Node {
	th := tp.th
	item := tp.item

	col := ColorDefault
	icon := IconGlyph(IconInfo)
	switch item.Type {
	case NotificationInfo:
		col = ColorPrimary
	case NotificationSuccess:
		col = ColorSuccess
		icon = IconGlyph(IconSuccess)
	case NotificationWarning:
		col = ColorWarning
		icon = IconGlyph(IconWarning)
	case NotificationError:
		col = ColorError
		icon = IconGlyph(IconError)
	}
	// --neo-notification-color = the type colour; untyped toasts use the text colours.
	titleFG := th.Palette.FG.ToStyleColor()
	bodyFG := th.Palette.FGSecondary.ToStyleColor()
	iconFG := th.Palette.FG.ToStyleColor()
	if col != ColorDefault {
		roleFG := th.Palette.RoleColor(col).ToStyleColor()
		titleFG, bodyFG, iconFG = roleFG, roleFG, roleFG
	}
	closable := item.Closable == nil || *item.Closable

	var titleNode matrix.Node
	titleText := matrix.Text(item.Title, style.Style{FG: titleFG, Attrs: style.AttrBold, TextWrap: style.WrapTruncate})
	if item.Subtitle != "" {
		titleNode = matrix.Col(
			matrix.HostProps{Style: style.Style{NoShrink: true}},
			titleText,
			matrix.Text(item.Subtitle, style.Style{FG: bodyFG, TextWrap: style.WrapTruncate}),
		)
	} else {
		titleNode = titleText
	}
	header := matrix.Row(
		matrix.HostProps{Style: style.Style{Gap: 1, AlignItems: style.AlignCenter}},
		matrix.Text(icon, style.Style{FG: iconFG, Attrs: style.AttrBold, NoShrink: true}),
		titleNode,
	)
	var actionNode matrix.Node
	if item.ActionLabel != "" {
		actionNode = Button(ButtonProps{
			Label:   item.ActionLabel,
			Text:    true,
			Color:   col,
			Style:   style.Style{AlignSelf: style.AlignCenter, HasAlignSelf: true},
			TestID:  testIDWithSuffix(item.ID, "action"),
			OnClick: item.OnAction,
		})
	}

	return matrix.Box(
		matrix.HostProps{
			OnLayout: tp.onMeasure,
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
			},
		},
		Card(CardProps{
			Header:      header,
			Closable:    closable,
			CloseDimmed: true, // reference .neo-notification-close-button: opacity 0.5 at rest
			OnClose: func() {
				if tp.onDismiss != nil {
					tp.onDismiss(item.ID)
				}
			},
			Action:    actionNode,
			Elevation: tp.elev,
			Shadow:    true,
			Glass:     tp.glass,
			Rounded:   tp.rounded,
			Width:     style.Cells(tp.width),
			TestID:    item.ID,
		}, matrix.Text(item.Content, style.Style{FG: bodyFG, TextWrap: style.WrapWord})),
	)
}

// TooltipProps configures a hover-delayed floating morphonic [Tooltip].
type TooltipProps struct {
	Text      string
	Content   matrix.Node
	Placement Placement
	Delay     time.Duration
	Disabled  bool
	Glass     bool
	Tinted    bool
	Elevation int
	Rounded   Radius
	TestID    string
}

type tooltipComponentProps struct {
	props TooltipProps
	child matrix.Node
}

// Tooltip wraps child and shows a floating morphonic tooltip via Portal on hover.
func Tooltip(props TooltipProps, child matrix.Node) matrix.Node {
	return matrix.FC(tooltipComponent, tooltipComponentProps{
		props: props,
		child: child,
	})
}

func tooltipComponent(c *matrix.Ctx, tp tooltipComponentProps) matrix.Node {
	th := UseTheme(c)
	win := matrix.UseWindowSize(c)
	p := tp.props
	visible, setVisible := matrix.UseState(c, false)
	onMeasure, anchor := matrix.UseMeasure(c)
	stopRef := matrix.UseRef[matrix.Cleanup](c, nil)

	cancel := func() {
		if stopRef.Current != nil {
			stopRef.Current()
			stopRef.Current = nil
		}
	}
	matrix.UseEffect(c, func() matrix.Cleanup { return cancel }, matrix.OnMount)

	delay := p.Delay
	if delay == 0 {
		delay = 100 * time.Millisecond // reference NeoTooltip openDelay
	}

	wrapped := matrix.Box(
		matrix.HostProps{
			OnLayout: onMeasure,
			Style:    style.Style{AlignSelf: style.AlignStart, HasAlignSelf: true, NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) {
					if p.Disabled || (p.Text == "" && p.Content == nil) {
						return
					}
					cancel()
					if delay < 0 {
						setVisible(true)
						return
					}
					if svc := c.Services(); svc != nil && svc.Clock() != nil {
						stopRef.Current = svc.Clock().AfterFunc(delay, func() {
							setVisible(true)
						})
					} else {
						setVisible(true)
					}
				},
				OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) {
					cancel()
					if visible {
						setVisible(false)
					}
				},
				OnMouseDown: func(_ *matrix.SyntheticMouseEvent) {
					cancel()
					if visible {
						setVisible(false)
					}
				},
			},
		},
		tp.child,
	)

	if !visible || p.Disabled || (p.Text == "" && p.Content == nil) || anchor.Empty() {
		return matrix.Fragment(wrapped, nil)
	}

	content := p.Content
	tipW := 16
	tipH := 3
	if content == nil {
		maxLineW := 0
		for _, line := range strings.Split(p.Text, "\n") {
			if w := term.StringWidth(line); w > maxLineW {
				maxLineW = w
			}
		}
		tipW = min(44, max(8, maxLineW+4))
		wrappedLines := term.WrapText(p.Text, max(1, tipW-4), style.WrapWord)
		tipH = max(3, len(wrappedLines)+2)
		content = matrix.Text(p.Text, style.Style{FG: th.Palette.FG.ToStyleColor(), TextWrap: style.WrapWord})
	} else if p.Text != "" {
		wrappedLines := term.WrapText(p.Text, max(1, tipW-4), style.WrapWord)
		tipH = max(3, len(wrappedLines)+2)
	}
	place := p.Placement
	if place == PlacementCenter {
		place = PlacementBottom // floating-ui default placement of NeoTooltip
	}
	x, y := computePopupPos(anchor, tipW, tipH, win.W, win.H, place)
	elev := p.Elevation
	if elev == 0 {
		elev = 2
	}

	portal := matrix.Portal(
		matrix.PortalProps{ZIndex: 680},
		matrix.Box(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), PointerEvents: style.PointerNone}},
			Surface(
				SurfaceProps{
					Elevation: elev,
					Glass:     p.Glass,
					Tinted:    p.Tinted,
					Rounded:   p.Rounded,
					Position:  style.PositionAbsolute,
					Left:      style.IntPtr(x),
					Top:       style.IntPtr(y),
					Width:     style.Cells(tipW),
					Padding:   style.PadXY(1, 0),
					TestID:    p.TestID,
				},
				content,
			),
		),
	)
	return matrix.Fragment(wrapped, portal)
}

// MenuItem defines one selectable entry or divider in a [Menu].
type MenuItem struct {
	ID       string
	Label    string
	Icon     string
	Shortcut string
	Color    ColorRole
	Disabled bool
	Divider  bool
	OnSelect func()
}

// MenuProps configures a trigger-anchored floating morphonic [Menu].
type MenuProps struct {
	Open          *bool
	Items         []MenuItem
	Trigger       matrix.Node
	Placement     Placement
	Width         style.Dimension
	CloseOnSelect *bool
	Elevation     int
	Glass         bool
	Rounded       Radius
	TestID        string
	OnOpenChange  func(bool)
	OnSelect      func(MenuItem)
}

// Menu renders Trigger paired with a Portal floating morphonic menu list supporting
// keyboard Up/Down/Enter/Escape and mouse hover/click selection.
func Menu(props MenuProps) matrix.Node {
	return matrix.FC(menuComponent, props)
}

func menuComponent(c *matrix.Ctx, p MenuProps) matrix.Node {
	th := UseTheme(c)
	win := matrix.UseWindowSize(c)
	openState, setOpenState := matrix.UseState(c, false)
	isOpen := openState
	if p.Open != nil {
		isOpen = *p.Open
	}
	hiIdx, setHiIdx := matrix.UseState(c, 0)
	listTop := matrix.UseRef(c, 0) // first item row the open menu shows
	onMeasure, anchor := matrix.UseMeasure(c)
	prevFocusRef := matrix.UseRef(c, "")
	wasOpenRef := matrix.UseRef(c, false)
	svc := c.Services()
	if isOpen && !wasOpenRef.Current {
		if svc != nil {
			prevFocusRef.Current = svc.ActiveFocusID()
		}
		wasOpenRef.Current = true
	}
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		if !isOpen && wasOpenRef.Current {
			wasOpenRef.Current = false
			prevID := prevFocusRef.Current
			prevFocusRef.Current = ""
			if prevID != "" && svc != nil {
				svc.SetFocus(prevID)
			}
		}
		return nil
	}, isOpen)

	setOpen := func(next bool) {
		if p.Open == nil {
			setOpenState(next)
		}
		if p.OnOpenChange != nil {
			p.OnOpenChange(next)
		}
	}

	closeOnSel := p.CloseOnSelect == nil || *p.CloseOnSelect
	selectItem := func(it MenuItem) {
		if it.Disabled || it.Divider {
			return
		}
		if closeOnSel {
			setOpen(false)
		}
		if it.OnSelect != nil {
			it.OnSelect()
		}
		if p.OnSelect != nil {
			p.OnSelect(it)
		}
	}

	moveHighlight := func(delta int) {
		if len(p.Items) == 0 {
			return
		}
		for step := 1; step <= len(p.Items); step++ {
			cand := (hiIdx + delta*step + len(p.Items)*len(p.Items)) % len(p.Items)
			if !p.Items[cand].Divider && !p.Items[cand].Disabled {
				setHiIdx(cand)
				return
			}
		}
	}

	var triggerNode matrix.Node
	if p.Trigger != nil {
		triggerNode = matrix.Box(
			matrix.HostProps{
				OnLayout: onMeasure,
				TestID:   testIDWithSuffix(p.TestID, "trigger"),
				Style:    style.Style{AlignSelf: style.AlignStart, HasAlignSelf: true, NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						setOpen(!isOpen)
					},
				},
			},
			p.Trigger,
		)
	}

	if !isOpen || (p.Trigger != nil && anchor.Empty()) {
		return matrix.Fragment(triggerNode, nil)
	}

	menuW := 26
	if w, ok := resolvedCells(p.Width); ok && w > 0 {
		menuW = w
	}
	// A menu taller than the window shows a slice of its items, scrolled so the highlighted
	// one stays in view.
	shown := len(p.Items)
	if win.H > 2 && shown > 0 {
		shown = max(1, min(shown, win.H-2))
	}
	top := listTop.Current
	switch {
	case hiIdx < top:
		top = hiIdx
	case hiIdx >= top+shown:
		top = hiIdx - shown + 1
	}
	top = max(0, min(top, len(p.Items)-shown))
	listTop.Current = top
	menuH := shown + 2
	place := p.Placement
	if place == PlacementCenter {
		place = PlacementBottomStart
	}
	x, y := computePopupPos(anchor, menuW, menuH, win.W, win.H, place)
	elev := p.Elevation
	if elev == 0 {
		elev = 3
	}

	portal := matrix.Portal(
		matrix.PortalProps{ZIndex: 650, FocusTrap: true},
		matrix.FC(menuOverlayComponent, menuOverlayProps{
			props:         p,
			th:            th,
			x:             x,
			y:             y,
			menuW:         menuW,
			elev:          elev,
			top:           top,
			shown:         shown,
			hiIdx:         hiIdx,
			setHiIdx:      setHiIdx,
			setOpen:       setOpen,
			selectItem:    selectItem,
			moveHighlight: moveHighlight,
		}),
	)

	return matrix.Fragment(triggerNode, portal)
}

type menuOverlayProps struct {
	props         MenuProps
	th            ThemeHandle
	x, y          int
	menuW, elev   int
	top, shown    int // the slice of items on screen
	hiIdx         int
	setHiIdx      func(int)
	setOpen       func(bool)
	selectItem    func(MenuItem)
	moveHighlight func(int)
}

func menuOverlayComponent(c *matrix.Ctx, mp menuOverlayProps) matrix.Node {
	p := mp.props
	th := mp.th
	focus := matrix.UseFocus(c, matrix.FocusOpts{AutoFocus: true})

	rows := make([]matrix.Node, 0, mp.shown)
	for i, it := range p.Items[mp.top : mp.top+mp.shown] {
		idx := mp.top + i
		item := it
		if item.Divider {
			rows = append(rows, Divider(DividerProps{Elevation: -2}).(*matrix.Element).WithKey(fmt.Sprintf("div-%d", idx)))
			continue
		}
		// A disabled item is never drawn highlighted: the arrow keys and the pointer pass it by,
		// though the menu may open with the highlight on it.
		isHi := idx == mp.hiIdx && !item.Disabled
		bg := style.NoColor
		fg := th.Palette.FG.ToStyleColor()
		if item.Color != ColorDefault {
			fg = th.Palette.RoleColor(item.Color).ToStyleColor()
		}
		if isHi {
			// Reference list items are flat buttons pressed to inset-1 on hover/focus with the
			// highlight text colour (NeoListBaseItem elevation 0, hover -1).
			bg = th.Palette.BGInset.ToStyleColor()
			if item.Color == ColorDefault {
				fg = th.Palette.FGHighlight.ToStyleColor()
			}
		}
		if item.Disabled {
			fg = th.Palette.FGDisabled.BlendOver(th.Palette.BG).ToStyleColor()
		}
		lbl := item.Label
		if item.Icon != "" {
			lbl = item.Icon + " " + lbl
		}
		rows = append(rows, matrix.Row(
			matrix.HostProps{
				TestID: testIDWithSuffix(p.TestID, "item-"+item.ID),
				Style: style.Style{
					BG:             bg,
					Height:         style.Cells(1),
					Padding:        style.PadXY(1, 0),
					JustifyContent: style.JustifySpaceBetween,
					NoShrink:       true,
				},
				Handlers: matrix.EventHandlers{
					OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) {
						if !item.Disabled {
							mp.setHiIdx(idx)
						}
					},
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						mp.selectItem(item)
					},
				},
			},
			matrix.Text(lbl, style.Style{FG: fg, TextWrap: style.WrapTruncate}),
			func() matrix.Node {
				if item.Shortcut == "" {
					return nil
				}
				return matrix.Text(item.Shortcut, style.Style{FG: th.Palette.FGSecondary.ToStyleColor(), NoShrink: true})
			}(),
		).WithKey("item-"+item.ID))
	}

	return matrix.Box(
		matrix.HostProps{
			Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(_ *matrix.SyntheticMouseEvent) { mp.setOpen(false) },
			},
		},
		Surface(
			SurfaceProps{
				Elevation: mp.elev,
				Shadow:    false,
				Glass:     p.Glass,
				Rounded:   p.Rounded,
				Position:  style.PositionAbsolute,
				Left:      style.IntPtr(mp.x),
				Top:       style.IntPtr(mp.y),
				Width:     style.Cells(mp.menuW),
				FocusID:   focus.ID,
				Focusable: true,
				TestID:    testIDWithSuffix(p.TestID, "list"),
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					OnClick:     func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
					// The wheel walks the highlight, which scrolls a long menu.
					OnWheel: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						switch ev.Action {
						case term.MouseWheelUp:
							mp.moveHighlight(-1)
						case term.MouseWheelDown:
							mp.moveHighlight(1)
						}
					},
					OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
						switch ev.Key {
						case term.KeyEscape:
							ev.StopPropagation()
							mp.setOpen(false)
						case term.KeyUp:
							ev.StopPropagation()
							mp.moveHighlight(-1)
						case term.KeyDown:
							ev.StopPropagation()
							mp.moveHighlight(1)
						case term.KeyEnter:
							ev.StopPropagation()
							if mp.hiIdx >= 0 && mp.hiIdx < len(p.Items) {
								mp.selectItem(p.Items[mp.hiIdx])
							}
						}
					},
				},
			},
			rows...,
		),
	)
}

func placementToFlex(p Placement) (style.JustifyContent, style.AlignItems) {
	switch p {
	case PlacementTop:
		return style.JustifyStart, style.AlignCenter
	case PlacementTopStart:
		return style.JustifyStart, style.AlignStart
	case PlacementTopEnd:
		return style.JustifyStart, style.AlignEnd
	case PlacementBottom:
		return style.JustifyEnd, style.AlignCenter
	case PlacementBottomStart:
		return style.JustifyEnd, style.AlignStart
	case PlacementBottomEnd:
		return style.JustifyEnd, style.AlignEnd
	case PlacementLeft:
		return style.JustifyCenter, style.AlignStart
	case PlacementRight:
		return style.JustifyCenter, style.AlignEnd
	default: // PlacementCenter
		return style.JustifyCenter, style.AlignCenter
	}
}

func computePopupPos(anchor term.Rect, popW, popH, winW, winH int, p Placement) (int, int) {
	if winW <= 0 {
		winW = 80
	}
	if winH <= 0 {
		winH = 24
	}
	var x, y int
	// floating-ui semantics: Top/Bottom centre on the anchor horizontally, Left/Right centre
	// vertically; *Start/*End align the matching edges.
	switch p {
	case PlacementTop, PlacementTopStart:
		x = anchor.X
		if p == PlacementTop {
			x = anchor.X + (anchor.W-popW)/2
		}
		y = anchor.Y - popH
		if y < 0 && anchor.Y+anchor.H+popH <= winH {
			y = anchor.Y + anchor.H
		}
	case PlacementTopEnd:
		x = anchor.X + anchor.W - popW
		y = anchor.Y - popH
		if y < 0 && anchor.Y+anchor.H+popH <= winH {
			y = anchor.Y + anchor.H
		}
	case PlacementRight:
		x = anchor.X + anchor.W
		y = anchor.Y + (anchor.H-popH)/2
		if x+popW > winW && anchor.X-popW >= 0 {
			x = anchor.X - popW
		}
	case PlacementLeft:
		x = anchor.X - popW
		y = anchor.Y + (anchor.H-popH)/2
		if x < 0 && anchor.X+anchor.W+popW <= winW {
			x = anchor.X + anchor.W
		}
	case PlacementBottomEnd:
		x = anchor.X + anchor.W - popW
		y = anchor.Y + anchor.H
		if y+popH > winH && anchor.Y-popH >= 0 {
			y = anchor.Y - popH
		}
	default: // PlacementBottom, PlacementBottomStart
		x = anchor.X
		if p == PlacementBottom {
			x = anchor.X + (anchor.W-popW)/2
		}
		y = anchor.Y + anchor.H
		if y+popH > winH && anchor.Y-popH >= 0 {
			y = anchor.Y - popH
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

// Motion timings of the reference library (utils/transition.utils.ts): quickDuration 200ms,
// shortDuration 300ms, defaultDuration 400ms, and the 600ms notification fly.
const (
	motionFrame = time.Second / 30
	quickMotion = 200 * time.Millisecond
	slideMotion = 400 * time.Millisecond
	toastMotion = 600 * time.Millisecond
)

func motionSteps(d time.Duration) int {
	return max(1, int((d+motionFrame-1)/motionFrame))
}

// usePresence drives a time-bounded enter/exit transition: level climbs 0 -> 1 in whole frames
// over enter while open and falls back to 0 over exit after close. mounted stays true until the
// exit has finished. The interval only runs while the level is moving, so a settled overlay
// emits no frames, and the level only takes values k/steps so frames repeat exactly.
func usePresence(c *matrix.Ctx, open bool, enter, exit time.Duration) (mounted bool, level float64) {
	inSteps, outSteps := motionSteps(enter), motionSteps(exit)
	// k counts enter frames 0..inSteps; leaving maps the current level onto exit frames.
	type presence struct {
		k    int
		open bool
	}
	st, setSt := matrix.UseStateFunc(c, presence{})
	if open != st.open {
		next := presence{open: open}
		if open {
			next.k = int(math.Round(float64(st.k) / float64(outSteps) * float64(inSteps)))
		} else {
			next.k = int(math.Round(float64(st.k) / float64(inSteps) * float64(outSteps)))
		}
		if !open && st.k == 0 {
			next.k = 0
		}
		setSt(func(presence) presence { return next })
		st = next
	}
	target, steps := 0, outSteps
	if st.open {
		target, steps = inSteps, inSteps
	}
	iv := time.Duration(0)
	if st.k != target {
		iv = motionFrame
	}
	matrix.UseInterval(c, iv, func() {
		setSt(func(cur presence) presence {
			if cur.open && cur.k < inSteps {
				cur.k++
			} else if !cur.open && cur.k > 0 {
				cur.k--
			}
			return cur
		})
	})
	return st.open || st.k > 0, clamp01(float64(st.k) / float64(steps))
}

// focusReturnState is what a modal overlay remembers about keyboard focus.
type focusReturnState struct {
	prev    string // focus just before the overlay's content mounted
	settled string // focus after the overlay's latest commit
}

// overlayFocusReturn hands keyboard focus back to the element that held it before a modal
// overlay opened, as a closing dialog does. Mount it as the first child of the overlay's
// Portal for as long as the overlay is interactive: its layout effect runs before the
// controls inside register (so it sees the focus from before the overlay) and its cleanup
// before they unregister (so it still sees which of them holds focus). A focus move made by
// the action that closed the overlay is kept.
func overlayFocusReturn() matrix.Node {
	return matrix.FC0(overlayFocusReturnComponent)
}

type focusChangeSubscriber interface {
	SubscribeFocus(fn func(activeID string)) matrix.Cleanup
}

func overlayFocusReturnComponent(c *matrix.Ctx) matrix.Node {
	svc := c.Services()
	st := matrix.UseRef(c, focusReturnState{})
	active := func() string {
		if svc == nil {
			return ""
		}
		return svc.ActiveFocusID()
	}
	// Re-render on every focus move so settled follows the focus inside the overlay.
	now := matrix.UseSyncExternalStore(c, func(onChange func()) matrix.Cleanup {
		if fs, ok := svc.(focusChangeSubscriber); ok {
			return fs.SubscribeFocus(func(string) { onChange() })
		}
		return nil
	}, active)
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		if svc == nil {
			return nil
		}
		st.Current.prev = svc.ActiveFocusID()
		st.Current.settled = st.Current.prev
		return func() {
			if cur := svc.ActiveFocusID(); cur == "" || cur == st.Current.settled {
				svc.SetFocus(st.Current.prev)
			}
		}
	}, matrix.OnMount)
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		st.Current.settled = active()
		return nil
	}, now)
	return nil
}

func easeOutCubic(t float64) float64 {
	t = clamp01(t)
	u := 1 - t
	return 1 - u*u*u
}

// backdropFadeSteps is how many distinct strengths the backdrop passes through while fading.
// Every strength re-tints (and, the first time, re-uploads) each pixel image under the scrim,
// so the 200ms fade uses a few even steps rather than one per frame.
const backdropFadeSteps = 4

// fadedBackdrop scales the palette backdrop's alpha by level (the reference fades the backdrop
// in and out over 200ms), snapped up to one of backdropFadeSteps strengths.
func fadedBackdrop(th ThemeHandle, level float64) style.Color {
	b := th.Palette.Backdrop
	level = math.Ceil(clamp01(level)*backdropFadeSteps) / backdropFadeSteps
	return b.WithAlpha(b.A * level).ToStyleColor()
}

// backdropOnly renders the fading backdrop left behind while a closed overlay finishes its exit.
// It takes no pointer events and holds no focus.
func backdropOnly(th ThemeHandle, level float64, z int) matrix.Node {
	return matrix.Portal(
		matrix.PortalProps{ZIndex: z},
		matrix.Box(matrix.HostProps{Style: style.Style{
			Width:         style.Pct(100),
			Height:        style.Pct(100),
			BG:            fadedBackdrop(th, level),
			PointerEvents: style.PointerNone,
		}}),
	)
}

// drawerSlideStyle positions a drawer panel absolutely along its edge, pushed out by frac of
// its size (in whole cells). Sizes that do not resolve to cells keep flex placement.
func drawerSlideStyle(place Placement, w, h style.Dimension, winW, winH int, frac float64) style.Style {
	var st style.Style
	cw, okW := resolvedCells(w)
	ch, okH := resolvedCells(h)
	switch place {
	case PlacementLeft, PlacementRight:
		if !okW {
			return st
		}
		off := int(math.Round(frac * float64(cw)))
		x := -off
		if place == PlacementRight {
			x = winW - cw + off
		}
		st.Position, st.Left, st.Top = style.PositionAbsolute, style.IntPtr(x), style.IntPtr(0)
		st.Width, st.Height = style.Cells(cw), style.Cells(max(1, winH))
	default:
		if !okH {
			return st
		}
		off := int(math.Round(frac * float64(ch)))
		y := -off
		if place == PlacementBottom {
			y = winH - ch + off
		}
		st.Position, st.Left, st.Top = style.PositionAbsolute, style.IntPtr(0), style.IntPtr(y)
		st.Width, st.Height = style.Cells(max(1, winW)), style.Cells(ch)
	}
	return st
}
