package ui

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// FileEntry describes a file or directory item displayed in a FileBrowser.
type FileEntry struct {
	Path    string
	RelPath string
	Name    string
	IsDir   bool
	Size    int64
	ModTime time.Time
}

// FileBrowserProps configures a reusable, virtualized filesystem tree browser widget.
type FileBrowserProps struct {
	RootDir         string
	SelectedPath    string
	ShowHidden      bool
	DirsOnly        bool
	Extensions      []string // Optional lowercase extension filter (e.g. ".go", ".md")
	HideBreadcrumbs bool
	ShowFilter      bool
	FocusID         string
	AutoFocus       bool
	TestID          string
	Style           style.Style
	OnSelect        func(entry FileEntry)
	OnOpen          func(entry FileEntry)
	OnDirChange     func(dir string)
}

type fbRow struct {
	entry    FileEntry
	depth    int
	expanded bool
}

// FileBrowser renders a reusable lazy-loading, virtualized file & directory browser with
// keyboard expand/collapse, hidden-file toggle ('.'), live filtering ('/'), size badges,
// and clickable breadcrumbs.
func FileBrowser(props FileBrowserProps) matrix.Node {
	return matrix.FC(fileBrowserComponent, props)
}

func fileBrowserComponent(c *matrix.Ctx, p FileBrowserProps) matrix.Node {
	th := matrix.UseTheme(c)
	rootDir := p.RootDir
	if rootDir == "" {
		rootDir = "."
	}
	if abs, err := filepath.Abs(rootDir); err == nil {
		rootDir = abs
	}

	curRoot, setCurRoot := matrix.UseState(c, rootDir)
	expanded, setExpanded := matrix.UseState(c, map[string]bool{})
	treeVer, setTreeVer := matrix.UseState(c, 0)
	showHidden, setShowHidden := matrix.UseState(c, p.ShowHidden)
	filterQuery, setFilterQuery := matrix.UseState(c, "")
	filterActive, setFilterActive := matrix.UseState(c, p.ShowFilter)
	localSel, setLocalSel := matrix.UseState(c, p.SelectedPath)

	// Sync external RootDir changes cleanly.
	prevRootRef := matrix.UseRef(c, rootDir)
	if prevRootRef.Current != rootDir {
		prevRootRef.Current = rootDir
		setCurRoot(rootDir)
		setExpanded(map[string]bool{})
		setTreeVer(treeVer + 1)
	}

	selPath := p.SelectedPath
	if selPath == "" {
		selPath = localSel
	}

	extKey := strings.Join(p.Extensions, ",")
	rows := matrix.UseMemo(c, func() []fbRow {
		return scanFileBrowserRows(curRoot, expanded, showHidden, p.DirsOnly, p.Extensions, filterQuery)
	}, curRoot, treeVer, showHidden, p.DirsOnly, extKey, filterQuery)

	selectedIdx := 0
	for i, r := range rows {
		if r.entry.Path == selPath {
			selectedIdx = i
			break
		}
	}
	if selectedIdx >= len(rows) {
		selectedIdx = max(0, len(rows)-1)
	}

	toggleDir := func(dir string, want *bool) {
		next := make(map[string]bool, len(expanded)+1)
		maps.Copy(next, expanded)
		if want != nil {
			next[dir] = *want
		} else {
			next[dir] = !next[dir]
		}
		setExpanded(next)
		setTreeVer(treeVer + 1)
	}

	navigateDir := func(dir string) {
		setCurRoot(dir)
		setExpanded(map[string]bool{})
		setTreeVer(treeVer + 1)
		if p.OnDirChange != nil {
			p.OnDirChange(dir)
		}
	}

	focusID := p.FocusID
	if focusID == "" {
		focusID = "file-browser-" + matrix.UseId(c)
	}

	matrix.UseScopedKey(c, focusID, false, func(ev *matrix.SyntheticKeyEvent) {
		if ev.Key == term.KeyRune {
			switch ev.Rune {
			case '.':
				ev.StopPropagation()
				setShowHidden(!showHidden)
				setTreeVer(treeVer + 1)
				return
			case '/':
				ev.StopPropagation()
				setFilterActive(!filterActive)
				return
			}
		}
		if ev.Key == term.KeyBackspace && !filterActive {
			parent := filepath.Dir(curRoot)
			if parent != curRoot {
				ev.StopPropagation()
				navigateDir(parent)
				return
			}
		}
		if selectedIdx < 0 || selectedIdx >= len(rows) {
			return
		}
		cur := rows[selectedIdx]
		switch ev.Key {
		case term.KeyRight:
			if cur.entry.IsDir {
				ev.StopPropagation()
				t := true
				toggleDir(cur.entry.Path, &t)
			}
		case term.KeyLeft:
			if cur.entry.IsDir && cur.expanded {
				ev.StopPropagation()
				f := false
				toggleDir(cur.entry.Path, &f)
			} else if parent := filepath.Dir(cur.entry.Path); parent != cur.entry.Path && strings.HasPrefix(parent, curRoot) && parent != curRoot {
				ev.StopPropagation()
				setLocalSel(parent)
			}
		}
	})

	var crumbsNode matrix.Node
	if !p.HideBreadcrumbs {
		parentDir := filepath.Dir(curRoot)
		canGoUp := parentDir != curRoot
		var upBtn matrix.Node
		if canGoUp {
			upBtn = matrix.Box(
				matrix.HostProps{
					TestID: p.TestID + "-up",
					Style:  style.Style{Padding: style.PadXY(1, 0), BG: th.SurfaceHover, NoShrink: true},
					Handlers: matrix.EventHandlers{
						OnClick: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							navigateDir(parentDir)
						},
					},
				},
				matrix.Text("..", style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
			)
		}
		crumbsNode = matrix.Row(
			matrix.HostProps{
				Style: style.Style{
					Height:         style.Cells(1),
					BG:             th.SurfaceElevated,
					Padding:        style.PadXY(1, 0),
					Gap:            1,
					JustifyContent: style.JustifySpaceBetween,
					NoShrink:       true,
				},
			},
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1, FlexGrow: 1, Overflow: style.OverflowHidden}},
				upBtn,
				matrix.Text(curRoot, style.Style{FG: th.TextSecondary, TextWrap: style.WrapTruncate}),
			),
			matrix.Text(fmt.Sprintf("%d items", len(rows)), style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}),
		)
	}

	var filterNode matrix.Node
	if filterActive {
		filterNode = TextInput(TextInputProps{
			Value:       filterQuery,
			Placeholder: "Filter files...",
			Prefix:      "/",
			TestID:      p.TestID + "-filter",
			OnChange:    setFilterQuery,
			Style:       style.Style{Height: style.Cells(3)},
		})
	}

	list := VirtualList(VirtualListProps{
		ItemCount:  len(rows),
		Selected:   selectedIdx,
		FocusID:    focusID,
		AutoFocus:  p.AutoFocus,
		ShowScroll: true,
		Style:      style.Style{FlexGrow: 1, Width: style.Pct(100)},
		OnSelect: func(idx int) {
			if idx >= 0 && idx < len(rows) {
				setLocalSel(rows[idx].entry.Path)
				if p.OnSelect != nil {
					p.OnSelect(rows[idx].entry)
				}
			}
		},
		OnActivate: func(idx int) {
			if idx < 0 || idx >= len(rows) {
				return
			}
			r := rows[idx]
			setLocalSel(r.entry.Path)
			if r.entry.IsDir {
				toggleDir(r.entry.Path, nil)
			}
			if p.OnOpen != nil {
				p.OnOpen(r.entry)
			}
		},
		RenderRow: func(idx int, selected bool) matrix.Node {
			r := rows[idx]
			indent := strings.Repeat("  ", r.depth)
			chevron := "  "
			icon := "▪"
			iconFG := th.TextMuted
			if r.entry.IsDir {
				if r.expanded {
					chevron = "▾ "
				} else {
					chevron = "▸ "
				}
				icon = "▸"
				iconFG = th.Accent
			}
			bg := style.NoColor
			fg := th.TextPrimary
			metaFG := th.TextMuted
			attrs := style.AttrNone
			if selected {
				bg = th.SelectionBG
				fg = th.SelectionFG
				iconFG = th.SelectionFG
				metaFG = th.SelectionFG
				attrs = style.AttrBold
			} else if r.entry.IsDir {
				fg = th.Accent
			}
			sizeStr := ""
			if !r.entry.IsDir {
				sizeStr = fmtFileSize(r.entry.Size)
			}
			return matrix.Row(
				matrix.HostProps{
					Style: style.Style{
						BG:             bg,
						Height:         style.Cells(1),
						Padding:        style.PadXY(1, 0),
						JustifyContent: style.JustifySpaceBetween,
						NoShrink:       true,
					},
					Handlers: matrix.EventHandlers{
						OnClick: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							setLocalSel(r.entry.Path)
							if r.entry.IsDir {
								toggleDir(r.entry.Path, nil)
							}
							if p.OnSelect != nil {
								p.OnSelect(r.entry)
							}
							if p.OnOpen != nil {
								p.OnOpen(r.entry)
							}
						},
					},
				},
				matrix.Row(
					matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}},
					matrix.Text(indent+chevron+icon+" ", style.Style{FG: iconFG, TextWrap: style.WrapNone, NoShrink: true}),
					matrix.Text(r.entry.Name, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapTruncate}),
				),
				matrix.Text(sizeStr, style.Style{FG: metaFG, TextWrap: style.WrapNone, NoShrink: true}),
			)
		},
	})

	st := p.Style
	if !st.BG.IsSet() {
		st.BG = th.Surface
	}
	if st.Border == style.BorderNone {
		st.Border = th.BorderPreset
	}
	if !st.BorderColor.IsSet() {
		st.BorderColor = th.Border
	}
	st.FlexDirection = style.Column
	st.Overflow = style.OverflowHidden

	return matrix.Box(
		matrix.HostProps{
			TestID: p.TestID,
			Style:  st,
		},
		crumbsNode,
		filterNode,
		list,
	)
}

