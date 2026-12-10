package main

import (
	"bytes"
	"fmt"
	"hash/fnv"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/dock"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui/editor"
)

const (
	paneExplorer = "explorer"
	paneLog      = "log"
	paneJSON     = "layout-json"
	filePrefix   = "file:"
	maxFileBytes = 16 << 20
	hexBytes     = 4096
	indexCap     = 20000
	maxLog       = 400
	watchEvery   = 2 * time.Second
)

type fileKind uint8

const (
	kindText fileKind = iota
	kindImage
	kindBinary
	kindError
)

// buffer is one open file; doc is touched on the UI goroutine only
type buffer struct {
	rel      string
	kind     fileKind
	size     int64
	mode     fs.FileMode
	modTime  time.Time
	doc      *editor.Document
	savedVer uint64
	saved    string // text on disk, so undo back to it is clean
	checked  uint64 // version the dirty check last ran for
	differs  bool
	saves    int
	dirty    bool // last dirty state the store saw
	stale    bool // changed on disk under unsaved edits
	pixels   *term.PixelBuffer
	format   string
	imgW     int
	imgH     int
	head     []byte // first bytes of a binary file
	err      string
}

type entry struct {
	name string
	dir  bool
	size int64
}

type listing struct {
	entries []entry
	ready   bool
	loading bool
	stale   bool
	err     string
}

type logKind uint8

const (
	logInfo logKind = iota
	logOK
	logWatch
	logWarn
)

type logLine struct {
	seq  int
	at   time.Time
	kind logKind
	text string
}

// store revisions, one per kind of change
const (
	revTree = iota
	revBufs
	revLog
	revIndex
	revCount
)

// workspace owns everything read from or written to disk
type workspace struct {
	root string
	now  func() time.Time

	mu       sync.Mutex
	bufs     map[string]*buffer
	loading  map[string]bool
	dirs     map[string]*listing
	index    []string
	indexed  bool
	indexing bool
	indexDur time.Duration
	logs     []logLine
	logSeq   int
	watching bool
	wrap     map[string]bool

	revs   [revCount]atomic.Uint64
	subMu  sync.Mutex
	subs   map[uint64]func()
	subSeq uint64
}

func newWorkspace(root string) *workspace {
	return &workspace{
		root:    root,
		now:     time.Now,
		bufs:    map[string]*buffer{},
		loading: map[string]bool{},
		dirs:    map[string]*listing{},
		wrap:    map[string]bool{},
		subs:    map[uint64]func(){},
	}
}

func (w *workspace) wrapped(rel string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.wrap[rel]
}

func (w *workspace) toggleWrap(rel string) {
	w.mu.Lock()
	w.wrap[rel] = !w.wrap[rel]
	w.mu.Unlock()
	w.bump(revBufs)
}

func (w *workspace) subscribe(fn func()) matrix.Cleanup {
	w.subMu.Lock()
	w.subSeq++
	id := w.subSeq
	w.subs[id] = fn
	w.subMu.Unlock()
	return func() {
		w.subMu.Lock()
		delete(w.subs, id)
		w.subMu.Unlock()
	}
}

func (w *workspace) bump(kinds ...int) {
	for _, k := range kinds {
		w.revs[k].Add(1)
	}
	w.subMu.Lock()
	fns := make([]func(), 0, len(w.subs))
	for _, fn := range w.subs {
		fns = append(fns, fn)
	}
	w.subMu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// useRev re-renders when one kind of change lands
func useRev(c *matrix.Ctx, w *workspace, kind int) uint64 {
	return matrix.UseSyncExternalStore(c, w.subscribe, w.revs[kind].Load, kind)
}

func (w *workspace) abs(rel string) string { return filepath.Join(w.root, filepath.FromSlash(rel)) }

func (w *workspace) rel(abs string) string {
	r, err := filepath.Rel(w.root, abs)
	if err != nil {
		return filepath.ToSlash(abs)
	}
	return filepath.ToSlash(r)
}

func (w *workspace) logf(kind logKind, format string, args ...any) {
	w.mu.Lock()
	w.logSeq++
	w.logs = append(w.logs, logLine{seq: w.logSeq, at: w.now(), kind: kind, text: fmt.Sprintf(format, args...)})
	if len(w.logs) > maxLog {
		w.logs = append(w.logs[:0], w.logs[len(w.logs)-maxLog:]...)
	}
	w.mu.Unlock()
	w.bump(revLog)
}

func (w *workspace) logLines() []logLine {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.logs)
}

