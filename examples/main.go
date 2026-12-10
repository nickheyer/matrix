// Command examples is the unified launcher and interactive gallery for all Matrix example apps.
//
// Usage:
//
//	go run .            # launch the interactive Examples Gallery TUI
//	go run . --list     # list all demo IDs and titles
//	go run . <id> ...   # build and run a specific demo (passing remaining flags/args)
package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

// Demo describes one runnable example application in the Matrix examples module.
type Demo struct {
	ID         string
	Dir        string
	Title      string
	Category   string
	Variant    ui.Variant
	Summary    string
	Highlights []string
	Controls   string
	Args       func(examplesDir string) []string
}

func defaultDemos() []Demo {
	return []Demo{
		{
			ID:       "vdom",
			Dir:      "./vdom",
			Title:    "1M-Row VDOM Engine",
			Category: "Flagship",
			Variant:  ui.VariantPrimary,
			Summary:  "1,000,000-row lock-free dataset mutating at up to 50,000 mutations/sec while filtering, sorting, and rendering sub-millisecond frames.",
			Highlights: []string{
				"VirtualTable with O(viewport) rendering and atomic row packing",
				"Live Fiber telemetry (P50/P99 frame times, Diff %, Layout Cache %)",
				"Non-blocking UseDeferredValue + cancellable UseAsync radix/counting sort",
			},
			Controls: "/ Search • s Sort • g/G Top/1M • F12 DevTools • q Quit",
		},
		{
			ID:       "workbench",
			Dir:      "./workbench",
			Title:    "Dock IDE Workbench",
			Category: "IDE / Dock",
			Variant:  ui.VariantSecondary,
			Summary:  "Multi-pane IDE workbench combining dock splits/tabs/floats, FileBrowser, Syntax-highlighted CodeEditor, HexView, and LogView.",
			Highlights: []string{
				"Draggable tabs, drop-zone previews, floating windows, and layout JSON persistence",
				"Piece-table CodeEditor with Chroma/Tree-sitter highlighting and disk watch",
				"Adaptive Kitty/Sixel/HalfBlock Image viewer and responsive HexView",
			},
			Controls: "Ctrl+P Quick Open • Ctrl+S Save • ^W Layout • F1 Help • Ctrl+Q Quit",
			Args:     func(examplesDir string) []string { return []string{filepath.Dir(examplesDir)} },
		},
		{
			ID:       "3d",
			Dir:      "./3d",
			Title:    "3D Model Viewer",
			Category: "Graphics",
			Variant:  ui.VariantInfo,
			Summary:  "Parallel software 3D renderer projecting OBJ, STL, PLY, OFF, and glTF models across Kitty, Sixel, half-blocks, quadrant, sextant, Braille, and ASCII.",
			Highlights: []string{
				"Side-by-side 6-viewport method comparison grid",
				"Interactive pointer-drag orbit, zoom, and Y/Z up-axis toggle",
				"Built-in library + async file import via FileDialog or drag-and-drop paste",
			},
			Controls: "1-4 Model • w Shading • m Method • c Compare • Space Spin • q Quit",
		},
		{
			ID:       "neo",
			Dir:      "./neo",
			Title:    "Neo Morphonic Showcase",
			Category: "Design",
			Variant:  ui.VariantSuccess,
			Summary:  "OKLCH morphonic UI system with 4-corner directional lighting, raised/inset/convex/glass surfaces, and 30+ components.",
			Highlights: []string{
				"Live light-mode/dark-mode and directional LightSource switching",
				"Elevated cards, forms, pin inputs, steppers, drawers, and dialogs",
				"OKLCH perceptual color palette derivation",
			},
			Controls: "Tab Navigate • Click Interactive Controls • q Quit",
		},
		{
			ID:       "neodos",
			Dir:      "./neodos",
			Title:    "NEO-DOS Digital Rain",
			Category: "Visual FX",
			Variant:  ui.VariantSuccess,
			Summary:  "Two-layer parallax digital rain canvas with mouse bursts, figure-8 traces, and a translucent morphonic operator console.",
			Highlights: []string{
				"30Hz Canvas rain with TrueColor phosphor gradients and half-width katakana",
				"Glass tty0 prompt with neo.Typewriter transcript and pill choice",
				"Spring-animated operator drawer with live stream telemetry",
			},
			Controls: "Space Pause • +/- Speed • c Charset • d Density • o Operator • q Quit",
		},
		{
			ID:       "kanban",
			Dir:      "./kanban",
			Title:    "Kanban Board",
			Category: "Interaction",
			Variant:  ui.VariantWarning,
			Summary:  "Pointer-captured drag-and-drop Kanban board with floating DragGhost preview, snap drop indicators, and DataGrid view.",
			Highlights: []string{
				"1:1 pointer-locked DragGhost Portal and column DropIndicator",
				"Context menu, CommandPalette, HelpModal, and Activity-preserved DataGrid view",
				"Responsive column layout via UseMediaQuery",
			},
			Controls: "hjkl/Arrows Move • Drag Card • v Table View • n New • ? Help • q Quit",
		},
		{
			ID:       "router",
			Dir:      "./router",
			Title:    "Declarative Router",
			Category: "Navigation",
			Variant:  ui.VariantInfo,
			Summary:  "Nested Outlet layouts, :id URL parameters, KeepAlive route caching, BeforeLeave guards, Breadcrumbs, and history.",
			Highlights: []string{
				"KeepAlive preserves list selection across route transitions",
				"BeforeLeave guard blocks leaving unsaved settings",
				"Alt+Left/Right browser-style history stack",
			},
			Controls: "1-3 Routes • Enter Inspect • Alt+←/→ History • q Quit",
		},
		{
			ID:       "ssh",
			Dir:      "./ssh",
			Title:    "Multi-User SSH Lobby",
			Category: "Transport",
			Variant:  ui.VariantPrimary,
			Summary:  "Serve an interactive Matrix lobby over SSH where every connected client gets an isolated session sharing live room state.",
			Highlights: []string{
				"matrix.Store broadcasts joins, leaves, resizes, and chat across sessions",
				"Auto-generated ephemeral host key and live SSH connection banner",
				"Per-client color profile detection and theme switching",
			},
			Controls: "Enter Chat • t Theme • q Disconnect",
		},
		{
			ID:       "web",
			Dir:      "./web",
			Title:    "Browser WebSocket Lobby",
			Category: "Transport",
			Variant:  ui.VariantPrimary,
			Summary:  "Run any Matrix TUI in a browser over WebSocket + xterm.js with multi-tab presence and invite links.",
			Highlights: []string{
				"Serves xterm.js frontend over HTTP + WebSocket on 127.0.0.1:8080",
				"Live multi-tab roster, wave toast notifications, and activity log",
				"Per-browser viewport sizing and OSC clipboard integration",
			},
			Controls: "c Copy Invite • w Wave • q Close Session",
		},
		{
			ID:       "counter",
			Dir:      "./counter",
			Title:    "Minimal Counter",
			Category: "Starter",
			Variant:  ui.VariantDefault,
			Summary:  "The minimal 47-line Matrix starter showing UseState, UseTheme, Panel, and Button.",
			Highlights: []string{
				"Zero boilerplate functional component entrypoint",
				"Click or keyboard-activate the primary button",
			},
			Controls: "Enter/Click Increment • Ctrl+C Quit",
		},
	}
}

