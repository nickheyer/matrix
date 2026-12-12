// Command counter is a 30-line single-import Matrix quickstart application.
package main

import (
	"log"

	ui "github.com/nickheyer/matrix"
)

var Counter = ui.Component0(func(c *ui.Ctx) ui.Node {
	count, setCount := ui.UseState(c, 0)
	theme := ui.Use(c, ui.ThemeContext)
	app := ui.UseApp(c)

	ui.UseKey(c, func(e *ui.KeyEvent) {
		switch {
		case e.Matches("up"), e.Matches("k"):
			setCount(count + 1)
		case e.Matches("down"), e.Matches("j"):
			setCount(count - 1)
		case e.Matches("q"), e.Matches("ctrl+c"):
			app.Quit()
		}
	})

	return ui.Col(ui.Props{Style: ui.Style{
		Padding: ui.PadXY(2, 1),
		Gap:     1,
		Border:  ui.BorderRounded,
	}},
		ui.Textf(ui.Style{FG: theme.Accent, Attrs: ui.AttrBold}, "Count: %d", count),
		ui.Text("up/k +1   down/j -1   q quit", ui.Style{FG: theme.TextMuted}),
	)
})

func main() {
	if err := ui.Run(Counter(), ui.WithTitle("counter")); err != nil {
		log.Fatal(err)
	}
}