// list returns a directory as last read; a missing or stale one is read off the UI goroutine
func (w *workspace) list(dir string) listing {
	w.mu.Lock()
	l := w.dirs[dir]
	if l == nil {
		l = &listing{}
		w.dirs[dir] = l
	}
	if (!l.ready || l.stale) && !l.loading {
		l.loading = true
		go w.readDir(dir)
	}
	out := *l
	w.mu.Unlock()
	return out
}

// reread marks a directory stale so its next listing reads it again
func (w *workspace) reread(dir string) {
	w.mu.Lock()
	if l := w.dirs[dir]; l != nil {
		l.stale = true
	}
	w.mu.Unlock()
}

func (w *workspace) readDir(dir string) {
	des, err := os.ReadDir(dir)
	out := make([]entry, 0, len(des))
	for _, de := range des {
		if de.Name() == ".git" {
			continue
		}
		e := entry{name: de.Name(), dir: de.IsDir()}
		if info, ierr := os.Stat(filepath.Join(dir, de.Name())); ierr == nil {
			e.dir, e.size = info.IsDir(), info.Size() // follow symlinks
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b entry) int {
		if a.dir != b.dir {
			if a.dir {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
	})
	w.mu.Lock()
	l := w.dirs[dir]
	if l == nil {
		l = &listing{}
		w.dirs[dir] = l
	}
	l.entries, l.ready, l.loading, l.stale, l.err = out, true, false, false, ""
	if err != nil {
		l.err = err.Error()
	}
	w.mu.Unlock()
	w.bump(revTree)
}

// buffer returns a loaded file, starting the read if needed
func (w *workspace) buffer(rel string) *buffer {
	w.mu.Lock()
	defer w.mu.Unlock()
	if b := w.bufs[rel]; b != nil {
		return b
	}
	if !w.loading[rel] {
		w.loading[rel] = true
		go func() {
			b := loadFile(w.abs(rel), rel)
			w.mu.Lock()
			delete(w.loading, rel)
			w.bufs[rel] = b
			w.mu.Unlock()
			w.logf(logInfo, "open   %s  %s", rel, describe(b))
			w.bump(revBufs)
		}()
	}
	return nil
}

func (w *workspace) peek(rel string) *buffer {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.bufs[rel]
}

func (w *workspace) drop(rel string) {
	w.mu.Lock()
	delete(w.bufs, rel)
	w.mu.Unlock()
	w.bump(revBufs)
}

func (w *workspace) saveCount(b *buffer) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return b.saves
}

// isDirty compares content once per version; UI goroutine only
func (w *workspace) isDirty(b *buffer) bool {
	if b == nil || b.kind != kindText {
		return false
	}
	ver := b.doc.Version()
	w.mu.Lock()
	savedVer, saved, checked, differs := b.savedVer, b.saved, b.checked, b.differs
	w.mu.Unlock()
	switch {
	case ver == savedVer:
		return false
	case ver == checked:
		return differs
	}
	differs = b.doc.Len() != len(saved) || b.doc.Text() != saved
	w.mu.Lock()
	b.checked, b.differs = ver, differs
	w.mu.Unlock()
	return differs
}

// touched records a clean/dirty flip after an edit
func (w *workspace) touched(b *buffer) {
	d := w.isDirty(b)
	w.mu.Lock()
	flip := b.dirty != d
	b.dirty = d
	w.mu.Unlock()
	if flip {
		w.bump(revBufs)
	}
}

// dirtyFiles lists unsaved buffers; UI goroutine only
func (w *workspace) dirtyFiles() []string {
	w.mu.Lock()
	bufs := make([]*buffer, 0, len(w.bufs))
	for _, b := range w.bufs {
		bufs = append(bufs, b)
	}
	w.mu.Unlock()
	var out []string
	for _, b := range bufs {
		if w.isDirty(b) {
			out = append(out, b.rel)
		}
	}
	slices.Sort(out)
	return out
}

// save snapshots on the UI goroutine and writes off it
func (w *workspace) save(rel string, done func(error)) bool {
	b := w.peek(rel)
	if b == nil || b.kind != kindText {
		return false
	}
	text, ver := b.doc.Text(), b.doc.Version()
	path := w.abs(rel)
	go func() {
		err := os.WriteFile(path, []byte(text), b.mode.Perm()|0o200)
		var info fs.FileInfo
		if err == nil {
			info, err = os.Stat(path)
		}
		w.mu.Lock()
		if err == nil {
			b.savedVer, b.saved, b.size, b.modTime, b.stale = ver, text, info.Size(), info.ModTime(), false
			b.saves++
		}
		w.mu.Unlock()
		if err != nil {
			w.logf(logWarn, "save   %s failed: %v", rel, err)
		} else {
			w.logf(logOK, "save   %s  %s", rel, fmtBytes(int64(len(text))))
		}
		w.bump(revBufs)
		if done != nil {
			done(err)
		}
	}()
	return true
}

// reload replaces a buffer with what is on disk now
func (w *workspace) reload(rel string) {
	go func() {
		b := loadFile(w.abs(rel), rel)
		w.mu.Lock()
		if _, open := w.bufs[rel]; open {
			w.bufs[rel] = b
		}
		w.mu.Unlock()
		w.logf(logWatch, "reload %s from disk", rel)
		w.bump(revBufs)
	}()
}

// watch stats open files off the UI goroutine; clean ones follow the disk
func (w *workspace) watch() {
	w.mu.Lock()
	if w.watching {
		w.mu.Unlock()
		return
	}
	w.watching = true
	type seen struct {
		rel  string
		mod  time.Time
		size int64
		b    *buffer
	}
	var open []seen
	for rel, b := range w.bufs {
		if b.kind != kindError {
			open = append(open, seen{rel, b.modTime, b.size, b})
		}
	}
	w.mu.Unlock()
	go func() {
		defer func() {
			w.mu.Lock()
			w.watching = false
			w.mu.Unlock()
		}()
		for _, s := range open {
			info, err := os.Stat(w.abs(s.rel))
			if err != nil || (info.ModTime().Equal(s.mod) && info.Size() == s.size) {
				continue
			}
			w.mu.Lock()
			cur := w.bufs[s.rel]
			dirty := cur == s.b && s.b.dirty
			if cur == s.b && dirty && !s.b.stale {
				s.b.stale = true
			}
			w.mu.Unlock()
			switch {
			case cur != s.b:
			case dirty:
				w.logf(logWarn, "watch  %s changed on disk; your edits are kept", s.rel)
				w.bump(revBufs)
			default:
				w.reload(s.rel)
			}
		}
	}()
}

// indexFiles walks the workspace once for quick open
func (w *workspace) indexFiles() {
	w.mu.Lock()
	if w.indexed || w.indexing {
		w.mu.Unlock()
		return
	}
	w.indexing = true
	w.mu.Unlock()
	go func() {
		start := time.Now()
		var files []string
		_ = filepath.WalkDir(w.root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if d.Name() == ".git" || d.Name() == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			files = append(files, w.rel(p))
			if len(files) >= indexCap {
				return filepath.SkipAll
			}
			return nil
		})
		w.mu.Lock()
		w.index, w.indexed, w.indexing, w.indexDur = files, true, false, time.Since(start)
		w.mu.Unlock()
		w.logf(logInfo, "index  %d files in %s", len(files), w.indexDur.Round(time.Millisecond))
		w.bump(revIndex)
	}()
}

