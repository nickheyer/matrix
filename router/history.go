package router

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nickheyer/matrix"
)

const maxRedirects = 10

// GuardAction identifies the decision returned by a [GuardFunc].
type GuardAction uint8

// GuardAction constants specify how a route guard handles a pending navigation.
const (
	GuardAllow GuardAction = iota
	GuardDeny
	GuardRedirect
)

// GuardResult represents the outcome of a route enter or leave [GuardFunc].
// The zero value allows navigation.
type GuardResult struct {
	action     GuardAction
	reason     string
	redirectTo string
}

// Allow permits navigation to proceed.
func Allow() GuardResult {
	return GuardResult{action: GuardAllow}
}

// Deny blocks navigation with an explanatory reason.
func Deny(reason string) GuardResult {
	return GuardResult{action: GuardDeny, reason: reason}
}

// Redirect cancels the current target and redirects navigation to to.
func Redirect(to string) GuardResult {
	return GuardResult{action: GuardRedirect, redirectTo: to}
}

// Action returns the [GuardAction] decision represented by r.
func (r GuardResult) Action() GuardAction {
	return r.action
}

// Reason returns the denial reason when r.Action() is [GuardDeny].
func (r GuardResult) Reason() string {
	return r.reason
}

// RedirectTo returns the redirect target when r.Action() is [GuardRedirect].
func (r GuardResult) RedirectTo() string {
	return r.redirectTo
}

// Allowed reports whether r allows navigation without blocking or redirecting.
func (r GuardResult) Allowed() bool {
	return r.action == GuardAllow
}

// NavAction identifies the navigation operation triggering a guard or transition.
type NavAction uint8

// NavAction constants enumerate history navigation operations.
const (
	NavPush NavAction = iota
	NavReplace
	NavBack
	NavForward
	NavGo
)

// String returns a human-readable name for the navigation action.
func (a NavAction) String() string {
	switch a {
	case NavPush:
		return "push"
	case NavReplace:
		return "replace"
	case NavBack:
		return "back"
	case NavForward:
		return "forward"
	case NavGo:
		return "go"
	default:
		return "unknown"
	}
}

// GuardContext supplies route, location, parameter, and metadata context to a [GuardFunc].
type GuardContext struct {
	From    Location
	To      Location
	Params  Params
	Query   QueryParams
	Route   Route
	Matches []Match
	Action  NavAction
	Meta    map[string]any
}

// GuardFunc evaluates whether a route enter or leave transition is permitted.
type GuardFunc func(ctx GuardContext) GuardResult

// NavOption configures a single navigation call such as [History.Push] or [History.Replace].
type NavOption func(*navOptions)

type navOptions struct {
	state      any
	hasState   bool
	replace    bool
	focusID    string
	hasFocusID bool
	key        string
}

// WithState attaches arbitrary in-memory state to the target [Location].
func WithState(state any) NavOption {
	return func(o *navOptions) {
		o.state = state
		o.hasState = true
	}
}

// WithReplace replaces the current history entry instead of pushing a new entry.
func WithReplace() NavOption {
	return func(o *navOptions) {
		o.replace = true
	}
}

// WithFocusID sets the initial focus ID recorded for the destination history entry.
func WithFocusID(id string) NavOption {
	return func(o *navOptions) {
		o.focusID = id
		o.hasFocusID = true
	}
}

// WithKey assigns an explicit unique key to the destination [Location].
func WithKey(key string) NavOption {
	return func(o *navOptions) {
		o.key = key
	}
}

// HistoryEntry records a single visited location and its saved focus target in a [History] stack.
type HistoryEntry struct {
	Location Location `json:"location"`
	FocusID  string   `json:"focus_id,omitempty"`
	Title    string   `json:"title,omitempty"`
}

// Snapshot is a JSON-serializable representation of a [History] stack for deep-link persistence.
type Snapshot struct {
	Entries []HistoryEntry `json:"entries"`
	Index   int            `json:"index"`
}

// HistoryOption configures a [History] created via [NewHistory].
type HistoryOption func(*History)

