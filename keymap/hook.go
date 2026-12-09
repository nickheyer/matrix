package keymap

import (
	"fmt"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

type hookConfig struct {
	initialMode  string
	chordTimeout time.Duration
	data         any
	enabled      bool
	hasHostEnv   bool
	hostEnv      HostEnv
}

// HookOption customizes UseKeymap behavior.
type HookOption func(*hookConfig)

// WithInitialMode sets the starting modal mode (e.g. keymap.ModeNormal).
func WithInitialMode(mode string) HookOption {
	return func(cfg *hookConfig) { cfg.initialMode = mode }
}

// WithChordTimeout overrides the multi-key chord timeout (default 1000ms).
func WithChordTimeout(d time.Duration) HookOption {
	return func(cfg *hookConfig) { cfg.chordTimeout = d }
}

// WithContextData attaches arbitrary application state passed into EvalContext.Data for When predicates.
func WithContextData(data any) HookOption {
	return func(cfg *hookConfig) { cfg.data = data }
}

// WithEnabled controls whether UseKeymap actively intercepts keyboard events (default true).
func WithEnabled(enabled bool) HookOption {
	return func(cfg *hookConfig) { cfg.enabled = enabled }
}

// WithHostEnv overrides the detected host terminal environment (useful for deterministic testing
// of VS Code / tmux / screen fallback key hint promotion).
func WithHostEnv(env HostEnv) HookOption {
	return func(cfg *hookConfig) {
		cfg.hasHostEnv = true
		cfg.hostEnv = env
	}
}

// HelpEntry represents one formatted shortcut entry for a Help overlay.
type HelpEntry struct {
	Keys     string
	Title    string
	Category string
	Mode     string
}

// HelpGroup groups HelpEntries under a single category heading.
type HelpGroup struct {
	Category string
	Entries  []HelpEntry
}

// Handle is returned by UseKeymap and provides live modal state, pending chord status,
// host-environment awareness, and zero-boilerplate adapters for ui.StatusBar,
// ui.CommandPalette, and HelpModal.
type Handle struct {
	Mode         string
	SetMode      func(mode string)
	PendingChord string
	Registry     *Registry
	HostEnv      HostEnv

	evalCtx EvalContext
}

// Warnings returns any host-environment key interception warnings for the active Registry.
func (h Handle) Warnings() []EnvWarning {
	if h.Registry == nil {
		return nil
	}
	return h.Registry.EnvironmentWarnings(h.HostEnv)
}

// Hints returns up to maxHints (<=0 means unlimited) ui.KeyHint items for ui.StatusBar,
// automatically filtered to bindings active in the current mode, focus scope, and When context,
// and promoting the first host-safe alias when running inside VS Code, tmux, or screen.
func (h Handle) Hints(maxHints int) []ui.KeyHint {
	if h.Registry == nil {
		return nil
	}
	entries := h.Registry.activeEntries(h.evalCtx)
	hints := make([]ui.KeyHint, 0, len(entries))
	for _, e := range entries {
		b := e.binding
		if b.Hidden || b.HideFromHints {
			continue
		}
		keyDisp := e.primaryDisplayForEnv(h.HostEnv)
		if keyDisp == "" {
			continue
		}
		lbl := b.ShortLabel
		if lbl == "" {
			lbl = b.Title
		}
		if lbl == "" {
			lbl = b.ID
		}
		hints = append(hints, ui.KeyHint{Key: keyDisp, Label: lbl})
		if maxHints > 0 && len(hints) >= maxHints {
			break
		}
	}
	return hints
}

// Commands returns ui.Command entries ready to plug directly into ui.CommandPalette,
// automatically filtered to active bindings with host-safe primary shortcut badges.
func (h Handle) Commands() []ui.Command {
	if h.Registry == nil {
		return nil
	}
	entries := h.Registry.activeEntries(h.evalCtx)
	cmds := make([]ui.Command, 0, len(entries))
	for i, e := range entries {
		b := e.binding
		if b.Hidden || b.HideFromPalette {
			continue
		}
		id := b.ID
		if id == "" {
			id = fmt.Sprintf("binding-%d", i)
		}
		cat := b.Category
		if cat == "" {
			cat = "General"
		}
		title := b.Title
		if title == "" {
			title = b.ShortLabel
		}
		if title == "" {
			title = id
		}
		cmds = append(cmds, ui.Command{
			ID:       id,
			Category: cat,
			Title:    title,
			Shortcut: e.primaryDisplayForEnv(h.HostEnv),
			Run:      b.Run,
		})
	}
	return cmds
}

// HelpGroups returns active non-hidden bindings grouped by Category (preserving category
// first-seen order) for rendering a keybinding help overlay, ordering working aliases first.
func (h Handle) HelpGroups() []HelpGroup {
	if h.Registry == nil {
		return nil
	}
	entries := h.Registry.activeEntries(h.evalCtx)
	groupIndex := make(map[string]int)
	var groups []HelpGroup
	for _, e := range entries {
		b := e.binding
		if b.Hidden {
			continue
		}
		cat := b.Category
		if cat == "" {
			cat = "General"
		}
		idx, ok := groupIndex[cat]
		if !ok {
			idx = len(groups)
			groupIndex[cat] = idx
			groups = append(groups, HelpGroup{Category: cat})
		}
		title := b.Title
		if title == "" {
			title = b.ShortLabel
		}
		if title == "" {
			title = b.ID
		}
		modeLabel := ""
		if len(e.modes) > 0 {
			modeLabel = strings.Join(e.modes, ",")
		}
		groups[idx].Entries = append(groups[idx].Entries, HelpEntry{
			Keys:     e.orderedDisplaysForEnv(h.HostEnv),
			Title:    title,
			Category: cat,
			Mode:     modeLabel,
		})
	}
	return groups
}

// UseKeymap binds reg into the Matrix keyboard pipeline with full multi-key chord support,
// modal mode state, deterministic Clock timeouts, and automatic StatusBar/CommandPalette adapters.
func UseKeymap(c *matrix.Ctx, reg *Registry, opts ...HookOption) Handle {
	cfg := hookConfig{
		initialMode:  ModeNormal,
		chordTimeout: DefaultChordTimeout,
		enabled:      true,
	}
	for _, fn := range opts {
		if fn != nil {
			fn(&cfg)
		}
	}

	mode, setModeState := matrix.UseState(c, cfg.initialMode)
	pending, setPending := matrix.UseState(c, "")

	services := c.Services()
	var clk matrix.Clock
	hostEnv := cfg.hostEnv
	// Which bindings are active depends on the focused element when any of them has a Scope or
	// a When predicate (which is handed the focus). The component then has to render again
	// when focus moves, whoever else does or does not: otherwise the Hints, Commands and
	// HelpGroups it shows are those of the element that had focus when it last rendered. A
	// keymap of global bindings only has no use for focus moves and does not listen to them.
	subscribeFocus := func(func()) matrix.Cleanup { return nil }
	if fs, ok := services.(matrix.FocusSubscriber); ok && reg.focusSensitive() {
		subscribeFocus = func(onChange func()) matrix.Cleanup {
			return fs.SubscribeFocus(func(string) { onChange() })
		}
	}
	activeFocus := matrix.UseSyncExternalStore(c, subscribeFocus, func() string {
		if services == nil {
			return ""
		}
		return services.ActiveFocusID()
	}, reg.focusSensitive())
	if services != nil {
		clk = services.Clock()
		if !cfg.hasHostEnv {
			hostEnv = HostEnvFromCapabilities(services.Capabilities())
		}
	} else if !cfg.hasHostEnv {
		hostEnv = HostEnv{KittyKeyboard: true}
	}
	if clk == nil {
		clk = matrix.RealClock()
	}

	matcherRef := matrix.UseRef(c, (*Matcher)(nil))
	if matcherRef.Current == nil {
		matcherRef.Current = NewMatcher(reg, clk, cfg.chordTimeout)
	}
	m := matcherRef.Current
	m.SetRegistry(reg)
	m.SetClock(clk)
	m.SetTimeout(cfg.chordTimeout)

	// The matcher reports the pending chord to this component for as long as it is mounted.
	// On unmount the report is switched off before the chord (and its timeout timer) is
	// dropped: dropping it is a change of the pending chord, and there is no component left
	// to tell.
	matrix.UseEffect(c, func() matrix.Cleanup {
		m.OnPendingChange(setPending)
		return func() {
			m.OnPendingChange(nil)
			m.Reset()
		}
	}, matrix.OnMount)
	// A disabled keymap has no chord in progress (and says so: the component is still there).
	matrix.UseEffect(c, func() matrix.Cleanup {
		if !cfg.enabled {
			m.Reset()
		}
		return nil
	}, cfg.enabled)

	evalCtx := EvalContext{
		Mode:    mode,
		FocusID: activeFocus,
		Data:    cfg.data,
	}

	// handle offers a key to the matcher (match) and acts on what it decides.
	handle := func(ev *matrix.SyntheticKeyEvent, match func(term.KeyEvent, EvalContext) MatchResult) {
		if !cfg.enabled {
			return
		}
		liveFocus := activeFocus
		if services != nil {
			liveFocus = services.ActiveFocusID()
		}
		res := match(ev.KeyEvent, EvalContext{
			Mode:    mode,
			FocusID: liveFocus,
			Data:    cfg.data,
		})
		if res.Handled {
			ev.StopPropagation()
			if res.Binding != nil && res.Binding.Run != nil {
				res.Binding.Run()
			}
		}
	}
	// A chord in progress owns the next key, whatever has focus: the "m" of "ctrl+w m" must
	// not be typed into the editor that let ctrl+w pass. Every other key is the focused
	// element's first (a field takes "g" as text before "g g" can begin) and reaches the
	// keymap only when nothing has handled it.
	matrix.UseKeyCapture(c, func(ev *matrix.SyntheticKeyEvent) { handle(ev, m.continueChord) })
	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) { handle(ev, m.HandleKey) })

	setMode := func(next string) {
		m.Reset()
		setModeState(next)
	}

	return Handle{
		Mode:         mode,
		SetMode:      setMode,
		PendingChord: pending,
		Registry:     reg,
		HostEnv:      hostEnv,
		evalCtx:      evalCtx,
	}
}

