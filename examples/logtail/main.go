package main

import (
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

// LogLevel classifies severity for filtering and color-coding.
type LogLevel uint8

const (
	LevelDebug LogLevel = iota
	LevelInfo
	LevelWarn
	LevelError
)

func (l LogLevel) String() string {
	switch l {
	case LevelDebug:
		return "DEBUG"
	case LevelInfo:
		return "INFO"
	case LevelWarn:
		return "WARN"
	case LevelError:
		return "ERROR"
	default:
		return "INFO"
	}
}

// LogEntry represents one structured log line.
type LogEntry struct {
	Seq       int
	Timestamp string
	Level     LogLevel
	Service   string
	Message   string
}

func (e LogEntry) FormatPlain() string {
	return fmt.Sprintf("[%s] %-5s %-12s %s", e.Timestamp, e.Level.String(), e.Service, e.Message)
}

// LogTailProps configures the LogTail component (injectable stream for tests or real stdin/pipes).
type LogTailProps struct {
	Initial []LogEntry
	Stream  <-chan LogEntry
}

func main() {
	stream := make(chan LogEntry, 256)
	go generateDemoLogs(stream)

	if err := matrix.RunWith(
		func(c *matrix.Ctx) matrix.Node {
			return matrix.FC(LogTail, LogTailProps{Stream: stream})
		},
		matrix.WithTitle("Matrix LogTail — Real-Time Virtualized Log Stream"),
		matrix.WithTheme(&style.TokyoNight),
		devtools.Option(),
	); err != nil {
		fmt.Fprintf(os.Stderr, "matrix error: %v\n", err)
		os.Exit(1)
	}
}

func generateDemoLogs(out chan<- LogEntry) {
	services := []string{"api-gateway", "auth-svc", "ledger-db", "scheduler", "edge-proxy"}
	messages := []struct {
		level LogLevel
		msg   string
	}{
		{LevelInfo, "request completed status=200 latency=1.4ms"},
		{LevelDebug, "cache hit key=session:8f3a1 ttl=290s"},
		{LevelInfo, "raft heartbeat ack peers=5/5 term=42"},
		{LevelWarn, "connection pool utilization high active=44/50"},
		{LevelError, "upstream timeout peer=us-west-2 retry=2/3 circuit=half-open"},
	}
	seq := 1
	ticker := time.NewTicker(90 * time.Millisecond)
	defer ticker.Stop()
	for t := range ticker.C {
		m := messages[seq%len(messages)]
		entry := LogEntry{
			Seq:       seq,
			Timestamp: t.Format("15:04:05.000"),
			Level:     m.level,
			Service:   services[seq%len(services)],
			Message:   fmt.Sprintf("#%05d %s", seq, m.msg),
		}
		select {
		case out <- entry:
		default:
		}
		seq++
	}
}

// LogTail renders a streaming, filterable, virtualized log viewer with "/" search focus,
// true two-stroke "g g" / "G" chords, clipboard copy, and zero redundant hints.
func LogTail(c *matrix.Ctx, props LogTailProps) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	clip := matrix.UseClipboard(c)
	services := c.Services()

	entries, setEntries := matrix.UseStateFunc(c, append([]LogEntry(nil), props.Initial...))
	paused, setPaused := matrix.UseState(c, false)
	minLevel, setMinLevel := matrix.UseState(c, LevelDebug)
	query, setQuery := matrix.UseState(c, "")
	deferredQuery := matrix.UseDeferredValue(c, query)
	selected, setSelected := matrix.UseState(c, 0)
	copiedBanner, setCopiedBanner := matrix.UseState(c, "")

	pausedRef := matrix.UseRef(c, paused)
	pausedRef.Current = paused

	latest, ok := matrix.UseStream(c, props.Stream)
	lastSeqRef := matrix.UseRef(c, -1)
	matrix.UseEffect(c, func() matrix.Cleanup {
		if !ok || pausedRef.Current || latest.Seq == lastSeqRef.Current {
			return nil
		}
		lastSeqRef.Current = latest.Seq
		item := latest
		setEntries(func(prev []LogEntry) []LogEntry {
			const maxRetained = 5000
			next := append(append([]LogEntry(nil), prev...), item)
			if len(next) > maxRetained {
				next = next[len(next)-maxRetained:]
			}
			return next
		})
		return nil
	}, ok, latest.Seq)

	throttledTotal := matrix.UseThrottle(c, len(entries), 150*time.Millisecond)

	filtered := matrix.UseMemo(c, func() []LogEntry {
		q := strings.ToLower(strings.TrimSpace(deferredQuery))
		out := make([]LogEntry, 0, len(entries))
		for _, e := range entries {
			if e.Level < minLevel {
				continue
			}
			if q != "" &&
				!strings.Contains(strings.ToLower(e.Service), q) &&
				!strings.Contains(strings.ToLower(e.Message), q) &&
				!strings.Contains(strings.ToLower(e.Level.String()), q) {
				continue
			}
			out = append(out, e)
		}
		return out
	}, len(entries), minLevel, deferredQuery)

	if selected >= len(filtered) {
		selected = max(0, len(filtered)-1)
	}

	focusSearch := func() {
		if services != nil {
			services.SetFocus("log-search")
		}
	}
	focusList := func() {
		if services != nil {
			services.SetFocus("log-list")
		}
	}

	// Esc inside the search input returns focus immediately to the log list.
	matrix.UseScopedKey(c, "log-search", false, func(ev *matrix.SyntheticKeyEvent) {
		if ev.Key == term.KeyEscape {
			ev.StopPropagation()
			focusList()
		}
	})

	copySelected := func() {
		if selected >= 0 && selected < len(filtered) {
			plain := filtered[selected].FormatPlain()
			clip.Copy(plain)
			setCopiedBanner(fmt.Sprintf("Copied #%d", filtered[selected].Seq))
		}
	}

	reg := keymap.MustNewStrict(
		keymap.Binding{
			ID:         "search",
			Keys:       keymap.KeysSearch(),
			Category:   "Filter",
			Title:      "Focus Search Filter",
			ShortLabel: "Search",
			Priority:   70,
			Run:        focusSearch,
		},
		keymap.Binding{
			ID:         "pause",
			Keys:       []string{"p"},
			Category:   "Stream",
			Title:      "Pause / Resume Stream",
			ShortLabel: "Pause",
			Priority:   60,
			Run:        func() { setPaused(!paused) },
		},
		keymap.Binding{
			ID:         "yank",
			Keys:       []string{"y"},
			Category:   "Stream",
			Title:      "Copy Selected Log Line",
			ShortLabel: "Copy",
			Priority:   55,
			Run:        copySelected,
		},
		keymap.Binding{
			ID:         "top",
			Keys:       []string{"g g"},
			Category:   "Navigation",
			Title:      "Jump to Oldest Entry",
			ShortLabel: "Top",
			Priority:   50,
			Run:        func() { setSelected(0) },
		},
		keymap.Binding{
			ID:         "bottom",
			Keys:       []string{"G"},
			Category:   "Navigation",
			Title:      "Jump to Latest Entry",
			ShortLabel: "Bottom",
			Priority:   45,
			Run:        func() { setSelected(max(0, len(filtered)-1)) },
		},
		keymap.Binding{
			ID:         "lvl-all",
			Keys:       []string{"1"},
			Category:   "Filter",
			Title:      "Show All Levels",
			ShortLabel: "All",
			Priority:   40,
			Run:        func() { setMinLevel(LevelDebug); setSelected(0) },
		},
		keymap.Binding{
			ID:         "lvl-warn",
			Keys:       []string{"2"},
			Category:   "Filter",
			Title:      "Show Warn & Error",
			ShortLabel: "Warn+",
			Priority:   35,
			Run:        func() { setMinLevel(LevelWarn); setSelected(0) },
		},
		keymap.Binding{
			ID:            "lvl-error",
			Keys:          []string{"3"},
			Category:      "Filter",
			Title:         "Show Errors Only",
			ShortLabel:    "Error",
			HideFromHints: true,
			Priority:      30,
			Run:           func() { setMinLevel(LevelError); setSelected(0) },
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
	km := keymap.UseKeymap(c, reg)

	levelColor := func(l LogLevel) style.Color {
		switch l {
		case LevelError:
			return th.Danger
		case LevelWarn:
			return th.Warning
		case LevelDebug:
			return th.TextMuted
		default:
			return th.Info
		}
	}

	statusBadge := ui.Badge(ui.BadgeProps{Label: "LIVE", Variant: ui.VariantSuccess})
	if paused {
		statusBadge = ui.Badge(ui.BadgeProps{Label: "PAUSED", Variant: ui.VariantWarning})
	}

	var leftStatus []matrix.Node
	leftStatus = append(leftStatus, statusBadge)
	if km.PendingChord != "" {
		leftStatus = append(leftStatus, ui.Badge(ui.BadgeProps{Label: km.PendingChord, Variant: ui.VariantInfo}))
	}
	if copiedBanner != "" {
		leftStatus = append(leftStatus, matrix.Text(copiedBanner, style.Style{FG: th.Success, Attrs: style.AttrBold, TextWrap: style.WrapNone}))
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
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1}},
				matrix.Text("◆ MATRIX LOGTAIL", style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
				ui.Badge(ui.BadgeProps{Label: fmt.Sprintf("Min: %s", minLevel.String()), Variant: ui.VariantPrimary}),
				ui.Badge(ui.BadgeProps{Label: fmt.Sprintf("%d/%d lines", len(filtered), throttledTotal), Variant: ui.VariantInfo}),
			),
		),
		matrix.Box(
			matrix.HostProps{Style: style.Style{Padding: style.PadXY(1, 0), NoShrink: true}},
			ui.TextInput(ui.TextInputProps{
				Value:       query,
				Prefix:      "/",
				Placeholder: "Filter service or message (Esc to return)...",
				FocusID:     "log-search",
				TestID:      "log-search",
				OnChange: func(v string) {
					setQuery(v)
					setSelected(0)
				},
				OnSubmit: func(_ string) { focusList() },
			}),
		),
		matrix.Box(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden}},
			ui.VirtualList(ui.VirtualListProps{
				ItemCount:  len(filtered),
				Selected:   selected,
				FocusID:    "log-list",
				AutoFocus:  true,
				ShowScroll: true,
				Style:      style.Style{FlexGrow: 1, Border: th.BorderPreset, BorderColor: th.Border, BG: th.Surface},
				OnSelect:   setSelected,
				RenderRow: func(i int, sel bool) matrix.Node {
					e := filtered[i]
					bg := style.NoColor
					fg := th.TextPrimary
					if sel {
						bg = th.SelectionBG
						fg = th.SelectionFG
					}
					return matrix.Row(
						matrix.HostProps{Style: style.Style{BG: bg, Height: style.Cells(1), Gap: 1, Padding: style.PadXY(1, 0)}},
						matrix.Text(e.Timestamp, style.Style{FG: th.TextMuted, Width: style.Cells(12), TextWrap: style.WrapNone, NoShrink: true}),
						matrix.Text(fmt.Sprintf("%-5s", e.Level.String()), style.Style{FG: levelColor(e.Level), Attrs: style.AttrBold, Width: style.Cells(5), TextWrap: style.WrapNone, NoShrink: true}),
						matrix.Text(fmt.Sprintf("%-11s", e.Service), style.Style{FG: th.Accent, Width: style.Cells(11), TextWrap: style.WrapNone, NoShrink: true}),
						matrix.Text(e.Message, style.Style{FG: fg, TextWrap: style.WrapTruncate}),
					)
				},
			}),
		),
		ui.StatusBar(ui.StatusBarProps{
			Left:  leftStatus,
			Hints: km.Hints(7),
		}),
	)
}
