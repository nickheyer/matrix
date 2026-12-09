package web_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/web"
)

type discardResponse struct{ header http.Header }

func (d *discardResponse) Header() http.Header         { return d.header }
func (d *discardResponse) Write(p []byte) (int, error) { return len(p), nil }
func (d *discardResponse) WriteHeader(int)             {}

// The host page depends on nothing but the configuration, so it is rendered once, when the
// handler is made, not for every request: serving it costs no more than serving the client
// script, which is stored ready to send.
func TestHostPageIsRenderedOnce(t *testing.T) {
	cfg := web.DefaultConfig()
	cfg.PageTitle = `Page <&> "title"`
	h, err := web.NewHandler(web.StaticHandler(func(*matrix.Ctx) matrix.Node { return matrix.Text("x") }), cfg)
	if err != nil {
		t.Fatal(err)
	}
	allocs := func(path string) float64 {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		w := &discardResponse{header: http.Header{}}
		return testing.AllocsPerRun(50, func() { h.ServeHTTP(w, req) })
	}
	page, script := allocs("/"), allocs("/assets/client.js")
	if page > script {
		t.Fatalf("serving the page allocates %.0f times, the client script %.0f: the page is rendered per request", page, script)
	}
}
