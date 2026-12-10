package matrixtest

import (
	"flag"
	"testing"
)

// The package defines no -update flag: that name is the test binary's to define (its own
// golden tests, another snapshot library), and defining it twice panics at init. A binary
// that does define it is listened to.
func TestSnapshotUpdateFlagDoesNotClaimUpdate(t *testing.T) {
	t.Setenv("MATRIX_UPDATE_SNAPSHOTS", "")
	if flag.Lookup("update") != nil {
		t.Fatalf("an -update flag is already defined: importing testutil would collide with a test binary's own")
	}
	if f := flag.Lookup("matrix.update"); f == nil {
		t.Fatalf("-matrix.update is not defined")
	}
	if shouldUpdateSnapshots() {
		t.Fatalf("updating snapshots without having been asked to")
	}

	// The package's own flag.
	*updateSnapshots = true
	if !shouldUpdateSnapshots() {
		t.Fatalf("-matrix.update is not honored")
	}
	*updateSnapshots = false

	// A consumer defines -update after this package was initialized, as its own package
	// variables would: no panic, and its value counts.
	consumer := flag.Bool("update", false, "the test binary's own update flag")
	if shouldUpdateSnapshots() {
		t.Fatalf("an unset -update of the test binary is taken as set")
	}
	*consumer = true
	if !shouldUpdateSnapshots() {
		t.Fatalf("the test binary's own -update is not honored")
	}
	*consumer = false
	if shouldUpdateSnapshots() {
		t.Fatalf("still updating after -update was reset")
	}
}
