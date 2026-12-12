// Package matrix is a declarative, concurrent terminal UI framework for Go modeled on
// React 19 and CSS Flexbox/Grid.
//
// Matrix is an import-only Go library with a single import path for everyday applications:
// components, hooks, priority-lane scheduling, CSS Flexbox and Grid layout, perceptual OKLCH
// color and themes, terminal capability probing, hardware graphics (Kitty and DEC Sixel with
// sub-cell Unicode fallbacks), inline CLI rendering, and SSH/WebSocket streaming all live in
// package matrix.
//
// # Components and Hooks
//
// Functional components are defined with [Component], [Component0], [Memo], or [Memo0] and
// mounted with [Run], [RunContext], or [CreateRoot]:
//
//	var Counter = matrix.Component0(func(c *matrix.Ctx) matrix.Node {
//		count, setCount := matrix.UseState(c, 0)
//		theme := matrix.Use(c, matrix.ThemeContext)
//		app := matrix.UseApp(c)
//
//		matrix.UseKey(c, func(e *matrix.KeyEvent) {
//			switch {
//			case e.Key == matrix.KeyUp:
//				setCount(count + 1)
//			case e.Matches("q"):
//				app.Quit()
//			}
//		})
//
//		return matrix.Col(matrix.Props{
//			Style: matrix.Style{Padding: matrix.PadXY(2, 1), Border: matrix.BorderRounded},
//		},
//			matrix.Textf(matrix.Style{FG: theme.Accent, Attrs: matrix.AttrBold}, "Count: %d", count),
//		)
//	})
//
// Hook state setters ([UseState], [UseStateFunc], [UseReducer]) are goroutine-safe and may be
// called from event handlers, passive effects ([UseEffect]), or background workers. Concurrent
// rendering features include interruptible transitions ([UseTransition], [UseAsyncTransition],
// [StartTransition]), deferred values ([UseDeferredValue]), optimistic UI ([UseOptimistic]),
// external store subscriptions ([UseSyncExternalStore]), async resources ([NewResource],
// [Suspense], [SuspenseList], [Use]), panic boundaries ([ErrorBoundary]), state-preserving
// offscreen containers ([Activity]), and z-ordered overlays ([Portal]).
//
// # Layout, Styling, and Graphics
//
// Host elements ([Box], [Row], [Col], [Grid], [Text], [Canvas], [PixelCanvas]) are laid out by
// a retained CSS Flexbox and 2D CSS Grid engine with incremental dirty-subtree caching and
// cost-merged damage repainting. [PixelCanvas] provides an [image.Image]-compatible RGBA
// [PixelBuffer] that automatically negotiates Kitty graphics, DEC Sixel, or Unicode half-block
// rendering ([GraphicsAuto]) and handles translucent overlay tinting and 4-piece portal
// occlusion automatically.
//
// # Full-Screen, Inline CLI, and Remote Sessions
//
// By default [Run] uses the terminal's alternate screen and sleeps at 0% CPU when idle.
// Passing [WithInlineMode] renders a dynamically sized interactive block directly below the
// shell prompt while preserving scrollback. Passing [WithTerminal] with [NewStreamTerminal]
// runs any Matrix application over an SSH channel, WebSocket, or custom byte transport.
//
// # Deterministic Testing
//
// Package github.com/nickheyer/matrix/tests/utils provides a zero-TTY, deterministic virtual
// clock, in-memory terminal, and component test harness modeled on net/http/httptest.
package matrix
