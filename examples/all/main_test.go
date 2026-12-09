package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
)

func TestLauncherNavigationThemeAndLaunch(t *testing.T) {
	demos := defaultDemos()
	var builtID string
	var launchedDemo Demo
	var launchedBin string
	var launchedIdx, launchedTheme int
	launched := false

	h, err := testutil.New(LauncherApp(LauncherProps{
		Demos:     demos,
		Built:     map[string]bool{"counter": true},
		StatusMsg: "Returned from Minimal Counter Starter",
		BuildDemo: func(_ context.Context, d Demo) (string, error) {
			builtID = d.ID
			return "/tmp/fake-" + d.ID, nil
		},
		OnLaunch: func(idx, themeIdx int, d Demo, binPath string) {
			launched = true
			launchedIdx = idx
			launchedTheme = themeIdx
			launchedDemo = d
			launchedBin = binPath
		},
	}), 120, 32)
	if err != nil {
		t.Fatalf("testutil.New failed: %v", err)
	}
	defer h.Close()

	scr := h.ScreenText()
	for _, d := range demos {
		if !strings.Contains(scr, d.Title) {
			t.Fatalf("expected demo %q in gallery list:\n%s", d.Title, scr)
		}
	}
	if !strings.Contains(scr, "Returned from Minimal Counter Starter") {
		t.Fatalf("expected status banner visible:\n%s", scr)
	}

	// Move down to NEODOS Digital Rain and confirm detail pane updates.
	h.Press(term.KeyDown)
	scr = h.ScreenText()
	if !strings.Contains(scr, "go run ./examples/neodos") {
		t.Fatalf("expected detail pane to update to neodos:\n%s", scr)
	}

	// Cycle theme with 't'.
	initialTheme := h.Engine().Theme().Name
	h.Type("t")
	themes := style.AllThemes()
	if len(themes) > 1 && h.Engine().Theme().Name == initialTheme {
		t.Fatalf("expected theme to change after pressing 't', stayed %q", initialTheme)
	}

	// Launch selected demo with Enter.
	h.Press(term.KeyEnter)
	if !h.WaitFor(2*time.Second, func() bool { return launched }) {
		t.Fatalf("expected OnLaunch callback to fire; screen:\n%s", h.ScreenText())
	}
	if builtID != "neodos" || launchedDemo.ID != "neodos" || launchedBin != "/tmp/fake-neodos" {
		t.Fatalf("unexpected launch payload: built=%q demo=%q bin=%q", builtID, launchedDemo.ID, launchedBin)
	}
	if launchedIdx != 1 || launchedTheme != 1 {
		t.Fatalf("expected idx=1 theme=1, got idx=%d theme=%d", launchedIdx, launchedTheme)
	}
}

func TestLauncherBuildFailureAndExit(t *testing.T) {
	demos := defaultDemos()
	launched := false
	exited := false
	exitIdx, exitTheme := -1, -1

	h, err := testutil.New(LauncherApp(LauncherProps{
		Demos: demos,
		BuildDemo: func(_ context.Context, d Demo) (string, error) {
			return "", errors.New("compile boom: " + d.ID)
		},
		OnLaunch: func(_, _ int, _ Demo, _ string) {
			launched = true
		},
		OnExit: func(idx, themeIdx int) {
			exited = true
			exitIdx = idx
			exitTheme = themeIdx
		},
	}), 120, 32)
	if err != nil {
		t.Fatalf("testutil.New failed: %v", err)
	}
	defer h.Close()

	// Trigger quick launch on #4 (explorer), which fails to build.
	h.Type("4")
	if !h.WaitFor(2*time.Second, func() bool { return h.Contains("compile boom: explorer") }) {
		t.Fatalf("expected build error displayed in launcher:\n%s", h.ScreenText())
	}
	if launched {
		t.Fatal("OnLaunch must not run when build fails")
	}

	// Pressing 'q' after a failed build should cleanly exit the gallery.
	h.Type("q")
	if !h.WaitFor(2*time.Second, func() bool { return exited }) {
		t.Fatalf("expected OnExit callback on 'q'")
	}
	if exitIdx != 3 || exitTheme != 0 {
		t.Fatalf("expected exitIdx=3 exitTheme=0, got exitIdx=%d exitTheme=%d", exitIdx, exitTheme)
	}
}

func TestBuildNeoModuleDemoBinary(t *testing.T) {
	repoRoot, err := findRepoRoot()
	if err != nil {
		t.Fatalf("findRepoRoot failed: %v", err)
	}

	var neoDemo Demo
	found := false
	for _, d := range defaultDemos() {
		if d.ID == "neo" {
			neoDemo = d
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected neo demo in defaultDemos()")
	}
	if neoDemo.runCommand() != "cd ext/neo && go run ./cmd/neo-demo" {
		t.Fatalf("unexpected runCommand: %q", neoDemo.runCommand())
	}

	binPath, err := buildDemoBinary(context.Background(), repoRoot, t.TempDir(), neoDemo)
	if err != nil {
		t.Fatalf("buildDemoBinary(neo) failed: %v", err)
	}
	if binPath == "" {
		t.Fatal("expected non-empty compiled binary path")
	}
}