// WithRoutes compiles and attaches routes to a standalone [History] for guard and redirect evaluation.
func WithRoutes(routes []Route) HistoryOption {
	return func(h *History) {
		h.matcher = NewMatcher(routes)
	}
}

// WithOnNavigate registers a callback invoked after every successful navigation.
func WithOnNavigate(fn func(from, to Location)) HistoryOption {
	return func(h *History) {
		h.onNavigate = fn
	}
}

// WithOnBlocked registers a callback invoked whenever a guard denies navigation.
func WithOnBlocked(fn func(reason string, to Location)) HistoryOption {
	return func(h *History) {
		h.onBlocked = fn
	}
}

// WithFocusReader attaches a callback that returns the active focus ID when navigating away.
func WithFocusReader(fn func() string) HistoryOption {
	return func(h *History) {
		h.focusReader = fn
	}
}

// History is a thread-safe navigation stack managing history entries, route guards,
// per-entry focus snapshots, and JSON deep-link state serialization. When navigations
// overlap (one is requested while the guards of another still run), a Push or Replace
// requested last wins and is evaluated against the location the history has reached by
// then; a Back, Forward or Go that another navigation overtook reports false.
type History struct {
	mu            sync.RWMutex
	entries       []HistoryEntry
	index         int
	version       uint64
	keySeq        uint64
	restoreSeq    uint64
	restoreFocus  string
	blockedReason string
	// initialSynced reports that the current entry has been resolved through the route table
	// (redirects and enter guards). A navigation made while no routes are attached leaves it
	// false, so the Router that binds next resolves the entry before showing it.
	initialSynced bool
	// navSeq counts committed changes to entries or index. A navigation records it before
	// running guards (outside the lock); if it changed by the time the guards return, they
	// were evaluated against a state that no longer exists and the navigation is not
	// committed as is (see navStateLocked).
	navSeq uint64
	// navTicket numbers navigations and snapshot restores in the order they start;
	// committedTicket is the number of the most recently started one that has committed.
	navTicket       uint64
	committedTicket uint64
	// denied reports that an enter guard denied the current entry when it was resolved as the
	// initial (or restored) location, so there is no screen that may be shown for it.
	denied bool

	matcher     *Matcher
	onNavigate  func(from, to Location)
	onBlocked   func(reason string, to Location)
	focusReader func() string

	// The Router component bound to this history (routerToken names it), and what it
	// currently contributes: see routerBinding.
	routerToken uint64
	router      *routerBinding

	subsMu sync.Mutex
	subs   map[uint64]func()
	subSeq uint64
}

// NewHistory creates a [History] initialized at initialPath (defaulting to "/").
func NewHistory(initialPath string, opts ...HistoryOption) *History {
	loc := ParseLocation(initialPath)
	loc.Key = "loc-1"
	h := &History{
		entries: []HistoryEntry{{Location: loc}},
		index:   0,
		version: 1,
		keySeq:  1,
		subs:    make(map[uint64]func()),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(h)
		}
	}
	if h.matcher != nil {
		h.resolveInitial()
	}
	return h
}

func (h *History) nextKeyLocked() string {
	h.keySeq++
	return fmt.Sprintf("loc-%d", h.keySeq)
}

// observeKeyLocked advances the key sequence past a key of the generated "loc-N" form that
// entered the stack from outside (WithKey or a restored snapshot), so generated keys never
// collide with it.
func (h *History) observeKeyLocked(key string) {
	n, ok := strings.CutPrefix(key, "loc-")
	if !ok {
		return
	}
	if v, err := strconv.ParseUint(n, 10, 64); err == nil && v < 1<<62 && v > h.keySeq {
		h.keySeq = v
	}
}

// Push navigates to a new destination, truncating any forward history entries.
// Pass [WithReplace] to replace the current entry in place.
func (h *History) Push(to string, opts ...NavOption) {
	var cfg navOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.replace {
		h.navigate(to, NavReplace, cfg)
		return
	}
	h.navigate(to, NavPush, cfg)
}

