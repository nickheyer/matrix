package main

import (
	"strings"

	"github.com/nickheyer/matrix/ext/dock"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

const (
	paneExplorer = "explorer"
	paneTerminal = "terminal"
	paneJSON     = "layout-json"
	paneCounter  = "counter"
	paneTour     = "tour"
	filePrefix   = "file:"
	scratchID    = "scratch-"
)

var sources = map[string]string{
	"cmd/app/main.go": `package main

import (
	"log"

	"example.com/app/internal/workspace"
)

func main() {
	ws := workspace.New("app")
	ws.Open("README.md")
	ws.Split("terminal", workspace.Below)

	if err := ws.Run(); err != nil {
		log.Fatal(err)
	}
}
`,
	"internal/workspace/layout.go": `package workspace

// Side says where a split puts the new pane.
type Side int

const (
	Left Side = iota
	Right
	Above
	Below
)

type Layout struct {
	Root   *Node
	Active string
}

func (l *Layout) Split(pane string, side Side) {
	l.Root = l.Root.wrap(pane, side)
	l.Active = pane
}
`,
	"internal/workspace/panes.go": `package workspace

type Pane struct {
	ID     string
	Title  string
	Closed bool
}

func (w *Workspace) Open(path string) *Pane {
	if p, ok := w.panes[path]; ok {
		return p
	}
	p := &Pane{ID: path, Title: path}
	w.panes[path] = p
	return p
}
`,
	"README.md": `# app

A tiny project to push panes around.

  drag a tab      onto a group edge or center
  tear it off     drag it into its own body, or ⧉
  dock a window   drag its ⊞ onto a group
  window chrome   ◢ resize  _ minimize  × close
  maximize        ⤢ or ctrl+w m

Type here, then float or maximize this tab:
the text and caret stay put.
`,
	"go.mod": `module example.com/app

go 1.26
`,
	"Makefile": `dev:
	go run ./cmd/app

test:
	go test ./...
`,
}

var tourText = `try it
------
[ ] drag Terminal tab to the right edge
[ ] float main.go with ⧉, type, dock it
[ ] ctrl+s save   ctrl+r reset
[ ] ctrl+o load   layout comes back
[ ] F1 for every shortcut
`

var projectTree = []ui.TreeItem{
	{ID: "cmd", Label: "cmd", Children: []ui.TreeItem{
		{ID: "cmd/app", Label: "app", Children: []ui.TreeItem{
			{ID: "cmd/app/main.go", Label: "main.go", Icon: "◇"},
		}},
	}},
	{ID: "internal", Label: "internal", Children: []ui.TreeItem{
		{ID: "internal/workspace", Label: "workspace", Children: []ui.TreeItem{
			{ID: "internal/workspace/layout.go", Label: "layout.go", Icon: "◇"},
			{ID: "internal/workspace/panes.go", Label: "panes.go", Icon: "◇"},
		}},
	}},
	{ID: "README.md", Label: "README.md", Icon: "≡"},
	{ID: "go.mod", Label: "go.mod", Icon: "≡"},
	{ID: "Makefile", Label: "Makefile", Icon: "≡"},
}

type logKind int

const (
	logInfo logKind = iota
	logOK
	logWatch
	logWarn
)

var logEvents = []struct {
	kind logKind
	text string
}{
	{logInfo, "GET  /api/layout       200  1.2ms"},
	{logOK, "go build ./...         ok   0.41s"},
	{logInfo, "GET  /api/panes        200  0.8ms"},
	{logWatch, "watch  cmd/app/main.go changed"},
	{logOK, "go test ./...          ok   1.82s"},
	{logInfo, "POST /api/layout/save  201  2.9ms"},
	{logWarn, "warn   slow request    /api/tree 212ms"},
	{logInfo, "GET  /healthz          200  0.1ms"},
}

func fileID(path string) string { return filePrefix + path }

func fileSpec(path string) dock.PaneSpec {
	return dock.PaneSpec{ID: fileID(path), Title: baseName(path), Closable: true, Floatable: true, MinW: 20, MinH: 4}
}

func baseName(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[i+1:]
	}
	return path
}

var (
	explorerSpec = dock.PaneSpec{ID: paneExplorer, Title: "Explorer", Icon: "☰", Floatable: true, MinW: 14}
	terminalSpec = dock.PaneSpec{ID: paneTerminal, Title: "Terminal", Icon: "❯", Floatable: true, MinH: 3}
	jsonSpec     = dock.PaneSpec{ID: paneJSON, Title: "layout.json", Icon: "{}", Floatable: true}
	counterSpec  = dock.PaneSpec{ID: paneCounter, Title: "Counter", Icon: "±", Closable: true, Floatable: true, MinW: 22, MinH: 7}
	tourSpec     = dock.PaneSpec{ID: paneTour, Title: "Tour", Icon: "✎", Closable: true, Floatable: true}
)

// focus id inside each pane
func focusTarget(paneID string) string {
	switch {
	case paneID == "":
		return ""
	case paneID == paneExplorer:
		return "explorer-tree"
	case paneID == paneTerminal:
		return "terminal-log"
	case paneID == paneJSON:
		return "layout-json"
	case paneID == paneCounter:
		return "counter-inc"
	}
	return "ed:" + paneID
}

func floatOf(l dock.Layout, paneID string) string {
	for _, fw := range l.Floating {
		if fw.PaneID == paneID {
			return fw.ID
		}
	}
	return ""
}

// default bench sized to the terminal
func defaultLayout(w, h int) dock.Layout {
	w, h = max(w, 80), max(h, 24)
	readme := fileID("README.md")
	l := dock.NewLayout(fileSpec("README.md"), fileSpec("cmd/app/main.go"))
	l = l.SplitPane(readme, dock.SplitHorizontal, explorerSpec, true, 0.24)
	l = l.SplitPane(readme, dock.SplitVertical, terminalSpec, false, 0.64)
	l = l.AddTab("", jsonSpec, false)

	cw := min(30, max(24, w/4))
	l = l.AddTab("", counterSpec, false)
	l = l.UndockToFloat(paneCounter, term.Rect{X: w - cw - 3, Y: h - 11, W: cw, H: 9})

	l = l.AddTab("", tourSpec, false)
	l = l.UndockToFloat(paneTour, term.Rect{X: w/2 - 22, Y: h / 4, W: 44, H: 11})
	l = l.MinimizeFloating(floatOf(l, paneTour))
	return l.SelectTab(readme).SelectTab(paneExplorer)
}
