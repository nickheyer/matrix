// Package matrixtest provides a deterministic in-memory test harness and golden
// ANSI snapshot assertion helpers for Matrix applications.
//
// [New] and [NewWithOptions] mount any Matrix component into a [term.MemoryTerminal]
// with a deterministic [matrix.FakeClock], exposing synthetic key, mouse, paste,
// and resize drivers, semantic DOM queries ([Harness.FindByTestID],
// [Harness.FindByText], [Harness.ClickTestID], [Harness.ClickText]),
// [Harness.AdvanceClock], and golden snapshot verification ([Harness.AssertSnapshot],
// [Harness.AssertPlainSnapshot]).
//
// [KittySim] models a terminal's Kitty Graphics Protocol state in either real
// kitty or Konsole semantics ([KittyDialect]). Feed it [term.MemoryTerminal]
// output to assert which images are stored and placed, to compare them against
// the rendered frame ([KittySim.CheckPlacements]), and to catch streams that
// would let a real terminal paint a surface with its image missing. It also
// models how terminals lose images by themselves (screen switches, display
// erases, size limits) and returns the replies they would send
// ([KittySim.TakeReplies]), so recovery paths can be tested end to end.
package matrixtest
