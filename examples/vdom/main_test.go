package main

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
)

func TestVDOMExampleHydrates1MRows(t *testing.T) {
	var h *harness.Harness
	var err error
	h, err = harness.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.FC(DomApp, (*matrix.Engine)(nil))
	}, 120, 35)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.WaitFor(5*time.Second, func() bool { return h.Contains("1,000,000") && h.Contains("#0000001") }) {
		t.Fatalf("expected 1,000,000 rows hydrated:\n%s", h.ScreenText())
	}
}
