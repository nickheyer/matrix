// Command workbench is a CSS Grid + Flexbox DevOps observability dashboard showcasing
// draggable split panes, sticky scroll headers, OKLCH telemetry ramps, Portal modals
// with FocusTrap, and live theme switching.
package main

import (
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	ui "github.com/nickheyer/matrix"
)

type serviceInfo struct {
	Name    string
	Region  string
	RPS     int
	Latency int
	Load    float64
}

var baseServices = []serviceInfo{
	{Name: "edge-gateway", Region: "us-east", RPS: 14820, Latency: 4, Load: 0.34},
	{Name: "auth-reconciler", Region: "us-west", RPS: 6210, Latency: 9, Load: 0.51},
	{Name: "vector-indexer", Region: "eu-central", RPS: 3190, Latency: 27, Load: 0.82},
	{Name: "billing-ledger", Region: "us-east", RPS: 940, Latency: 12, Load: 0.22},
	{Name: "telemetry-sink", Region: "ap-south", RPS: 22400, Latency: 6, Load: 0.67},
}

var palettes = []*ui.Theme{
	&ui.TokyoNight,
	&ui.CatppuccinMocha,
	&ui.RosePine,
	&ui.Nord,
	&ui.MatrixNeon,
	&ui.GitHubLight,
}

var sparkBars = []rune("▁▂▃▄▅▆▇█")

