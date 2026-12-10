package matrix

import (
	"time"

	"github.com/nickheyer/matrix/input"
	"github.com/nickheyer/matrix/term"
)

type keyMapConfig struct {
	initialMode  string
	chordTimeout time.Duration
	data         any
	enabled      bool
	hasHostEnv   bool
	hostEnv      input.HostEnv
}

// KeyMapOption customizes [UseKeyMap] behavior.
type KeyMapOption func(*keyMapConfig)

// WithKeyMapMode sets the starting modal mode (e.g. [input.ModeNormal]).
func WithKeyMapMode(mode string) KeyMapOption {
	return func(cfg *keyMapConfig) { cfg.initialMode = mode }
}

// WithKeyMapTimeout overrides the multi-key chord timeout (default 1000ms).
func WithKeyMapTimeout(d time.Duration) KeyMapOption {
	return func(cfg *keyMapConfig) { cfg.chordTimeout = d }
}

// WithKeyMapData attaches arbitrary application state passed into
// [input.EvalContext].Data for When predicates.
func WithKeyMapData(data any) KeyMapOption {
	return func(cfg *keyMapConfig) { cfg.data = data }
}

// WithKeyMapEnabled controls whether [UseKeyMap] actively intercepts keyboard
// events (default true).
func WithKeyMapEnabled(enabled bool) KeyMapOption {
	return func(cfg *keyMapConfig) { cfg.enabled = enabled }
}

// WithKeyMapHostEnv overrides the detected host terminal environment (useful for
// deterministic testing of VS Code, tmux, or screen fallback hint promotion).
func WithKeyMapHostEnv(env input.HostEnv) KeyMapOption {
	return func(cfg *keyMapConfig) {
		cfg.hasHostEnv = true
		cfg.hostEnv = env
	}
}

// KeyMapHandle is returned by [UseKeyMap] and provides live modal state,
// pending chord status, host-environment awareness, and adapters returning
// [input.KeyHint], [input.Command], and [input.HelpGroup] slices.
type KeyMapHandle struct {
	Mode         string
	SetMode      func(mode string)
	PendingChord string
	Registry     *input.Registry
	HostEnv      input.HostEnv

	evalCtx input.EvalContext
}

// Warnings returns any host-environment key interception warnings for the active Registry.
func (h KeyMapHandle) Warnings() []input.EnvWarning {
	if h.Registry == nil {
		return nil
	}
	return h.Registry.EnvironmentWarnings(h.HostEnv)
}

// Hints returns up to maxHints (<=0 means unlimited) [input.KeyHint] items
// filtered to active bindings in the current mode/focus/When context.
func (h KeyMapHandle) Hints(maxHints int) []input.KeyHint {
	return h.Registry.Hints(h.evalCtx, h.HostEnv, maxHints)
}

// Commands returns active [input.Command] entries ready for command palettes.
func (h KeyMapHandle) Commands() []input.Command {
	return h.Registry.Commands(h.evalCtx, h.HostEnv)
}

// HelpGroups returns active non-hidden bindings grouped by category for help overlays.
func (h KeyMapHandle) HelpGroups() []input.HelpGroup {
	return h.Registry.HelpGroups(h.evalCtx, h.HostEnv)
}

// UseKeyMap binds reg into the Matrix keyboard pipeline with multi-key chord
// support, modal mode state, deterministic Clock timeouts, and hint/command adapters.
func UseKeyMap(c *Ctx, reg *input.Registry, opts ...KeyMapOption) KeyMapHandle {
	cfg := keyMapConfig{
		initialMode:  input.ModeNormal,
		chordTimeout: input.DefaultChordTimeout,
		enabled:      true,
	}
	for _, fn := range opts {
		if fn != nil {
			fn(&cfg)
		}
	}

	mode, setModeState := UseState(c, cfg.initialMode)
	pending, setPending := UseState(c, "")

	services := c.Services()
	var clk Clock
	hostEnv := cfg.hostEnv

	focusSensitive := reg != nil && reg.FocusSensitive()
	subscribeFocus := func(func()) Cleanup { return nil }
	if fs, ok := services.(FocusSubscriber); ok && focusSensitive {
		subscribeFocus = func(onChange func()) Cleanup {
			return fs.SubscribeFocus(func(string) { onChange() })
		}
	}
	activeFocus := UseSyncExternalStore(c, subscribeFocus, func() string {
		if services == nil {
			return ""
		}
		return services.ActiveFocusID()
	}, focusSensitive)

	if services != nil {
		clk = services.Clock()
		if !cfg.hasHostEnv {
			hostEnv = input.HostEnvFromCapabilities(services.Capabilities())
		}
	} else if !cfg.hasHostEnv {
		hostEnv = input.HostEnv{KittyKeyboard: true}
	}
	if clk == nil {
		clk = RealClock()
	}

	matcherRef := UseRef(c, (*input.Matcher)(nil))
	if matcherRef.Current == nil {
		matcherRef.Current = input.NewMatcher(reg, clk, cfg.chordTimeout)
	}
	m := matcherRef.Current
	m.SetRegistry(reg)
	m.SetClock(clk)
	m.SetTimeout(cfg.chordTimeout)

	UseEffect(c, func() Cleanup {
		m.OnPendingChange(setPending)
		return func() {
			m.OnPendingChange(nil)
			m.Reset()
		}
	}, OnMount)

	UseEffect(c, func() Cleanup {
		if !cfg.enabled {
			m.Reset()
		}
		return nil
	}, cfg.enabled)

	evalCtx := input.EvalContext{
		Mode:    mode,
		FocusID: activeFocus,
		Data:    cfg.data,
	}

	handle := func(ev *SyntheticKeyEvent, match func(term.KeyEvent, input.EvalContext) input.MatchResult) {
		if !cfg.enabled {
			return
		}
		liveFocus := activeFocus
		if services != nil {
			liveFocus = services.ActiveFocusID()
		}
		res := match(ev.KeyEvent, input.EvalContext{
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

	UseKeyCapture(c, func(ev *SyntheticKeyEvent) { handle(ev, m.ContinueChord) })
	UseKey(c, func(ev *SyntheticKeyEvent) { handle(ev, m.HandleKey) })

	setMode := func(next string) {
		m.Reset()
		setModeState(next)
	}

	return KeyMapHandle{
		Mode:         mode,
		SetMode:      setMode,
		PendingChord: pending,
		Registry:     reg,
		HostEnv:      hostEnv,
		evalCtx:      evalCtx,
	}
}
