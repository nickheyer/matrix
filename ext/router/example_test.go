package router_test

import (
	"fmt"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/router"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/matrixtest"
)

func Example() {
	hist := router.NewHistory("/")

	home := func(c *matrix.Ctx) matrix.Node {
		return matrix.Text("Home Screen")
	}
	user := func(c *matrix.Ctx) matrix.Node {
		params := router.UseParams(c)
		q := router.UseQuery(c)
		return matrix.Text(fmt.Sprintf("User %s (%s)", params.Get("id"), q.Default("tab", "overview")))
	}
	layout := func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			router.Breadcrumbs(router.BreadcrumbsProps{}),
			router.Outlet(c),
		)
	}

	app := func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.RouterProps{
			History: hist,
			Routes: []router.Route{
				{
					Path:      "/",
					Title:     "App",
					Component: layout,
					Children: []router.Route{
						{Path: "", Title: "Home", Component: home},
						{Path: "users/:id", Title: "Profile", Component: user},
					},
				},
			},
		})
	}

	h, err := matrixtest.New(app, 40, 4)
	if err != nil {
		panic(err)
	}
	defer h.Close()

	fmt.Println("initial:", h.Contains("Home Screen"))
	hist.Push("/users/42?tab=repos")
	h.Flush()
	fmt.Println("profile:", h.Contains("User 42 (repos)"))
	fmt.Println("title:", h.Terminal().Title())
	// Output:
	// initial: true
	// profile: true
	// title: Profile
}

func ExampleMatchPath() {
	m, ok := router.MatchPath("/docs/:section?/edit", "/docs/routing/edit")
	fmt.Println(ok, m.Params.Get("section"))
	// Output:
	// true routing
}
