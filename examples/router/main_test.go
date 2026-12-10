package main

import (
	"testing"

	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/term"
)

func TestRouterExampleRoutesAndGuard(t *testing.T) {
	h, err := harness.New(App, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("Cluster Overview") {
		t.Fatalf("expected Overview route, got:\n%s", h.ScreenText())
	}
	h.Type("2")
	if !h.Contains("Edge Gateway") {
		t.Fatalf("expected Services route, got:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEnter) // -> /services/:id
	if !h.Contains("us-west-2") {
		t.Fatalf("expected Service Detail route, got:\n%s", h.ScreenText())
	}
}