func findExamplesDir() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		modPath := filepath.Join(dir, "go.mod")
		if data, err := os.ReadFile(modPath); err == nil {
			if strings.Contains(string(data), "module github.com/nickheyer/matrix/examples") {
				return dir, nil
			}
		}
		if sub := filepath.Join(dir, "examples", "go.mod"); true {
			if data, err := os.ReadFile(sub); err == nil {
				if strings.Contains(string(data), "module github.com/nickheyer/matrix/examples") {
					return filepath.Join(dir, "examples"), nil
				}
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("could not locate examples/go.mod")
		}
		dir = parent
	}
}

func findDemo(demos []Demo, query string) (Demo, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	for _, d := range demos {
		if strings.ToLower(d.ID) == q {
			return d, true
		}
	}
	return Demo{}, false
}

func buildDemoBinary(examplesDir, cacheDir string, d Demo) (string, error) {
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	binPath := filepath.Join(cacheDir, "matrix-demo-"+d.ID+ext)
	if info, err := os.Stat(binPath); err == nil && !info.IsDir() {
		return binPath, nil
	}
	cmd := exec.Command("go", "build", "-o", binPath, d.Dir)
	cmd.Dir = examplesDir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("build %s: %s", d.ID, msg)
	}
	return binPath, nil
}

