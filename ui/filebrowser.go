package ui

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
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

// FileRowDecoration customizes the icon, colors, emphasis, and trailing badge of a
// [FileBrowser] row.
type FileRowDecoration struct {
	Icon    string
	IconFG  style.Color
	FG      style.Color
	BG      style.Color
	Bold    bool
	Badge   string
	BadgeFG style.Color
}

// FileBrowserProps configures a reusable, virtualized filesystem tree browser widget.
type FileBrowserProps struct {
	RootDir         string
	SelectedPath    string
	RevealPath      string // relative or absolute path to expand and select whenever it changes
	RefreshKey      any    // changing this value invalidates cached directory listings and re-reads visible dirs
	ShowHidden      bool
	DirsOnly        bool
	Extensions      []string // Optional lowercase extension filter (e.g. ".go", ".md")
	HideBreadcrumbs bool
	HideUp          bool // hides the ".." parent-directory button when breadcrumbs are shown
	HideSize        bool // hides the trailing file-size column
	ShowFilter      bool
	FocusID         string
	AutoFocus       bool
	TestID          string
	Style           style.Style
	DecorateRow     func(entry FileEntry) FileRowDecoration
	OnSelect        func(entry FileEntry)
	OnOpen          func(entry FileEntry)
	OnContextMenu   func(entry FileEntry, x, y int)
	OnDirChange     func(dir string)
}

