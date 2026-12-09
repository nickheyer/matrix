package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

// Demo describes one runnable example in the Matrix gallery.
type Demo struct {
	ID         string
	WorkDir    string // optional module subdirectory relative to repoRoot
	Dir        string
	Title      string
	Category   string
	TagVariant ui.Variant
	Summary    string
	Highlights []string
	Controls   string
	Args       func(repoRoot, explorerTarget string) []string
}

func (d Demo) displayPath() string {
	if d.WorkDir == "" {
		return d.Dir
	}
	return "./" + filepath.ToSlash(filepath.Join(d.WorkDir, d.Dir))
}

func (d Demo) runCommand() string {
	if d.WorkDir == "" {
		return "go run " + d.Dir
	}
	return "cd " + d.WorkDir + " && go run " + d.Dir
}

func defaultDemos() []Demo {
	return []Demo{
		{
			ID:         "dom",
			Dir:        "./examples/dom",
			Title:      "1M-Row VDOM Engine",
			Category:   "Flagship",
			TagVariant: ui.VariantPrimary,
			Summary:    "Live 1,000,000-row lock-free dataset updated at up to 50,000 mutations/sec while filtering, sorting, and rendering sub-millisecond frames with zero blocking.",
			Highlights: []string{
				"1,000,000-row VirtualTable with O(viewport) rendering and lock-free atomic mutations",
				"Live Engine Telemetry (P50/P99 frame times, Diff %, Layout Cache %, Frame Budget)",
				"Non-blocking UseDeferredValue + cancellable UseAsync query & counting/radix sort",
			},
			Controls: "/ Search • s Sort • g/G Top/1M • d DevTools • Ctrl+Q Quit",
		},
		{
			ID:         "neodos",
			Dir:        "./examples/neodos",
			Title:      "NEODOS Digital Rain",
			Category:   "Visual FX",
			TagVariant: ui.VariantSuccess,
			Summary:    "Two-layer parallax Matrix digital rain visualizer with TrueColor phosphor gradients, half-width katakana streams, interactive mouse bursts, and a translucent nested DOS typewriter overlay.",
			Highlights: []string{
				"Custom matrix.Canvas renderer with 30Hz parallax foreground/background streams",
				"Translucent RGBA Portal DOS prompt with deterministic typewriter cursor",
				"Live charset, speed, density, and glitch pulse controls via declarative keymap",
			},
			Controls: "Space Pause • +/- Speed • c Charset • d Density • m Prompt • r Pulse • q Quit",
		},
		{
			ID:         "3d-renderer",
			Dir:        "./examples/3d-renderer",
			Title:      "3D Braille Renderer",
			Category:   "Graphics",
			TagVariant: ui.VariantInfo,
			Summary:    "Real-time 60Hz 3D software rasterizer projecting a shaded torus, cube, octahedron, and low-poly bunny onto a 2x4 subpixel Braille Canvas with spring zoom and mouse orbit.",
			Highlights: []string{
				"Sub-cell 2x4 Braille Canvas with z-buffered wireframe/point rendering",
				"Physics-based UseSpring zoom & smooth pointer-drag orbit rotation",
				"0% idle CPU when paused; zero-alloc steady-state ANSI frame diffing",
			},
			Controls: "1-4 Shape • w Point Cloud • +/- Zoom • Drag Orbit • Space Pause • q Quit",
		},
		{
			ID:         "explorer",
			Dir:        "./examples/explorer",
			Title:      "File Explorer & Code Editor",
			Category:   "IDE / Graphics",
			TagVariant: ui.VariantSecondary,
			Summary:    "Lazy virtualized directory tree paired with an O(log N) Piece-Table code editor, binary hex inspector, and Kitty/Sixel/HalfBlock image viewer.",
			Highlights: []string{
				"Draggable SplitPane divider with spatial focus navigation",
				"Piece-Table CodeEditor with Go/JSON highlighting, find/replace, and undo/redo",
				"Adaptive Kitty, DEC Sixel, and HalfBlock image rendering with live scaling",
			},
			Controls: "Arrows Navigate/Expand • Alt+Left/Right Switch Pane • Ctrl+S Save • Ctrl+Q Quit",
			Args: func(repoRoot, explorerTarget string) []string {
				if explorerTarget != "" {
					return []string{explorerTarget}
				}
				return []string{repoRoot}
			},
		},
		{
			ID:         "kanban",
			Dir:        "./examples/kanban",
			Title:      "Drag-and-Drop Kanban Board",
			Category:   "Interactive",
			TagVariant: ui.VariantSuccess,
			Summary:    "Responsive Kanban board featuring pointer-captured card drag-and-drop with floating Portal ghost previews, Vim keymap chords, and HelpModal.",
			Highlights: []string{
				"Pointer-captured drag-and-drop with live snap indicators across columns",
				"Declarative keymap chords (gg / G), modal card creation, and ToastStack",
				"UseMediaQuery automatic switch between 3-column and tabbed mobile view",
			},
			Controls: "h/j/k/l Move • H/L Shift Card • n New Card • ? Help • d Archive • q Quit",
		},
		{
			ID:         "neo",
			WorkDir:    "ext/neo",
			Dir:        "./cmd/neo-demo",
			Title:      "Neo Morphonic UI Showcase",
			Category:   "Design System",
			TagVariant: ui.VariantPrimary,
			Summary:    "Tactile OKLCH morphonic UI component suite",
			Highlights: []string{
				"Raised, Inset, Pressed, Convex, Flat, and Glass surfaces with exact geometry parity",
				"Live Light/Dark OKLCH presets and four-corner directional light source switching",
				"Full interactive suite: Inputs, PIN, Stepper, Range, Switch, Select, Dialog, Drawer, & Toasts",
			},
			Controls: "Click / Tab Navigate • Header: Mode / Light Direction • Ctrl+Q / Ctrl+C Quit",
		},
		{
			ID:         "dock",
			WorkDir:    "ext/dock",
			Dir:        "./cmd/dock-demo",
			Title:      "Dock IDE Workbench",
			Category:   "IDE / Layout",
			TagVariant: ui.VariantSecondary,
			Summary:    "Tiling, tabbed and floating window manager with drag-and-drop docking, a minimize tray, and JSON layout save/load around panes that keep their state through every move.",
			Highlights: []string{
				"Nested splits and tab groups with live drop-zone previews for split, merge, tear-off and snap-to-edge",
				"Activity-preserved panes: editor buffers, a ticking log, a counter and a file tree survive tab switches, float, dock and maximize",
				"EncodeLayout / DecodeLayout persistence: save, reset, then load restores the exact arrangement",
			},
			Controls: "Drag tabs / ⊞ to dock • Ctrl+W m/f Max/Float • Ctrl+S/O/R Save/Load/Reset • Ctrl+K Commands • F1 Help • Ctrl+Q Quit",
		},
		{
			ID:         "router",
			WorkDir:    "ext/router",
			Dir:        "./cmd/router-demo",
			Title:      "Multi-Screen Router Tour",
			Category:   "Navigation",
			TagVariant: ui.VariantInfo,
			Summary:    "Declarative multi-screen app with nested layouts, :id, ?query and *wildcard routes, an auth Guard, an unsaved-changes BeforeLeave dialog, KeepAlive screens and a JSON history you can save, reload and resume at next launch.",
			Highlights: []string{
				"TabRouter tabs, automatic Breadcrumbs and four levels of nested Outlet",
				"Sign-in Guard redirect plus BeforeLeave Stay / Discard / Save & go on unsaved edits",
				"KeepAlive Notes vs plain Scratch, Alt+←/→ history and EncodeState/RestoreState round-trip",
			},
			Controls: "1-7 Tabs • Alt+←/→ Back/Fwd • f Filter • Ctrl+S Save • Ctrl+O Load • Ctrl+Q Quit",
		},
		{
			ID:         "syntax",
			WorkDir:    "ext/syntax",
			Dir:        "./cmd/syntax-demo",
			Title:      "Syntax Highlighting Lab",
			Category:   "Editor",
			TagVariant: ui.VariantInfo,
			Summary:    "Live CodeEditor and MarkdownWith highlighting for Go, JSON, TOML, Python and Markdown with switchable Tree-sitter/Chroma engines, Matrix themes vs. Chroma styles, and a caret-following syntax tree and query inspector.",
			Highlights: []string{
				"Auto / Tree-sitter / Chroma engines, with honest no-parser states (plain editor text, plain fences)",
				"Matrix themes re-theme the whole app; 10 Chroma styles bring their own code canvas",
				"Tree() inspector follows the caret; Query.Captures with a live custom S-expression query box",
			},
			Controls: "Alt+1-5 Sample • Alt+E Engine • Alt+C/T/S Colors/Theme/Style • Alt+I Inspector • F1 Keys • Ctrl+Q Quit",
		},
		{
			ID:         "ssh",
			WorkDir:    "ext/ssh",
			Dir:        "./cmd/ssh-demo",
			Title:      "Multi-User SSH Server",
			Category:   "Networking",
			TagVariant: ui.VariantInfo,
			Summary:    "Serves a Matrix app over SSH to many users at once, each seeing their own session metadata, everyone online, and a shared live activity feed with chat.",
			Highlights: []string{
				"UseSession metadata (user, address, auth, TERM, live size) plus ActiveSessions() in every session",
				"Chain middleware (connect log, per-user theme via SetEnv) with paired OnSessionStart/OnSessionEnd hooks",
				"Ephemeral or persisted host key, none/password/authorized-keys auth, graceful Shutdown on Ctrl+C",
			},
			Controls: "Connect from another terminal with the printed ssh command • Enter Chat • t Theme • q Quit • Ctrl+C Stop Server",
		},
		{
			ID:         "web",
			WorkDir:    "ext/web",
			Dir:        "./cmd/web-demo",
			Title:      "Browser TUI Server",
			Category:   "Networking",
			TagVariant: ui.VariantInfo,
			Summary:    "Serves a multi-user Matrix lobby to any browser over WebSocket and xterm.js, where each tab greets its ?user=, follows the page's light/dark preference, and watches the others join, wave, and leave live.",
			Highlights: []string{
				"web.UseSession ?user= greeting with live UseWindowSize and browser-reported cell pixels",
				"WithAutoTheme follows prefers-color-scheme; SetTitle tab titles and a CopyClipboard invite link",
				"Shared roster counted by ActiveSessions, wave toasts, and graceful Shutdown(ctx) on Ctrl+C",
			},
			Controls: "Open the printed URL in two tabs • c Copy Link • w Wave • q Leave • Ctrl+C Stop Server",
		},
		{
			ID:         "counter",
			Dir:        "./examples/counter",
			Title:      "Minimal Counter Starter",
			Category:   "Starter",
			TagVariant: ui.VariantInfo,
			Summary:    "Minimal Quick Start example from the README showing UseState, UseTheme, centered Flexbox layout, a Panel, and an interactive Primary Button.",
			Highlights: []string{
				"Exact Quick Start component featured in README.md",
				"Typed UseState hook with functional Panel and Button composition",
				"F12 DevTools enabled out of the box via devtools.Option()",
			},
			Controls: "Click / Enter Increment • F12 DevTools • Ctrl+C Quit",
		},
	}
}