func runDemoProcess(binPath, dir string, args []string) error {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)
	defer signal.Stop(sigCh)

	cmd := exec.Command(binPath, args...)
	cmd.Dir = dir
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func isInterruptExit(err error) bool {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ProcessState != nil {
		return strings.Contains(strings.ToLower(exitErr.Error()), "interrupt")
	}
	return false
}

type galleryProps struct {
	Demos        []Demo
	InitialIndex int
	ThemeIndex   int
	Built        map[string]bool
	StatusMsg    string
	ErrMsg       string
	OnLaunch     func(idx, themeIdx int, d Demo)
	OnExit       func(idx, themeIdx int)
}

func galleryApp(c *matrix.Ctx, p galleryProps) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	win := matrix.UseWindowSize(c)

	themes := style.AllThemes()
	selected, setSelected := matrix.UseState(c, max(0, min(len(p.Demos)-1, p.InitialIndex)))
	themeIdx, setThemeIdx := matrix.UseState(c, p.ThemeIndex)

	cur := p.Demos[selected]
	launch := func() {
		if p.OnLaunch != nil {
			p.OnLaunch(selected, themeIdx, cur)
		}
		app.Quit()
	}
	quit := func() {
		if p.OnExit != nil {
			p.OnExit(selected, themeIdx)
		}
		app.Quit()
	}
	cycleTheme := func() {
		if len(themes) == 0 {
			return
		}
		next := (themeIdx + 1) % len(themes)
		setThemeIdx(next)
		app.SetTheme(themes[next])
	}

	km := keymap.UseKeymap(c, keymap.MustNewStrict(
		keymap.Binding{ID: "up", Keys: []string{"up", "k"}, Category: "Browse", Title: "Previous example", ShortLabel: "Prev", Priority: 80, Run: func() { setSelected(max(0, selected-1)) }},
		keymap.Binding{ID: "down", Keys: []string{"down", "j"}, Category: "Browse", Title: "Next example", ShortLabel: "Next", Priority: 79, Run: func() { setSelected(min(len(p.Demos)-1, selected+1)) }},
		keymap.Binding{ID: "run", Keys: []string{"enter"}, Category: "Action", Title: "Launch selected example", ShortLabel: "Launch", Priority: 100, Run: launch},
		keymap.Binding{ID: "theme", Keys: []string{"t"}, Category: "View", Title: "Cycle theme", ShortLabel: "Theme", Priority: 50, Run: cycleTheme},
		keymap.Binding{ID: "quit", Keys: keymap.KeysQuit(), Category: "App", Title: "Quit gallery", ShortLabel: "Quit", Priority: 10, Run: quit},
	))

	highlights := make([]matrix.Node, 0, len(cur.Highlights))
	for i, h := range cur.Highlights {
		highlights = append(highlights, matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
			matrix.Text("•", style.Style{FG: th.Accent, NoShrink: true}),
			matrix.Text(h, style.Style{FG: th.TextPrimary, TextWrap: style.WrapWord}),
		).WithKey(fmt.Sprintf("hl-%d", i)))
	}

	var notice matrix.Node
	switch {
	case p.ErrMsg != "":
		notice = matrix.Text("✕ "+p.ErrMsg, style.Style{FG: th.Danger, Attrs: style.AttrBold, TextWrap: style.WrapWord})
	case p.StatusMsg != "":
		notice = matrix.Text("✓ "+p.StatusMsg, style.Style{FG: th.Success, TextWrap: style.WrapTruncate})
	}

	listPanel := ui.Panel(
		ui.PanelProps{
			Title:    fmt.Sprintf("Examples (%d)", len(p.Demos)),
			Subtitle: "Enter launches",
			Style:    style.Style{Width: style.Cells(max(26, min(36, win.W/3))), Padding: style.PadXY(1, 0), NoShrink: true},
		},
		ui.VirtualList(ui.VirtualListProps{
			ItemCount:  len(p.Demos),
			RowHeight:  2,
			Selected:   selected,
			AutoFocus:  true,
			FocusID:    "gallery-list",
			TestID:     "gallery-list",
			ShowScroll: true,
			Style:      style.Style{FlexGrow: 1},
			OnSelect:   setSelected,
			OnActivate: func(i int) { setSelected(i); launch() },
			RenderRow: func(i int, sel bool) matrix.Node {
				d := p.Demos[i]
				bg, fg := style.NoColor, th.TextPrimary
				if sel {
					bg, fg = th.SelectionBG, th.SelectionFG
				}
				tag := d.Category
				if p.Built[d.ID] {
					tag += " · cached"
				}
				return matrix.Col(
					matrix.HostProps{
						TestID: "demo-" + d.ID,
						Style:  style.Style{Height: style.Cells(2), BG: bg, Padding: style.PadXY(1, 0)},
						Handlers: matrix.EventHandlers{
							OnClick: func(ev *matrix.SyntheticMouseEvent) {
								ev.StopPropagation()
								setSelected(i)
							},
						},
					},
					matrix.Text(d.Title, style.Style{FG: fg, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
					matrix.Text(fmt.Sprintf("./%s · %s", d.ID, tag), style.Style{FG: th.TextMuted, TextWrap: style.WrapTruncate}),
				)
			},
		}),
	)

	detailPanel := ui.Panel(
		ui.PanelProps{
			Title:    cur.Title,
			Subtitle: "cd examples && go run " + cur.Dir,
			TestID:   "gallery-detail",
			Style:    style.Style{FlexGrow: 1, Padding: style.Pad(1), Gap: 1},
		},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, AlignItems: style.AlignCenter, NoShrink: true}},
			ui.Badge(ui.BadgeProps{Label: cur.Category, Variant: cur.Variant}),
			matrix.Text("id: "+cur.ID, style.Style{FG: th.TextMuted, TextWrap: style.WrapNone}),
		),
		matrix.Text(cur.Summary, style.Style{FG: th.TextPrimary, TextWrap: style.WrapWord}),
		ui.Divider("Highlights"),
		matrix.Col(matrix.HostProps{Style: style.Style{Gap: 0}}, highlights...),
		ui.Divider("Controls"),
		matrix.Text(cur.Controls, style.Style{FG: th.TextSecondary, TextWrap: style.WrapWord}),
		matrix.Spacer(),
		notice,
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter, NoShrink: true}},
			ui.Button(ui.ButtonProps{Label: "Launch " + cur.Title, Variant: ui.VariantPrimary, TestID: "launch-btn", OnClick: launch}),
		),
	)

	return ui.AppShell(ui.AppShellProps{
		Header: ui.Toolbar(ui.ToolbarProps{
			Left: []matrix.Node{
				matrix.Text("◆ MATRIX EXAMPLES", style.Style{GradientFrom: th.GradientStart, GradientTo: th.GradientEnd, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
				matrix.Text("select an application to run", style.Style{FG: th.TextMuted, TextWrap: style.WrapTruncate}),
			},
			Right: []matrix.Node{
				ui.Chip(ui.ChipProps{Label: th.Name, Keys: "t", TestID: "theme-chip", OnClick: cycleTheme}),
			},
		}),
		Body: matrix.Row(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden}},
			listPanel,
			detailPanel,
		),
		Footer: ui.StatusBar(ui.StatusBarProps{
			Left:  []matrix.Node{matrix.Text("examples/"+cur.ID, style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true})},
			Hints: km.Hints(6),
		}),
	})
}

