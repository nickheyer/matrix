// Package matrix provides a React Fiber-inspired, concurrent Virtual DOM TUI
// framework for building responsive, high-throughput terminal applications in Go.
//
// Most applications only need to import github.com/nickheyer/matrix alongside
// [github.com/nickheyer/matrix/style] and [github.com/nickheyer/matrix/ui].
//
// Key capabilities re-exported at the root package include:
//   - Declarative VDOM elements ([Box], [Row], [Col], [Grid], [Text], [Canvas],
//     [PixelCanvas], [Spacer], [Fragment], [FC], [FC0], [Memo]) and control
//     boundaries ([Portal], [ErrorBoundary], [Suspense], [Activity], [StrictMode]).
//   - Typed React and TUI hooks ([UseState], [UseReducer], [UseRef], [UseMemo],
//     [UseCallback], [UseEffect], [UseLayoutEffect], [UseContext], [UseTransition],
//     [UseDeferredValue], [UseAsync], [UseResource], [UseStream], [UseInterval],
//     [UseSpring], [UseFocus], [UseKey], [UseWindowSize], [UseMediaQuery],
//     [UseDebounce], [UseThrottle], [UseClipboard], [UseSyncExternalStore], [UseApp]).
//   - Application lifecycle entrypoints ([Run], [RunWith], [RunContext],
//     [RunWithContext], [NewEngine], [NewEngineWith]) configured via [Option] helpers.
package matrix
