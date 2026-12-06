package main

import (
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

func renderExplorerTab(th *style.Theme, selID string, setSelID func(string), code string, setCode func(string)) matrix.Node {
	treeItems := []ui.TreeItem{
		{
			ID: "pkg-matrix", Label: "matrix", Icon: "📦",
			Children: []ui.TreeItem{
				{ID: "arch-fiber", Label: "fiber/workloop.go", Icon: "⚡", Meta: "React Fiber"},
				{ID: "arch-layout", Label: "layout/flex.go", Icon: "📐", Meta: "Yoga-Flex"},
				{ID: "arch-diff", Label: "term/diff.go", Icon: "🖥", Meta: "DEC 2026"},
			},
		},
		{
			ID: "pkg-ui", Label: "ui", Icon: "🎨",
			Children: []ui.TreeItem{
				{ID: "ui-virtual", Label: "virtual.go", Icon: "📋", Meta: "1M+ rows"},
				{ID: "ui-overlays", Label: "overlays.go", Icon: "🪟", Meta: "Portals"},
			},
		},
	}

	left := ui.Panel(
		ui.PanelProps{Title: "Workspace Tree (Drag Divider →)", Style: style.Style{FlexGrow: 1}},
		ui.TreeView(ui.TreeViewProps{
			Items:      treeItems,
			SelectedID: selID,
			FocusID:    "explorer-tree",
			Style:      style.Style{FlexGrow: 1},
			OnSelect:   func(it ui.TreeItem) { setSelID(it.ID) },
		}),
	)

	right := ui.SplitPane(ui.SplitPaneProps{
		Direction:    style.Column,
		InitialRatio: 0.48,
		Style:        style.Style{FlexGrow: 1},
		First: ui.Panel(
			ui.PanelProps{Title: "Architecture Notes (Markdown)", Style: style.Style{FlexGrow: 1, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden}},
			ui.ScrollView(
				ui.ScrollViewProps{Style: style.Style{FlexGrow: 1}},
				ui.Markdown(sampleMarkdown),
			),
		),
		Second: ui.Panel(
			ui.PanelProps{Title: "Live Editable Code Buffer (TextArea — Wheel, Undo/Redo, Click Cursor)", Style: style.Style{FlexGrow: 1}},
			ui.TextArea(ui.TextAreaProps{
				Value:       code,
				LineNumbers: true,
				FocusID:     "code-editor",
				Style:       style.Style{FlexGrow: 1, Border: style.BorderNone},
				OnChange:    setCode,
				HighlightLine: func(_ int, line string) style.Color {
					trim := strings.TrimSpace(line)
					if strings.HasPrefix(trim, "//") {
						return th.TextMuted
					}
					if strings.HasPrefix(trim, "func ") || strings.HasPrefix(trim, "return ") {
						return th.Secondary
					}
					return th.TextPrimary
				},
			}),
		),
	})

	return ui.SplitPane(ui.SplitPaneProps{
		Direction:    style.Row,
		InitialRatio: 0.30,
		Style:        style.Style{FlexGrow: 1},
		First:        left,
		Second:       right,
	})
}

const sampleMarkdown = `# Matrix Architecture
> A literal React Fiber Virtual DOM ported to Go for massive lag-proof TUI apps.

## Core Guarantees
- **Time-Sliced Fiber Reconciler**: Urgent input on SyncLane preempts heavy TransitionLane renders.
- **Dirty-Subtree Flexbox Cache**: Clean subtrees skip layout in O(1).
- **DEC 2026 Synchronized Output**: Double-buffered zero-alloc ANSI cell diff with tear-free frames.
- **0% Idle CPU**: Event-driven VSync sleeps completely when nothing is animating or dirty.

` + "```go" + `
func Counter(c *matrix.Ctx) matrix.Node {
    n, setN := matrix.UseState(c, 0)
    return ui.Button(ui.ButtonProps{
        Label: fmt.Sprintf("Clicks: %d", n),
        OnClick: func() { setN(n + 1) },
    })
}
` + "```"

const sampleGoCode = `// Edit me directly! Arrow keys, Enter, Backspace, Ctrl+Z/Y, mouse wheel & scrollbar all work live.
package main

import (
    "context"
    "fmt"
    "time"

    "github.com/nickheyer/matrix"
    "github.com/nickheyer/matrix/anim"
    "github.com/nickheyer/matrix/devtools"
    "github.com/nickheyer/matrix/style"
    "github.com/nickheyer/matrix/ui"
)

func SearchDashboard(c *matrix.Ctx) matrix.Node {
    th := matrix.UseTheme(c)
    query, setQuery := matrix.UseState(c, "")
    deferred := matrix.UseDeferredValue(c, query)
    progress := matrix.UseSpring(c, 0.85, anim.SpringSmooth)

    // Background data hydration never blocks input or frame delivery:
    data := matrix.UseAsync(c, func(ctx context.Context) ([]string, error) {
        select {
        case <-time.After(50 * time.Millisecond):
            return []string{"fiber", "layout", "diff", "portal", "suspense"}, nil
        case <-ctx.Done():
            return nil, ctx.Err()
        }
    }, matrix.OnMount)

    return ui.Panel(
        ui.PanelProps{Title: "Instant Search", Style: style.Style{BG: th.Surface}},
        ui.TextInput(ui.TextInputProps{Value: query, OnChange: setQuery}),
        ui.ProgressBar(ui.ProgressBarProps{Value: progress, ShowPercent: true}),
        matrix.Text(fmt.Sprintf("Loaded %d items • query=%q", len(data.Data), deferred)),
    )
}

func main() {
    if err := matrix.RunWith(SearchDashboard,
        matrix.WithTitle("Search Dashboard"),
        matrix.WithTheme(&style.TokyoNight),
        devtools.Option(),
    ); err != nil {
        panic(err)
    }
}`