var Workbench = ui.Component0(func(c *ui.Ctx) ui.Node {
	theme := ui.Use(c, ui.ThemeContext)
	app := ui.UseApp(c)
	ws := ui.UseWindowSize(c)

	selected, setSelected := ui.UseState(c, 0)
	sidebarW, setSidebarW := ui.UseState(c, 28)
	dragging, setDragging := ui.UseState(c, false)
	scrollY, setScrollY := ui.UseState(c, 0)
	tick, setTick := ui.UseState(c, 0)
	themeIdx, setThemeIdx := ui.UseState(c, 0)
	modalOpen, setModalOpen := ui.UseState(c, false)
	query, setQuery := ui.UseState(c, "")

	scrollRef := ui.UseRef[*ui.HostNode](c, nil)

	ui.UseInterval(c, 250*time.Millisecond, func() {
		setTick(tick + 1)
	})

	cycleTheme := func() {
		next := (themeIdx + 1) % len(palettes)
		setThemeIdx(next)
		app.SetTheme(palettes[next])
	}

	clampScroll := func(next int) {
		maxY := 24
		if scrollRef.Current != nil {
			maxY = scrollRef.Current.MaxScrollY()
		}
		setScrollY(max(0, min(maxY, next)))
	}

	ui.UseKey(c, func(e *ui.KeyEvent) {
		if modalOpen {
			switch {
			case e.Key == ui.KeyEscape, e.Matches("ctrl+k"):
				setModalOpen(false)
			case e.Key == ui.KeyEnter:
				for i, sv := range baseServices {
					if query == "" || strings.Contains(strings.ToLower(sv.Name), strings.ToLower(query)) {
						setSelected(i)
						break
					}
				}
				setModalOpen(false)
			case e.Key == ui.KeyBackspace:
				if len(query) > 0 {
					_, sz := utf8.DecodeLastRuneInString(query)
					setQuery(query[:len(query)-sz])
				}
			case e.Key == ui.KeyRune && (e.Mod == ui.ModNone || e.Mod == ui.ModShift):
				setQuery(query + string(e.Rune))
			}
			return
		}
		switch {
		case e.Matches("q"), e.Matches("ctrl+c"):
			app.Quit()
		case e.Matches("ctrl+k"), e.Matches("/"):
			setQuery("")
			setModalOpen(true)
		case e.Matches("t"):
			cycleTheme()
		case e.Key == ui.KeyUp:
			setSelected((selected - 1 + len(baseServices)) % len(baseServices))
		case e.Key == ui.KeyDown:
			setSelected((selected + 1) % len(baseServices))
		case e.Matches("j"):
			clampScroll(scrollY + 1)
		case e.Matches("k"):
			clampScroll(scrollY - 1)
		case e.Key == ui.KeyPageDown:
			clampScroll(scrollY + 6)
		case e.Key == ui.KeyPageUp:
			clampScroll(scrollY - 6)
		}
	})

	// Build service list cards.
	var serviceNodes []ui.Node
	for i, sv := range baseServices {
		wave := 0.08 * math.Sin(float64(tick)*0.4+float64(i))
		load := max(0.05, min(0.99, sv.Load+wave))
		loadColor := theme.Success.LerpOKLCH(theme.Danger, load)
		rowBG := ui.NoColor
		if i == selected {
			rowBG = theme.SurfaceHover
		}
		idx := i
		serviceNodes = append(serviceNodes, ui.Row(ui.Props{
			ID:        fmt.Sprintf("svc-%d", i),
			Focusable: true,
			OnClick:   func(*ui.MouseEvent) { setSelected(idx) },
			Style: ui.Style{
				JustifyContent: ui.JustifySpaceBetween,
				Padding:        ui.PadXY(1, 0),
				BG:             rowBG,
				MouseShape:     ui.MouseShapePointer,
			},
		},
			ui.Text(sv.Name, ui.Style{FG: theme.TextPrimary, Attrs: ui.AttrBold}),
			ui.Textf(ui.Style{FG: loadColor}, "%2.0f%%", load*100),
		).Key(sv.Name))
	}

	active := baseServices[selected]
	var spark strings.Builder
	for x := 0; x < 32; x++ {
		v := 0.5 + 0.45*math.Sin(float64(tick+x)*0.35+float64(selected))
		idx := max(0, min(len(sparkBars)-1, int(v*float64(len(sparkBars)))))
		spark.WriteRune(sparkBars[idx])
	}

	// Build scrollable log table with a sticky header row.
	logChildren := []ui.Node{
		ui.Row(ui.Props{
			Style: ui.Style{
				Position:       ui.PositionSticky,
				Top:            ui.Int(0),
				ZIndex:         2,
				BG:             theme.SurfaceElevated,
				Padding:        ui.PadXY(1, 0),
				JustifyContent: ui.JustifySpaceBetween,
			},
		},
			ui.Text("SEQ   EVENT STREAM ("+active.Name+")", ui.Style{FG: theme.Accent, Attrs: ui.AttrBold}),
			ui.Textf(ui.Style{FG: theme.TextMuted}, "scroll=%d", scrollY),
		).Key("sticky-hdr"),
	}
	for row := 0; row < 36; row++ {
		ms := active.Latency + ((row*7 + tick) % 19)
		sevColor := theme.Success
		sev := "OK  "
		if ms > 28 {
			sevColor = theme.Warning
			sev = "SLOW"
		}
		logChildren = append(logChildren, ui.Row(ui.Props{
			Style: ui.Style{Padding: ui.PadXY(1, 0), Gap: 2},
		},
			ui.Textf(ui.Style{FG: theme.TextMuted}, "#%03d", row+1),
			ui.Text(sev, ui.Style{FG: sevColor, Attrs: ui.AttrBold}),
			ui.Textf(ui.Style{FG: theme.TextPrimary, TextWrap: ui.WrapTruncate},
				"region=%s trace_id=%04x-%02d p99=%dms rps=%d",
				active.Region, (selected+1)*0x1a3+row, tick%99, ms, active.RPS+(row*13)%120),
		).Key(strconv.Itoa(row)))
	}

	var modalNode ui.Node
	if modalOpen {
		var matches []ui.Node
		for i, sv := range baseServices {
			if query != "" && !strings.Contains(strings.ToLower(sv.Name), strings.ToLower(query)) {
				continue
			}
			idx := i
			matches = append(matches, ui.Row(ui.Props{
				ID:        fmt.Sprintf("cmd-%d", i),
				Focusable: true,
				OnClick: func(*ui.MouseEvent) {
					setSelected(idx)
					setModalOpen(false)
				},
				Style: ui.Style{
					JustifyContent: ui.JustifySpaceBetween,
					Padding:        ui.PadXY(1, 0),
					MouseShape:     ui.MouseShapePointer,
				},
			},
				ui.Text(sv.Name, ui.Style{FG: theme.TextPrimary}),
				ui.Text(sv.Region, ui.Style{FG: theme.TextMuted}),
			).Key(sv.Name))
		}
		cardW := min(50, max(28, ws.W-8))
		modalNode = ui.Portal(ui.PortalProps{ZIndex: 100, FocusTrap: true},
			ui.Box(ui.Props{
				OnClick: func(*ui.MouseEvent) { setModalOpen(false) },
				Style: ui.Style{
					Position: ui.PositionAbsolute,
					Left:     ui.Int(0),
					Top:      ui.Int(0),
					Width:    ui.Cells(ws.W),
					Height:   ui.Cells(ws.H),
					BG:       ui.RGBA(0, 0, 0, 130),
				},
			}),
			ui.Col(ui.Props{
				Style: ui.Style{
					Position:    ui.PositionAbsolute,
					Left:        ui.Int(max(2, (ws.W-cardW)/2)),
					Top:         ui.Int(max(2, ws.H/5)),
					Width:       ui.Cells(cardW),
					BG:          theme.SurfaceOverlay,
					Border:      ui.BorderRounded,
					BorderColor: theme.BorderFocused,
					BorderTitle: " Jump to Service (Esc close) ",
					Padding:     ui.PadXY(2, 1),
					Gap:         1,
					Shadow:      true,
					Layer:       true,
				},
			},
				ui.Text("Filter: "+query+"▌", ui.Style{FG: theme.Accent, Attrs: ui.AttrBold}),
				ui.Col(ui.Props{}, matches...),
			),
		)
	}

	dividerColor := theme.BorderSubtle
	if dragging {
		dividerColor = theme.Accent
	}

	return ui.Grid(ui.Props{
		Style: ui.Style{
			Width:               ui.Cells(ws.W),
			Height:              ui.Cells(ws.H),
			BG:                  theme.Canvas,
			GridTemplateRows:    ui.Tracks(ui.TrackCells(3), ui.Fr(1), ui.TrackCells(1)),
			GridTemplateColumns: ui.Tracks(ui.TrackCells(sidebarW), ui.TrackCells(1), ui.Fr(1)),
		},
	},
		// Header spanning all 3 columns
		ui.Row(ui.Props{
			Style: ui.Style{
				ColSpan:        3,
				BG:             theme.SurfaceElevated,
				Border:         ui.BorderSingle,
				BorderColor:    theme.Border,
				Padding:        ui.PadXY(2, 0),
				AlignItems:     ui.AlignCenter,
				JustifyContent: ui.JustifySpaceBetween,
			},
		},
			ui.Text("MATRIX WORKBENCH", ui.Style{
				GradientFrom: theme.GradientStart,
				GradientTo:   theme.GradientEnd,
				Attrs:        ui.AttrBold,
			}),
			ui.Textf(ui.Style{FG: theme.TextSecondary}, "Theme: %s (t)  ·  Palette: Ctrl+K", theme.Name),
		),

		// Left Sidebar
		ui.Col(ui.Props{
			Style: ui.Style{
				BG:          theme.Surface,
				Border:      ui.BorderRounded,
				BorderColor: theme.Border,
				BorderTitle: " Services ",
				Padding:     ui.PadXY(1, 0),
			},
		}, serviceNodes...),

		// Draggable Split Divider (pointer-captured automatically during drag)
		ui.Box(ui.Props{
			OnMouseDown: func(*ui.MouseEvent) { setDragging(true) },
			OnMouseUp:   func(*ui.MouseEvent) { setDragging(false) },
			OnMouseMove: func(ev *ui.MouseEvent) {
				if ev.Action == ui.MouseDrag {
					setSidebarW(max(18, min(ws.W-26, ev.X)))
				}
			},
			Style: ui.Style{
				BG:         dividerColor,
				MouseShape: ui.MouseShapeResizeEW,
			},
		}),

		// Main Telemetry + Sticky Log Stream
		ui.Col(ui.Props{Style: ui.Style{Gap: 1}},
			ui.Row(ui.Props{
				Style: ui.Style{
					Height:         ui.Cells(4),
					BG:             theme.Surface,
					Border:         ui.BorderRounded,
					BorderColor:    theme.Border,
					BorderTitle:    " Live Telemetry ",
					Padding:        ui.PadXY(2, 0),
					AlignItems:     ui.AlignCenter,
					JustifyContent: ui.JustifySpaceBetween,
				},
			},
				ui.Textf(ui.Style{FG: theme.TextPrimary, Attrs: ui.AttrBold},
					"%s (%s) · %d req/s · p99 %dms", active.Name, active.Region, active.RPS, active.Latency),
				ui.Text(spark.String(), ui.Style{FG: theme.Accent}),
			),
			ui.Col(ui.Props{
				Ref:     scrollRef,
				ScrollY: scrollY,
				OnWheel: func(ev *ui.MouseEvent) {
					if ev.Action == ui.MouseWheelUp {
						clampScroll(scrollY - 2)
					} else if ev.Action == ui.MouseWheelDown {
						clampScroll(scrollY + 2)
					}
				},
				Style: ui.Style{
					FlexGrow:    1,
					Overflow:    ui.OverflowScroll,
					BG:          theme.Surface,
					Border:      ui.BorderRounded,
					BorderColor: theme.Border,
				},
			}, logChildren...),
		),

		// Footer spanning all 3 columns
		ui.Row(ui.Props{
			Style: ui.Style{
				ColSpan:        3,
				BG:             theme.SurfaceElevated,
				Padding:        ui.PadXY(2, 0),
				JustifyContent: ui.JustifySpaceBetween,
			},
		},
			ui.Text("↑/↓ service  ·  j/k/wheel scroll logs  ·  drag divider  ·  / or Ctrl+K search", ui.Style{FG: theme.TextMuted}),
			ui.Text("t theme  ·  q quit", ui.Style{FG: theme.TextSecondary}),
		),
		modalNode,
	)
})

func main() {
	if err := ui.Run(
		Workbench(),
		ui.WithTitle("Matrix Workbench"),
		ui.WithAutoTheme(&ui.TokyoNight, &ui.GitHubLight),
		ui.WithSpatialNavigation(),
	); err != nil {
		log.Fatal(err)
	}
}
