package ui

import (
	"fmt"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// KeyValueItem represents one row in a [KeyValueList].
type KeyValueItem struct {
	Key   string
	Value string
	KeyFG style.Color
	FG    style.Color
}

// KeyValueListProps configures an aligned two-column key/value metadata list.
type KeyValueListProps struct {
	Items    []KeyValueItem
	KeyWidth int // <= 0 auto-sizes to the widest key (capped at 20 cells)
	Gap      int // <= 0 defaults to 1 cell
	TestID   string
	Style    style.Style
}

// KeyValueList renders a compact aligned list of key/value pairs.
func KeyValueList(props KeyValueListProps) matrix.Node {
	return matrix.FC(keyValueListComponent, props)
}

func keyValueListComponent(c *matrix.Ctx, p KeyValueListProps) matrix.Node {
	th := matrix.UseTheme(c)
	keyW := p.KeyWidth
	if keyW <= 0 {
		for _, item := range p.Items {
			if w := utf8.RuneCountInString(item.Key); w > keyW {
				keyW = w
			}
		}
		keyW = min(20, max(1, keyW))
	}
	gap := p.Gap
	if gap <= 0 {
		gap = 1
	}

	rows := make([]matrix.Node, 0, len(p.Items))
	for i, item := range p.Items {
		kfg := item.KeyFG
		if !kfg.IsSet() {
			kfg = th.TextMuted
		}
		vfg := item.FG
		if !vfg.IsSet() {
			vfg = th.TextPrimary
		}
		rows = append(rows, matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), Gap: gap, NoShrink: true}},
			matrix.Text(item.Key, style.Style{FG: kfg, Width: style.Cells(keyW), NoShrink: true, TextWrap: style.WrapNone}),
			matrix.Text(item.Value, style.Style{FG: vfg, FlexGrow: 1, TextWrap: style.WrapTruncate}),
		).WithKey(fmt.Sprintf("kv-%d-%s", i, item.Key)))
	}
	return matrix.Col(matrix.HostProps{TestID: p.TestID, Style: p.Style}, rows...)
}
