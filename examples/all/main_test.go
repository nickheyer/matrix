package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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

// Every extension module ships a demo under ext/<name>/cmd/<name>-demo, and the gallery lists
// each of them with the module directory it has to be built in.
func TestExtensionDemosAreRegisteredAndBuild(t *testing.T) {
	repoRoot, err := findRepoRoot()
	if err != nil {
		t.Fatalf("findRepoRoot failed: %v", err)
	}
	demos := map[string]Demo{}
	for _, d := range defaultDemos() {
		if _, dup := demos[d.ID]; dup {
			t.Fatalf("demo id %q is registered twice", d.ID)
		}
		demos[d.ID] = d
	}

	mods, err := os.ReadDir(filepath.Join(repoRoot, "ext"))
	if err != nil {
		t.Fatal(err)
	}
	built := 0
	for _, m := range mods {
		if !m.IsDir() {
			continue
		}
		name := m.Name()
		t.Run(name, func(t *testing.T) {
			d, ok := demos[name]
			if !ok {
				t.Fatalf("ext/%s has no demo in defaultDemos()", name)
			}
			if want := "cd ext/" + name + " && go run ./cmd/" + name + "-demo"; d.runCommand() != want {
				t.Fatalf("runCommand = %q, want %q", d.runCommand(), want)
			}
			if d.Title == "" || d.Summary == "" || d.Controls == "" || len(d.Highlights) != 3 {
				t.Fatalf("gallery entry of %q is incomplete: %+v", name, d)
			}
			binPath, err := buildDemoBinary(context.Background(), repoRoot, t.TempDir(), d)
			if err != nil {
				t.Fatalf("buildDemoBinary(%s) failed: %v", name, err)
			}
			if info, err := os.Stat(binPath); err != nil || info.Size() == 0 {
				t.Fatalf("no binary at %q: %v", binPath, err)
			}
		})
		built++
	}
	if built != 6 {
		t.Fatalf("found %d extension modules under ext/, want 6", built)
	}
}
