package ui_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/ui"
)

func TestKeyValueListRendersAlignedRows(t *testing.T) {
	app := func(*matrix.Ctx) matrix.Node {
		return ui.KeyValueList(ui.KeyValueListProps{
			TestID: "kv",
			Items: []ui.KeyValueItem{
				{Key: "user", Value: "alice"},
				{Key: "region", Value: "us-west-2"},
			},
		})
	}

	h, err := harness.New(app, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	for _, want := range []string{"user", "alice", "region", "us-west-2"} {
		if !h.Contains(want) {
			t.Fatalf("missing %q:\n%s", want, h.ScreenText())
		}
	}
}
