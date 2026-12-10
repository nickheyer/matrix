package neo_test

import (
	"fmt"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/matrixtest"
)

func ExampleDefaultLightPalette() {
	pal := neo.DefaultLightPalette()
	fmt.Printf("mode=%s bgL=%.2f lightShadowL=%.2f darkShadowL=%.2f\n",
		pal.Mode, pal.BG.L, pal.ShadowLight.L, pal.ShadowDark.L)
	// Output:
	// mode=light bgL=0.93 lightShadowL=0.99 darkShadowL=0.84
}

func ExampleThemeProvider() {
	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.Card(
				neo.CardProps{Title: "Morphonic", Elevation: 3, Style: style.Style{Width: style.Cells(24)}},
				matrix.Text("Hello Neo"),
			),
		)
	}

	h, err := matrixtest.New(app, 30, 8)
	if err != nil {
		panic(err)
	}
	defer h.Close()

	fmt.Println("has title:", h.Contains("Morphonic"))
	fmt.Println("has body:", h.Contains("Hello Neo"))
	// Output:
	// has title: true
	// has body: true
}
