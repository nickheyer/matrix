package ui

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// Once a render has gone on without a directory read that outlasted its budget, later renders
// (every filter keystroke rebuilds the rows) must not wait for that same read again: a hung read
// would otherwise hold each of them for the whole budget.
func TestFileBrowserLoaderDoesNotWaitAgainForAReadARenderGaveUpOn(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var holding atomic.Bool
	release := make(chan struct{})
	gate := func(string) {
		if holding.Load() {
			<-release
		}
	}
	fbReadGate.Store(&gate)
	defer fbReadGate.Store(nil)
	defer close(release)

	list := func(l *fbLoader, deadline time.Time) ([]fbListEntry, bool) {
		l.beginBuild()
		defer l.endBuild()
		return l.list(dir, deadline)
	}

	t.Run("refresh", func(t *testing.T) {
		holding.Store(false)
		l := newFBLoader()
		if e, ok := list(l, time.Now().Add(time.Minute)); !ok || len(e) != 1 {
			t.Fatalf("first listing = %v, %v", e, ok)
		}
		holding.Store(true)
		l.invalidate()
		// The render right after the refresh has no budget left: it shows the previous listing.
		if e, ok := list(l, time.Now()); !ok || len(e) != 1 {
			t.Fatalf("listing while the refresh hangs = %v, %v", e, ok)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			if e, ok := list(l, time.Now().Add(time.Hour)); !ok || len(e) != 1 {
				t.Errorf("later listing while the refresh hangs = %v, %v", e, ok)
			}
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("a later render waited again for the refresh an earlier render had given up on")
		}
	})

	t.Run("first read", func(t *testing.T) {
		holding.Store(true)
		l := newFBLoader()
		if _, ok := list(l, time.Now()); ok {
			t.Fatalf("a listing before the first read finished")
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			if _, ok := list(l, time.Now().Add(time.Hour)); ok {
				t.Errorf("a listing before the first read finished")
			}
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("a later render waited again for the first read an earlier render had given up on")
		}
	})
}