// Replace navigates to to by replacing the current history entry in place without
// truncating forward entries.
func (h *History) Replace(to string, opts ...NavOption) {
	var cfg navOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	cfg.replace = true
	h.navigate(to, NavReplace, cfg)
}

// Back navigates one step backward in the history stack, returning false if at the start
// or blocked by a guard.
func (h *History) Back() bool {
	return h.Go(-1)
}

// Forward navigates one step forward in the history stack, returning false if at the end
// or blocked by a guard.
func (h *History) Forward() bool {
	return h.Go(1)
}

// Go moves delta entries relative to the current history index, returning false if out of
// bounds, delta is zero, or a guard blocks the transition.
func (h *History) Go(delta int) bool {
	if delta == 0 {
		return false
	}
	action := NavGo
	switch delta {
	case -1:
		action = NavBack
	case 1:
		action = NavForward
	}

	h.mu.Lock()
	nextIdx := h.index + delta
	if nextIdx < 0 || nextIdx >= len(h.entries) {
		h.mu.Unlock()
		return false
	}
	h.navTicket++
	ticket := h.navTicket
	fromEntry := h.entries[h.index]
	targetEntry := h.entries[nextIdx]
	startSeq := h.navSeq
	matcher := h.activeMatcherLocked()
	focusRead := h.activeFocusReaderLocked()
	h.mu.Unlock()

	resolvedLoc, title, redirected, blockedReason, blocked := h.evaluateTransition(action, fromEntry.Location, targetEntry.Location, matcher)
	if blocked {
		h.recordBlocked(ticket, startSeq, blockedReason, targetEntry.Location)
		return false
	}

	var curFocus string
	if focusRead != nil {
		curFocus = focusRead()
	}

	var onNavList []func(Location, Location)
	h.mu.Lock()
	// A relative move is not re-evaluated once the stack changed under it: the caller learns
	// from the false result that it did not happen.
	if h.navStateLocked(ticket, startSeq) == navCurrent && nextIdx < len(h.entries) {
		h.entries[h.index].FocusID = curFocus
		h.index = nextIdx
		h.blockedReason = ""
		h.denied = false
		h.initialSynced = matcher != nil
		h.navSeq++
		h.committedTicket = ticket
		if redirected {
			if resolvedLoc.Key == "" {
				resolvedLoc.Key = h.nextKeyLocked()
			}
			h.entries[nextIdx].Location = resolvedLoc
			h.entries[nextIdx].FocusID = ""
			h.entries[nextIdx].Title = title
			h.restoreFocus = ""
		} else {
			h.entries[nextIdx].Location = h.entries[nextIdx].Location.normalized()
			if title != "" {
				h.entries[nextIdx].Title = title
			}
			h.restoreFocus = h.entries[nextIdx].FocusID
			if h.restoreFocus != "" {
				h.restoreSeq++
			}
		}
		h.version++
		onNavList = h.navigateCallbacksLocked()
	} else {
		h.mu.Unlock()
		return false
	}
	toLoc := h.entries[h.index].Location
	h.mu.Unlock()

	for _, fn := range onNavList {
		fn(fromEntry.Location, toLoc)
	}
	h.notify()
	return true
}

// CanGoBack reports whether [History.Back] has a previous entry available.
func (h *History) CanGoBack() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.index > 0
}

// CanGoForward reports whether [History.Forward] has a next entry available.
func (h *History) CanGoForward() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.index >= 0 && h.index < len(h.entries)-1
}

// Current returns a copy of the active [HistoryEntry].
func (h *History) Current() HistoryEntry {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.index < 0 || h.index >= len(h.entries) {
		return HistoryEntry{}
	}
	e := h.entries[h.index]
	e.Location = e.Location.normalized()
	return e
}

// Entries returns a defensive copy of all entries in the history stack.
func (h *History) Entries() []HistoryEntry {
	h.mu.RLock()
	defer h.mu.RUnlock()
	cp := make([]HistoryEntry, len(h.entries))
	for i, e := range h.entries {
		e.Location = e.Location.normalized()
		cp[i] = e
	}
	return cp
}

