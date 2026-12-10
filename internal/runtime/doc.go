// Package runtime implements Matrix's main VSync event and render loop,
// input coalescing, focus management, active terminal capability probing, and
// frame telemetry.
//
// [Engine] coordinates raw terminal I/O, [fiber.Reconciler] work slicing,
// [layout.ComputeLayout], [layout.Paint], and [term.DiffRenderer] frame flushing
// while keeping idle CPU usage at 0%.
package runtime
