package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/editor"
	"github.com/nickheyer/matrix/editor/syntax"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

const sampleGoCode = `package main

import "fmt"

// Welcome to Matrix v1 CodeEditor + pure-Go syntax highlighters!
func greet(target string) {
	items := []string{"TTY", "SSH", "WebSocket", "DevTools"}
	for i, name := range items {
		fmt.Printf("%d. %s -> %s\n", i+1, target, name)
	}
}
`

func editorView(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	ws, setWS := matrix.UseState(c, func() editor.Workspace {
		var w editor.Workspace
		w = w.Open("welcome.go", "welcome.go", "go", sampleGoCode)
		return w.Open("go.mod", "go.mod", "toml", "module github.com/nickheyer/matrix\n\ngo 1.26.0\n")
	}())
	cursorPos, setCursorPos := matrix.UseState(c, [2]int{1, 1})

	openFile := func(entry ui.FileEntry) {
		if entry.IsDir || entry.Size > 256*1024 {
			return
		}
		raw, err := os.ReadFile(entry.Path)
		if err != nil {
			return
		}
		lang := syntax.DetectLanguage(entry.Path)
		setWS(ws.Open(entry.Path, filepath.Base(entry.Path), lang, string(raw)))
	}

	tabNodes := make([]ui.TabItem, 0, len(ws.Tabs))
	for _, tab := range ws.Tabs {
		title := tab.Title
		if tab.Dirty() {
			title += " •"
		}
		tabNodes = append(tabNodes, ui.TabItem{ID: tab.ID, Label: title})
	}

	activeTab, hasTab := ws.ActiveTab()
	var editorBody matrix.Node
	if hasTab {
		editorBody = editor.CodeEditor(editor.Props{
			Document:    activeTab.Doc,
			LineNumbers: true,
			Highlighter: syntax.ForLanguage(activeTab.Language, th),
			TabSize:     4,
			OnCursor:    func(line, col int) { setCursorPos([2]int{line, col}) },
			Style:       style.Style{FlexGrow: 1},
		})
	} else {
		editorBody = matrix.Text("Select a file from the left tree.", style.Style{FG: th.TextMuted})
	}

	browser := ui.FileBrowser(ui.FileBrowserProps{
		RootDir: ".",
		OnOpen:  openFile,
		Style:   style.Style{FlexGrow: 1},
	})

	rightPane := matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, BG: th.Surface}},
		ui.Tabs(ui.TabsProps{
			Items:    tabNodes,
			ActiveID: activeTab.ID,
			OnChange: func(id string) {
				for i, tab := range ws.Tabs {
					if tab.ID == id {
						setWS(ws.Activate(i))
						break
					}
				}
			},
		}),
		editorBody,
		matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), BG: th.SurfaceElevated, Padding: style.PadXY(1, 0), JustifyContent: style.JustifySpaceBetween, NoShrink: true}},
			matrix.Text(fmt.Sprintf("%s · %s", activeTab.Title, activeTab.Language), style.Style{FG: th.TextSecondary}),
			matrix.Text(fmt.Sprintf("Ln %d, Col %d", cursorPos[0], cursorPos[1]), style.Style{FG: th.Accent}),
		),
	)

	return ui.SplitPane(ui.SplitPaneProps{
		Direction:    style.Row,
		InitialRatio: 0.28,
		First:        browser,
		Second:       rightPane,
		Style:        style.Style{FlexGrow: 1, Padding: style.Pad(1)},
	})
}