// Index returns the zero-based index of the current entry in [History.Entries].
func (h *History) Index() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.index
}

// BlockedReason returns the most recent guard denial reason, or "" if the last navigation succeeded.
func (h *History) BlockedReason() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.blockedReason
}

// Snapshot returns a serializable [Snapshot] of the current history stack and index.
func (h *History) Snapshot() Snapshot {
	h.mu.RLock()
	defer h.mu.RUnlock()
	cp := make([]HistoryEntry, len(h.entries))
	for i, e := range h.entries {
		loc := e.Location.normalized()
		if loc.State != nil {
			if _, err := json.Marshal(loc.State); err != nil {
				loc.State = nil
			}
		}
		e.Location = loc
		cp[i] = e
	}
	return Snapshot{
		Entries: cp,
		Index:   h.index,
	}
}

// RestoreSnapshot replaces the history stack and active index with snap.
func (h *History) RestoreSnapshot(snap Snapshot) error {
	if len(snap.Entries) == 0 {
		return errors.New("router: cannot restore empty history snapshot")
	}
	if snap.Index < 0 || snap.Index >= len(snap.Entries) {
		return fmt.Errorf("router: snapshot index %d out of range [0, %d)", snap.Index, len(snap.Entries))
	}

	entries := make([]HistoryEntry, len(snap.Entries))
	seenKeys := make(map[string]bool, len(snap.Entries))
	h.mu.Lock()
	for i, e := range snap.Entries {
		loc := e.Location.normalized()
		if seenKeys[loc.Key] {
			loc.Key = "" // duplicate key: the entry gets a fresh one below
		}
		seenKeys[loc.Key] = true
		h.observeKeyLocked(loc.Key)
		e.Location = loc
		entries[i] = e
	}
	for i := range entries {
		if entries[i].Location.Key == "" {
			entries[i].Location.Key = h.nextKeyLocked()
		}
	}
	h.entries = entries
	h.index = snap.Index
	h.blockedReason = ""
	h.denied = false
	h.initialSynced = false
	h.restoreFocus = entries[snap.Index].FocusID
	if h.restoreFocus != "" {
		h.restoreSeq++
	}
	h.navSeq++
	// The restored stack supersedes every navigation still running its guards.
	h.navTicket++
	h.committedTicket = h.navTicket
	h.version++
	h.mu.Unlock()

	// The restored current entry is a deep link: it passes through redirects and enter guards
	// exactly like the initial location of a new History.
	h.resolveInitial()
	h.notify()
	return nil
}

// EncodeState serializes the history stack, index, and serializable locations to JSON.
func (h *History) EncodeState() ([]byte, error) {
	return json.Marshal(h.Snapshot())
}

// RestoreState decodes a JSON snapshot produced by [History.EncodeState] and replaces the
// active history stack.
func (h *History) RestoreState(data []byte) error {
	var snap Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return fmt.Errorf("router: invalid history snapshot: %w", err)
	}
	return h.RestoreSnapshot(snap)
}

// Subscribe registers fn to run whenever the history state changes and returns a cleanup
// function compatible with [matrix.UseSyncExternalStore].
func (h *History) Subscribe(fn func()) matrix.Cleanup {
	if fn == nil {
		return func() {}
	}
	h.subsMu.Lock()
	h.subSeq++
	id := h.subSeq
	if h.subs == nil {
		h.subs = make(map[uint64]func())
	}
	h.subs[id] = fn
	h.subsMu.Unlock()

	return func() {
		h.subsMu.Lock()
		delete(h.subs, id)
		h.subsMu.Unlock()
	}
}

func (h *History) notify() {
	h.subsMu.Lock()
	fns := make([]func(), 0, len(h.subs))
	for _, fn := range h.subs {
		fns = append(fns, fn)
	}
	h.subsMu.Unlock()

	for _, fn := range fns {
		fn()
	}
}

