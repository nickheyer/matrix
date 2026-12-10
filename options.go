package matrix

import (
	"io"
	"time"

	iruntime "github.com/nickheyer/matrix/internal/runtime"
	ivdom "github.com/nickheyer/matrix/internal/vdom"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// DevToolsFactory constructs the DevTools overlay Node for an active [Engine].
type DevToolsFactory func(engine *Engine) Node

// DevToolsServerFactory binds an out-of-process DevTools server for an active [Engine].
type DevToolsServerFactory func(engine *Engine, addr string) (io.Closer, error)

// Options configures a Matrix application runtime.
type Options struct {
	Terminal                term.Terminal
	Clock                   Clock
	TargetFPS               int
	TimeSlice               time.Duration
	Theme                   *style.Theme
	AutoTheme               bool
	DarkTheme               *style.Theme
	LightTheme              *style.Theme
	Title                   string
	SyncOutput              bool
	Inline                  bool
	DisableProbe            bool
	ProbeTimeout            time.Duration
	SpatialNavigation       bool
	StrictMode              bool
	EnableDevTools          bool
	DevToolsFactory         DevToolsFactory
	DevToolsSock            string
	DevToolsServerFactory   DevToolsServerFactory
	DisableOverflowTooltips bool
	DisableScrollRegions    bool
	Headless                bool
}

// DefaultOptions returns recommended runtime options (60fps VSync, 4ms concurrent slice, TokyoNight).
// When built with `-tags devtools`, DevTools overlay and socket support are wired automatically.
func DefaultOptions() Options {
	d := iruntime.DefaultOptions()
	o := Options{
		Terminal:                d.Terminal,
		Clock:                   d.Clock,
		TargetFPS:               d.TargetFPS,
		TimeSlice:               d.TimeSlice,
		Theme:                   d.Theme,
		AutoTheme:               d.AutoTheme,
		DarkTheme:               d.DarkTheme,
		LightTheme:              d.LightTheme,
		Title:                   d.Title,
		SyncOutput:              d.SyncOutput,
		Inline:                  d.Inline,
		DisableProbe:            d.DisableProbe,
		ProbeTimeout:            d.ProbeTimeout,
		SpatialNavigation:       d.SpatialNavigation,
		StrictMode:              d.StrictMode,
		EnableDevTools:          d.EnableDevTools,
		DevToolsSock:            d.DevToolsSock,
		DisableOverflowTooltips: d.DisableOverflowTooltips,
		DisableScrollRegions:    d.DisableScrollRegions,
		Headless:                d.Headless,
	}
	applyBuiltInDevTools(&o)
	return o
}

func (o Options) toInternal() iruntime.Options {
	ro := iruntime.Options{
		Terminal:                o.Terminal,
		Clock:                   o.Clock,
		TargetFPS:               o.TargetFPS,
		TimeSlice:               o.TimeSlice,
		Theme:                   o.Theme,
		AutoTheme:               o.AutoTheme,
		DarkTheme:               o.DarkTheme,
		LightTheme:              o.LightTheme,
		Title:                   o.Title,
		SyncOutput:              o.SyncOutput,
		Inline:                  o.Inline,
		DisableProbe:            o.DisableProbe,
		ProbeTimeout:            o.ProbeTimeout,
		SpatialNavigation:       o.SpatialNavigation,
		StrictMode:              o.StrictMode,
		EnableDevTools:          o.EnableDevTools,
		DevToolsSock:            o.DevToolsSock,
		DisableOverflowTooltips: o.DisableOverflowTooltips,
		DisableScrollRegions:    o.DisableScrollRegions,
		Headless:                o.Headless,
	}
	if o.EnableDevTools && o.DevToolsFactory != nil {
		fn := o.DevToolsFactory
		ro.DevToolsFactory = func(raw *iruntime.Engine) ivdom.Node {
			return fn(&Engine{raw: raw})
		}
	}
	if o.EnableDevTools && o.DevToolsServerFactory != nil {
		fn := o.DevToolsServerFactory
		ro.DevToolsServerFactory = func(raw *iruntime.Engine, addr string) (io.Closer, error) {
			return fn(&Engine{raw: raw}, addr)
		}
	}
	return ro
}

// Option is a functional configuration option for [RunWith], [RunWithContext], and [NewEngineWith].
type Option func(*Options)

// WithTheme sets the active theme for the application.
func WithTheme(t *Theme) Option { return func(o *Options) { o.Theme = t } }

// WithAutoTheme enables automatic dark/light theme selection using active OSC 11 background
// probing and live DEC Mode 2031 color-scheme notifications. Passing nil for dark or light
// defaults to style.TokyoNight and style.GitHubLight respectively.
func WithAutoTheme(dark, light *Theme) Option {
	return func(o *Options) {
		o.AutoTheme = true
		if dark != nil {
			o.DarkTheme = dark
		}
		if light != nil {
			o.LightTheme = light
		}
	}
}

// WithTitle sets the terminal window title via OSC 2.
func WithTitle(title string) Option { return func(o *Options) { o.Title = title } }

// WithFPS sets the target frame rate in frames per second.
func WithFPS(fps int) Option { return func(o *Options) { o.TargetFPS = fps } }

// WithTimeSlice sets the concurrent Fiber work-loop time slice before yielding to urgent input.
func WithTimeSlice(d time.Duration) Option { return func(o *Options) { o.TimeSlice = d } }

// WithInlineMode renders below the current shell prompt instead of entering the alternate screen buffer.
func WithInlineMode() Option { return func(o *Options) { o.Inline = true } }

// WithTerminal injects a custom [term.Terminal] backend implementation.
func WithTerminal(t Terminal) Option { return func(o *Options) { o.Terminal = t } }

// WithClock overrides the runtime [Clock] (for example with [NewFakeClock] in tests).
func WithClock(clk Clock) Option { return func(o *Options) { o.Clock = clk } }

// WithoutSyncOutput disables DEC Mode 2026 synchronized frame output even if supported.
func WithoutSyncOutput() Option { return func(o *Options) { o.SyncOutput = false } }

// WithoutProbe disables active startup terminal capability probing.
func WithoutProbe() Option { return func(o *Options) { o.DisableProbe = true } }

// WithProbeTimeout bounds active startup terminal capability probing duration.
func WithProbeTimeout(d time.Duration) Option { return func(o *Options) { o.ProbeTimeout = d } }

// WithSpatialNavigation enables geometric directional arrow-key focus navigation across widgets.
func WithSpatialNavigation() Option { return func(o *Options) { o.SpatialNavigation = true } }

// WithStrictMode enables React StrictMode development checks across the entire application tree.
func WithStrictMode() Option { return func(o *Options) { o.StrictMode = true } }

// WithoutDevTools disables the built-in F12 / Ctrl+Shift+D DevTools shortcut and overlay.
func WithoutDevTools() Option {
	return func(o *Options) {
		o.EnableDevTools = false
		o.DevToolsSock = ""
		o.DevToolsFactory = nil
		o.DevToolsServerFactory = nil
	}
}

// WithoutOverflowTooltips disables automatic hover tooltips for truncated text nodes.
func WithoutOverflowTooltips() Option { return func(o *Options) { o.DisableOverflowTooltips = true } }

// WithoutScrollRegions makes the renderer write scrolled rows in full instead of having the
// terminal move them with scroll margins: for a terminal that mishandles those.
func WithoutScrollRegions() Option { return func(o *Options) { o.DisableScrollRegions = true } }

// WithDevTools enables DevTools with a custom overlay factory.
func WithDevTools(fn DevToolsFactory) Option {
	return func(o *Options) {
		o.EnableDevTools = true
		o.DevToolsFactory = fn
	}
}

// WithDevToolsSocket configures a Unix domain socket path for remote out-of-process DevTools attach.
func WithDevToolsSocket(sockPath string) Option {
	return func(o *Options) {
		o.EnableDevTools = true
		o.DevToolsSock = sockPath
	}
}

// BuildOptions applies functional options onto [DefaultOptions].
func BuildOptions(opts ...Option) Options {
	o := DefaultOptions()
	for _, fn := range opts {
		if fn != nil {
			fn(&o)
		}
	}
	return o
}
