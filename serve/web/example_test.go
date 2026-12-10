package web_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/serve/web"
)

func ExampleNewHandler() {
	app := func(c *matrix.Ctx) matrix.Node {
		sess := web.UseSession(c)
		user := "guest"
		if sess != nil && sess.Query.Get("user") != "" {
			user = sess.Query.Get("user")
		}
		return matrix.Text("Hello, " + user)
	}

	cfg := web.DefaultConfig()
	cfg.PageTitle = "Matrix Dashboard"
	cfg.WSPath = "/ws"

	h, err := web.NewHandler(web.StaticHandler(app), cfg)
	if err != nil {
		panic(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	fmt.Println(rec.Code, strings.Contains(rec.Body.String(), "<title>Matrix Dashboard</title>"))
	// Output:
	// 200 true
}

func ExampleNewServer() {
	app := func(_ *matrix.Ctx) matrix.Node {
		return matrix.Text("Matrix Web App")
	}

	cfg := web.DefaultConfig()
	cfg.Addr = "127.0.0.1:0"
	cfg.MaxSessions = 16

	srv, err := web.NewServer(web.StaticHandler(app), cfg)
	if err != nil {
		panic(err)
	}
	fmt.Println(srv.ActiveSessions(), srv.Addr())
	// Output:
	// 0 127.0.0.1:0
}