type historyStoreState struct {
	// current is the normalized active entry; only it and the stack length are copied, so
	// a snapshot costs the same however long the history grows.
	current       HistoryEntry
	index         int
	length        int
	version       uint64
	blockedReason string
	restoreFocus  string
	restoreSeq    uint64
	denied        bool
}

func historyStoreEqual(a, b historyStoreState) bool {
	return a.version == b.version && a.blockedReason == b.blockedReason && a.restoreSeq == b.restoreSeq
}

func (h *History) storeSnapshot() historyStoreState {
	h.mu.RLock()
	defer h.mu.RUnlock()
	cur := HistoryEntry{Location: ParseLocation("/")}
	if h.index >= 0 && h.index < len(h.entries) {
		cur = h.entries[h.index]
		cur.Location = cur.Location.normalized()
	}
	return historyStoreState{
		current:       cur,
		index:         h.index,
		length:        len(h.entries),
		version:       h.version,
		blockedReason: h.blockedReason,
		restoreFocus:  h.restoreFocus,
		restoreSeq:    h.restoreSeq,
		denied:        h.denied,
	}
}

// routerState is what a mounted Router contributes to its History: the compiled routes
// navigations are resolved against, the Router's callbacks and the reader of the focused
// element (saved with a history entry, to restore focus on the way back).
type routerState struct {
	matcher    *Matcher
	onNavigate func(from, to Location)
	onBlocked  func(reason string, to Location)
	focusRead  func() string
}

// routerBinding is the Router's standing connection to its History. The History is handed
// the binding once, under its lock, when the Router mounts; from then on every render of the
// Router publishes its current state through it with one atomic store. A navigation - on
// whatever goroutine it runs - reads a state that one render published whole, and the Router
// does not take the History's lock to render.
type routerBinding struct {
	state atomic.Pointer[routerState]
}

func (b *routerBinding) load() *routerState {
	if b == nil {
		return nil
	}
	return b.state.Load()
}

func (h *History) bindRouter(token uint64, binding *routerBinding) {
	h.mu.Lock()
	h.routerToken = token
	h.router = binding
	st := binding.load()
	needSync := !h.initialSynced && st != nil && st.matcher != nil
	h.mu.Unlock()

	// The Router binds while rendering and reads the resolved entry right after, but
	// components that subscribed earlier learn about a redirect or denial only from notify.
	if needSync && h.resolveInitial() {
		h.notify()
	}
}

func (h *History) unbindRouter(token uint64) {
	h.mu.Lock()
	if h.routerToken == token {
		h.routerToken = 0
		h.router = nil
	}
	h.mu.Unlock()
}

func (h *History) activeMatcherLocked() *Matcher {
	if st := h.router.load(); st != nil && st.matcher != nil {
		return st.matcher
	}
	return h.matcher
}

func (h *History) activeFocusReaderLocked() func() string {
	if st := h.router.load(); st != nil && st.focusRead != nil {
		return st.focusRead
	}
	return h.focusReader
}

func (h *History) navigateCallbacksLocked() []func(Location, Location) {
	var out []func(Location, Location)
	if h.onNavigate != nil {
		out = append(out, h.onNavigate)
	}
	if st := h.router.load(); st != nil && st.onNavigate != nil {
		out = append(out, st.onNavigate)
	}
	return out
}

func (h *History) blockedCallbacksLocked() []func(string, Location) {
	var out []func(string, Location)
	if h.onBlocked != nil {
		out = append(out, h.onBlocked)
	}
	if st := h.router.load(); st != nil && st.onBlocked != nil {
		out = append(out, st.onBlocked)
	}
	return out
}

