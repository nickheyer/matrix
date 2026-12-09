package main

import (
	"bytes"
	"flag"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
	"github.com/nickheyer/matrix/ui/editor"
)

const maxTextFileBytes = 16 << 20 // 16 MiB safeguard

type fileKind uint8

const (
	kindNone fileKind = iota
	kindText
	kindImage
	kindBinary
	kindError
)

type treeEntry struct {
	path     string
	relPath  string
	name     string
	isDir    bool
	depth    int
	expanded bool
}

type loadedFile struct {
	path      string
	relPath   string
	kind      fileKind
	size      int64
	mode      os.FileMode
	modTime   time.Time
	doc       *editor.Document
	savedVer  uint64
	pixels    *term.PixelBuffer
	imgFormat string
	imgW      int
	imgH      int
	rawSample []byte
	errMsg    string
}

type ctxMenuState struct {
	open  bool
	x, y  int
	entry treeEntry
}

type explorerProps struct {
	rootDir      string
	initialFile  string
	graphicsMode matrix.GraphicsMode
}

func parseGraphicsFlag(v string) (matrix.GraphicsMode, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "auto":
		return matrix.GraphicsAuto, nil
	case "kitty":
		return matrix.GraphicsKitty, nil
	case "sixel":
		return matrix.GraphicsSixel, nil
	case "halfblock":
		return matrix.GraphicsHalfBlock, nil
	case "quadrant":
		return matrix.GraphicsQuadrant, nil
	case "sextant":
		return matrix.GraphicsSextant, nil
	case "braille":
		return matrix.GraphicsBraille, nil
	default:
		return matrix.GraphicsAuto, fmt.Errorf("unknown graphics mode %q (expected auto, kitty, sixel, halfblock, quadrant, sextant, braille)", v)
	}
}

func main() {
	graphicsFlag := flag.String("graphics", "auto", "image graphics protocol: auto, kitty, sixel, halfblock, quadrant, sextant, braille")
	strictFlag := flag.Bool("strict", false, "enable React StrictMode double-render & effect remount checks")
	sockFlag := flag.String("devtools-sock", "", "expose remote DevTools Pro Unix domain socket at this path")
	flag.Parse()

	mode, err := parseGraphicsFlag(*graphicsFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "explorer error: %v\n", err)
		os.Exit(2)
	}

	target := "."
	if flag.NArg() > 0 {
		target = flag.Arg(0)
	}
	rootDir, initialFile := resolveStartTarget(target)

	opts := []matrix.Option{
		matrix.WithTitle("Matrix Explorer — " + filepath.Base(rootDir)),
		matrix.WithAutoTheme(nil, nil),
		matrix.WithSpatialNavigation(),
	}
	if *strictFlag {
		opts = append(opts, matrix.WithStrictMode())
	}
	if *sockFlag != "" {
		opts = append(opts, devtools.WithUnixSocket(*sockFlag))
	} else {
		opts = append(opts, devtools.Option())
	}

	err = matrix.RunWith(
		func(c *matrix.Ctx) matrix.Node {
			return appWithGraphics(rootDir, initialFile, mode)(c)
		},
		opts...,
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "explorer error: %v\n", err)
		os.Exit(1)
	}
}

func resolveStartTarget(target string) (rootDir, initialFile string) {
	abs, err := filepath.Abs(target)
	if err != nil {
		abs = target
	}
	info, err := os.Stat(abs)
	if err == nil && !info.IsDir() {
		return filepath.Dir(abs), abs
	}
	return abs, ""
}

// App mounts the File Explorer + Editor/Viewer rooted at rootDir (optionally pre-opening initialFile).
func App(rootDir, initialFile string) func(*matrix.Ctx) matrix.Node {
	return appWithGraphics(rootDir, initialFile, matrix.GraphicsAuto)
}

func appWithGraphics(rootDir, initialFile string, mode matrix.GraphicsMode) func(*matrix.Ctx) matrix.Node {
	return func(c *matrix.Ctx) matrix.Node {
		return matrix.FC(explorerComponent, explorerProps{
			rootDir:      rootDir,
			initialFile:  initialFile,
			graphicsMode: mode,
		})
	}
}

