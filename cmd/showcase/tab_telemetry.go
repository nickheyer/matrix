package main

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/anim"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

type LogEntry struct {
	Time    string
	Level   string
	Service string
	Message string
}

type springGaugeProps struct {
	Label  string
	Target float64
}

// springGaugeComponent isolates 60Hz spring physics inside a tiny leaf fiber so animations
// never re-render parent charts, tables, or logs.
func springGaugeComponent(c *matrix.Ctx, p springGaugeProps) matrix.Node {
	smooth := matrix.UseSpring(c, p.Target, anim.SpringSmooth)
	return ui.ProgressBar(ui.ProgressBarProps{Label: p.Label, Value: smooth, ShowPercent: true})
}

type braillePanelProps struct {
	CPU  []float64
	MEM  []float64
	Tick int
}

// braillePanelComponent uses UseTheme directly inside Memo — Context propagation pierces
// Memo automatically on theme switches while bailing out in O(1) when Tick is unchanged!
func braillePanelComponent(c *matrix.Ctx, p braillePanelProps) matrix.Node {
	th := matrix.UseTheme(c)
	minY := 0.0
	maxY := 100.0
	return ui.Panel(
		ui.PanelProps{
			Title:    "Cluster Telemetry (2×4 Subpixel Braille)",
			Subtitle: fmt.Sprintf("sample #%5d", p.Tick),
			Style:    style.Style{FlexGrow: 2, FlexBasis: style.Cells(0), Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden},
		},
		ui.BrailleChart(ui.BrailleChartProps{
			MinY: &minY,
			MaxY: &maxY,
			Unit: "%",
			Series: []ui.BrailleSeries{
				{Label: "CPU", Data: p.CPU, Color: th.Accent},
				{Label: "MEM", Data: p.MEM, Color: th.Secondary},
			},
			Style: style.Style{FlexGrow: 1},
		}),
	)
}

func regionalBarsComponent(c *matrix.Ctx, _ struct{}) matrix.Node {
	th := matrix.UseTheme(c)
	return ui.BarChart([]ui.BarItem{
		{Label: "us-west", Value: 74.2, Color: th.Accent},
		{Label: "us-east", Value: 88.5, Color: th.Warning},
		{Label: "eu-cent", Value: 41.0, Color: th.Success},
		{Label: "ap-east", Value: 63.8, Color: th.Secondary},
	})
}

type logStreamPanelProps struct {
	Logs     []LogEntry
	LastTime string
}

func logStreamPanelComponent(c *matrix.Ctx, p logStreamPanelProps) matrix.Node {
	th := matrix.UseTheme(c)
	logs := p.Logs
	return ui.Panel(
		ui.PanelProps{
			Title:       "Live Coalesced Log Stream (UseStream)",
			Subtitle:    fmt.Sprintf("%3d buffered entries", len(logs)),
			HeaderRight: ui.Badge(ui.BadgeProps{Label: "ZERO-LAG", Variant: ui.VariantSuccess}),
			Style:       style.Style{FlexGrow: 1, Overflow: style.OverflowHidden},
		},
		ui.VirtualList(ui.VirtualListProps{
			ItemCount:  len(logs),
			Selected:   max(0, len(logs)-1),
			ShowScroll: true,
			Style:      style.Style{FlexGrow: 1},
			RenderRow: func(i int, _ bool) matrix.Node {
				entry := logs[len(logs)-1-i]
				lvlCol := th.Info
				switch entry.Level {
				case "WARN":
					lvlCol = th.Warning
				case "ERROR":
					lvlCol = th.Danger
				case "DEBUG":
					lvlCol = th.TextMuted
				}
				return matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1, Height: style.Cells(1), Padding: style.PadXY(1, 0)}},
					matrix.Text(entry.Time, style.Style{FG: th.TextMuted, Width: style.Cells(12), NoShrink: true}),
					matrix.Text(fmt.Sprintf("%-5s", entry.Level), style.Style{FG: lvlCol, Attrs: style.AttrBold, Width: style.Cells(6), NoShrink: true}),
					matrix.Text(fmt.Sprintf("%-13s", entry.Service), style.Style{FG: th.Accent, Width: style.Cells(14), NoShrink: true}),
					matrix.Text(entry.Message, style.Style{FG: th.TextPrimary, FlexGrow: 1, TextWrap: style.WrapTruncate}),
				)
			},
		}),
	)
}