// resolveInitial passes the current entry, which no route table has checked yet, through
// redirects and enter guards, and reports whether that changed the observable state (a
// redirect or a denial). The caller notifies subscribers.
func (h *History) resolveInitial() (changed bool) {
	h.mu.RLock()
	if h.initialSynced || h.index < 0 || h.index >= len(h.entries) {
		h.mu.RUnlock()
		return false
	}
	curEntry := h.entries[h.index]
	startSeq := h.navSeq
	matcher := h.activeMatcherLocked()
	h.mu.RUnlock()

	if matcher == nil {
		return false
	}

	resolvedLoc, title, redirected, blockedReason, blocked := h.evaluateInitial(curEntry.Location, matcher)
	if blocked {
		var cbs []func(string, Location)
		h.mu.Lock()
		if h.navSeq != startSeq {
			h.mu.Unlock()
			return false
		}
		h.initialSynced = true
		h.blockedReason = blockedReason
		h.denied = true
		h.version++
		cbs = h.blockedCallbacksLocked()
		h.mu.Unlock()
		for _, fn := range cbs {
			fn(blockedReason, curEntry.Location)
		}
		return true
	}

	h.mu.Lock()
	if h.navSeq != startSeq {
		// A navigation committed while the guards ran; it decides the current entry.
		h.mu.Unlock()
		return false
	}
	h.initialSynced = true
	h.denied = false
	if h.index >= 0 && h.index < len(h.entries) {
		if redirected {
			if resolvedLoc.Key == "" {
				resolvedLoc.Key = h.nextKeyLocked()
			}
			h.entries[h.index].Location = resolvedLoc
			h.entries[h.index].Title = title
			// The saved focus target belongs to the screen that was redirected away from.
			h.entries[h.index].FocusID = ""
			h.restoreFocus = ""
			h.navSeq++
			h.version++
			changed = true
		} else if title != "" && h.entries[h.index].Title != title {
			h.entries[h.index].Title = title
		}
	}
	h.mu.Unlock()
	return changed
}

func (h *History) navigate(to string, action NavAction, cfg navOptions) {
	h.mu.Lock()
	h.navTicket++
	ticket := h.navTicket
	base := "/"
	if h.index >= 0 && h.index < len(h.entries) {
		base = h.entries[h.index].Location.Path
	}
	h.mu.Unlock()

	// A relative target means relative to the location the navigation was requested from,
	// even if the navigation is evaluated again after another one moved the history.
	targetLoc := resolveRelativeLocation(base, to)
	if cfg.hasState {
		targetLoc.State = cfg.state
	}
	if cfg.key != "" {
		targetLoc.Key = cfg.key
	}
	for !h.tryNavigate(ticket, action, targetLoc, cfg) {
	}
}

// tryNavigate evaluates the navigation numbered ticket from the current entry to targetLoc
// and commits it. It reports false when the attempt is outdated (an older navigation
// committed while its guards ran) and must be evaluated again from where that one landed.
func (h *History) tryNavigate(ticket uint64, action NavAction, targetLoc Location, cfg navOptions) bool {
	h.mu.RLock()
	fromLoc := ParseLocation("/")
	if h.index >= 0 && h.index < len(h.entries) {
		fromLoc = h.entries[h.index].Location
	}
	startSeq := h.navSeq
	matcher := h.activeMatcherLocked()
	focusRead := h.activeFocusReaderLocked()
	h.mu.RUnlock()

	resolvedLoc, title, redirected, blockedReason, blocked := h.evaluateTransition(action, fromLoc, targetLoc, matcher)
	if blocked {
		return h.recordBlocked(ticket, startSeq, blockedReason, targetLoc) != navOutdated
	}

	var curFocus string
	if focusRead != nil {
		curFocus = focusRead()
	}

	var onNavList []func(Location, Location)
	h.mu.Lock()
	if st := h.navStateLocked(ticket, startSeq); st != navCurrent {
		// Another navigation committed while this one's guards ran (for example a guard that
		// navigated itself, or a concurrent goroutine), so this one was evaluated against a
		// location that is no longer current and must not be committed on top of a screen
		// whose BeforeLeave it never asked. A newer navigation supersedes it; after an older
		// one it is evaluated again from where that one landed, so the latest request wins.
		h.mu.Unlock()
		return st == navSuperseded
	}
	if resolvedLoc.Key == "" {
		resolvedLoc.Key = h.nextKeyLocked()
	} else {
		h.observeKeyLocked(resolvedLoc.Key)
	}
	if cfg.hasState && !redirected && resolvedLoc.State == nil {
		resolvedLoc.State = cfg.state
	}
	if h.index >= 0 && h.index < len(h.entries) && action == NavPush {
		h.entries[h.index].FocusID = curFocus
	}
	newEntry := HistoryEntry{
		Location: resolvedLoc,
		FocusID:  cfg.focusID,
		Title:    title,
	}
	if action == NavReplace && h.index >= 0 && h.index < len(h.entries) {
		h.entries[h.index] = newEntry
	} else {
		if h.index >= 0 && h.index < len(h.entries) {
			h.entries = append(h.entries[:h.index+1], newEntry)
		} else {
			h.entries = append(h.entries, newEntry)
		}
		h.index = len(h.entries) - 1
	}
	h.blockedReason = ""
	h.denied = false
	// Without routes nothing was checked: the next Router to bind must resolve this entry.
	h.initialSynced = matcher != nil
	if cfg.hasFocusID && cfg.focusID != "" {
		h.restoreFocus = cfg.focusID
		h.restoreSeq++
	} else {
		h.restoreFocus = ""
	}
	h.navSeq++
	h.committedTicket = ticket
	h.version++
	onNavList = h.navigateCallbacksLocked()
	h.mu.Unlock()

	for _, fn := range onNavList {
		fn(fromLoc, resolvedLoc)
	}
	h.notify()
	return true
}