func explorerComponent(c *matrix.Ctx, props explorerProps) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	clip := matrix.UseClipboard(c)
	caps := app.Capabilities()

	expanded, setExpanded := matrix.UseState(c, map[string]bool{props.rootDir: true})
	treeVer, setTreeVer := matrix.UseState(c, 0)
	selectedPath, setSelectedPath := matrix.UseState(c, props.initialFile)
	// Keep multiple open files mounted inside matrix.Activity boundaries so switching tabs
	// preserves each CodeEditor's live Fiber state, scroll position, cursor, and unsaved edits!
	openTabs, setOpenTabs := matrix.UseState(c, []loadedFile{})
	activePath, setActivePath := matrix.UseState(c, "")
	cursorByPath, setCursorByPath := matrix.UseState(c, map[string][2]int{})
	_, setDirtyVer := matrix.UseStateFunc(c, 0)
	softWrap, setSoftWrap := matrix.UseState(c, false)
	useKitty, setUseKitty := matrix.UseState(c, true)
	imgFit, setImgFit := matrix.UseState(c, ui.FitContain)
	splitRatio, setSplitRatio := matrix.UseState(c, 0.27)
	statusMsg, setStatusMsg := matrix.UseState(c, "")
	ctxMenu, setCtxMenu := matrix.UseState(c, ctxMenuState{})
	infoOpen, setInfoOpen := matrix.UseState(c, false)
	infoAnchor, setInfoAnchor := matrix.UseState(c, term.Rect{X: 30, Y: 2, W: 1, H: 1})
	quickOpen, setQuickOpen := matrix.UseState(c, false)

	var active loadedFile
	for _, f := range openTabs {
		if f.path == activePath {
			active = f
			break
		}
	}
	isFileDirty := func(f loadedFile) bool {
		return f.kind == kindText && f.doc != nil && f.doc.Version() != f.savedVer
	}
	docDirty := isFileDirty(active)
	curPos := cursorByPath[active.path]
	cursorLine, cursorCol := curPos[0], curPos[1]

	statusTimerRef := matrix.UseRef[matrix.Cleanup](c, nil)
	flashStatus := func(msg string) {
		if statusTimerRef.Current != nil {
			statusTimerRef.Current()
			statusTimerRef.Current = nil
		}
		setStatusMsg(msg)
		if svc := c.Services(); svc != nil && svc.Clock() != nil {
			statusTimerRef.Current = svc.Clock().AfterFunc(2*time.Second, func() {
				setStatusMsg("")
			})
		}
	}
	matrix.UseEffect(c, func() matrix.Cleanup {
		return func() {
			if statusTimerRef.Current != nil {
				statusTimerRef.Current()
			}
		}
	}, matrix.OnMount)

	openFile := func(fullPath string) {
		setSelectedPath(fullPath)
		setStatusMsg("")
		for _, existing := range openTabs {
			if existing.path == fullPath {
				// Already open in a hidden Activity tab: reveal it immediately with preserved state!
				setActivePath(fullPath)
				return
			}
		}
		f := loadFile(props.rootDir, fullPath)
		next := make([]loadedFile, len(openTabs), len(openTabs)+1)
		copy(next, openTabs)
		if len(next) >= 8 {
			// Evict oldest clean non-active tab to keep memory bounded.
			evict := -1
			for i, tab := range next {
				if tab.path != activePath && !isFileDirty(tab) {
					evict = i
					break
				}
			}
			if evict >= 0 {
				next = append(next[:evict], next[evict+1:]...)
			}
		}
		next = append(next, f)
		setOpenTabs(next)
		setActivePath(f.path)
	}

	closeTab := func(path string) {
		idx := -1
		for i, tab := range openTabs {
			if tab.path == path {
				idx = i
				break
			}
		}
		if idx < 0 {
			return
		}
		next := make([]loadedFile, 0, len(openTabs)-1)
		next = append(next, openTabs[:idx]...)
		next = append(next, openTabs[idx+1:]...)
		setOpenTabs(next)
		if activePath == path {
			if len(next) == 0 {
				setActivePath("")
			} else {
				nextIdx := min(idx, len(next)-1)
				setActivePath(next[nextIdx].path)
				setSelectedPath(next[nextIdx].path)
			}
		}
	}

	// Build flat visible tree rows lazily from expanded directories (memoized so drags, edits, and
	// DevTools ticks never run os.ReadDir syscalls).
	entries := matrix.UseMemo(c, func() []treeEntry {
		return buildVisibleTree(props.rootDir, expanded)
	}, props.rootDir, treeVer)

	// On initial mount, open initialFile (or the first regular file in rootDir).
	matrix.UseEffect(c, func() matrix.Cleanup {
		if props.initialFile != "" {
			nextExp := cloneBoolMap(expanded)
			for dir := filepath.Dir(props.initialFile); strings.HasPrefix(dir, props.rootDir); dir = filepath.Dir(dir) {
				nextExp[dir] = true
				if dir == props.rootDir {
					break
				}
			}
			setExpanded(nextExp)
			setTreeVer(treeVer + 1)
			openFile(props.initialFile)
			return nil
		}
		for _, e := range entries {
			if !e.isDir {
				openFile(e.path)
				break
			}
		}
		return nil
	}, matrix.OnMount)

	selectedIdx := 0
	for i, e := range entries {
		if e.path == selectedPath {
			selectedIdx = i
			break
		}
	}

	toggleDir := func(dirPath string, want *bool) {
		next := cloneBoolMap(expanded)
		if want != nil {
			next[dirPath] = *want
		} else {
			next[dirPath] = !next[dirPath]
		}
		setExpanded(next)
		setTreeVer(treeVer + 1)
	}

	saveActive := func() {
		if active.kind != kindText || active.doc == nil || active.path == "" {
			return
		}
		if err := os.WriteFile(active.path, []byte(active.doc.Text()), 0o644); err != nil {
			flashStatus("Save failed: " + err.Error())
			return
		}
		next := make([]loadedFile, len(openTabs))
		copy(next, openTabs)
		for i := range next {
			if next[i].path == active.path {
				next[i].savedVer = active.doc.Version()
				next[i].size = int64(active.doc.Len())
				break
			}
		}
		setOpenTabs(next)
		setDirtyVer(func(v int) int { return v + 1 })
		flashStatus("Saved")
	}

	// Declarative global keymap (single source of truth for StatusBar hints).
	reg := keymap.MustNewStrict(
		keymap.Binding{
			ID: "save", Keys: []string{"ctrl+s"}, Category: "File",
			Title: "Save File", ShortLabel: "Save", Priority: 100,
			Run: saveActive,
		},
		keymap.Binding{
			ID: "pane-left", Keys: []string{"alt+left", "alt+h"}, Category: "Navigate",
			Title: "Focus Tree", ShortLabel: "Tree", Priority: 80,
			Run: func() { app.MoveFocus(matrix.FocusLeft) },
		},
		keymap.Binding{
			ID: "pane-right", Keys: []string{"alt+right", "alt+l"}, Category: "Navigate",
			Title: "Focus Editor", ShortLabel: "Editor", Priority: 79,
			Run: func() { app.MoveFocus(matrix.FocusRight) },
		},
		keymap.Binding{
			ID: "quick-open", Keys: []string{"ctrl+p"}, Category: "File",
			Title: "Quick Open File", ShortLabel: "Quick Open", HideFromHints: true, Priority: 75,
			Run: func() { setQuickOpen(!quickOpen) },
		},
		keymap.Binding{
			ID: "file-info", Keys: []string{"ctrl+i"}, Category: "File",
			Title: "File Info Popover", ShortLabel: "Info", HideFromHints: true, Priority: 70,
			Run: func() {
				if active.path != "" {
					setInfoOpen(!infoOpen)
				}
			},
		},
		keymap.Binding{
			ID: "close-tab", Keys: []string{"ctrl+w"}, Category: "File",
			Title: "Close Active Tab", ShortLabel: "Close Tab", HideFromHints: true, Priority: 65,
			Run: func() {
				if len(openTabs) > 1 && active.path != "" {
					closeTab(active.path)
				}
			},
		},
		keymap.Binding{
			ID: "quit", Keys: []string{"ctrl+q"}, Category: "App",
			Title: "Quit", ShortLabel: "Quit", Priority: 10,
			Run: app.Quit,
		},
	)
	km := keymap.UseKeymap(c, reg)

	// Tree-scoped Left/Right directory expand/collapse and '[' / ']' divider resize keys.
	matrix.UseScopedKey(c, "tree", false, func(ev *matrix.SyntheticKeyEvent) {
		if ev.Key == term.KeyRune {
			switch ev.Rune {
			case '[':
				ev.StopPropagation()
				setSplitRatio(max(0.15, splitRatio-0.035))
				return
			case ']':
				ev.StopPropagation()
				setSplitRatio(min(0.72, splitRatio+0.035))
				return
			}
		}
		if selectedIdx < 0 || selectedIdx >= len(entries) {
			return
		}
		cur := entries[selectedIdx]
		switch ev.Key {
		case term.KeyRight:
			if cur.isDir {
				ev.StopPropagation()
				t := true
				toggleDir(cur.path, &t)
			}
		case term.KeyLeft:
			if cur.isDir && cur.expanded {
				ev.StopPropagation()
				f := false
				toggleDir(cur.path, &f)
			} else if parent := filepath.Dir(cur.path); parent != cur.path && strings.HasPrefix(parent, props.rootDir) && parent != props.rootDir {
				ev.StopPropagation()
				setSelectedPath(parent)
			}
		}
	})

	// --- Header ---
	titlePath := filepath.Base(props.rootDir)
	if active.relPath != "" {
		titlePath = active.relPath
	}
	if docDirty {
		titlePath += " ●"
	}

	metaText := ""
	switch active.kind {
	case kindText:
		if active.doc != nil {
			metaText = fmt.Sprintf("%s · %d lines", languageLabel(active.path), active.doc.LineCount())
		}
	case kindImage:
		metaText = fmt.Sprintf("%s · %dx%d", strings.ToUpper(active.imgFormat), active.imgW, active.imgH)
	case kindBinary:
		metaText = fmt.Sprintf("Binary · %s", formatBytes(active.size))
	}

	header := matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				BG:             th.SurfaceElevated,
				Height:         style.Cells(1),
				Padding:        style.PadXY(1, 0),
				JustifyContent: style.JustifySpaceBetween,
				NoShrink:       true,
			},
		},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1}},
			matrix.Text("Explorer", style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
			matrix.Text(titlePath, style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate}),
		),
		matrix.Text(metaText, style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}),
	)

	// --- Left Pane: Lazy File Tree ---
	treePane := ui.VirtualList(ui.VirtualListProps{
		ItemCount:  len(entries),
		Selected:   selectedIdx,
		FocusID:    "tree",
		ShowScroll: true,
		Style: style.Style{
			FlexGrow:    1,
			Width:       style.Pct(100),
			Height:      style.Pct(100),
			BG:          th.Surface,
			Border:      th.BorderPreset,
			BorderTitle: filepath.Base(props.rootDir),
		},
		OnSelect: func(idx int) {
			if idx >= 0 && idx < len(entries) {
				setSelectedPath(entries[idx].path)
			}
		},
		OnActivate: func(idx int) {
			if idx < 0 || idx >= len(entries) {
				return
			}
			e := entries[idx]
			if e.isDir {
				toggleDir(e.path, nil)
				setSelectedPath(e.path)
			} else {
				openFile(e.path)
			}
		},
		RenderRow: func(idx int, selected bool) matrix.Node {
			e := entries[idx]
			indent := strings.Repeat("  ", e.depth)
			prefix := "  "
			if e.isDir {
				if e.expanded {
					prefix = "▾ "
				} else {
					prefix = "▸ "
				}
			}
			icon, iconColor := entryIcon(e, th)
			bg := style.NoColor
			fg := th.TextPrimary
			attrs := style.AttrNone
			if selected {
				bg = th.SelectionBG
				fg = th.SelectionFG
				iconColor = th.SelectionFG
				attrs = style.AttrBold
			} else if e.isDir {
				fg = th.Accent
			}
			if e.path == active.path && docDirty && !selected {
				fg = th.Warning
			}
			return matrix.Row(
				matrix.HostProps{
					Style: style.Style{BG: bg, Height: style.Cells(1), Padding: style.PadXY(1, 0), NoShrink: true},
					Handlers: matrix.EventHandlers{
						OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
							if ev.Button == term.MouseRight {
								ev.StopPropagation()
								setSelectedPath(e.path)
								setCtxMenu(ctxMenuState{open: true, x: ev.X, y: ev.Y, entry: e})
							}
						},
						OnClick: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							if e.isDir {
								toggleDir(e.path, nil)
								setSelectedPath(e.path)
							} else {
								openFile(e.path)
							}
						},
					},
				},
				matrix.Text(indent+prefix, style.Style{FG: iconColor, TextWrap: style.WrapNone, NoShrink: true}),
				matrix.Text(icon+" ", style.Style{FG: iconColor, TextWrap: style.WrapNone, NoShrink: true}),
				matrix.Text(e.name, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapTruncate}),
			)
		},
	})

	// --- Right Pane: Activity-Preserved Multi-Tab Editor / Image Viewer / Binary Inspector ---
	renderFileTab := func(tab loadedFile) matrix.Node {
		tabCopy := tab
		switch tabCopy.kind {
		case kindImage:
			reqMode := props.graphicsMode
			if reqMode == matrix.GraphicsAuto && caps.KittyGraphics {
				if useKitty {
					reqMode = matrix.GraphicsKitty
				} else {
					reqMode = matrix.GraphicsSixel
				}
			}
			resolved := term.ResolveGraphicsMode(reqMode, caps)
			protoBadge := strings.ToUpper(resolved.String())
			if props.graphicsMode == matrix.GraphicsAuto && caps.KittyGraphics && !useKitty && !caps.Sixel {
				protoBadge = "HALFBLOCK (NO SIXEL)"
			}

			fitBtn := func(label string, target ui.ImageFit) matrix.Node {
				variant := ui.VariantGhost
				if imgFit == target {
					variant = ui.VariantPrimary
				}
				return ui.Button(ui.ButtonProps{
					Label:   label,
					Variant: variant,
					OnClick: func() { setImgFit(target) },
				})
			}

			var kittyToggle matrix.Node
			if props.graphicsMode == matrix.GraphicsAuto && caps.KittyGraphics {
				kittyToggle = ui.Tooltip(ui.TooltipProps{
					Text: "Switch between native Kitty Graphics and DEC Sixel fallback",
				}, ui.Toggle(ui.ToggleProps{
					Label:    "Kitty",
					Value:    useKitty,
					TestID:   "kitty-toggle",
					OnChange: setUseKitty,
				}))
			}

			toolbar := matrix.Row(
				matrix.HostProps{
					Style: style.Style{
						BG:             th.SurfaceElevated,
						Height:         style.Cells(1),
						Padding:        style.PadXY(1, 0),
						Gap:            2,
						AlignItems:     style.AlignCenter,
						JustifyContent: style.JustifySpaceBetween,
						NoShrink:       true,
					},
				},
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1, AlignItems: style.AlignCenter}},
					fitBtn("Contain", ui.FitContain),
					fitBtn("Cover", ui.FitCover),
					fitBtn("Fill", ui.FitFill),
					kittyToggle,
				),
				ui.Badge(ui.BadgeProps{Label: protoBadge, Variant: ui.VariantPrimary}),
			)

			return matrix.Col(
				matrix.HostProps{
					Style: style.Style{
						FlexGrow:    1,
						Width:       style.Pct(100),
						Height:      style.Pct(100),
						BG:          th.Surface,
						Border:      th.BorderPreset,
						BorderColor: th.Border,
						BorderTitle: filepath.Base(tabCopy.path),
						Overflow:    style.OverflowHidden,
					},
				},
				toolbar,
				ui.Image(ui.ImageProps{
					Pixels: tabCopy.pixels,
					Mode:   reqMode,
					Fit:    imgFit,
					BG:     th.Canvas,
					TestID: "image-viewer",
					Style:  style.Style{FlexGrow: 1, Width: style.Pct(100)},
				}),
			)

		case kindText:
			hl := highlighterForPath(tabCopy.path, th)
			tabDirty := isFileDirty(tabCopy)
			var saveBtn matrix.Node
			if tabDirty {
				saveBtn = ui.Tooltip(ui.TooltipProps{
					Text: "Write unsaved changes to disk (Ctrl+S)",
				}, ui.Button(ui.ButtonProps{
					Label:   "Save",
					Variant: ui.VariantPrimary,
					TestID:  "save-btn",
					OnClick: saveActive,
				}))
			} else if statusMsg != "" {
				saveBtn = matrix.Text(statusMsg, style.Style{FG: th.Success, TextWrap: style.WrapNone, NoShrink: true})
			}

			toolbar := matrix.Row(
				matrix.HostProps{
					Style: style.Style{
						BG:             th.SurfaceElevated,
						Height:         style.Cells(1),
						Padding:        style.PadXY(1, 0),
						Gap:            2,
						AlignItems:     style.AlignCenter,
						JustifyContent: style.JustifySpaceBetween,
						NoShrink:       true,
					},
				},
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter}},
					ui.Tooltip(ui.TooltipProps{
						Text: "Toggle soft line wrapping inside the Piece-Table editor",
					}, ui.Toggle(ui.ToggleProps{
						Label:    "Wrap",
						Value:    softWrap,
						TestID:   "wrap-toggle",
						OnChange: setSoftWrap,
					})),
					saveBtn,
				),
				matrix.Text(
					fmt.Sprintf("Ln %d, Col %d", cursorLine+1, cursorCol+1),
					style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true},
				),
			)

			return matrix.Col(
				matrix.HostProps{
					Style: style.Style{
						FlexGrow: 1,
						Width:    style.Pct(100),
						Height:   style.Pct(100),
						Overflow: style.OverflowHidden,
					},
				},
				toolbar,
				matrix.Keyed(tabCopy.path, editor.CodeEditor(editor.Props{
					Document:    tabCopy.doc,
					LineNumbers: true,
					SoftWrap:    softWrap,
					TabIndents:  true,
					Highlighter: hl,
					FocusID:     "editor:" + tabCopy.path,
					TestID:      "code-editor",
					OnCursor: func(ln, col int) {
						nextCursors := make(map[string][2]int, len(cursorByPath)+1)
						for k, v := range cursorByPath {
							nextCursors[k] = v
						}
						nextCursors[tabCopy.path] = [2]int{ln, col}
						setCursorByPath(nextCursors)
						setDirtyVer(func(v int) int { return v + 1 })
					},
					Style: style.Style{
						FlexGrow:    1,
						Width:       style.Pct(100),
						BorderTitle: filepath.Base(tabCopy.path),
					},
				})),
			)

		case kindBinary:
			return matrix.Col(
				matrix.HostProps{
					Style: style.Style{
						FlexGrow:    1,
						Width:       style.Pct(100),
						Height:      style.Pct(100),
						BG:          th.Surface,
						Border:      th.BorderPreset,
						BorderTitle: filepath.Base(tabCopy.path),
						Padding:     style.PadXY(2, 1),
						Gap:         1,
						Overflow:    style.OverflowHidden,
					},
				},
				matrix.Text(
					fmt.Sprintf("Binary file (%s) — read-only hex preview", formatBytes(tabCopy.size)),
					style.Style{FG: th.Warning, Attrs: style.AttrBold},
				),
				matrix.Text(formatHexDump(tabCopy.rawSample), style.Style{FG: th.TextSecondary, TextWrap: style.WrapNone}),
			)

		case kindError:
			return matrix.Box(
				matrix.HostProps{
					Style: style.Style{
						FlexGrow:       1,
						Width:          style.Pct(100),
						Height:         style.Pct(100),
						BG:             th.Surface,
						Border:         th.BorderPreset,
						JustifyContent: style.JustifyCenter,
						AlignItems:     style.AlignCenter,
						Padding:        style.PadXY(2, 1),
					},
				},
				matrix.Text(tabCopy.errMsg, style.Style{FG: th.Danger}),
			)
		}
		return nil
	}

	var rightPane matrix.Node
	if len(openTabs) == 0 {
		rightPane = matrix.Box(
			matrix.HostProps{
				Style: style.Style{
					FlexGrow:       1,
					Width:          style.Pct(100),
					Height:         style.Pct(100),
					BG:             th.Surface,
					Border:         th.BorderPreset,
					JustifyContent: style.JustifyCenter,
					AlignItems:     style.AlignCenter,
				},
			},
			matrix.Text("Select a file to edit or preview", style.Style{FG: th.TextMuted}),
		)
	} else {
		var tabStrip matrix.Node
		if len(openTabs) > 1 {
			pills := make([]matrix.Node, 0, len(openTabs))
			for _, tab := range openTabs {
				tCopy := tab
				isActiveTab := tCopy.path == activePath
				label := filepath.Base(tCopy.path)
				if isFileDirty(tCopy) {
					label += " ●"
				}
				bg := th.Surface
				fg := th.TextSecondary
				attrs := style.AttrNone
				if isActiveTab {
					bg = th.SelectionBG
					fg = th.SelectionFG
					attrs = style.AttrBold
				}
				pills = append(pills, matrix.Row(
					matrix.HostProps{
						TestID: "tab-" + filepath.Base(tCopy.path),
						Style:  style.Style{BG: bg, Padding: style.PadXY(1, 0), Gap: 1, Height: style.Cells(1), NoShrink: true},
						Handlers: matrix.EventHandlers{
							OnClick: func(ev *matrix.SyntheticMouseEvent) {
								ev.StopPropagation()
								setActivePath(tCopy.path)
								setSelectedPath(tCopy.path)
							},
						},
					},
					matrix.Text(label, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapNone, NoShrink: true}),
					matrix.Box(
						matrix.HostProps{
							Style: style.Style{NoShrink: true},
							Handlers: matrix.EventHandlers{
								OnClick: func(ev *matrix.SyntheticMouseEvent) {
									ev.StopPropagation()
									closeTab(tCopy.path)
								},
							},
						},
						matrix.Text("×", style.Style{FG: th.TextMuted, TextWrap: style.WrapNone}),
					),
				).WithKey("tabhdr-"+tCopy.path))
			}
			tabStrip = matrix.Row(
				matrix.HostProps{
					TestID: "explorer-tabs",
					Style:  style.Style{Height: style.Cells(1), BG: th.Canvas, Gap: 1, Overflow: style.OverflowHidden, NoShrink: true},
				},
				pills...,
			)
		}

		// Render every open file inside its own matrix.Activity boundary so hidden tabs preserve
		// their mounted CodeEditor scroll offset, cursor, selection, and undo history cleanly!
		activityPanes := make([]matrix.Node, 0, len(openTabs))
		for _, tab := range openTabs {
			mode := matrix.ActivityHidden
			if tab.path == activePath {
				mode = matrix.ActivityVisible
			}
			activityPanes = append(activityPanes, matrix.Activity(mode, renderFileTab(tab)).WithKey("act-"+tab.path))
		}

		// Always keep the same Col -> [optional tabStrip, keyed Box(activityPanes...)] structure
		// so opening a second tab never changes tree depth or unmounts the first Activity tab!
		rightPane = matrix.Col(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Width: style.Pct(100), Height: style.Pct(100), Overflow: style.OverflowHidden}},
			tabStrip,
			matrix.Box(
				matrix.HostProps{Style: style.Style{FlexGrow: 1, Width: style.Pct(100), Overflow: style.OverflowHidden}},
				activityPanes...,
			).WithKey("activity-host"),
		)
	}

	// Build right-click ContextMenu items for the clicked file tree entry.
	var ctxItems []ui.MenuItem
	if ctxMenu.open {
		ent := ctxMenu.entry
		if ent.isDir {
			lbl := "Expand Folder"
			if ent.expanded {
				lbl = "Collapse Folder"
			}
			ctxItems = append(ctxItems, ui.MenuItem{
				ID: "toggle", Label: lbl, Icon: "▸",
				OnSelect: func() { toggleDir(ent.path, nil) },
			})
		} else {
			ctxItems = append(ctxItems,
				ui.MenuItem{
					ID: "open", Label: "Open in Tab", Icon: "◈",
					OnSelect: func() { openFile(ent.path) },
				},
				ui.MenuItem{
					ID: "info", Label: "File Info…", Icon: "ℹ", Shortcut: "Ctrl+I",
					OnSelect: func() {
						openFile(ent.path)
						setInfoAnchor(term.Rect{X: ctxMenu.x, Y: ctxMenu.y, W: 1, H: 1})
						setInfoOpen(true)
					},
				},
			)
		}
		ctxItems = append(ctxItems,
			ui.MenuItem{Separator: true},
			ui.MenuItem{
				ID: "copy-path", Label: "Copy Relative Path", Icon: "⎘",
				OnSelect: func() {
					clip.Copy(ent.relPath)
					flashStatus("Copied " + ent.relPath)
				},
			},
		)
		for _, tab := range openTabs {
			if tab.path == ent.path {
				ctxItems = append(ctxItems, ui.MenuItem{
					ID: "close-tab", Label: "Close Tab", Icon: "×", Danger: true, Shortcut: "Ctrl+W",
					OnSelect: func() { closeTab(ent.path) },
				})
				break
			}
		}
	}

	// Build Quick Open Combobox options from workspace entries.
	var quickOpenModal matrix.Node
	if quickOpen {
		opts := make([]ui.ComboboxOption, 0, len(entries))
		for _, e := range entries {
			if !e.isDir {
				opts = append(opts, ui.ComboboxOption{
					Value:       e.path,
					Label:       e.name,
					Description: e.relPath,
				})
			}
		}
		quickOpenModal = ui.Modal(
			ui.ModalProps{
				Open:    true,
				Title:   "Quick Open File (Ctrl+P)",
				Width:   style.Cells(56),
				OnClose: func() { setQuickOpen(false) },
			},
			ui.Combobox(ui.ComboboxProps{
				Options:     opts,
				Value:       activePath,
				Placeholder: "Type filename to fuzzy-jump...",
				FocusID:     "quick-open-combobox",
				AutoFocus:   true,
				TestID:      "quick-open-combobox",
				OnChange: func(path string) {
					setQuickOpen(false)
					openFile(path)
				},
			}),
		)
	}

	fileInfoPopover := ui.Popover(
		ui.PopoverProps{
			Open:      infoOpen && active.path != "",
			Anchor:    infoAnchor,
			Placement: ui.PlacementBottomStart,
			Title:     "File Info — " + filepath.Base(active.path),
			Width:     style.Cells(46),
			TestID:    "file-info-popover",
			OnClose:   func() { setInfoOpen(false) },
		},
		matrix.Text("Path:     "+active.relPath, style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate}),
		matrix.Text("Size:     "+formatBytes(active.size), style.Style{FG: th.TextSecondary}),
		matrix.Text("Mode:     "+active.mode.String(), style.Style{FG: th.TextSecondary}),
		matrix.Text("Modified: "+active.modTime.Format("2006-01-02 15:04:05"), style.Style{FG: th.TextSecondary}),
		matrix.Text(fmt.Sprintf("Tabs:     %d open (preserved via Activity)", len(openTabs)), style.Style{FG: th.Accent}),
	)

	split := ui.SplitPane(ui.SplitPaneProps{
		Direction:     style.Row,
		InitialRatio:  0.27,
		Ratio:         splitRatio,
		OnRatioChange: setSplitRatio,
		MinRatio:      0.15,
		MaxRatio:      0.72,
		First:         treePane,
		Second:        rightPane,
		Style:         style.Style{FlexGrow: 1, Width: style.Pct(100)},
	})

	statusBar := ui.StatusBar(ui.StatusBarProps{
		Hints: km.Hints(5),
	})

	return matrix.Fragment(
		matrix.Grid(
			matrix.HostProps{
				Style: style.Style{
					Width:               style.Pct(100),
					Height:              style.Pct(100),
					BG:                  th.Canvas,
					GridTemplateColumns: style.Tracks(style.Fr(1)),
					GridTemplateRows:    style.Tracks(style.TrackCells(1), style.Fr(1), style.TrackCells(1)),
				},
			},
			header,
			split,
			statusBar,
		),
		ui.ContextMenu(ui.ContextMenuProps{
			Open:    ctxMenu.open,
			X:       ctxMenu.x,
			Y:       ctxMenu.y,
			Items:   ctxItems,
			TestID:  "explorer-ctx-menu",
			OnClose: func() { setCtxMenu(ctxMenuState{}) },
		}),
		fileInfoPopover,
		quickOpenModal,
	)
}

