package main

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
)

func TestMissionControlShowcaseEndToEnd(t *testing.T) {
	var eng *matrix.Engine
	h, err := testutil.New(func(_ *matrix.Ctx) matrix.Node {
		return matrix.FC(MissionControl, eng)
	}, 140, 42)
	if err != nil {
		t.Fatal(err)
	}
	eng = h.Engine()
	defer h.Close()

	// Wait briefly for off-UI UseAsync 100k dataset hydration to arrive cleanly.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		h.Flush()
		if h.Contains("100000 Rows") {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Verify initial 100k Fleet Grid renders cleanly with ZERO slow renders!
	if !h.Contains("MATRIX MISSION CONTROL") || !h.Contains("100000 Rows") {
		t.Fatalf("expected Mission Control header & 100000 rows, got:\n%s", h.ScreenText())
	}
	if sr := eng.MetricsSnapshot().SlowRenders; len(sr) != 0 {
		t.Fatalf("expected 0 slow renders after offloading dataset to UseAsync, got %+v", sr)
	}

	// Navigate down in the 100k row VirtualTable
	h.Press(term.KeyDown)
	h.Press(term.KeyPageDown)
	h.Press(term.KeyEnd)

	// Switch to Telemetry & Logs tab (F2)
	h.Press(term.KeyF2)
	if !h.Contains("Cluster Telemetry") {
		t.Fatalf("expected Telemetry tab, got:\n%s", h.ScreenText())
	}

	// Switch to Explorer & Editor tab (F3)
	h.Press(term.KeyF3)
	if !h.Contains("Workspace Tree") || !h.Contains("Matrix Architecture") {
		t.Fatalf("expected Explorer tab, got:\n%s", h.ScreenText())
	}

	// Switch to Fiber Lab tab (F4)
	h.Press(term.KeyF4)
	if !h.Contains("React ErrorBoundary") {
		t.Fatalf("expected Fiber Lab tab, got:\n%s", h.ScreenText())
	}

	// Open Ctrl+K Command Palette & switch theme live!
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'k', Mod: term.ModCtrl})
	if !h.Contains("Command Palette") {
		t.Fatalf("expected Command Palette open")
	}
	h.Type("Matrix Neon")
	h.Press(term.KeyEnter)
	if eng.Theme().Name != "Matrix Neon" {
		t.Fatalf("expected live theme switch to Matrix Neon, got %q", eng.Theme().Name)
	}

	// Toggle F12 DevTools live overlay & advance clock
	h.Press(term.KeyF12)
	h.Step(16 * time.Millisecond)
	if !h.Contains("Matrix DevTools") {
		t.Fatalf("expected live DevTools overlay")
	}
	h.Press(term.KeyEscape)
}
