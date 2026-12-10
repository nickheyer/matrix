package main

import (
	"fmt"
	"math"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

const demoRowCount = 1_000_000

func dataView(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	tick, setTick := matrix.UseStateFunc(c, 0)
	selectedRow, setSelectedRow := matrix.UseState(c, 0)

	matrix.UseInterval(c, 250*time.Millisecond, func() {
		setTick(func(v int) int { return v + 1 })
	})

	seriesA := make([]float64, 48)
	seriesB := make([]float64, 48)
	for i := range seriesA {
		ph := float64(i+tick) * 0.25
		seriesA[i] = 52 + 28*math.Sin(ph) + 8*math.Cos(ph*0.4)
		seriesB[i] = 44 + 22*math.Cos(ph*0.7)
	}

	cols := []ui.Column{
		{Key: "id", Title: "Row ID", Width: style.Cells(10), Pin: ui.PinLeft},
		{Key: "service", Title: "Service", Width: style.Cells(16)},
		{Key: "region", Title: "Region", Width: style.Cells(12)},
		{Key: "latency", Title: "P99 Latency", FlexGrow: 1, Align: style.TextRight},
		{Key: "status", Title: "Status", Width: style.Cells(10)},
	}

	regions := []string{"us-west-2", "us-east-1", "eu-central-1", "ap-northeast-1"}
	services := []string{"fiber-reconciler", "diff-engine", "layout-grid", "kitty-store", "ssh-session"}

	logs := []string{
		fmt.Sprintf("[10:0%d:01] INFO  reconciler frame P50=210us P99=640us", tick%10),
		fmt.Sprintf("[10:0%d:02] TRACE kitty-store cache hits=99.4%%", tick%10),
		"[10:00:03] INFO  diff-engine synchronized update complete",
		"[10:00:04] WARN  spike detected on us-east-1 edge node",
	}

	topCharts := matrix.Row(
		matrix.HostProps{Style: style.Style{Height: style.Cells(10), Gap: 1, NoShrink: true}},
		ui.Panel(
			ui.PanelProps{Title: "2x4 Braille Telemetry", Style: style.Style{FlexGrow: 2, FlexBasis: style.Cells(0)}},
			ui.BrailleChart(ui.BrailleChartProps{
				Unit: "%",
				Series: []ui.BrailleSeries{
					{Label: "CPU", Data: seriesA, Color: th.Accent},
					{Label: "Mem", Data: seriesB, Color: th.Secondary},
				},
				Style: style.Style{FlexGrow: 1},
			}),
		),
		ui.Panel(
			ui.PanelProps{Title: "Throughput & Sub-Cell Bars", Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Gap: 1}},
			ui.Sparkline(ui.SparklineProps{Data: seriesA, Height: 2}),
			ui.BarChart([]ui.BarItem{
				{Label: "Diff", Value: seriesA[len(seriesA)-1], Color: th.Success},
				{Label: "Layt", Value: seriesB[len(seriesB)-1], Color: th.Info},
			}),
			ui.ProgressBar(ui.ProgressBarProps{Label: "Budget", Value: 0.72, ShowPercent: true}),
		),
	)

	bottomSplit := ui.SplitPane(ui.SplitPaneProps{
		Direction:    style.Column,
		InitialRatio: 0.68,
		First: ui.VirtualTable(ui.VirtualTableProps{
			Columns:   cols,
			RowCount:  demoRowCount,
			Selected:  selectedRow,
			Zebra:     true,
			AutoFocus: true,
			OnSelect:  setSelectedRow,
			CellValue: func(row int, colKey string) (string, style.Color, style.TextAttr) {
				switch colKey {
				case "id":
					return fmt.Sprintf("#%07d", row), th.TextMuted, style.AttrNone
				case "service":
					return services[row%len(services)], th.TextPrimary, style.AttrBold
				case "region":
					return regions[(row/3)%len(regions)], th.TextSecondary, style.AttrNone
				case "latency":
					return fmt.Sprintf("%.2f ms", 0.4+float64((row*17+tick)%400)/100.0), th.Accent, style.AttrNone
				case "status":
					if row%19 == 0 {
						return "WARN", th.Warning, style.AttrBold
					}
					return "HEALTHY", th.Success, style.AttrNone
				}
				return "", style.NoColor, style.AttrNone
			},
			Style: style.Style{FlexGrow: 1},
		}),
		Second: ui.LogView(ui.LogViewProps{
			Entries: func() []ui.LogEntry {
				out := make([]ui.LogEntry, len(logs))
				for i, line := range logs {
					out[i] = ui.LogEntry{
						Key:    fmt.Sprintf("log-%d", i),
						Prefix: "SYS",
						Text:   line,
					}
				}
				return out
			}(),
			Style: style.Style{FlexGrow: 1},
		}),
		Style: style.Style{FlexGrow: 1},
	})

	return matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1, Padding: style.Pad(1)}},
		topCharts,
		bottomSplit,
	)
}