// LauncherProps configures the interactive demo gallery menu.
type LauncherProps struct {
	Demos        []Demo
	InitialIndex int
	InitialTheme int
	Built        map[string]bool
	StatusMsg    string
	ErrMsg       string
	BuildDemo    func(ctx context.Context, d Demo) (string, error)
	OnLaunch     func(idx, themeIdx int, d Demo, binPath string)
	OnExit       func(idx, themeIdx int)
}

// LauncherApp renders the interactive Matrix examples gallery component.
func LauncherApp(props LauncherProps) func(*matrix.Ctx) matrix.Node {
	return func(c *matrix.Ctx) matrix.Node {
		return matrix.FC(launcherComponent, props)
	}
}

func launcherComponent(c *matrix.Ctx, p LauncherProps) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	themes := style.AllThemes()
	isCompact := matrix.UseMediaQuery(c, matrix.MediaQuery{MaxWidth: 92})

	initIdx := max(0, min(max(0, len(p.Demos)-1), p.InitialIndex))
	initTheme := 0
	if len(themes) > 0 {
		initTheme = ((p.InitialTheme % len(themes)) + len(themes)) % len(themes)
	}

	selected, setSelected := matrix.UseState(c, initIdx)
	themeIdx, setThemeIdx := matrix.UseState(c, initTheme)
	building, setBuilding := matrix.UseState(c, false)
	buildTarget, setBuildTarget := matrix.UseState(c, "")
	errMsg, setErrMsg := matrix.UseState(c, p.ErrMsg)

	mountedRef := matrix.UseRef(c, true)
	matrix.UseEffect(c, func() matrix.Cleanup {
		return func() {
			mountedRef.Current = false
		}
	}, matrix.OnMount)

	if selected >= len(p.Demos) {
		selected = max(0, len(p.Demos)-1)
	}

	cycleTheme := func() {
		if len(themes) == 0 {
			return
		}
		next := (themeIdx + 1) % len(themes)
		setThemeIdx(next)
		app.SetTheme(themes[next])
	}

	quitMenu := func() {
		if p.OnExit != nil {
			p.OnExit(selected, themeIdx)
		}
		app.Quit()
	}

	launchAt := func(idx int) {
		if building || idx < 0 || idx >= len(p.Demos) {
			return
		}
		d := p.Demos[idx]
		setSelected(idx)
		setErrMsg("")
		setBuilding(true)
		setBuildTarget(d.Title)

		finish := func(binPath string, err error) {
			if !mountedRef.Current {
				return
			}
			setBuilding(false)
			setBuildTarget("")
			if err != nil {
				setErrMsg(err.Error())
				return
			}
			if p.OnLaunch != nil {
				p.OnLaunch(idx, themeIdx, d, binPath)
			}
			app.Quit()
		}

		if p.BuildDemo == nil {
			finish("", errors.New("no demo builder configured"))
			return
		}

		if svc := c.Services(); svc != nil {
			svc.SpawnWorker(context.Background(), func(ctx context.Context) {
				binPath, err := p.BuildDemo(ctx, d)
				if ctx.Err() != nil {
					return
				}
				finish(binPath, err)
			})
			return
		}

		binPath, err := p.BuildDemo(context.Background(), d)
		finish(binPath, err)
	}

	bindings := []keymap.Binding{
		{
			ID:         "launch",
			Keys:       []string{"enter"},
			Category:   "Gallery",
			Title:      "Launch Selected Demo",
			ShortLabel: "Launch",
			Priority:   100,
			Run:        func() { launchAt(selected) },
		},
		{
			ID:         "theme",
			Keys:       []string{"t"},
			Category:   "Appearance",
			Title:      "Cycle Theme",
			ShortLabel: "Theme",
			Priority:   60,
			Run:        cycleTheme,
		},
		{
			ID:         "quit",
			Keys:       []string{"q", "ctrl+q", "escape"},
			Category:   "App",
			Title:      "Quit Gallery",
			ShortLabel: "Quit",
			Priority:   10,
			Run:        quitMenu,
		},
	}
	quickCount := min(9, len(p.Demos)) // digit keys reach the first nine
	for i := 0; i < quickCount; i++ {
		idx := i
		num := fmt.Sprintf("%d", i+1)
		bindings = append(bindings, keymap.Binding{
			ID:            fmt.Sprintf("quick-%d", i+1),
			Keys:          []string{num},
			Category:      "Quick Launch",
			Title:         "Launch " + p.Demos[idx].Title,
			HideFromHints: true,
			Priority:      50 - i,
			Run:           func() { launchAt(idx) },
		})
	}
	km := keymap.UseKeymap(c, keymap.MustNewStrict(bindings...), keymap.WithEnabled(!building))

	header := matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				Height:         style.Cells(1),
				BG:             th.SurfaceElevated,
				Padding:        style.PadXY(1, 0),
				JustifyContent: style.JustifySpaceBetween,
				NoShrink:       true,
			},
		},
		matrix.Text("◆ MATRIX EXAMPLES GALLERY", style.Style{
			GradientFrom: th.GradientStart,
			GradientTo:   th.GradientEnd,
			Attrs:        style.AttrBold,
			TextWrap:     style.WrapNone,
			NoShrink:     true,
		}),
		matrix.Text(th.Name, style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}),
	)

	listStyle := style.Style{
		FlexGrow: 1,
		Width:    style.Pct(100),
		Height:   style.Pct(100),
		BG:       th.Surface,
	}
	if !isCompact {
		listStyle.Width = style.Cells(42)
		listStyle.FlexGrow = 0
		listStyle.NoShrink = true
	}

	demoList := ui.Panel(
		ui.PanelProps{
			Title:    fmt.Sprintf("Select Demo (1-%d / ↑↓)", quickCount),
			Subtitle: "Enter launches in terminal",
			Style:    listStyle,
		},
		ui.VirtualList(ui.VirtualListProps{
			ItemCount:  len(p.Demos),
			RowHeight:  2,
			Selected:   selected,
			FocusID:    "demo-list",
			AutoFocus:  true,
			ShowScroll: true,
			Style:      style.Style{FlexGrow: 1},
			OnSelect: func(idx int) {
				if !building {
					setSelected(idx)
				}
			},
			OnActivate: func(idx int) {
				launchAt(idx)
			},
			RenderRow: func(idx int, isSel bool) matrix.Node {
				d := p.Demos[idx]
				bg := style.NoColor
				titleFG := th.TextPrimary
				metaFG := th.TextMuted
				numFG := th.Accent
				if isSel {
					bg = th.SelectionBG
					titleFG = th.SelectionFG
					metaFG = th.SelectionFG
					numFG = th.SelectionFG
				}
				cachedLabel := ""
				if p.Built != nil && p.Built[d.ID] {
					cachedLabel = "● cached"
				}
				return matrix.Col(
					matrix.HostProps{
						Style: style.Style{
							BG:       bg,
							Height:   style.Cells(2),
							Padding:  style.PadXY(1, 0),
							NoShrink: true,
						},
					},
					matrix.Row(
						matrix.HostProps{Style: style.Style{JustifyContent: style.JustifySpaceBetween, Gap: 1}},
						matrix.Row(
							matrix.HostProps{Style: style.Style{Gap: 1, FlexGrow: 1}},
							matrix.Text(fmt.Sprintf("%d.", idx+1), style.Style{FG: numFG, Attrs: style.AttrBold, NoShrink: true}),
							matrix.Text(d.Title, style.Style{FG: titleFG, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
						),
						matrix.Text(cachedLabel, style.Style{FG: th.Success, TextWrap: style.WrapNone, NoShrink: true}),
					),
					matrix.Text("   "+d.Category+" · "+d.displayPath(), style.Style{FG: metaFG, TextWrap: style.WrapTruncate}),
				)
			},
		}),
	)

	var detailPane matrix.Node
	if !isCompact && len(p.Demos) > 0 {
		cur := p.Demos[selected]
		highlightNodes := make([]matrix.Node, 0, len(cur.Highlights))
		for _, h := range cur.Highlights {
			highlightNodes = append(highlightNodes, matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1}},
				matrix.Text("•", style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true}),
				matrix.Text(h, style.Style{FG: th.TextPrimary, TextWrap: style.WrapWord}),
			))
		}

		var actionNode matrix.Node
		if building {
			actionNode = ui.Spinner(ui.SpinnerProps{Label: "Compiling " + cur.displayPath() + "..."})
		} else {
			actionNode = ui.Button(ui.ButtonProps{
				Label:   "▶ Launch " + cur.Title,
				Variant: ui.VariantPrimary,
				TestID:  "launch-btn",
				OnClick: func() { launchAt(selected) },
			})
		}

		var noticeNode matrix.Node
		if errMsg != "" {
			noticeNode = ui.Panel(
				ui.PanelProps{
					Title: "Launch Failed",
					Style: style.Style{BG: th.DangerSubtle, BorderColor: th.Danger, Padding: style.PadXY(1, 0), NoShrink: true},
				},
				matrix.Text(errMsg, style.Style{FG: th.Danger, TextWrap: style.WrapWord}),
			)
		} else if p.StatusMsg != "" {
			noticeNode = matrix.Row(
				matrix.HostProps{Style: style.Style{BG: th.SurfaceElevated, Padding: style.PadXY(1, 0), Gap: 1, NoShrink: true}},
				matrix.Text("✓", style.Style{FG: th.Success, Attrs: style.AttrBold, NoShrink: true}),
				matrix.Text(p.StatusMsg, style.Style{FG: th.Success, TextWrap: style.WrapTruncate}),
			)
		}

		detailPane = ui.Panel(
			ui.PanelProps{
				Title:       cur.Title,
				Subtitle:    cur.runCommand(),
				HeaderRight: ui.Badge(ui.BadgeProps{Label: cur.Category, Variant: cur.TagVariant}),
				Style:       style.Style{FlexGrow: 1, Padding: style.PadXY(2, 1), Gap: 1, Overflow: style.OverflowHidden},
			},
			matrix.Text(cur.Summary, style.Style{FG: th.TextSecondary, TextWrap: style.WrapWord}),
			ui.Divider("Highlights"),
			matrix.Col(matrix.HostProps{Style: style.Style{Gap: 0}}, highlightNodes...),
			ui.Divider("Controls"),
			matrix.Text(cur.Controls, style.Style{FG: th.Info, TextWrap: style.WrapWord}),
			matrix.Row(
				matrix.HostProps{Style: style.Style{Padding: style.PadTRBL(1, 0, 0, 0), Gap: 2, AlignItems: style.AlignCenter}},
				actionNode,
				matrix.Text("Exits return directly to this menu", style.Style{FG: th.TextMuted, TextWrap: style.WrapTruncate}),
			),
			noticeNode,
		)
	}

	var body matrix.Node
	if isCompact {
		var statusStrip matrix.Node
		if building {
			statusStrip = ui.Spinner(ui.SpinnerProps{Label: "Compiling " + buildTarget + "..."})
		} else if errMsg != "" {
			statusStrip = matrix.Text(errMsg, style.Style{FG: th.Danger, TextWrap: style.WrapTruncate})
		} else if p.StatusMsg != "" {
			statusStrip = matrix.Text("✓ "+p.StatusMsg, style.Style{FG: th.Success, TextWrap: style.WrapTruncate})
		}
		body = matrix.Col(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden}},
			demoList,
			statusStrip,
		)
	} else {
		body = matrix.Row(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden}},
			demoList,
			detailPane,
		)
	}

	return matrix.Col(
		matrix.HostProps{
			Style: style.Style{
				Width:  style.Pct(100),
				Height: style.Pct(100),
				BG:     th.Canvas,
			},
		},
		header,
		body,
		ui.StatusBar(ui.StatusBarProps{
			Left: []matrix.Node{
				matrix.Text(fmt.Sprintf("1-%d Quick Launch", quickCount), style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}),
			},
			Hints: km.Hints(6),
		}),
	)
}

