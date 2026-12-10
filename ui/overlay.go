package ui

import (
	"strings"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
)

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