func buildVisibleTree(rootDir string, expanded map[string]bool) []treeEntry {
	var out []treeEntry
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		dirEntries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		var dirs, files []os.DirEntry
		for _, de := range dirEntries {
			name := de.Name()
			if name == ".git" {
				continue
			}
			if de.IsDir() {
				dirs = append(dirs, de)
			} else {
				files = append(files, de)
			}
		}
		sortByName := func(a, b os.DirEntry) int {
			return strings.Compare(strings.ToLower(a.Name()), strings.ToLower(b.Name()))
		}
		slices.SortFunc(dirs, sortByName)
		slices.SortFunc(files, sortByName)

		for _, de := range dirs {
			full := filepath.Join(dir, de.Name())
			rel, _ := filepath.Rel(rootDir, full)
			isExp := expanded[full]
			out = append(out, treeEntry{
				path:     full,
				relPath:  rel,
				name:     de.Name(),
				isDir:    true,
				depth:    depth,
				expanded: isExp,
			})
			if isExp {
				walk(full, depth+1)
			}
		}
		for _, de := range files {
			full := filepath.Join(dir, de.Name())
			rel, _ := filepath.Rel(rootDir, full)
			out = append(out, treeEntry{
				path:    full,
				relPath: rel,
				name:    de.Name(),
				isDir:   false,
				depth:   depth,
			})
		}
	}
	walk(rootDir, 0)
	return out
}

