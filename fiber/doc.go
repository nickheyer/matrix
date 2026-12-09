// Package fiber implements Matrix's concurrent React Fiber reconciler,
// priority lanes, double-buffered work loop, typed hooks, and deterministic clock.
//
// Application authors typically consume the re-exported hooks and types from
// [github.com/nickheyer/matrix]; extension authors and test harnesses interact
// directly with [Reconciler], [RuntimeServices], [Clock], [FakeClock],
// [Lanes], and read-only [FiberSnapshot] trees. MIT.
package fiber