// telemetryTabComponent isolates telemetry timers, log streaming, and memoized sub-panels
// so inactive tabs do zero background work and unchanged subtrees bail out in O(1).
func telemetryTabComponent(c *matrix.Ctx) matrix.Node {
	cpuSeries, setCPUSeries := matrix.UseStateFunc(c, initialWave(48, 36, 18, 0))
	memSeries, setMemSeries := matrix.UseStateFunc(c, initialWave(48, 58, 12, 1.5))
	tickCount, setTickCount := matrix.UseStateFunc(c, 0)
	targetLoad, setTargetLoad := matrix.UseState(c, 0.62)

	matrix.UseInterval(c, 150*time.Millisecond, func() {
		setTickCount(func(prev int) int {
			next := prev + 1
			t := float64(next) * 0.25
			nextCPU := 45 + 26*math.Sin(t) + 10*math.Cos(t*2.3)
			nextMem := 58 + 14*math.Cos(t*0.7) + 6*math.Sin(t*1.9)
			setCPUSeries(func(old []float64) []float64 { return appendWindow(old, nextCPU, 60) })
			setMemSeries(func(old []float64) []float64 { return appendWindow(old, nextMem, 60) })
			if next%12 == 0 {
				setTargetLoad(0.25 + 0.65*(0.5+0.5*math.Sin(t*0.8)))
			}
			return next
		})
	})

	logCh := matrix.UseMemo(c, func() chan []LogEntry {
		return make(chan []LogEntry, 32)
	}, matrix.OnMount)

	matrix.UseEffect(c, func() matrix.Cleanup {
		ctx, cancel := context.WithCancel(context.Background())
		services := c.Services()
		run := func(runCtx context.Context) {
			rng := rand.New(rand.NewSource(time.Now().UnixNano()))
			levels := []string{"INFO", "INFO", "INFO", "DEBUG", "WARN", "ERROR"}
			svcs := []string{"api-gateway", "fiber-worker", "ledger-core", "cache-mesh", "auth-edge"}
			msgs := []string{
				"reconciled batch of 4,096 virtual nodes in 310µs",
				"DEC 2026 synchronized frame flushed (diff ratio 1.8%)",
				"concurrent TransitionLane yielded to SyncLane key input",
				"connection pool healthy: 128/128 active streams",
				"latency spike detected on replica us-east-1b (p99=42ms)",
				"cache shard rebalanced cleanly with zero frame drops",
			}
			ring := make([]LogEntry, 0, 200)
			ticker := time.NewTicker(120 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-runCtx.Done():
					return
				case now := <-ticker.C:
					entry := LogEntry{
						Time:    now.Format("15:04:05.000"),
						Level:   levels[rng.Intn(len(levels))],
						Service: svcs[rng.Intn(len(svcs))],
						Message: msgs[rng.Intn(len(msgs))],
					}
					ring = append(ring, entry)
					if len(ring) > 200 {
						ring = ring[len(ring)-200:]
					}
					snap := make([]LogEntry, len(ring))
					copy(snap, ring)
					select {
					case logCh <- snap:
					default:
					}
				}
			}
		}
		if services != nil {
			services.SpawnWorker(ctx, run)
		} else {
			go run(ctx)
		}
		return func() { cancel() }
	}, matrix.OnMount)

	logs, _ := matrix.UseStream(c, (<-chan []LogEntry)(logCh), matrix.OnMount)
	lastLogTime := ""
	if len(logs) > 0 {
		lastLogTime = logs[len(logs)-1].Time
	}

	return matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1, Overflow: style.OverflowHidden}},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(12), Gap: 1, NoShrink: true}},
			matrix.Memo(braillePanelComponent, braillePanelProps{
				CPU:  cpuSeries,
				MEM:  memSeries,
				Tick: tickCount,
			}, func(a, b braillePanelProps) bool {
				return a.Tick == b.Tick
			}),
			ui.Panel(
				ui.PanelProps{
					Title: "Regional Load & Spring Gauge",
					Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Padding: style.PadXY(1, 1), Gap: 1, Overflow: style.OverflowHidden},
				},
				matrix.FC(springGaugeComponent, springGaugeProps{Label: "Spring", Target: targetLoad}),
				matrix.Memo(regionalBarsComponent, struct{}{}, nil),
			),
		),
		matrix.Memo(logStreamPanelComponent, logStreamPanelProps{
			Logs:     logs,
			LastTime: lastLogTime,
		}, func(a, b logStreamPanelProps) bool {
			return len(a.Logs) == len(b.Logs) && a.LastTime == b.LastTime
		}),
	)
}

func initialWave(n int, base, amp, phase float64) []float64 {
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		t := float64(i)*0.25 + phase
		out[i] = base + amp*math.Sin(t)
	}
	return out
}

func appendWindow(s []float64, v float64, maxLen int) []float64 {
	out := make([]float64, 0, min(len(s)+1, maxLen))
	if len(s) >= maxLen {
		out = append(out, s[len(s)-maxLen+1:]...)
	} else {
		out = append(out, s...)
	}
	return append(out, v)
}