func isImageExt(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif":
		return true
	default:
		return false
	}
}

func loadFile(rootDir, fullPath string) loadedFile {
	rel, err := filepath.Rel(rootDir, fullPath)
	if err != nil {
		rel = filepath.Base(fullPath)
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		return loadedFile{path: fullPath, relPath: rel, kind: kindError, errMsg: err.Error()}
	}
	if info.IsDir() {
		return loadedFile{kind: kindNone}
	}

	if isImageExt(fullPath) {
		f, err := os.Open(fullPath)
		if err != nil {
			return loadedFile{path: fullPath, relPath: rel, kind: kindError, errMsg: err.Error()}
		}
		defer func() { _ = f.Close() }()
		img, format, err := image.Decode(f)
		if err != nil {
			return loadedFile{path: fullPath, relPath: rel, kind: kindError, errMsg: "Image decode failed: " + err.Error()}
		}
		b := img.Bounds()
		return loadedFile{
			path:      fullPath,
			relPath:   rel,
			kind:      kindImage,
			size:      info.Size(),
			mode:      info.Mode(),
			modTime:   info.ModTime(),
			pixels:    term.PixelBufferFromImage(img),
			imgFormat: format,
			imgW:      b.Dx(),
			imgH:      b.Dy(),
		}
	}

	if info.Size() > maxTextFileBytes {
		return loadedFile{
			path:    fullPath,
			relPath: rel,
			kind:    kindError,
			size:    info.Size(),
			errMsg:  fmt.Sprintf("File too large to open (%s > 16 MiB)", formatBytes(info.Size())),
		}
	}

	f, err := os.Open(fullPath)
	if err != nil {
		return loadedFile{path: fullPath, relPath: rel, kind: kindError, errMsg: err.Error()}
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, maxTextFileBytes))
	if err != nil {
		return loadedFile{path: fullPath, relPath: rel, kind: kindError, errMsg: err.Error()}
	}

	if looksBinary(data) {
		sample := data
		if len(sample) > 256 {
			sample = sample[:256]
		}
		return loadedFile{
			path:      fullPath,
			relPath:   rel,
			kind:      kindBinary,
			size:      info.Size(),
			mode:      info.Mode(),
			modTime:   info.ModTime(),
			rawSample: sample,
		}
	}

	doc := editor.NewDocument(string(data))
	return loadedFile{
		path:     fullPath,
		relPath:  rel,
		kind:     kindText,
		size:     info.Size(),
		mode:     info.Mode(),
		modTime:  info.ModTime(),
		doc:      doc,
		savedVer: doc.Version(),
	}
}