// navState classifies a navigation whose guards have returned.
type navState uint8

const (
	// navCurrent: nothing committed since the navigation read the history; it may commit.
	navCurrent navState = iota
	// navOutdated: only older navigations (or the resolution of the initial entry) committed
	// in the meantime; its guards must be evaluated again.
	navOutdated
	// navSuperseded: a navigation that started later has committed; it is dropped.
	navSuperseded
)

func (h *History) navStateLocked(ticket, startSeq uint64) navState {
	switch {
	case h.committedTicket > ticket:
		return navSuperseded
	case h.navSeq != startSeq:
		return navOutdated
	default:
		return navCurrent
	}
}

// recordBlocked publishes a guard denial if the blocked navigation is still current, and
// returns the navigation's state; a denial evaluated against an outdated or superseded state
// is not published.
func (h *History) recordBlocked(ticket, startSeq uint64, reason string, to Location) navState {
	h.mu.Lock()
	if st := h.navStateLocked(ticket, startSeq); st != navCurrent {
		h.mu.Unlock()
		return st
	}
	h.blockedReason = reason
	h.version++
	cbs := h.blockedCallbacksLocked()
	h.mu.Unlock()

	for _, fn := range cbs {
		fn(reason, to)
	}
	h.notify()
	return navCurrent
}

func (h *History) evaluateInitial(target Location, matcher *Matcher) (finalLoc Location, title string, redirected bool, blockedReason string, blocked bool) {
	cur := target.normalized()
	if matcher == nil {
		return cur, "", false, "", false
	}
	// There is no screen to leave: only enter guards and redirects apply.
	return resolveNavigation(NavReplace, target, nil, cur, matcher)
}

func (h *History) evaluateTransition(action NavAction, from, target Location, matcher *Matcher) (finalLoc Location, title string, redirected bool, blockedReason string, blocked bool) {
	cur := target.normalized()
	if matcher == nil {
		return cur, "", false, "", false
	}
	fromMatches, _ := matcher.matchCompiled(from.Path)
	return resolveNavigation(action, from, fromMatches, cur, matcher)
}

const redirectLimitReason = "router: redirect limit exceeded"

