package ui

import (
	"fmt"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// LogEntry represents one line in a [LogView].
type LogEntry struct {
	Key         string
	Timestamp   string
	Prefix      string
	PrefixWidth int
	PrefixFG    style.Color
	Text        string
	Variant     Variant
	FG          style.Color
}

// LogViewProps configures a tail-following scrollable log or activity feed.
type LogViewProps struct {
	Entries        []LogEntry
	EmptyText      string
	PrefixWidth    int
	FocusID        string
	TestID         string
	Style          style.Style
	OnScrollChange func(back int) // optional callback invoked when scroll-back offset changes (0 = following tail)
}

// LogView renders a scrollable tail-anchored log feed with keyboard (Up/Down/PageUp/PageDown/
// Home/End) and mouse-wheel scrolling.
func LogView(props LogViewProps) matrix.Node {
	return matrix.FC(logViewComponent, props)
}

func logViewComponent(c *matrix.Ctx, p LogViewProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	back, setBack := matrix.UseStateFunc(c, 0)
	onMeasure, rect := matrix.UseMeasure(c)

	h := max(1, rect.H)
	n := len(p.Entries)
	maxBack := max(0, n-h)
	clampedBack := min(back, maxBack)
	end := n - clampedBack
	start := max(0, end-h)

	scrollTo := func(next int) {
		clamped := max(0, min(maxBack, next))
		setBack(func(int) int { return clamped })
		if p.OnScrollChange != nil {
			p.OnScrollChange(clamped)
		}
	}

	prefixW := p.PrefixWidth
	if prefixW <= 0 {
		for _, e := range p.Entries[start:end] {
			if e.PrefixWidth > prefixW {
				prefixW = e.PrefixWidth
			} else if w := utf8.RuneCountInString(e.Prefix); w > prefixW {
				prefixW = w
			}
		}
		prefixW = min(16, prefixW)
	}

	rows := make([]matrix.Node, 0, max(1, end-start))
	for i := start; i < end; i++ {
		e := p.Entries[i]
		fg := e.FG
		if !fg.IsSet() {
			switch e.Variant {
			case VariantSuccess:
				fg = th.Success
			case VariantWarning:
				fg = th.Warning
			case VariantDanger:
				fg = th.Danger
			case VariantInfo:
				fg = th.Info
			default:
				fg = th.TextPrimary
			}
		}
		var cols []matrix.Node
		if e.Timestamp != "" {
			cols = append(cols, matrix.Text(e.Timestamp, style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}))
		}
		if e.Prefix != "" || prefixW > 0 {
			pfg := e.PrefixFG
			if !pfg.IsSet() {
				pfg = th.Accent
			}
			pw := e.PrefixWidth
			if pw <= 0 {
				pw = prefixW
			}
			cols = append(cols, matrix.Text(e.Prefix, style.Style{
				FG:       pfg,
				Attrs:    style.AttrBold,
				Width:    style.Cells(pw),
				TextWrap: style.WrapNone,
				NoShrink: true,
			}))
		}
		cols = append(cols, matrix.Text(e.Text, style.Style{FG: fg, FlexGrow: 1, TextWrap: style.WrapTruncate}))

		key := e.Key
		if key == "" {
			key = fmt.Sprintf("log-%d", i)
		}
		rows = append(rows, matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), Gap: 1, NoShrink: true}},
			cols...,
		).WithKey(key))
	}

	if len(rows) == 0 && p.EmptyText != "" {
		rows = append(rows, matrix.Text(p.EmptyText, style.Style{FG: th.TextMuted, TextWrap: style.WrapTruncate}))
	}

	return matrix.Col(
		matrix.HostProps{
			TestID:    p.TestID,
			FocusID:   focus.ID,
			Focusable: true,
			OnLayout:  onMeasure,
			Style: style.Style{
				FlexGrow: 1,
				Padding:  style.PadXY(1, 0),
				Overflow: style.OverflowHidden,
			}.Merge(p.Style),
			Handlers: matrix.EventHandlers{
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					var delta int
					handled := true
					switch ev.Key {
					case term.KeyUp:
						delta = 1
					case term.KeyDown:
						delta = -1
					case term.KeyPageUp:
						delta = h
					case term.KeyPageDown:
						delta = -h
					case term.KeyHome:
						scrollTo(maxBack)
						ev.StopPropagation()
						return
					case term.KeyEnd:
						scrollTo(0)
						ev.StopPropagation()
						return
					default:
						handled = false
					}
					if handled {
						ev.StopPropagation()
						scrollTo(clampedBack + delta)
					}
				},
				OnWheel: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					switch ev.Action {
					case term.MouseWheelUp:
						scrollTo(clampedBack + 3)
					case term.MouseWheelDown:
						scrollTo(clampedBack - 3)
					}
				},
			},
		},
		rows...,
	)
}