func looksBinary(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	if bytes.IndexByte(sample, 0) >= 0 {
		return true
	}
	if !utf8.Valid(sample) {
		// Allow trailing partial UTF-8 rune if truncated at 8192 bytes.
		trim := sample
		for len(trim) > 0 && len(sample)-len(trim) < 4 && !utf8.Valid(trim) {
			trim = trim[:len(trim)-1]
		}
		if !utf8.Valid(trim) {
			return true
		}
	}
	return false
}

func highlighterForPath(path string, th *style.Theme) editor.Highlighter {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return editor.GoHighlighter(th)
	case ".json":
		return editor.JSONHighlighter(th)
	default:
		return nil
	}
}

func languageLabel(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return "Go"
	case ".json":
		return "JSON"
	case ".md":
		return "Markdown"
	case ".yaml", ".yml":
		return "YAML"
	case ".toml":
		return "TOML"
	case ".sh":
		return "Shell"
	default:
		return "Text"
	}
}

func entryIcon(e treeEntry, th *style.Theme) (string, style.Color) {
	if e.isDir {
		return "▪", th.Accent
	}
	if isImageExt(e.path) {
		return "▣", th.Secondary
	}
	switch strings.ToLower(filepath.Ext(e.path)) {
	case ".go":
		return "◈", th.Info
	case ".json":
		return "{}", th.Warning
	case ".md":
		return "≡", th.Success
	default:
		return "·", th.TextMuted
	}
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func formatHexDump(data []byte) string {
	var sb strings.Builder
	for off := 0; off < len(data); off += 16 {
		end := min(len(data), off+16)
		fmt.Fprintf(&sb, "%04x  ", off)
		for i := off; i < off+16; i++ {
			if i < end {
				fmt.Fprintf(&sb, "%02x ", data[i])
			} else {
				sb.WriteString("   ")
			}
			if i == off+7 {
				sb.WriteByte(' ')
			}
		}
		sb.WriteString(" |")
		for i := off; i < end; i++ {
			if data[i] >= 0x20 && data[i] <= 0x7e {
				sb.WriteByte(data[i])
			} else {
				sb.WriteByte('.')
			}
		}
		sb.WriteString("|\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}

func cloneBoolMap(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	return out
}