// HelpModalProps configures the auto-generated keymap help overlay.
type HelpModalProps struct {
	Open    bool
	Title   string
	Handle  Handle
	OnClose func()
}

// HelpModal renders a themed Portal modal displaying all active keybindings grouped by category.
func HelpModal(props HelpModalProps) matrix.Node {
	if !props.Open {
		return nil
	}
	return matrix.FC(helpModalComponent, props)
}

func helpModalComponent(c *matrix.Ctx, p HelpModalProps) matrix.Node {
	th := matrix.UseTheme(c)
	title := p.Title
	if title == "" {
		title = "Keyboard Shortcuts"
		if p.Handle.Mode != "" {
			title = fmt.Sprintf("Keyboard Shortcuts — %s mode", strings.ToUpper(p.Handle.Mode))
		}
	}

	groups := p.Handle.HelpGroups()
	sections := make([]matrix.Node, 0, len(groups)*2)
	for gi, g := range groups {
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
					matrix.Text(entry.Keys, style.Style{FG: th.Accent, Attrs: style.AttrBold}),
				),
			).WithKey(fmt.Sprintf("hk-%d-%d", gi, ei)))
		}
		sections = append(sections, matrix.Col(
			matrix.HostProps{Style: style.Style{Gap: 0, Padding: style.PadTRBL(0, 0, 1, 0), NoShrink: true}},
			rows...,
		).WithKey(fmt.Sprintf("hg-%d", gi)))
	}
	if len(sections) == 0 {
		sections = append(sections, matrix.Text("No active shortcuts in current context.", style.Style{FG: th.TextMuted}))
	}

	return ui.Modal(
		ui.ModalProps{
			Open:    p.Open,
			Title:   title,
			Width:   style.Cells(64),
			OnClose: p.OnClose,
		},
		matrix.Col(matrix.HostProps{Style: style.Style{Gap: 0}}, sections...),
	)
}
