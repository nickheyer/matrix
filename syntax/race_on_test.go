//go:build race

package syntax

// raceBuild reports that the tests run under the race detector, where the heaviest
// single-goroutine tests use smaller inputs: the detector makes them ten to forty times slower
// without making them any stronger.
const raceBuild = true