// resolveNavigation decides where a navigation from `from` (whose matched chain is fromMatches)
// towards cur finally lands. Until the destination is stable it repeatedly:
//   - asks BeforeLeave, leaf to root, of every route in fromMatches that the current destination
//     exits and that has not been asked yet (so each is asked at most once, always with the
//     destination it is actually being left for);
//   - runs the destination's enter Guards root to leaf;
//   - follows the matched leaf's declarative Route.Redirect.
//
// Any redirect (from BeforeLeave, a Guard or Route.Redirect) changes the destination and starts
// the next round, so a redirect can never carry the navigation out of a route whose BeforeLeave
// was not consulted. At most maxRedirects redirects are followed.
func resolveNavigation(action NavAction, from Location, fromCompiled []compiledMatch, cur Location, matcher *Matcher) (finalLoc Location, title string, redirected bool, blockedReason string, blocked bool) {
	fromMatches := make([]Match, len(fromCompiled))
	for i, cm := range fromCompiled {
		fromMatches[i] = cm.match
	}
	asked := make([]bool, len(fromMatches))
	hops := 0
	// follow moves the destination to `to` resolved against base, keeping the entry key.
	follow := func(base, to string) bool {
		hops++
		if hops > maxRedirects {
			return false
		}
		next := resolveRelativeLocation(base, to)
		next.Key = cur.Key
		cur = next
		redirected = true
		return true
	}

	for {
		toCompiled, _ := matcher.matchCompiled(cur.Path)
		toMatches := make([]Match, len(toCompiled))
		for i, cm := range toCompiled {
			toMatches[i] = cm.match
		}

		leftByRedirect := false
		for i := len(fromMatches) - 1; i >= 0 && !leftByRedirect; i-- {
			fm := fromMatches[i]
			if asked[i] || fm.Route.BeforeLeave == nil {
				continue
			}
			// Routes that stay matched at the same place are not being left. The route is told
			// by its key, not by its pattern: sibling routes can have the same pattern (two
			// layouts at "/", each with its own children), and going from one to the other
			// leaves the first.
			if i < len(toCompiled) && toCompiled[i].node.routeKey == fromCompiled[i].node.routeKey && toMatches[i].Path == fm.Path {
				continue
			}
			asked[i] = true
			res := fm.Route.BeforeLeave(GuardContext{
				From:    from,
				To:      cur,
				Params:  fm.Params,
				Query:   cur.Query,
				Route:   fm.Route,
				Matches: fromMatches,
				Action:  action,
				Meta:    fm.Meta,
			})
			switch res.Action() {
			case GuardDeny:
				return Location{}, "", false, res.Reason(), true
			case GuardRedirect:
				if !follow(from.Path, res.RedirectTo()) {
					return Location{}, "", false, redirectLimitReason, true
				}
				leftByRedirect = true
			}
		}
		if leftByRedirect {
			continue
		}

		if len(toMatches) == 0 {
			return cur, "", redirected, "", false
		}

		guardRedirected := false
		for _, m := range toMatches {
			if m.Route.Guard == nil {
				continue
			}
			res := m.Route.Guard(GuardContext{
				From:    from,
				To:      cur,
				Params:  m.Params,
				Query:   cur.Query,
				Route:   m.Route,
				Matches: toMatches,
				Action:  action,
				Meta:    m.Meta,
			})
			switch res.Action() {
			case GuardDeny:
				return Location{}, "", false, res.Reason(), true
			case GuardRedirect:
				// A redirect never lets the navigation enter the guarded route, whatever its
				// target; an empty target resolves to "/" exactly as it does for BeforeLeave.
				if !follow(cur.Path, res.RedirectTo()) {
					return Location{}, "", false, redirectLimitReason, true
				}
				guardRedirected = true
			}
			if guardRedirected {
				break
			}
		}
		if guardRedirected {
			continue
		}

		// Only the matched leaf redirects: a layout route that declares Redirect sends its own
		// path elsewhere but must not shadow the child routes nested under it.
		leaf := toMatches[len(toMatches)-1]
		if leaf.Route.Redirect != "" {
			if !follow(cur.Path, interpolateRedirect(leaf.Route.Redirect, leaf.Params)) {
				return Location{}, "", false, redirectLimitReason, true
			}
			continue
		}

		for i := len(toMatches) - 1; i >= 0; i-- {
			if toMatches[i].Title != "" {
				title = toMatches[i].Title
				break
			}
		}
		return cur, title, redirected, "", false
	}
}