func findRepoRoot() (string, error) {
	isRoot := func(dir string) bool {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
			return false
		}
		if _, err := os.Stat(filepath.Join(dir, "examples", "counter")); err != nil {
			return false
		}
		return true
	}

	if wd, err := os.Getwd(); err == nil {
		for dir := wd; ; {
			if isRoot(dir) {
				return dir, nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}

	if _, file, _, ok := runtime.Caller(0); ok {
		candidate := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
		if isRoot(candidate) {
			return candidate, nil
		}
	}

	return "", errors.New("could not locate matrix repository root (expected go.mod and examples/counter)")
}

func buildDemoBinary(ctx context.Context, repoRoot, cacheDir string, d Demo) (string, error) {
	binName := d.ID
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(cacheDir, binName)
	if info, err := os.Stat(binPath); err == nil && !info.IsDir() {
		return binPath, nil
	}

	buildDir := repoRoot
	if d.WorkDir != "" {
		buildDir = filepath.Join(repoRoot, d.WorkDir)
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-o", binPath, d.Dir)
	cmd.Dir = buildDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("go build %s failed: %s", d.displayPath(), msg)
	}
	return binPath, nil
}

func runDemoProcess(binPath, dir string, args []string) error {
	// Ignore SIGINT in the parent launcher while the foreground child owns the TTY.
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
		if strings.Contains(strings.ToLower(exitErr.Error()), "interrupt") {
			return true
		}
	}
	return false
}

