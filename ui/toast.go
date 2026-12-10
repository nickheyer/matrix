package ui

import (
	"fmt"
	"sync"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

const (
	defaultToastTTL = 4 * time.Second
	maxActiveToasts = 4
)

// Toast represents one floating notification banner.
type Toast struct {
	ID        string
	Title     string
	Message   string
	Variant   Variant
	OnDismiss func()
}

// ToastManager exposes reactive toast state and helpers returned by [UseToasts].
type ToastManager struct {
	Items     []Toast
	Push      func(variant Variant, title, message string)
	PushToast func(t Toast, ttl time.Duration)
	Dismiss   func(id string)
	Clear     func()
}

// Node renders the active toasts using [ToastStack].
func (m ToastManager) Node() matrix.Node {
	return ToastStack(m.Items)
}

type toastState struct {
	mu     sync.Mutex
	seq    uint64
	timers map[string]matrix.Cleanup
	closed bool
}

func (s *toastState) nextID() string {
	s.mu.Lock()
	s.seq++
	id := fmt.Sprintf("toast-%d", s.seq)
	s.mu.Unlock()
	return id
}

func (s *toastState) setTimer(id string, stop matrix.Cleanup) {
	s.mu.Lock()
	if prev := s.timers[id]; prev != nil {
		prev()
	}
	if s.closed {
		s.mu.Unlock()
		if stop != nil {
			stop()
		}
		return
	}
	if stop != nil {
		s.timers[id] = stop
	} else {
		delete(s.timers, id)
	}
	s.mu.Unlock()
}

func (s *toastState) stopTimer(id string) {
	s.mu.Lock()
	if prev := s.timers[id]; prev != nil {
		delete(s.timers, id)
		prev()
	}
	s.mu.Unlock()
}

func (s *toastState) closeAll() {
	s.mu.Lock()
	s.closed = true
	stops := make([]matrix.Cleanup, 0, len(s.timers))
	for id, stop := range s.timers {
		delete(s.timers, id)
		if stop != nil {
			stops = append(stops, stop)
		}
	}
	s.mu.Unlock()
	for _, stop := range stops {
		stop()
	}
}

func (s *toastState) reopen() {
	s.mu.Lock()
	s.closed = false
	s.mu.Unlock()
}

// UseToasts manages floating toast notifications with automatic clock-driven expiration and
// cleanup on unmount. If defaultTTL <= 0, notifications default to 4 seconds.
func UseToasts(c *matrix.Ctx, defaultTTL time.Duration) ToastManager {
	if defaultTTL <= 0 {
		defaultTTL = defaultToastTTL
	}
	items, setItems := matrix.UseStateFunc(c, []Toast(nil))
	ctrlRef := matrix.UseRef(c, (*toastState)(nil))
	if ctrlRef.Current == nil {
		ctrlRef.Current = &toastState{timers: make(map[string]matrix.Cleanup)}
	}
	ctrl := ctrlRef.Current

	matrix.UseEffect(c, func() matrix.Cleanup {
		ctrl.reopen()
		return ctrl.closeAll
	}, matrix.OnMount)

	dismiss := func(id string) {
		ctrl.stopTimer(id)
		setItems(func(prev []Toast) []Toast {
			out := make([]Toast, 0, len(prev))
			for _, item := range prev {
				if item.ID != id {
					out = append(out, item)
				}
			}
			return out
		})
	}

	clearAll := func() {
		ctrl.mu.Lock()
		stops := make([]matrix.Cleanup, 0, len(ctrl.timers))
		for id, stop := range ctrl.timers {
			delete(ctrl.timers, id)
			if stop != nil {
				stops = append(stops, stop)
			}
		}
		ctrl.mu.Unlock()
		for _, stop := range stops {
			stop()
		}
		setItems(func([]Toast) []Toast { return nil })
	}

	svc := c.Services()
	pushToast := func(t Toast, ttl time.Duration) {
		if t.ID == "" {
			t.ID = ctrl.nextID()
		}
		userDismiss := t.OnDismiss
		id := t.ID
		t.OnDismiss = func() {
			dismiss(id)
			if userDismiss != nil {
				userDismiss()
			}
		}
		if ttl <= 0 {
			ttl = defaultTTL
		}

		var evicted []string
		setItems(func(prev []Toast) []Toast {
			out := make([]Toast, 0, len(prev)+1)
			for _, item := range prev {
				if item.ID != id {
					out = append(out, item)
				}
			}
			out = append(out, t)
			if len(out) > maxActiveToasts {
				drop := len(out) - maxActiveToasts
				for i := range drop {
					evicted = append(evicted, out[i].ID)
				}
				out = out[drop:]
			}
			return out
		})
		for _, eid := range evicted {
			ctrl.stopTimer(eid)
		}

		if svc != nil && svc.Clock() != nil {
			ctrl.setTimer(id, svc.Clock().AfterFunc(ttl, func() {
				dismiss(id)
			}))
		}
	}

	push := func(variant Variant, title, message string) {
		pushToast(Toast{
			Title:   title,
			Message: message,
			Variant: variant,
		}, defaultTTL)
	}

	return ToastManager{
		Items:     items,
		Push:      push,
		PushToast: pushToast,
		Dismiss:   dismiss,
		Clear:     clearAll,
	}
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
				TestID: subTestID(toast.ID, "card"),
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
