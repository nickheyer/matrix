# Matrix Pre-v1.0 TODOs

1. `fiber/workloop.go` - Check `transitionDepth > 0` before `urgentDepth > 0` in `RequestUpdateLane` (or pass explicit scoped lane tokens) so `StartTransition` inside UI events does not run synchronously on `SyncLane`.
2. `fiber/workloop.go` - Mirror `pendingLanes` in an `atomic.Uint32` and sample `time.Now()` every 16 units instead of locking `r.mu` and calling `time.Now()` per fiber in the concurrent loop.
3. `fiber/workloop.go` - Track unmounted fibers on cleanup collection so `routeEffectError` skips unmounted `ErrorBoundary` ancestors instead of swallowing cleanup panics.
4. `fiber/workloop.go` - Serialize `Reconciler.Snapshot()` against commits (or restrict to the reconciler goroutine) and remove the live mutable `*layout.Node` `Rect` pointer from `FiberSnapshot` in `fiber/fiber.go`.
5. `fiber/child_reconciler.go` - Delete unmatched old fibers in sibling order instead of iterating map `existingChildren`, immediately `deleteChild` overwritten duplicate keys in `mapRemainingChildren`, and propagate `returnFiber.Mode` in `reconcileSingleElement`.
6. `fiber/hooks.go` - Replace `UseState(bool)` with a monotonic counter in `UseMediaQuery` and `UseFocus` so re-renders are never dropped when live render values drift from stored booleans.
7. `fiber/hooks.go` - Update `UseSyncExternalStoreWithEqual`'s `st.value` in a commit-phase `UseLayoutEffect` instead of mutating it during render so preempted renders cannot drop store updates.
8. `fiber/hooks.go` - Add `case <-runCtx.Done(): return`, a bounded drain cap, and a `superseded` atomic flag to `UseStream` so fast producers cannot starve UI or hang/race on unmount or channel swap.
9. `fiber/hooks.go` - Re-verify queue generation and empty state under `q.mu` in `updateQueue.dispatch` before early-returning on identical state to prevent TOCTOU dropped updates and double reducer execution.
10. `fiber/hooks.go` - Lazily initialize `UseInterval`'s `atomic.Pointer` via typed `nil` and memoize `UseTransition`'s `startTransition` closure so neither allocates every render.
11. `fiber/component.go` - Deduplicate `Resource.subscribe` listeners per boundary/fiber and guard `NewResource` against `load == nil` and unrecovered goroutine panics.
12. `fiber/clock.go` - Remove canceled timers from `c.timers` via `heap.Remove` inside `FakeClock` cleanup closures instead of leaking them until `Advance` passes their deadline.
13. `fiber/fiber.go` - Unexport internal `Fiber` fields referencing unexported types (`MemoizedState`, `Effects`), guard `Reconciler` callback setters, and remove stray `"MIT."` from `fiber/doc.go`.
14. `runtime/focus.go` - Guard `nextIdx < 0` in `FocusManager.Unregister` before indexing `fm.order[nextIdx]` to prevent out-of-range panics.
15. `runtime/focus.go` - Return `nil` immediately when the topmost `FocusTrap` portal has zero focusable children, and either honor or remove dead `HostProps.FocusTabIndex` and non-portal `HostProps.FocusTrap`.
16. `runtime/events.go` - Compact `eventQueue.items` when `head >= 1024 && head*2 >= len(items)` (or use a ring buffer) to prevent unbounded slice growth, and reset the patience timer when `<-q.space` advances `taken`.
17. `runtime/engine.go` - Clear `gfxHealArmed` when `gfxHealDue` is consumed in `healGraphics` so debounced Kitty graphics recovery cannot get permanently stuck.
18. `runtime/engine.go` - Verify `isNodeMounted(prevHover)` before firing `OnMouseLeave`, and update hover plus `showMouseShape` immediately after clearing `capturedNode` on `MouseRelease`.
19. `runtime/engine.go` - Call `e.cancel()` and close `e.runDone` on `RunContext` pre-canceled early exit and `defer e.cancel()` on `EnterRaw` error in `Run()`.
20. `runtime/engine.go` - Remove unused `lane` parameter from `scheduleRootRefresh`, fix inaccurate `rootShellComponent` comment (and `valuesEqual` doc in `fiber/hooks.go`), and replace DevTools function-name string filtering in `runtime/metrics.go` with an explicit portal flag.
21. `vdom/node.go` - Avoid allocating a new slice in `flattenChildren` when the variadic slice contains no typed-nil `*Element` holes.
22. `anim/anim.go` - Short-circuit non-finite (`NaN`/`Inf`) `Value`/`Target`/`Velocity` in `Spring.Step` and `Spring.IsSettled` to prevent permanent 60fps spin loops.
23. `matrix.go` - Re-export `anim.SpringConfig` (and presets), `term.Buffer`, and `term.Terminal`, pool `PixelBuffer` by dimension in `PixelCanvas`, and stop silently ignoring `opts[1:]` in variadic `Options` entrypoints.
24. `term/diff.go` - Mirror `Back`'s OSC 8 hyperlink table in `Front` (and compare resolved URLs in `sameCell` and `term/scroll.go`) so `Buffer.Clear()` restarting `LinkID` at 1 cannot alias stale URLs across frames.
25. `term/diff.go` - Set `DiffStats.BytesWritten` to `len(out)` instead of `len(buf)` so no-op frames report `0` bytes written.
26. `term/cell.go` - Remap `LinkID`s (or fall back to `Blit`) in `Buffer.BlitRect` whenever `len(src.links) > 0`.
27. `term/cell.go` - Clamp `tx` and `maxW` in `Buffer.DrawBorder` for left-aligned titles so titles never overwrite the top-right corner glyph.
28. `term/cell.go` - Loop eviction in `evictTintCacheLocked` until both entry count and byte cap are below half, and skip caching entries larger than `tintCacheMaxBytes`.
29. `term/backend_unix.go` - Synchronize `ApplyCapabilities`, `enterRawLocked`, `restoreLocked`, `suspend`, `SetTitle`, and `CopyClipboard` writes with `t.outMu`, and respect `t.held` in `SetTitle`/`CopyClipboard`.
30. `term/backend_unix.go` - Include `unix.POLLNVAL` in `UnixTerminal.Read`'s poll check to prevent 100% CPU busy-spinning on an invalidated fd.
31. `term/backend_windows.go` - Drop `ENABLE_WINDOW_INPUT` and drain/cancel console reads on `Close()` so `WindowsTerminal.Read` cannot block forever on non-byte console records.
32. `term/backend_windows.go` - Return `GetConsoleMode`/`SetConsoleMode` errors in `EnterRaw`, clamp `Size()` to `>= 1`, and match `UnixTerminal` parity for `MouseSGR`, Focus events, `SyncHold`, and `OSC52`.
33. `term/parser.go` - Abort `parseCSI` on embedded `ESC` (`0x1b`) or invalid control bytes (`<0x20` / `>=0x7f`) so truncated CSI sequences cannot swallow subsequent keys.
34. `term/parser.go` - Only map CSI `R` to `KeyF3` when `p1 <= 1` so Cursor Position Reports (`CSI row ; col R`) are not emitted as bogus `KeyF3` presses.
35. `term/parser.go` - Track a draining state after hitting the 4 KiB OSC/DCS/APC cap so trailing bytes are discarded until `BEL`/`ST` instead of spilling as typed keystrokes.
36. `term/parser.go` - Reject `cp > utf8.MaxRune` before casting `rune(cp)` in `kittyKeyEvent`.
37. `term/kitty_store.go` - Skip registering and placing images in `kittyStore.encode` when `ResolvePixels` returns an empty (`<= 0`) buffer.
38. `term/sixel.go` - Pool the 1.1 MiB `hist`/`bucketToPal` quantizer buffers in `quantizeSixel` via `sync.Pool` and track touched bucket indices to avoid full 32,768-slot scans and zeroing per encode.
39. `term/backend.go` - Fall back to `"xterm"` instead of `""` in `FormatMouseShape` for unknown shapes when `x11Names` is true.
40. `layout/paint.go` - Remove `&& n.Style.ZIndex == 0` from clip-empty guards so off-damage `ZIndex != 0` nodes and canvases are pruned during incremental damage paints.
41. `layout/paint.go` - Match `DrawBorder`'s `startY`/`endY` in `occludeBorderEdges` so partial left/right borders and 1–2 row boxes occlude Kitty/Sixel images accurately.
42. `layout/paint.go` - Pass `UnderlineColor` and `LinkURL` to `DrawGradientText`, replace `strings.Split` in `paintText` with `widestLine(text)`, use `cmp.Compare` in `compareStackOrder`, and use stack arrays in `paintChildren` and `layout/hittest.go`.
43. `layout/grid.go` - Treat percentage child sizes as intrinsic when sizing `TrackAuto` tracks in Phases 1–2, and call `sizeFlexibleTracksToContent` for `Fr` columns in `measureGridIntrinsic` when `maxW <= 0`.
44. `layout/node.go` - Return early on `child == anchor` in `InsertBefore` and skip `nil` entries in `SetChildren`.
45. `style/color.go` - Return `(uint8, bool)` from `hexDigit`/`hexByte` so invalid strings in `style.Hex` return `NoColor` instead of opaque black (fixing `term.ParseOSC11Color` validation).
46. `style/color.go` - Handle translucent `dst.A < 255` via Porter-Duff source-over in `Color.BlendOver` and avoid hardcoding a dark navy fallback RGB on light themes.
47. `style/style.go` - Fix stale `FlexShrinkSet` comment to reference `NoShrink`, and inline/deprecate redundant `BorderSharpOrRounded` in `style/theme.go`.
48. `ui/editor/search.go` - Determine newline-matching capability from the parsed `syntax.Regexp` AST instead of substring checks so `[^x]`, `\W`, `\D`, `[[:space:]]`, and `(?is)` match across lines.
49. `ui/editor/widget.go` - Drive `SoftWrap` vertical scrollbar visibility and thumb geometry from wrapped visual row counts instead of logical line counts.
50. `ui/editor/widget.go` - Require `screenCol+w <= textW` when painting graphemes so width-2 glyphs at the rightmost column never overflow into the scrollbar/border, and filter `OnMouseDown` to `term.MouseLeft`.
51. `ui/editor/widget.go` - Return `matrix.Node` (matching all `ui/` widgets) from `CodeEditor` and replace direct `fiber`/`layout` imports with `matrix.*` re-exports (same for `ui/graphics.go`).
52. `ui/editor/document.go` - Shift retained undo groups to index 0 and `clear` the tail before reslicing `d.undoStack` so evicted strings are not pinned in memory.
53. `ui/virtual.go` - Recompute `hasVScroll` after `showHBar` reduces `viewH`, divide flex column widths by `flexSum` instead of `max(1.0, flexSum)`, use `UseStateFunc` for inline cell edits, and sanitize control characters in `startEdit`.
54. `ui/virtual.go` - Replace hardcoded global child `TestID`s (`col-resize-`, `table-scrollbar`, etc.) with scoped `subTestID` helpers (also in `ui/navigation.go`, `ui/overlays.go`, `ui/filebrowser.go`, and `ui/combobox.go`).
55. `ui/combobox.go` - Switch `query` to `UseStateFunc`, wire `OnPaste`, skip disabled options during keyboard navigation, and clamp `maxVisible` to terminal height.
56. `ui/navigation.go` - Wire `Select` to `useOverlayFocus` with a focusable popup clamped to `UseWindowSize`, focus on click, remove duplicate `UseFocus` in `TreeView`, and filter `SplitPane` divider drag to `term.MouseLeft`.
57. `ui/primitives.go` - Render a visible focus treatment on focused `Button`s, align `Style`/`TestID` fields consistently across widget `*Props` structs, and forward missing `editor.Props` fields in `ui/inputs.go`.
58. `ui/popovers.go` - Add a `PlacementAuto` zero value so `Tooltip` can explicitly use `PlacementBottomStart`.
59. `ui/overlays.go` - Clamp `CommandPalette` width and `maxVisible` to `UseWindowSize`, and rewrite `fuzzyScore` to match decoded runes instead of raw UTF-8 bytes.
60. `ui/filebrowser.go` - Look up the parent `FileEntry` and invoke `p.OnSelect` on `KeyLeft` so controlled mode works.
61. `ui/height_tree.go` - Update `t.est = defaultHeight` in the lazy `heightAt != nil` branch of `heightTree.resize`.
62. `ui/dataviz.go` - Compute `natural` width in `inlineRunsComponent` in one pass without calling `wrapStyledRuns` twice, and use `th.TextPrimary` for non-bold runs.
63. `devtools/remote.go` - Verify `fs.ModeSocket` before removing `sockPath`, set `0o600` socket permissions, enforce connection limits and RPC read/write deadlines, move initial `poll()` off the UI goroutine, and dial outside `sess.mu`.
64. `devtools/devtools.go` - Include selected node `ID` and `Rect` in the highlight `UseEffect` deps and clamp flamegraph `KeyDown` scroll to `maxDepth`.
65. `keymap/hook.go` - Clear `m.OnPendingChange(nil)` before `m.Reset()` in unmount cleanup, and subscribe to focus changes when scoped bindings exist so `Hints`/`Commands`/`HelpGroups` stay current.
66. `testutil/snapshot.go` - Reuse an existing `-update` flag via `flag.Lookup("update")` (or namespace `-matrix.update`) to prevent init-time flag collision panics in consumer test binaries.
67. `testutil/kittysim.go` - Only increment `Stats.SixelImages` when a DCS payload contains the Sixel `q` introducer.
68. `ext/dock/workspace.go` - Filter all action button `OnMouseDown` handlers to `term.MouseLeft` (also `ext/dock/floating.go`), subtract `minBar` height from `rt.area`, ignore minimized floats when checking `MaximizedPaneID`, and cascade keyboard-floated window rects.
69. `ext/dock/ops.go` - Start `ToggleMaximize` with `out := l.Normalize()` so unnormalized layouts with empty `ActivePaneID` still maximize.
70. `ext/router/matcher.go` - Filter `prefixParams` by segment index (`< n.segCount`) so child param names cannot overwrite parent params, and preserve relative paths plus unnamed `*` in `interpolateRedirect`.
71. `ext/router/history.go` - Compare compiled `routeKey` (via `matchCompiled`) in `resolveNavigation` so `BeforeLeave` fires when switching between sibling layouts sharing `Path: "/"`.
72. `ext/router/components.go` - Honor caller `Style.FG`/`Style.Attrs` on `Link` text labels and tie-break `TabRouter` active tab by query parameter count.
73. `ext/router/router.go` - Memoize `NewMatcher(p.Routes)` and `hist.bindRouter` instead of recompiling routes and locking `hist.mu` on every render.
74. `ext/neo/provider.go` - Call `UseApp` and `UseEffect` unconditionally and guard `SyncRuntimeTheme` inside the effect to fix Rules-of-Hooks violation (fix same conditional-hook pattern in `ext/neo/text.go` and `ext/neo/progress.go`).
75. `ext/neo/floating.go` - Respect `Backdrop: false` on `Dialog` exit, pass `Open` through `DialogConfirm` so exit fade runs, and ignore disabled items in `Menu` `OnMouseEnter`.
76. `ext/neo/collapse.go` - Pass `OpenID` to `CollapseGroupProps.OpenIDs` in `Accordion` so controlled `OpenID` updates work after mount.
77. `ext/neo/inputs.go` - Skip disabled options and clear `query` on close in `Select`, fix controlled empty value and control-rune filtering in `PinInput`, filter `Range` `OnMouseDown` to `term.MouseLeft`, and guard `FormHandle` callbacks under `f.mu` in `ext/neo/form.go`.
78. `ext/neo/morph_sdf.go` - Hoist `MixSRGB` color conversions out of per-cell loops (also `ext/neo/surface.go` and clip convex loop to `buf.Clip()`), add vertical-span copy fast path to `stripBuilder.build`, and use `snapshotBG` on Flat/Glass/Directional curved text borders.
79. `ext/neo/morph_cache.go` - Hash palette fields without copying 1,840 bytes per lookup (or reuse precomputed `paletteKey` from `ThemeProvider`), and quantize `ratio` to quarter-pixels in `ext/neo/morph_widgets.go`'s `paintMorphRange`.
80. `ext/neo/loading.go` - Wire or remove ignored props (`LoadingMatrixProps.Style`, `ProgressProps.Track`/`Elevation` in `ext/neo/progress.go`, `SwitchProps.Tinted`/`Elevation` and `RangeProps.Ticks`/`Elevation` in `ext/neo/inputs.go`, `BadgeProps.Rounded` in `ext/neo/cards.go`) and fix `Mark` doc comment in `ext/neo/text.go`.
81. `ext/ssh/server.go` - Enforce a `MaxConnections` limit before spawning `handleConn` so pre-auth and idle TCP connections cannot bypass `MaxSessions`, and do not invoke `OnSessionEnd` when `OnSessionStart` was never called.
82. `ext/ssh/terminal.go` - Bound `msg.Term` length in `handlePTYReqPayload` and remove the unreachable `maxTermCells` branch in `updateSizeLocked`.
83. `ext/web/terminal.go` - Track entered `altScreenEntered`/`mouseEnabled` flags for `Restore`, serialize `Write` with `modeMu`/`writeMu`, bound `Close()` write timeouts, and stop holding `modeMu` across blocking `SendPong` I/O.
84. `ext/web/server.go` - Send non-zero `SendExit(1, ...)` on `RunContext` errors, close `wt` before invoking `OnSessionEnd`, pre-render static `pageHTML` once in `NewHandler`, validate ports/dots in `ext/web/hosts.go`, and fix `[SetTitle]` godoc link in `ext/web/protocol.go`.
85. `ext/syntax/treesitter.go` - Serialize `TreeSitterHighlighter.Tree()` against `oldTree.Edit` with `parseMu` to fix the data race, and reuse `h.parser` under `parseMu` in uncached `HighlightLine` instead of allocating a new `Parser` per call.
86. `ext/syntax/markdown.go` - Do not fall back to Chroma when `EngineTreeSitter` is explicitly requested, and qualify `[ui.MarkdownWith]` godoc links with full import paths (also `ext/syntax/doc.go`).
87. `ext/syntax/builtin_parsers.go` - Stop TOML `parsePair` at `,`/`}`, guard Go `parseValueSpec` with `b.startsExpr()`, and validate `HH:MM:SS` plus trailing scalar delimiters in `matchTOMLDateTime`.
88. `ext/dock/go.mod` - Tag root `v1.0.0` and move local cross-module wiring to `go.work` so `replace` directives are removed across all 6 `ext/*/go.mod` files and `go install ...@version` works.
89. `docs/EXTENSIONS.md` - Fix `matrix-neo` dependencies (`matrix` + `rivo/uniseg`) and add `NoClientAuth: true` (or an auth callback) to the `matrix-ssh` Quick Start snippet so it runs without error.
90. `examples/all/main.go` - Change `3d-renderer` highlight from `PixelCanvas` to `Canvas`, fix `App` doc prefix in `examples/3d-renderer/main.go`, and register the 5 new `ext/*/cmd/*` demos.
