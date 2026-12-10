package neo

import (
	"math"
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

type overlayBodyProps[T any] struct {
	inner T
	level float64
	// leaving is set while a closed overlay plays its exit: it renders but is inert.
	leaving bool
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
