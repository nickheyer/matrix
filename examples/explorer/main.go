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
	doc       *editor.Document
	savedVer  uint64
	pixels    *term.PixelBuffer
	imgFormat string
	imgW      int
	imgH      int
	rawSample []byte
	errMsg    string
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

	err = matrix.RunWith(
		func(c *matrix.Ctx) matrix.Node {
			return appWithGraphics(rootDir, initialFile, mode)(c)
		},
		matrix.WithTitle("Matrix Explorer — "+filepath.Base(rootDir)),
		matrix.WithAutoTheme(nil, nil),
		matrix.WithSpatialNavigation(),
		devtools.Option(),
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
	caps := app.Capabilities()

	expanded, setExpanded := matrix.UseState(c, map[string]bool{props.rootDir: true})
	treeVer, setTreeVer := matrix.UseState(c, 0)
	selectedPath, setSelectedPath := matrix.UseState(c, props.initialFile)
	active, setActive := matrix.UseState(c, loadedFile{kind: kindNone})
	cursorLine, setCursorLine := matrix.UseState(c, 0)
	cursorCol, setCursorCol := matrix.UseState(c, 0)
	docDirty, setDocDirty := matrix.UseState(c, false)
	softWrap, setSoftWrap := matrix.UseState(c, false)
	useKitty, setUseKitty := matrix.UseState(c, true)
	imgFit, setImgFit := matrix.UseState(c, ui.FitContain)
	splitRatio, setSplitRatio := matrix.UseState(c, 0.27)
	statusMsg, setStatusMsg := matrix.UseState(c, "")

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
		f := loadFile(props.rootDir, fullPath)
		setActive(f)
		setSelectedPath(fullPath)
		setCursorLine(0)
		setCursorCol(0)
		setDocDirty(false)
		setStatusMsg("")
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
		updated := active
		updated.savedVer = active.doc.Version()
		updated.size = int64(active.doc.Len())
		setActive(updated)
		setDocDirty(false)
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

	// --- Right Pane: Context-Aware Editor / Image Viewer / Binary Inspector ---
	var rightPane matrix.Node
	switch active.kind {
	case kindImage:
		// If terminal supports Kitty Graphics in auto mode, expose toggle: ON = Kitty, OFF = force Sixel (falls back cleanly if no Sixel).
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
			kittyToggle = ui.Toggle(ui.ToggleProps{
				Label:    "Kitty",
				Value:    useKitty,
				TestID:   "kitty-toggle",
				OnChange: setUseKitty,
			})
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

		rightPane = matrix.Col(
			matrix.HostProps{
				Style: style.Style{
					FlexGrow:    1,
					Width:       style.Pct(100),
					Height:      style.Pct(100),
					BG:          th.Surface,
					Border:      th.BorderPreset,
					BorderColor: th.Border,
					BorderTitle: filepath.Base(active.path),
					Overflow:    style.OverflowHidden,
				},
			},
			toolbar,
			ui.Image(ui.ImageProps{
				Pixels: active.pixels,
				Mode:   reqMode,
				Fit:    imgFit,
				BG:     th.Canvas,
				TestID: "image-viewer",
				Style:  style.Style{FlexGrow: 1, Width: style.Pct(100)},
			}),
		)

	case kindText:
		hl := highlighterForPath(active.path, th)
		var saveBtn matrix.Node
		if docDirty {
			saveBtn = ui.Button(ui.ButtonProps{
				Label:   "Save",
				Variant: ui.VariantPrimary,
				TestID:  "save-btn",
				OnClick: saveActive,
			})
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
				ui.Toggle(ui.ToggleProps{
					Label:    "Wrap",
					Value:    softWrap,
					TestID:   "wrap-toggle",
					OnChange: setSoftWrap,
				}),
				saveBtn,
			),
			matrix.Text(
				fmt.Sprintf("Ln %d, Col %d", cursorLine+1, cursorCol+1),
				style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true},
			),
		)

		rightPane = matrix.Col(
			matrix.HostProps{
				Style: style.Style{
					FlexGrow: 1,
					Width:    style.Pct(100),
					Height:   style.Pct(100),
					Overflow: style.OverflowHidden,
				},
			},
			toolbar,
			editor.CodeEditor(editor.Props{
				Document:    active.doc,
				LineNumbers: true,
				SoftWrap:    softWrap,
				TabIndents:  true,
				Highlighter: hl,
				FocusID:     "editor",
				TestID:      "code-editor",
				OnCursor: func(ln, col int) {
					setCursorLine(ln)
					setCursorCol(col)
					if active.doc != nil {
						setDocDirty(active.doc.Version() != active.savedVer)
					}
				},
				Style: style.Style{
					FlexGrow:    1,
					Width:       style.Pct(100),
					BorderTitle: filepath.Base(active.path),
				},
			}).WithKey(active.path),
		)

	case kindBinary:
		rightPane = matrix.Col(
			matrix.HostProps{
				Style: style.Style{
					FlexGrow:    1,
					Width:       style.Pct(100),
					Height:      style.Pct(100),
					BG:          th.Surface,
					Border:      th.BorderPreset,
					BorderTitle: filepath.Base(active.path),
					Padding:     style.PadXY(2, 1),
					Gap:         1,
					Overflow:    style.OverflowHidden,
				},
			},
			matrix.Text(
				fmt.Sprintf("Binary file (%s) — read-only hex preview", formatBytes(active.size)),
				style.Style{FG: th.Warning, Attrs: style.AttrBold},
			),
			matrix.Text(formatHexDump(active.rawSample), style.Style{FG: th.TextSecondary, TextWrap: style.WrapNone}),
		)

	case kindError:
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
					Padding:        style.PadXY(2, 1),
				},
			},
			matrix.Text(active.errMsg, style.Style{FG: th.Danger}),
		)

	default:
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
	}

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

	return matrix.Grid(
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
			rawSample: sample,
		}
	}

	doc := editor.NewDocument(string(data))
	return loadedFile{
		path:     fullPath,
		relPath:  rel,
		kind:     kindText,
		size:     info.Size(),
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