func main() {
	demos := defaultDemos()
	args := os.Args[1:]
	if len(args) > 0 && (args[0] == "--list" || args[0] == "-l" || args[0] == "list") {
		for _, d := range demos {
			fmt.Printf("%-12s %s — %s\n", d.ID, d.Title, d.Category)
		}
		return
	}

	examplesDir, err := findExamplesDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "examples error: %v\n", err)
		os.Exit(1)
	}
	cacheDir, err := os.MkdirTemp("", "matrix-examples-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "examples error: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = os.RemoveAll(cacheDir) }()

	if len(args) > 0 {
		if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
			fmt.Fprintln(os.Stderr, "usage: go run . [--list | <demo-id> [args...]]")
			for _, d := range demos {
				fmt.Fprintf(os.Stderr, "  %-12s %s\n", d.ID, d.Title)
			}
			return
		}
		d, ok := findDemo(demos, args[0])
		if !ok {
			fmt.Fprintf(os.Stderr, "examples: unknown demo %q (try --list)\n", args[0])
			os.Exit(2)
		}
		binPath, err := buildDemoBinary(examplesDir, cacheDir, d)
		if err != nil {
			fmt.Fprintf(os.Stderr, "examples error: %v\n", err)
			os.Exit(1)
		}
		demoArgs := args[1:]
		if len(demoArgs) == 0 && d.Args != nil {
			demoArgs = d.Args(examplesDir)
		}
		if err := runDemoProcess(binPath, examplesDir, demoArgs); err != nil && !isInterruptExit(err) {
			fmt.Fprintf(os.Stderr, "examples: %v\n", err)
			os.Exit(1)
		}
		return
	}

	themes := style.AllThemes()
	built := make(map[string]bool, len(demos))
	selectedIdx := 0
	themeIdx := max(0, slices.IndexFunc(themes, func(t *style.Theme) bool { return t.Name == style.TokyoNight.Name }))
	statusMsg := ""
	errMsg := ""

	for {
		var chosen *Demo
		activeTheme := &style.TokyoNight
		if len(themes) > 0 {
			activeTheme = themes[((themeIdx%len(themes))+len(themes))%len(themes)]
		}
		err := matrix.RunWith(
			func(*matrix.Ctx) matrix.Node {
				return matrix.FC(galleryApp, galleryProps{
					Demos:        demos,
					InitialIndex: selectedIdx,
					ThemeIndex:   themeIdx,
					Built:        built,
					StatusMsg:    statusMsg,
					ErrMsg:       errMsg,
					OnLaunch: func(idx, nextTheme int, d Demo) {
						selectedIdx = idx
						themeIdx = nextTheme
						cp := d
						chosen = &cp
					},
					OnExit: func(idx, nextTheme int) {
						selectedIdx = idx
						themeIdx = nextTheme
					},
				})
			},
			matrix.WithTitle("Matrix Examples Gallery"),
			matrix.WithTheme(activeTheme),
			devtools.Option(),
		)
		if err != nil {
			fmt.Fprintf(os.Stderr, "examples gallery error: %v\n", err)
			os.Exit(1)
		}
		if chosen == nil {
			return
		}

		fmt.Printf("Building %s...\n", chosen.ID)
		binPath, err := buildDemoBinary(examplesDir, cacheDir, *chosen)
		if err != nil {
			statusMsg = ""
			errMsg = err.Error()
			continue
		}
		built[chosen.ID] = true
		var demoArgs []string
		if chosen.Args != nil {
			demoArgs = chosen.Args(examplesDir)
		}
		runErr := runDemoProcess(binPath, examplesDir, demoArgs)
		if runErr == nil || isInterruptExit(runErr) {
			statusMsg = "Returned from " + chosen.Title
			errMsg = ""
		} else {
			statusMsg = ""
			errMsg = fmt.Sprintf("%s exited with error: %v", chosen.Title, runErr)
		}
	}
}
