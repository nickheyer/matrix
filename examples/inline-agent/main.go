// Command inline-agent demonstrates a below-prompt streaming AI coding agent CLI
// using WithInlineMode, Suspense, NewResource, UseAsyncTransition, and UseOptimistic.
package main

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"time"
	"unicode/utf8"

	ui "github.com/nickheyer/matrix"
)

type turnStep struct {
	Tool   string
	Detail string
	Done   bool
}

type chatTurn struct {
	Prompt     string
	Steps      []turnStep
	Answer     string
	Optimistic bool
}

var workspaceResource = ui.NewResource(context.Background(), func(ctx context.Context) (string, error) {
	select {
	case <-time.After(180 * time.Millisecond):
		return "matrix (39 Go files · 0 warnings · branch main)", nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
})

var WorkspaceHeader = ui.Component0(func(c *ui.Ctx) ui.Node {
	theme := ui.Use(c, ui.ThemeContext)
	summary := ui.Use(c, workspaceResource)
	return ui.Row(ui.Props{Style: ui.Style{Gap: 1}},
		ui.Text("●", ui.Style{FG: theme.Success, Attrs: ui.AttrBold}),
		ui.Text("Workspace:", ui.Style{FG: theme.TextSecondary}),
		ui.Text(summary, ui.Style{FG: theme.Accent}),
	)
})

var presets = []string{
	"Audit layout intrinsic cache hit rates",
	"Add OKLCH perceptual ramp to sparkline",
	"Write utils.Render harness for modal focus trap",
}

var InlineAgent = ui.Component0(func(c *ui.Ctx) ui.Node {
	theme := ui.Use(c, ui.ThemeContext)
	app := ui.UseApp(c)

	input, setInput := ui.UseState(c, presets[0])
	presetIdx, setPresetIdx := ui.UseState(c, 0)
	history, setHistory := ui.UseStateFunc(c, []chatTurn(nil))
	pending, startAsync := ui.UseAsyncTransition(c)

	turns, addOptimistic := ui.UseOptimistic(c, history, func(cur []chatTurn, draft string) []chatTurn {
		cp := make([]chatTurn, len(cur), len(cur)+1)
		copy(cp, cur)
		return append(cp, chatTurn{
			Prompt:     draft,
			Steps:      []turnStep{{Tool: "plan", Detail: "Analyzing AST & scheduling tool calls..."}},
			Optimistic: true,
		})
	})

	submit := func(prompt string) {
		if prompt == "" || pending {
			return
		}
		setInput("")
		startAsync(func(ctx context.Context) {
			addOptimistic(prompt)
			plan := []turnStep{
				{Tool: "read_file", Detail: "node.go, layout_flex.go"},
				{Tool: "go test", Detail: "go test -race ./... (42 passed)"},
				{Tool: "synthesize", Detail: "Formatting minimal patch summary"},
			}
			active := chatTurn{Prompt: prompt}
			for i := range plan {
				select {
				case <-time.After(220 * time.Millisecond):
				case <-ctx.Done():
					return
				}
				step := plan[i]
				step.Done = true
				active.Steps = append(append([]turnStep(nil), active.Steps...), step)
			}
			active.Answer = fmt.Sprintf("Completed %q with zero regressions.", prompt)
			setHistory(func(prev []chatTurn) []chatTurn {
				next := append([]chatTurn(nil), prev...)
				if len(next) >= 2 {
					next = next[len(next)-1:]
				}
				return append(next, active)
			})
		})
	}

	ui.UseKey(c, func(e *ui.KeyEvent) {
		switch {
		case e.Matches("ctrl+c"), e.Key == ui.KeyEscape:
			app.Quit()
		case e.Key == ui.KeyEnter:
			submit(input)
		case e.Key == ui.KeyTab:
			next := (presetIdx + 1) % len(presets)
			setPresetIdx(next)
			setInput(presets[next])
		case e.Key == ui.KeyBackspace:
			if len(input) > 0 {
				_, sz := utf8.DecodeLastRuneInString(input)
				setInput(input[:len(input)-sz])
			}
		case e.Key == ui.KeySpace:
			setInput(input + " ")
		case e.Key == ui.KeyRune && (e.Mod == ui.ModNone || e.Mod == ui.ModShift):
			setInput(input + string(e.Rune))
		}
	})

	var turnNodes []ui.Node
	for i, turn := range turns {
		var stepNodes []ui.Node
		for j, st := range turn.Steps {
			glyph, color := "⋯", theme.Warning
			if st.Done {
				glyph, color = "✓", theme.Success
			}
			stepNodes = append(stepNodes, ui.Row(ui.Props{Style: ui.Style{Gap: 1}},
				ui.Text("  "+glyph, ui.Style{FG: color}),
				ui.Text(st.Tool, ui.Style{FG: theme.Secondary, Attrs: ui.AttrBold}),
				ui.Text(st.Detail, ui.Style{FG: theme.TextMuted}),
			).Key(strconv.Itoa(j)))
		}
		if turn.Answer != "" {
			stepNodes = append(stepNodes, ui.Text("  → "+turn.Answer, ui.Style{FG: theme.TextPrimary}))
		}
		badge := ""
		if turn.Optimistic {
			badge = " (streaming...)"
		}
		turnNodes = append(turnNodes, ui.Col(ui.Props{},
			ui.Text("❯ "+turn.Prompt+badge, ui.Style{FG: theme.Accent, Attrs: ui.AttrBold}),
			ui.Col(ui.Props{}, stepNodes...),
		).Key(strconv.Itoa(i)))
	}

	status := "Ready · Enter run · Tab cycle preset · Esc exit"
	if pending {
		status = "Agent working · UI remains 100% responsive · Esc exit"
	}

	return ui.Col(ui.Props{
		Style: ui.Style{
			Border:      ui.BorderRounded,
			BorderColor: theme.BorderFocused,
			BorderTitle: " matrix inline-agent ",
			Padding:     ui.PadXY(2, 0),
			Gap:         0,
		},
	},
		ui.Suspense(ui.Text("Indexing repository...", ui.Style{FG: theme.TextMuted}), WorkspaceHeader()),
		ui.Col(ui.Props{}, turnNodes...),
		ui.Row(ui.Props{
			Style:  ui.Style{Gap: 1},
			Cursor: ui.CursorRequest{Active: true, X: 2 + ui.StringWidth(input), Y: 0, Shape: ui.CursorBar},
		},
			ui.Text("›", ui.Style{FG: theme.Accent, Attrs: ui.AttrBold}),
			ui.Text(input, ui.Style{FG: theme.TextPrimary}),
		),
		ui.Text(status, ui.Style{FG: theme.TextMuted, Attrs: ui.AttrDim}),
	)
})

func main() {
	if err := ui.Run(InlineAgent(), ui.WithInlineMode()); err != nil {
		log.Fatal(err)
	}
}
