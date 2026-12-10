package neo

import (
	"fmt"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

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
