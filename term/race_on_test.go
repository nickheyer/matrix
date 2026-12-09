//go:build race

package term

// raceBuild reports that the tests run under the race detector, where the randomized property
// tests use a fraction of their seeds: the detector makes them ten times slower without making
// their single-goroutine comparisons any stronger.
const raceBuild = true