func scanFileBrowserRows(rootDir string, expanded map[string]bool, showHidden, dirsOnly bool, exts []string, query string) []fbRow {
	q := strings.TrimSpace(strings.ToLower(query))
	extSet := make(map[string]bool, len(exts))
	for _, e := range exts {
		if e != "" {
			if !strings.HasPrefix(e, ".") {
				e = "." + e
			}
			extSet[strings.ToLower(e)] = true
		}
	}

	var out []fbRow
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		var dirs, files []os.DirEntry
		for _, de := range entries {
			name := de.Name()
			if !showHidden && strings.HasPrefix(name, ".") {
				continue
			}
			if de.IsDir() {
				dirs = append(dirs, de)
			} else if !dirsOnly {
				if len(extSet) > 0 && !extSet[strings.ToLower(filepath.Ext(name))] {
					continue
				}
				files = append(files, de)
			}
		}
		cmp := func(a, b os.DirEntry) int {
			return strings.Compare(strings.ToLower(a.Name()), strings.ToLower(b.Name()))
		}
		slices.SortFunc(dirs, cmp)
		slices.SortFunc(files, cmp)

		for _, de := range dirs {
			full := filepath.Join(dir, de.Name())
			rel, _ := filepath.Rel(rootDir, full)
			var mod time.Time
			if info, err := de.Info(); err == nil {
				mod = info.ModTime()
			}
			exp := expanded[full]
			if q == "" || strings.Contains(strings.ToLower(de.Name()), q) {
				out = append(out, fbRow{
					entry:    FileEntry{Path: full, RelPath: rel, Name: de.Name(), IsDir: true, ModTime: mod},
					depth:    depth,
					expanded: exp,
				})
			}
			if exp {
				walk(full, depth+1)
			}
		}
		for _, de := range files {
			if q != "" && !strings.Contains(strings.ToLower(de.Name()), q) {
				continue
			}
			full := filepath.Join(dir, de.Name())
			rel, _ := filepath.Rel(rootDir, full)
			var sz int64
			var mod time.Time
			if info, err := de.Info(); err == nil {
				sz = info.Size()
				mod = info.ModTime()
			}
			out = append(out, fbRow{
				entry: FileEntry{Path: full, RelPath: rel, Name: de.Name(), IsDir: false, Size: sz, ModTime: mod},
				depth: depth,
			})
		}
	}
	walk(rootDir, 0)
	return out
}

func fmtFileSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1fMB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fKB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%dB", n)
	}
}