func main() {
	repoRoot, err := findRepoRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "examples gallery error: %v\n", err)
		os.Exit(1)
	}

	explorerTarget := ""
	if len(os.Args) > 1 {
		if abs, err := filepath.Abs(os.Args[1]); err == nil {
			explorerTarget = abs
		} else {
			explorerTarget = os.Args[1]
		}
	}

	cacheDir, err := os.MkdirTemp("", "matrix-examples-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "examples gallery error: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = os.RemoveAll(cacheDir) }()

	demos := defaultDemos()
	themes := style.AllThemes()
	built := make(map[string]bool, len(demos))

	selectedIdx := 0
	themeIdx := 0
	statusMsg := ""
	errMsg := ""

	for {
		var chosen *Demo
		var chosenBin string

		activeTheme := &style.TokyoNight
		if len(themes) > 0 {
			activeTheme = themes[((themeIdx%len(themes))+len(themes))%len(themes)]
		}

		err := matrix.RunWith(
			LauncherApp(LauncherProps{
				Demos:        demos,
				InitialIndex: selectedIdx,
				InitialTheme: themeIdx,
				Built:        built,
				StatusMsg:    statusMsg,
				ErrMsg:       errMsg,
				BuildDemo: func(ctx context.Context, d Demo) (string, error) {
					return buildDemoBinary(ctx, repoRoot, cacheDir, d)
				},
				OnLaunch: func(idx, nextTheme int, d Demo, binPath string) {
					selectedIdx = idx
					themeIdx = nextTheme
					dCopy := d
					chosen = &dCopy
					chosenBin = binPath
				},
				OnExit: func(idx, nextTheme int) {
					selectedIdx = idx
					themeIdx = nextTheme
				},
			}),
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

		built[chosen.ID] = true
		var args []string
		if chosen.Args != nil {
			args = chosen.Args(repoRoot, explorerTarget)
		}

		runErr := runDemoProcess(chosenBin, repoRoot, args)
		if runErr == nil || isInterruptExit(runErr) {
			statusMsg = "Returned from " + chosen.Title
			errMsg = ""
		} else {
			statusMsg = ""
			errMsg = fmt.Sprintf("%s exited with error: %v", chosen.Title, runErr)
		}
	}
}