func (w *workspace) files() ([]string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.index, w.indexed
}

func loadFile(path, rel string) *buffer {
	b := &buffer{rel: rel}
	fail := func(msg string) *buffer {
		b.kind, b.err = kindError, msg
		return b
	}
	info, err := os.Stat(path)
	if err != nil {
		return fail(err.Error())
	}
	b.size, b.mode, b.modTime = info.Size(), info.Mode(), info.ModTime()
	if info.IsDir() {
		return fail(rel + " is a directory")
	}
	if info.Size() > maxFileBytes {
		return fail(fmt.Sprintf("File too large to open (%s > 16 MiB)", fmtBytes(info.Size())))
	}
	f, err := os.Open(path)
	if err != nil {
		return fail(err.Error())
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes))
	if err != nil {
		return fail(err.Error())
	}
	if isImage(rel) {
		img, format, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return fail("Image decode failed: " + err.Error())
		}
		bounds := img.Bounds()
		b.kind, b.pixels, b.format, b.imgW, b.imgH = kindImage, term.PixelBufferFromImage(img), format, bounds.Dx(), bounds.Dy()
		return b
	}
	if looksBinary(data) {
		b.kind, b.head = kindBinary, data[:min(len(data), hexBytes)]
		return b
	}
	b.saved = string(data)
	b.doc = editor.NewDocument(b.saved)
	b.savedVer = b.doc.Version()
	return b
}

