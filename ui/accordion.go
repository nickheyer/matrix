package ui

import (
	"fmt"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// AccordionItem defines one collapsible section inside an [Accordion].
type AccordionItem struct {
	ID          string
	Label       string
	Description string
	Disabled    bool
	Content     matrix.Node
}

// AccordionProps configures a single-open collapsible [Accordion] stack.
type AccordionProps struct {
	Items    []AccordionItem
	OpenID   string
	Divider  bool
	TestID   string
	Style    style.Style
	OnChange func(id string)
}

// Accordion renders a mutually exclusive collapsible stack of titled sections.
func Accordion(props AccordionProps) matrix.Node {
	return matrix.FC(accordionComponent, props)
}

func accordionComponent(c *matrix.Ctx, p AccordionProps) matrix.Node {
	th := matrix.UseTheme(c)
	prefix := "acc-" + matrix.UseID(c)
	openID, setOpenID := matrix.UseState(c, p.OpenID)
	prevProp := matrix.UseRef(c, p.OpenID)
	if p.OpenID != prevProp.Current {
		prevProp.Current = p.OpenID
		openID = p.OpenID
		setOpenID(p.OpenID)
	}

	toggle := func(id string) {
		next := id
		if openID == id {
			next = ""
		}
		setOpenID(next)
		if p.OnChange != nil {
			p.OnChange(next)
		}
	}

	rows := make([]matrix.Node, 0, len(p.Items)*2)
	for i, item := range p.Items {
		it := item
		isOpen := openID == it.ID && !it.Disabled
		if i > 0 {
			rows = append(rows, matrix.Keyed("sep-"+it.ID, Divider("")))
		}

		glyph := "▸"
		titleColor := th.TextPrimary
		if isOpen {
			glyph = "▾"
			titleColor = th.Accent
		}
		if it.Disabled {
			titleColor = th.TextMuted
		}

		headerLeft := []matrix.Node{
			matrix.Text(glyph, style.Style{FG: titleColor, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
			matrix.Text(it.Label, style.Style{FG: titleColor, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
		}
		if it.Description != "" {
			headerLeft = append(headerLeft, matrix.Text(" — "+it.Description, style.Style{FG: th.TextMuted, TextWrap: style.WrapTruncate}))
		}

		header := matrix.Row(
			matrix.HostProps{
				FocusID:   fmt.Sprintf("%s-%s", prefix, it.ID),
				Focusable: !it.Disabled,
				TestID:    subTestID(p.TestID, it.ID),
				Style: style.Style{
					Height:     style.Cells(1),
					Padding:    style.PadXY(1, 0),
					Gap:        1,
					AlignItems: style.AlignCenter,
					NoShrink:   true,
				},
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if !it.Disabled {
							toggle(it.ID)
						}
					},
					OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
						if !it.Disabled && (ev.Key == term.KeyEnter || ev.Key == term.KeySpace) {
							ev.StopPropagation()
							toggle(it.ID)
						}
					},
				},
			},
			headerLeft...,
		).WithKey("hdr-" + it.ID)
		rows = append(rows, header)

		if isOpen && it.Content != nil {
			if p.Divider {
				rows = append(rows, matrix.Keyed("inner-sep-"+it.ID, Divider("")))
			}
			rows = append(rows, matrix.Box(
				matrix.HostProps{
					Style: style.Style{
						Padding:  style.PadXY(2, 0),
						NoShrink: true,
					},
				},
				it.Content,
			).WithKey("body-"+it.ID))
		}
	}

	return matrix.Col(
		matrix.HostProps{
			TestID: p.TestID,
			Style: style.Style{
				Width:       style.Pct(100),
				BG:          th.Surface,
				Border:      th.BorderPreset,
				BorderColor: th.Border,
				NoShrink:    true,
			}.Merge(p.Style),
		},
		rows...,
	)
}