type fbRow struct {
	entry    FileEntry
	depth    int
	expanded bool
	loading  bool // Placeholder for a directory whose first listing is still being read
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
	treeVer, setTreeVer := matrix.UseStateFunc(c, 0)
	bumpTree := func() { setTreeVer(func(v int) int { return v + 1 }) }
	showHidden, setShowHidden := matrix.UseState(c, p.ShowHidden)
	filterQuery, setFilterQuery := matrix.UseState(c, "")
	filterActive, setFilterActive := matrix.UseState(c, p.ShowFilter)
	localSel, setLocalSel := matrix.UseState(c, p.SelectedPath)

	// Per-directory listings: the visible directories are read when first shown, and again on
	// expand/collapse, on navigation and on the hidden-files toggle; filtering is a pure
	// in-memory operation, so typing in the filter never touches the filesystem. The reads run
	// off the UI goroutine (see fbLoader): a huge or remote directory shows a placeholder until
	// it has been read instead of freezing the application.
	loaderRef := matrix.UseRef(c, (*fbLoader)(nil))
	if loaderRef.Current == nil {
		loaderRef.Current = newFBLoader()
		loaderRef.Current.notify = bumpTree
	}
	loader := loaderRef.Current
	matrix.UseEffect(c, func() matrix.Cleanup {
		loader.setClosed(false) // an effect can be re-run (StrictMode, a hidden Activity shown again)
		return func() { loader.setClosed(true) }
	}, matrix.OnMount)

	// Sync external RootDir changes cleanly.
	prevRootRef := matrix.UseRef(c, rootDir)
	if prevRootRef.Current != rootDir {
		prevRootRef.Current = rootDir
		loader.reset()
		setCurRoot(rootDir)
		setExpanded(map[string]bool{})
		bumpTree()
	}

	// External refresh signal invalidates cached directory listings.
	prevRefreshRef := matrix.UseRef(c, p.RefreshKey)
	if !reflect.DeepEqual(prevRefreshRef.Current, p.RefreshKey) {
		prevRefreshRef.Current = p.RefreshKey
		loader.invalidate()
		bumpTree()
	}

	// RevealPath expands ancestor folders inside curRoot and selects the target path when changed.
	prevRevealRef := matrix.UseRef(c, "")
	if p.RevealPath != "" && p.RevealPath != prevRevealRef.Current {
		prevRevealRef.Current = p.RevealPath
		target := p.RevealPath
		if !filepath.IsAbs(target) {
			target = filepath.Join(curRoot, target)
		}
		target = filepath.Clean(target)
		next := make(map[string]bool, len(expanded)+4)
		maps.Copy(next, expanded)
		changed := false
		for dir := filepath.Dir(target); dir != curRoot && strings.HasPrefix(dir, curRoot+string(filepath.Separator)); dir = filepath.Dir(dir) {
			if !next[dir] {
				next[dir] = true
				changed = true
			}
		}
		if changed {
			setExpanded(next)
			bumpTree()
		}
		setLocalSel(target)
	} else if p.RevealPath == "" && prevRevealRef.Current != "" {
		prevRevealRef.Current = ""
	}

	selPath := p.SelectedPath
	if selPath == "" {
		selPath = localSel
	}

	extKey := strings.Join(p.Extensions, ",")
	rows := matrix.UseMemo(c, func() []fbRow {
		return buildFileBrowserRows(loader, curRoot, expanded, showHidden, p.DirsOnly, p.Extensions, filterQuery)
	}, curRoot, treeVer, showHidden, p.DirsOnly, extKey, filterQuery)

	// Placeholder rows are neither counted nor selected.
	selectedIdx, firstItem, itemCount := -1, -1, 0
	for i, r := range rows {
		if r.loading {
			continue
		}
		itemCount++
		if firstItem < 0 {
			firstItem = i
		}
		if selectedIdx < 0 && r.entry.Path == selPath {
			selectedIdx = i
		}
	}
	if selectedIdx < 0 {
		selectedIdx = max(0, firstItem)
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
		// Expanding or collapsing re-reads the visible tree: it is the user's way to pick up
		// entries created or removed on disk.
		loader.invalidate()
		setExpanded(next)
		bumpTree()
	}

	navigateDir := func(dir string) {
		loader.reset()
		setCurRoot(dir)
		setExpanded(map[string]bool{})
		bumpTree()
		if p.OnDirChange != nil {
			p.OnDirChange(dir)
		}
	}

	autoID := matrix.UseID(c) // unconditional: hook order must not depend on props
	focusID := p.FocusID
	if focusID == "" {
		focusID = "file-browser-" + autoID
	}
	filterFocusID := focusID + "-filter"
	svc := c.Services()
	focusList := func() {
		if svc != nil {
			svc.SetFocus(focusID)
		}
	}
	// Closing the filter clears it (a hidden filter must not keep hiding entries) and hands
	// keyboard focus back to the list.
	closeFilter := func() {
		setFilterActive(false)
		setFilterQuery("")
		focusList()
	}

	matrix.UseScopedKey(c, focusID, false, func(ev *matrix.SyntheticKeyEvent) {
		if ev.Key == term.KeyRune {
			switch ev.Rune {
			case '.':
				ev.StopPropagation()
				loader.invalidate()
				setShowHidden(!showHidden)
				bumpTree()
				return
			case '/':
				ev.StopPropagation()
				if filterActive {
					closeFilter()
				} else {
					setFilterActive(true)
					// Opening the filter moves focus into it (it mounts already focused), but a
					// filter shown from the start (ShowFilter) never takes focus by itself.
					if svc != nil {
						svc.SetFocus(filterFocusID)
					}
				}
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
		if selectedIdx < 0 || selectedIdx >= len(rows) || rows[selectedIdx].loading {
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
			} else if parent := filepath.Dir(cur.entry.Path); parent != cur.entry.Path && parent != curRoot {
				// Up to the directory the entry is in: its row is above, one level out. The
				// move is a selection like any other - reported through OnSelect, which is
				// the only thing that moves a controlled SelectedPath. (No such row - the
				// filter hides the directory - and there is nowhere to move to.)
				for i := selectedIdx - 1; i >= 0; i-- {
					if r := rows[i]; !r.loading && r.entry.Path == parent {
						ev.StopPropagation()
						setLocalSel(parent)
						if p.OnSelect != nil {
							p.OnSelect(r.entry)
						}
						break
					}
				}
			}
		}
	})

	var crumbsNode matrix.Node
	if !p.HideBreadcrumbs {
		parentDir := filepath.Dir(curRoot)
		canGoUp := !p.HideUp && parentDir != curRoot
		var upBtn matrix.Node
		if canGoUp {
			upBtn = matrix.Box(
				matrix.HostProps{
					TestID: subTestID(p.TestID, "up"),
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
			matrix.Text(fmt.Sprintf("%d items", itemCount), style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}),
		)
	}

	var filterNode matrix.Node
	if filterActive {
		// The filter takes focus when opened with '/' so typed text filters instead of driving
		// list navigation; Enter/Down return to the list keeping the filter, Escape closes it.
		filterNode = matrix.Box(
			matrix.HostProps{
				Style: style.Style{NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
						switch ev.Key {
						case term.KeyEscape:
							ev.StopPropagation()
							closeFilter()
						case term.KeyDown:
							ev.StopPropagation()
							focusList()
						}
					},
				},
			},
			TextInput(TextInputProps{
				Value:       filterQuery,
				Placeholder: "Filter files...",
				Prefix:      "/",
				FocusID:     filterFocusID,
				TestID:      subTestID(p.TestID, "filter"),
				OnChange:    setFilterQuery,
				OnSubmit:    func(string) { focusList() },
				Style:       style.Style{Height: style.Cells(3)},
			}),
		)
	}

	list := VirtualList(VirtualListProps{
		ItemCount:  len(rows),
		Selected:   selectedIdx,
		FocusID:    focusID,
		AutoFocus:  p.AutoFocus,
		ShowScroll: true,
		Style:      style.Style{FlexGrow: 1, Width: style.Pct(100)},
		OnSelect: func(idx int) {
			if idx >= 0 && idx < len(rows) && !rows[idx].loading {
				setLocalSel(rows[idx].entry.Path)
				if p.OnSelect != nil {
					p.OnSelect(rows[idx].entry)
				}
			}
		},
		OnActivate: func(idx int) {
			if idx < 0 || idx >= len(rows) || rows[idx].loading {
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
			if r.loading {
				return matrix.Row(
					matrix.HostProps{Style: style.Style{Height: style.Cells(1), Padding: style.PadXY(1, 0), NoShrink: true}},
					matrix.Text(indent+"  ⋯ Loading…", style.Style{FG: th.TextMuted, Attrs: style.AttrItalic, TextWrap: style.WrapTruncate}),
				)
			}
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
			var badgeNode matrix.Node
			if p.DecorateRow != nil {
				dec := p.DecorateRow(r.entry)
				if dec.Icon != "" {
					icon = dec.Icon
				}
				if dec.IconFG.IsSet() {
					iconFG = dec.IconFG
				}
				if dec.FG.IsSet() {
					fg = dec.FG
				}
				if dec.BG.IsSet() {
					bg = dec.BG
				}
				if dec.Bold {
					attrs |= style.AttrBold
				}
				if dec.Badge != "" {
					bfg := dec.BadgeFG
					if !bfg.IsSet() {
						bfg = th.Warning
					}
					badgeNode = matrix.Text(dec.Badge, style.Style{FG: bfg, TextWrap: style.WrapNone, NoShrink: true})
				}
			}
			if selected {
				bg = th.SelectionBG
				fg = th.SelectionFG
				iconFG = th.SelectionFG
				metaFG = th.SelectionFG
				attrs = style.AttrBold
			} else if r.entry.IsDir && fg == th.TextPrimary {
				fg = th.Accent
			}
			var sizeNode matrix.Node
			if !p.HideSize && !r.entry.IsDir {
				sizeNode = matrix.Text(fmtFileSize(r.entry.Size), style.Style{FG: metaFG, TextWrap: style.WrapNone, NoShrink: true})
			}
			return matrix.Row(
				matrix.HostProps{
					TestID: subTestID(p.TestID, "row-"+filepath.ToSlash(r.entry.RelPath)),
					Style: style.Style{
						BG:             bg,
						Height:         style.Cells(1),
						Padding:        style.PadXY(1, 0),
						Gap:            1,
						JustifyContent: style.JustifySpaceBetween,
						NoShrink:       true,
					},
					Handlers: matrix.EventHandlers{
						OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
							if ev.Button == term.MouseRight && p.OnContextMenu != nil {
								ev.StopPropagation()
								setLocalSel(r.entry.Path)
								if p.OnSelect != nil {
									p.OnSelect(r.entry)
								}
								p.OnContextMenu(r.entry, ev.X, ev.Y)
							}
						},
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
				badgeNode,
				sizeNode,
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

// fbListEntry is one cached directory entry (symlinks resolved).
type fbListEntry struct {
	name    string
	lower   string
	isDir   bool
	size    int64
	modTime time.Time
}

// readFileBrowserDir reads dir once, resolving symlinks the way Bubbles' filepicker does (a link
// to a directory is listed and expandable as a directory), sorted directories first, then by
// case-insensitive name. Entries read before an error (e.g. EACCES mid-read) are kept.
func readFileBrowserDir(dir string) []fbListEntry {
	des, _ := os.ReadDir(dir)
	out := make([]fbListEntry, 0, len(des))
	for _, de := range des {
		name := de.Name()
		e := fbListEntry{name: name, lower: strings.ToLower(name), isDir: de.IsDir()}
		var info fs.FileInfo
		if de.Type()&fs.ModeSymlink != 0 {
			if fi, err := os.Stat(filepath.Join(dir, name)); err == nil {
				info = fi
			}
		}
		if info == nil {
			info, _ = de.Info()
		}
		if info != nil {
			e.isDir = info.IsDir()
			e.size = info.Size()
			e.modTime = info.ModTime()
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b fbListEntry) int {
		if a.isDir != b.isDir {
			if a.isDir {
				return -1
			}
			return 1
		}
		if c := strings.Compare(a.lower, b.lower); c != 0 {
			return c
		}
		return strings.Compare(a.name, b.name)
	})
	return out
}

// buildFileBrowserRows flattens the visible tree from the loader's listings. Directories whose
// listing is missing or stale are read in the background; all of them together may hold this
// build up for at most fbWaitBudget.
func buildFileBrowserRows(loader *fbLoader, rootDir string, expanded map[string]bool, showHidden, dirsOnly bool, exts []string, query string) []fbRow {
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
	deadline := time.Now().Add(fbWaitBudget)
	loader.beginBuild()
	defer loader.endBuild()
	var walk func(dir, relDir string, depth int)
	walk = func(dir, relDir string, depth int) {
		entries, ok := loader.list(dir, deadline)
		if !ok {
			out = append(out, fbRow{depth: depth, loading: true})
			return
		}
		for _, e := range entries {
			if !showHidden && strings.HasPrefix(e.name, ".") {
				continue
			}
			if !e.isDir && (dirsOnly || (len(extSet) > 0 && !extSet[strings.ToLower(filepath.Ext(e.name))])) {
				continue
			}
			matches := q == "" || strings.Contains(e.lower, q)
			if !e.isDir && !matches {
				continue
			}
			full := filepath.Join(dir, e.name)
			rel := e.name
			if relDir != "" {
				rel = relDir + string(filepath.Separator) + e.name
			}
			if e.isDir {
				exp := expanded[full]
				if matches {
					out = append(out, fbRow{
						entry:    FileEntry{Path: full, RelPath: rel, Name: e.name, IsDir: true, ModTime: e.modTime},
						depth:    depth,
						expanded: exp,
					})
				}
				if exp {
					walk(full, rel, depth+1)
				}
				continue
			}
			out = append(out, fbRow{
				entry: FileEntry{Path: full, RelPath: rel, Name: e.name, Size: e.size, ModTime: e.modTime},
				depth: depth,
			})
		}
	}
	walk(rootDir, "", 0)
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