func looksBinary(data []byte) bool {
	sample := data[:min(len(data), 8192)]
	if bytes.IndexByte(sample, 0) >= 0 {
		return true
	}
	// a rune cut at the sample edge is fine
	for i := 0; i < 4 && len(sample) > 0 && !utf8.Valid(sample); i++ {
		sample = sample[:len(sample)-1]
	}
	return !utf8.Valid(sample)
}

// hexDump prints per bytes a row: 16, 8 or 4 to fit the pane
func hexDump(data []byte, per int) string {
	var sb strings.Builder
	for off := 0; off < len(data); off += per {
		end := min(len(data), off+per)
		fmt.Fprintf(&sb, "%08x  ", off)
		for i := off; i < off+per; i++ {
			if i < end {
				fmt.Fprintf(&sb, "%02x ", data[i])
			} else {
				sb.WriteString("   ")
			}
			if i == off+7 && per > 8 {
				sb.WriteByte(' ')
			}
		}
		sb.WriteString(" |")
		for _, c := range data[off:end] {
			if c >= 0x20 && c <= 0x7e {
				sb.WriteByte(c)
			} else {
				sb.WriteByte('.')
			}
		}
		sb.WriteString("|\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}

func isImage(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif":
		return true
	}
	return false
}

func language(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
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
	case ".mod", ".sum":
		return "Go module"
	}
	if strings.EqualFold(filepath.Base(name), "Makefile") {
		return "Makefile"
	}
	return "Text"
}

func describe(b *buffer) string {
	switch b.kind {
	case kindText:
		return fmt.Sprintf("%s · %s · %d lines", language(b.rel), fmtBytes(b.size), b.doc.LineCount())
	case kindImage:
		return fmt.Sprintf("%s %dx%d · %s", strings.ToUpper(b.format), b.imgW, b.imgH, fmtBytes(b.size))
	case kindBinary:
		return "binary · " + fmtBytes(b.size)
	}
	return "error: " + b.err
}

// glyph by kind, known from the name alone
func fileGlyph(name string, dir bool) string {
	switch {
	case dir:
		return "▪"
	case isImage(name):
		return "▣"
	}
	switch language(name) {
	case "Go", "Go module":
		return "◈"
	case "JSON":
		return "{"
	case "Markdown":
		return "≡"
	case "YAML", "TOML", "Makefile":
		return "⚙"
	case "Shell":
		return "$"
	}
	return "·"
}

func glyphColor(th *style.Theme, name string, dir bool) style.Color {
	switch fileGlyph(name, dir) {
	case "▪":
		return th.Accent
	case "▣":
		return th.Secondary
	case "◈":
		return th.Info
	case "{":
		return th.Warning
	case "≡", "$":
		return th.Success
	case "⚙":
		return th.TextSecondary
	}
	return th.TextMuted
}

func fmtBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func fileID(rel string) string { return filePrefix + rel }

func fileSpec(rel string) dock.PaneSpec {
	return dock.PaneSpec{ID: fileID(rel), Title: filepath.Base(rel), Icon: "", Closable: true, Floatable: true, MinW: 24, MinH: 6}
}

var (
	explorerSpec = dock.PaneSpec{ID: paneExplorer, Title: "Explorer", Icon: "☰", Floatable: true, MinW: 16}
	logSpec      = dock.PaneSpec{ID: paneLog, Title: "Log", Icon: "❯", Floatable: true, MinH: 3}
	jsonSpec     = dock.PaneSpec{ID: paneJSON, Title: "layout.json", Icon: "{}", Floatable: true}
)

// decorate marks tabs: ● unsaved, kind glyph otherwise; nil dirty strips marks
func decorate(l dock.Layout, dirty map[string]bool) dock.Layout {
	out := l.Clone()
	for id, p := range out.Panes {
		rel, ok := strings.CutPrefix(id, filePrefix)
		if !ok {
			continue
		}
		switch {
		case dirty == nil:
			p.Icon = ""
		case dirty[rel]:
			p.Icon = "●"
		default:
			p.Icon = fileGlyph(rel, false)
		}
		out.Panes[id] = p
	}
	return out
}

// focus target inside each pane
func focusTarget(l dock.Layout, w *workspace) string {
	id := l.ActivePaneID
	switch {
	case id == "":
		return ""
	case id == paneExplorer:
		return "explorer-tree"
	case id == paneLog:
		return "log-view"
	case id == paneJSON:
		return "layout-json"
	}
	rel := strings.TrimPrefix(id, filePrefix)
	if b := w.peek(rel); b != nil && b.kind == kindBinary {
		return "hex:" + rel
	}
	return "ed:" + rel
}

func floatOf(l dock.Layout, paneID string) string {
	for _, fw := range l.Floating {
		if fw.PaneID == paneID {
			return fw.ID
		}
	}
	return ""
}

func groupOf(n *dock.Node, paneID string) *dock.Node {
	if n == nil {
		return nil
	}
	if n.Kind == dock.KindTabs {
		if slices.Contains(n.Tabs, paneID) {
			return n
		}
		return nil
	}
	if g := groupOf(n.First, paneID); g != nil {
		return g
	}
	return groupOf(n.Second, paneID)
}

// editorGroup is where files open: the active file's group, else the first holding a file
func editorGroup(l dock.Layout) string {
	if strings.HasPrefix(l.ActivePaneID, filePrefix) {
		if g := groupOf(l.Root, l.ActivePaneID); g != nil {
			return g.ID
		}
	}
	var walk func(n *dock.Node) string
	walk = func(n *dock.Node) string {
		if n == nil {
			return ""
		}
		if n.Kind == dock.KindTabs {
			for _, id := range n.Tabs {
				if strings.HasPrefix(id, filePrefix) {
					return n.ID
				}
			}
			return ""
		}
		if g := walk(n.First); g != "" {
			return g
		}
		return walk(n.Second)
	}
	return walk(l.Root)
}

// placeFile adds a file tab where an editor belongs
func placeFile(l dock.Layout, spec dock.PaneSpec) dock.Layout {
	if g := editorGroup(l); g != "" {
		return l.AddTab(g, spec, true)
	}
	// no editors left: back above the log, else right of the explorer
	if groupOf(l.Root, paneLog) != nil {
		return l.SplitPane(paneLog, dock.SplitVertical, spec, true, 0.7)
	}
	if groupOf(l.Root, paneExplorer) != nil {
		return l.SplitPane(paneExplorer, dock.SplitHorizontal, spec, false, 0.25)
	}
	return l.AddTab("", spec, true)
}

// default bench sized to the terminal
func defaultLayout(w, h int, first string) dock.Layout {
	w, h = max(w, 80), max(h, 24)
	var l dock.Layout
	if first != "" {
		l = dock.NewLayout(fileSpec(first))
		l = l.SplitPane(fileID(first), dock.SplitHorizontal, explorerSpec, true, float64(max(22, min(36, w/5)))/float64(w))
		l = l.SplitPane(fileID(first), dock.SplitVertical, logSpec, false, 1-float64(max(6, min(14, h/4)))/float64(h-2))
		l = l.AddTab("", jsonSpec, false)
		return l.SelectTab(logSpec.ID).SelectTab(fileID(first))
	}
	l = dock.NewLayout(explorerSpec)
	l = l.SplitPane(paneExplorer, dock.SplitHorizontal, logSpec, false, float64(max(22, min(36, w/5)))/float64(w))
	l = l.AddTab("", jsonSpec, false)
	return l.SelectTab(logSpec.ID).SelectTab(paneExplorer)
}

// layout file per workspace in the cache dir
func layoutFile(root string) string {
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(root))
	name := strings.Map(func(r rune) rune {
		if r == '.' || r == '-' || r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '_'
	}, filepath.Base(root))
	return filepath.Join(dir, "matrix-dock-demo", fmt.Sprintf("%s-%08x.json", name, h.Sum32()))
}

// firstFile picks a README, else the first file at the top level
func firstFile(root string) string {
	des, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	first := ""
	for _, de := range des {
		if de.IsDir() || !de.Type().IsRegular() {
			continue
		}
		if strings.HasPrefix(strings.ToLower(de.Name()), "readme") {
			return de.Name()
		}
		if first == "" {
			first = de.Name()
		}
	}
	return first
}
