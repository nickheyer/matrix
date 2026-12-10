// Package term provides terminal backend abstractions, double-buffered cell
// grids, zero-allocation ANSI frame diffing, escape sequence parsing, startup
// capability probing, and native pixel/sub-cell graphics placement coordination.
//
// Applications run against [UnixTerminal], [WindowsTerminal], [StreamTerminal], or
// headless [MemoryTerminal] via [Terminal] and optional extension interfaces
// ([CapabilityProvider], [CapabilityApplier], [AltScreenController], [OutputGate],
// [ClipboardReader]). Frame updates are rasterized into [Buffer] and flushed
// incrementally by [DiffRenderer], delegating native protocols to [kitty] and [sixel]
// and subcell fallbacks to [graphics].
package term
