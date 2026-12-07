package main

import (
	"context"
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/runtime"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

type queryResult struct {
	indices  []int
	duration time.Duration
	query    string
	sortKey  string
	sortDesc bool
}

const (
	minMutRate         = 100.0
	maxMutRate         = 50_000.0
	rateSweepPeriodSec = 24.0
	rateSweepMin       = 0.12
	rateSweepMax       = 0.95
)

func normToRate(norm float64) int {
	norm = clamp01(norm)
	if norm <= 0.001 {
		return 0
	}
	return int(math.Round(minMutRate * math.Pow(maxMutRate/minMutRate, norm)))
}

func normToRows(norm float64, maxRows int) int {
	if maxRows <= 1 {
		return 1
	}
	norm = clamp01(norm)
	if norm <= 0 {
		return 1
	}
	if norm >= 1 {
		return maxRows
	}
	return max(1, min(maxRows, int(math.Round(math.Pow(float64(maxRows), norm)))))
}

func rowsToNorm(rows, maxRows int) float64 {
	if maxRows <= 1 || rows <= 1 {
		return 0
	}
	if rows >= maxRows {
		return 1
	}
	return clamp01(math.Log(float64(rows)) / math.Log(float64(maxRows)))
}

type sortPreset struct {
	key  string
	desc bool
}

var sortCycle = []sortPreset{
	{key: "id", desc: false},
	{key: "cpu", desc: true},
	{key: "lat", desc: true},
	{key: "req", desc: true},
}

func main() {
	var eng *matrix.Engine
	var err error
	eng, err = matrix.NewEngineWith(
		func(_ *matrix.Ctx) matrix.Node {
			return matrix.FC(DomApp, eng)
		},
		matrix.WithTitle("Matrix VDOM — 1,000,000 Live Rows"),
		matrix.WithTheme(&style.TokyoNight),
		devtools.Option(),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "matrix init error: %v\n", err)
		os.Exit(1)
	}
	if err := eng.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "matrix run error: %v\n", err)
		os.Exit(1)
	}
}

// DomApp renders the 1,000,000-row lock-free VDOM benchmark & telemetry monitor.
func DomApp(c *matrix.Ctx, eng *matrix.Engine) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	svc := c.Services()

	// Hydrate 1,000,000 rows off the UI thread so frame #1 has zero blocking.
	dataAsync := matrix.UseAsync(c, func(_ context.Context) (*dataset, error) {
		return newDataset(totalRows), nil
	}, matrix.OnMount)
	ds := dataAsync.Data

	searchQuery, setSearchQuery := matrix.UseState(c, "")
	deferredQuery := matrix.UseDeferredValue(c, searchQuery)
	sortKey, setSortKey := matrix.UseState(c, "id")
	sortDesc, setSortDesc := matrix.UseState(c, false)
	selectedRow, setSelectedRow := matrix.UseState(c, 0)
	rateNorm, setRateNorm := matrix.UseState(c, 0.50)
	autoRate, setAutoRate := matrix.UseState(c, true)
	visibleRows, setVisibleRows := matrix.UseState(c, 24)
	rowsManual, setRowsManual := matrix.UseState(c, false)
	manualRows, setManualRows := matrix.UseState(c, 24)
	mutMode, setMutMode := matrix.UseState(c, mutateTop)
	_, setMutEpoch := matrix.UseStateFunc(c, uint8(1))

	lastResultRef := matrix.UseRef[*queryResult](c, nil)
	epochRef := matrix.UseRef[uint8](c, 1)
	rateNormRef := matrix.UseRef(c, 0.50)
	rateNormRef.Current = rateNorm
	autoRateRef := matrix.UseRef(c, true)
	autoRateRef.Current = autoRate
	ratePhaseRef := matrix.UseRef(c, math.Pi/2)
	mutCarryRef := matrix.UseRef(c, 0.0)
	visibleRowsRef := matrix.UseRef(c, 24)
	targetRowsRef := matrix.UseRef(c, 24)
	modeRef := matrix.UseRef(c, mutateTop)
	modeRef.Current = mutMode

	queryAsync := matrix.UseAsync(c, func(ctx context.Context) (*queryResult, error) {
		if ds == nil {
			return nil, nil
		}
		idxs, dur, err := ds.queryAndSort(ctx, deferredQuery, sortKey, sortDesc)
		if err != nil {
			return nil, err
		}
		return &queryResult{
			indices:  idxs,
			duration: dur,
			query:    deferredQuery,
			sortKey:  sortKey,
			sortDesc: sortDesc,
		}, nil
	}, ds != nil, deferredQuery, sortKey, sortDesc)

	if queryAsync.Data != nil {
		lastResultRef.Current = queryAsync.Data
	}
	activeRes := queryAsync.Data
	if activeRes == nil {
		activeRes = lastResultRef.Current
	}

	var visibleIdxs []int
	var queryDur time.Duration
	if activeRes != nil {
		visibleIdxs = activeRes.indices
		queryDur = activeRes.duration
	}
	visibleIdxsRef := matrix.UseRef[[]int](c, nil)
	visibleIdxsRef.Current = visibleIdxs

	rowCount := 0
	if ds != nil {
		rowCount = ds.len()
		if visibleIdxs != nil {
			rowCount = len(visibleIdxs)
		}
	}
	if selectedRow >= rowCount && rowCount > 0 {
		selectedRow = rowCount - 1
	}

	maxTargetRows := max(1, rowCount)
	targetRows := visibleRows
	if rowsManual {
		targetRows = manualRows
	}
	targetRows = max(1, min(maxTargetRows, targetRows))
	targetRowsRef.Current = targetRows
	rowsNorm := rowsToNorm(targetRows, maxTargetRows)
	mutsPerSec := normToRate(rateNorm)

	tickInterval := 33 * time.Millisecond
	if ds == nil {
		tickInterval = 0
	}
	matrix.UseInterval(c, tickInterval, func() {
		if ds == nil {
			return
		}
		if autoRateRef.Current {
			ratePhaseRef.Current += 2 * math.Pi * 0.033 / rateSweepPeriodSec
			if ratePhaseRef.Current >= 2*math.Pi {
				ratePhaseRef.Current -= 2 * math.Pi
			}
			wave := 0.5 - 0.5*math.Cos(ratePhaseRef.Current)
			nextNorm := rateSweepMin + wave*(rateSweepMax-rateSweepMin)
			rateNormRef.Current = nextNorm
			setRateNorm(nextNorm)
		}
		rate := normToRate(rateNormRef.Current)
		if rate <= 0 {
			mutCarryRef.Current = 0
			return
		}
		mutCarryRef.Current += float64(rate) * 0.033
		batch := int(mutCarryRef.Current)
		mutCarryRef.Current -= float64(batch)
		if batch <= 0 {
			return
		}
		nextEp := epochRef.Current + 1
		if nextEp == 0 {
			nextEp = 1
		}
		epochRef.Current = nextEp
		ds.mutateBatch(batch, targetRowsRef.Current, modeRef.Current, visibleIdxsRef.Current, nextEp)
		setMutEpoch(func(uint8) uint8 { return nextEp })
	})

	activeFocus := ""
	if svc != nil {
		activeFocus = svc.ActiveFocusID()
	}

	notSearching := func(ctx keymap.EvalContext) bool {
		return ctx.FocusID != "dom-search"
	}

	cycleSort := func() {
		nextIdx := 1
		for i, sp := range sortCycle {
			if sp.key == sortKey && sp.desc == sortDesc {
				nextIdx = (i + 1) % len(sortCycle)
				break
			}
		}
		setSortKey(sortCycle[nextIdx].key)
		setSortDesc(sortCycle[nextIdx].desc)
		setSelectedRow(0)
	}

	reg := keymap.MustNewStrict(
		keymap.Binding{
			ID:         "search",
			Keys:       []string{"/"},
			Category:   "Query",
			Title:      "Filter 1M Rows",
			ShortLabel: "Filter",
			Priority:   95,
			When:       notSearching,
			Run: func() {
				if svc != nil {
					svc.SetFocus("dom-search")
				}
			},
		},
		keymap.Binding{
			ID:            "unfocus-search",
			Keys:          []string{"escape"},
			Category:      "Query",
			Title:         "Back to Table",
			HideFromHints: true,
			Priority:      94,
			When: func(ctx keymap.EvalContext) bool {
				return ctx.FocusID == "dom-search"
			},
			Run: func() {
				if svc != nil {
					svc.SetFocus("dom-table")
				}
			},
		},
		keymap.Binding{
			ID:         "sort",
			Keys:       []string{"s"},
			Category:   "Query",
			Title:      "Cycle Sort Column",
			ShortLabel: "Sort",
			Priority:   85,
			When:       notSearching,
			Run:        cycleSort,
		},
		keymap.Binding{
			ID:         "top",
			Keys:       []string{"g"},
			Category:   "Navigate",
			Title:      "Jump to Row #1",
			ShortLabel: "Top",
			Priority:   70,
			When:       notSearching,
			Run:        func() { setSelectedRow(0) },
		},
		keymap.Binding{
			ID:         "bottom",
			Keys:       []string{"G"},
			Category:   "Navigate",
			Title:      "Jump to Last Row",
			ShortLabel: "Row 1M",
			Priority:   65,
			When:       notSearching,
			Run: func() {
				if rowCount > 0 {
					setSelectedRow(rowCount - 1)
				}
			},
		},
		keymap.Binding{
			ID:         "devtools",
			Keys:       []string{"d"},
			Category:   "Inspect",
			Title:      "Toggle Fiber DevTools",
			ShortLabel: "DevTools",
			Priority:   55,
			When:       notSearching,
			Run:        app.ToggleDevTools,
		},
		keymap.Binding{
			ID:         "quit",
			Keys:       []string{"ctrl+q"},
			Category:   "App",
			Title:      "Quit",
			ShortLabel: "Quit",
			Priority:   10,
			Run:        app.Quit,
		},
	)
	km := keymap.UseKeymap(c, reg, keymap.WithContextData(activeFocus))

	// Live engine telemetry from runtime.Metrics.
	var metrics runtime.MetricsSnapshot
	if eng != nil {
		metrics = eng.MetricsSnapshot()
	}
	lf := metrics.LastFrame
	diffPct := 0.0
	if lf.TotalCells > 0 {
		diffPct = float64(lf.CellsChanged) * 100.0 / float64(lf.TotalCells)
	}
	cachePct := 0.0
	if lf.LayoutVisited+lf.LayoutSkipped > 0 {
		cachePct = float64(lf.LayoutSkipped) * 100.0 / float64(lf.LayoutVisited+lf.LayoutSkipped)
	}
	budgetFrac := float64(metrics.P50FrameTime.Microseconds()) / 16667.0
	if budgetFrac > 1.0 {
		budgetFrac = 1.0
	}

	ftSeries := make([]float64, 0, max(2, len(metrics.History)))
	peakUS := 0.0
	for _, s := range metrics.History {
		us := float64(s.Total.Microseconds())
		if us > peakUS {
			peakUS = us
		}
		ftSeries = append(ftSeries, us)
	}
	if len(ftSeries) < 2 {
		ftSeries = []float64{0, 0}
	}
	minChartY := 0.0
	maxChartY := max(2000.0, peakUS*1.25)

	var totalMuts uint64
	if ds != nil {
		totalMuts = ds.totalMutations()
	}

	slowCount := len(metrics.SlowRenders)

	header := matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				Height:         style.Cells(1),
				BG:             th.SurfaceElevated,
				Padding:        style.PadXY(1, 0),
				JustifyContent: style.JustifySpaceBetween,
				NoShrink:       true,
			},
		},
		matrix.Text("◆ MATRIX VDOM", style.Style{
			GradientFrom: th.GradientStart,
			GradientTo:   th.GradientEnd,
			Attrs:        style.AttrBold,
			TextWrap:     style.WrapNone,
			NoShrink:     true,
		}),
		matrix.Text(
			fmt.Sprintf("P50 %s • P99 %s", fmtMicros(metrics.P50FrameTime), fmtMicros(metrics.P99FrameTime)),
			style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true},
		),
	)

	telemetryStrip := matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				Height:   style.Cells(7),
				Gap:      1,
				NoShrink: true,
			},
		},
		ui.Panel(
			ui.PanelProps{
				Title: "VDOM Pipeline Telemetry",
				Style: style.Style{Width: style.Pct(64), Padding: style.PadXY(1, 0), Gap: 1, Overflow: style.OverflowHidden},
			},
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true, Overflow: style.OverflowHidden}},
				telPill(th, "P50", fmtMicros(metrics.P50FrameTime), th.Success),
				telPill(th, "P99", fmtMicros(metrics.P99FrameTime), th.Accent),
				telPill(th, "DIFF", fmt.Sprintf("%.1f%% %s", diffPct, fmtByteSize(lf.BytesWritten)), th.Info),
				telPill(th, "CACHE", fmt.Sprintf("%.0f%%", cachePct), th.Secondary),
				telPill(th, "MUTS", fmtCompactU64(totalMuts), th.Warning),
			),
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 2, NoShrink: true, Overflow: style.OverflowHidden}},
				matrix.Text("Rec "+fmtMicros(lf.Reconcile), style.Style{FG: th.Accent, NoShrink: true}),
				matrix.Text("Com "+fmtMicros(lf.Commit), style.Style{FG: th.Secondary, NoShrink: true}),
				matrix.Text("Lay "+fmtMicros(lf.Layout), style.Style{FG: th.Info, NoShrink: true}),
				matrix.Text("Pnt "+fmtMicros(lf.Paint), style.Style{FG: th.Success, NoShrink: true}),
				matrix.Text("Dif "+fmtMicros(lf.Diff), style.Style{FG: th.Warning, NoShrink: true}),
				matrix.Text(fmt.Sprintf("Slow %d", slowCount), style.Style{FG: th.Success, Attrs: style.AttrBold, NoShrink: true}),
			),
			ui.ProgressBar(ui.ProgressBarProps{
				Value:        budgetFrac,
				Label:        "Frame Budget (16.6ms)",
				ShowPercent:  true,
				GradientFrom: th.Success,
				GradientTo:   th.Accent,
			}),
		),
		ui.Panel(
			ui.PanelProps{
				Title: "Frame Time (µs)",
				Style: style.Style{Width: style.Pct(36), Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden},
			},
			ui.BrailleChart(ui.BrailleChartProps{
				Series: []ui.BrailleSeries{
					{Label: "Frame µs", Data: ftSeries, Color: th.Accent},
				},
				MinY:  &minChartY,
				MaxY:  &maxChartY,
				Unit:  "µs",
				Style: style.Style{FlexGrow: 1},
			}),
		),
	)

	rateLabel := fmt.Sprintf("%s/s", fmtCompactU64(uint64(mutsPerSec)))
	if mutsPerSec == 0 {
		rateLabel = "Paused"
	}
	rowsLabel := fmt.Sprintf("%s rows", fmtCompactU64(uint64(targetRows)))
	if !rowsManual {
		rowsLabel = fmt.Sprintf("%d (vis)", targetRows)
	}

	mutationControls := ui.Panel(
		ui.PanelProps{
			Title: "Mutation Controls",
			Style: style.Style{
				Height:   style.Cells(5),
				Padding:  style.PadXY(1, 0),
				Gap:      0,
				NoShrink: true,
				Overflow: style.OverflowHidden,
			},
		},
		sliderControl(sliderProps{
			Label:        "Mutation Rate",
			Value:        rateNorm,
			ValueLabel:   rateLabel,
			GradientFrom: th.Success,
			GradientTo:   th.Warning,
			FocusID:      "dom-rate-slider",
			TestID:       "mutation-rate-slider",
			OnChange: func(norm float64) {
				autoRateRef.Current = false
				rateNormRef.Current = norm
				setAutoRate(false)
				setRateNorm(norm)
			},
			ChipLabel:  "Auto",
			ChipActive: autoRate,
			ChipTestID: "mutation-rate-auto",
			OnChipClick: func() {
				next := !autoRate
				if next {
					t := clamp01((rateNorm - rateSweepMin) / (rateSweepMax - rateSweepMin))
					ratePhaseRef.Current = math.Acos(1 - 2*t)
				}
				autoRateRef.Current = next
				setAutoRate(next)
			},
		}),
		sliderControl(sliderProps{
			Label:        "Mutate Rows",
			Value:        rowsNorm,
			ValueLabel:   rowsLabel,
			GradientFrom: th.Info,
			GradientTo:   th.Accent,
			FocusID:      "dom-rows-slider",
			TestID:       "mutate-rows-slider",
			OnChange: func(norm float64) {
				n := normToRows(norm, maxTargetRows)
				targetRowsRef.Current = n
				setRowsManual(true)
				setManualRows(n)
			},
			ChipLabel:  "Vis",
			ChipActive: !rowsManual,
			ChipTestID: "mutate-rows-vis",
			OnChipClick: func() {
				setRowsManual(false)
			},
		}),
		choiceSliderControl(choiceSliderProps{
			Label: "Target Rows",
			Options: []choiceOption{
				{Label: "Random", TestID: "target-random"},
				{Label: "Top", TestID: "target-top"},
				{Label: "Bottom", TestID: "target-bottom"},
			},
			Selected: int(mutMode),
			FocusID:  "dom-target-mode",
			TestID:   "target-mode-slider",
			OnChange: func(idx int) {
				next := mutateMode(idx)
				modeRef.Current = next
				setMutMode(next)
			},
		}),
	)

	queryStatus := "HYDRATING 1M ROWS..."
	queryVariant := ui.VariantWarning
	if ds != nil {
		if queryAsync.Loading && deferredQuery != searchQuery {
			queryStatus = "SCANNING..."
			queryVariant = ui.VariantInfo
		} else if strings.TrimSpace(searchQuery) == "" && sortKey == "id" && !sortDesc {
			queryStatus = fmt.Sprintf("%s / 1,000,000", fmtIntCommas(rowCount))
			queryVariant = ui.VariantSuccess
		} else if queryDur > 0 {
			queryStatus = fmt.Sprintf("%s matches · %.1fms", fmtIntCommas(rowCount), float64(queryDur.Microseconds())/1000.0)
			queryVariant = ui.VariantPrimary
		} else {
			queryStatus = fmt.Sprintf("%s matches", fmtIntCommas(rowCount))
			queryVariant = ui.VariantPrimary
		}
	}

	searchBar := matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				Height:     style.Cells(3),
				Gap:        1,
				AlignItems: style.AlignCenter,
				NoShrink:   true,
			},
		},
		ui.TextInput(ui.TextInputProps{
			Value:       searchQuery,
			Placeholder: "Filter 1,000,000 live rows (e.g. critical eu-central, api-gateway, #999999)...",
			Prefix:      "🔍",
			FocusID:     "dom-search",
			Style:       style.Style{FlexGrow: 1},
			OnChange: func(v string) {
				setSearchQuery(v)
				setSelectedRow(0)
			},
			OnSubmit: func(_ string) {
				if svc != nil {
					svc.SetFocus("dom-table")
				}
			},
		}),
		ui.Badge(ui.BadgeProps{Label: queryStatus, Variant: queryVariant}),
	)

	cols := []ui.Column{
		{Key: "id", Title: "ROW ID", Width: style.Cells(11), Sortable: true},
		{Key: "service", Title: "SERVICE", FlexGrow: 2, Sortable: true},
		{Key: "region", Title: "REGION", Width: style.Cells(16), Sortable: true},
		{Key: "status", Title: "STATUS", Width: style.Cells(13), Sortable: true},
		{Key: "cpu", Title: "CPU %", Width: style.Cells(9), Align: style.TextRight, Sortable: true},
		{Key: "mem", Title: "MEM", Width: style.Cells(10), Align: style.TextRight, Sortable: true},
		{Key: "lat", Title: "P99 LAT", Width: style.Cells(11), Align: style.TextRight, Sortable: true},
		{Key: "req", Title: "REQ/S", Width: style.Cells(11), Align: style.TextRight, Sortable: true},
	}

	curEpoch := epochRef.Current
	table := ui.VirtualTable(ui.VirtualTableProps{
		Columns:   cols,
		RowCount:  rowCount,
		Selected:  selectedRow,
		SortKey:   sortKey,
		SortDesc:  sortDesc,
		FocusID:   "dom-table",
		AutoFocus: true,
		Zebra:     true,
		Style: style.Style{
			FlexGrow:    1,
			Border:      th.BorderPreset,
			BorderColor: th.Border,
		},
		OnSelect: func(r int) { setSelectedRow(r) },
		OnSort: func(col string, desc bool) {
			setSortKey(col)
			setSortDesc(desc)
			setSelectedRow(0)
		},
		CellValue: func(row int, colKey string) (string, style.Color, style.TextAttr) {
			if ds == nil || row < 0 || row >= rowCount {
				return "", th.TextMuted, style.AttrNone
			}
			dsIdx := row
			if visibleIdxs != nil {
				dsIdx = visibleIdxs[row]
			}
			item := ds.rowAt(dsIdx)
			justMutated := item.epoch == curEpoch

			switch colKey {
			case "id":
				col := th.TextMuted
				attrs := style.AttrNone
				if row == selectedRow {
					col = th.SelectionFG
					attrs = style.AttrBold
				} else if justMutated {
					col = th.Accent
					attrs = style.AttrBold
				}
				return fmt.Sprintf("#%07d", item.id), col, attrs
			case "service":
				col := th.TextPrimary
				if justMutated {
					col = th.AccentHover
				}
				return item.serviceName(), col, style.AttrBold
			case "region":
				return item.regionName(), th.Info, style.AttrNone
			case "status":
				switch item.statusIdx {
				case 0:
					return "● HEALTHY", th.Success, style.AttrBold
				case 1:
					return "◌ SCALING", th.Secondary, style.AttrBold
				case 2:
					return "▲ DEGRADED", th.Warning, style.AttrBold
				default:
					return "✕ CRITICAL", th.Danger, style.AttrBold
				}
			case "cpu":
				col := th.Success
				if item.cpuX10 >= 820 {
					col = th.Danger
				} else if item.cpuX10 >= 560 {
					col = th.Warning
				}
				attrs := style.AttrNone
				if justMutated {
					attrs = style.AttrBold
				}
				return fmt.Sprintf("%.1f%%", float64(item.cpuX10)/10.0), col, attrs
			case "mem":
				return fmt.Sprintf("%d MB", item.memMB), th.TextSecondary, style.AttrNone
			case "lat":
				col := th.TextSecondary
				if item.latX10 >= 900 {
					col = th.Danger
				} else if item.latX10 >= 340 {
					col = th.Warning
				}
				attrs := style.AttrNone
				if justMutated {
					attrs = style.AttrBold
				}
				return fmt.Sprintf("%.1fms", float64(item.latX10)/10.0), col, attrs
			case "req":
				col := th.TextPrimary
				if justMutated {
					col = th.Info
				}
				return fmtIntCommas(item.reqPerSec), col, style.AttrNone
			default:
				return "", th.TextPrimary, style.AttrNone
			}
		},
	})

	tableWrap := matrix.Box(
		matrix.HostProps{
			Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden},
			OnLayout: func(r term.Rect) {
				vis := max(1, r.H-4) // 2 border + 1 header + 1 divider
				if vis != visibleRowsRef.Current {
					visibleRowsRef.Current = vis
					setVisibleRows(vis)
				}
			},
		},
		table,
	)

	return matrix.Col(
		matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas}},
		header,
		matrix.Col(
			matrix.HostProps{
				Style: style.Style{
					FlexGrow: 1,
					Padding:  style.PadXY(1, 0),
					Gap:      0,
					Overflow: style.OverflowHidden,
				},
			},
			telemetryStrip,
			mutationControls,
			searchBar,
			tableWrap,
		),
		ui.StatusBar(ui.StatusBarProps{
			Hints: km.Hints(7),
		}),
	)
}

func telPill(th *style.Theme, label, val string, col style.Color) matrix.Node {
	return matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				BG:       th.SurfaceElevated,
				Padding:  style.PadXY(1, 0),
				Gap:      1,
				Height:   style.Cells(1),
				NoShrink: true,
			},
		},
		matrix.Text(label, style.Style{FG: th.TextMuted, NoShrink: true}),
		matrix.Text(val, style.Style{FG: col, Attrs: style.AttrBold, NoShrink: true}),
	)
}

func fmtMicros(d time.Duration) string {
	us := d.Microseconds()
	if us < 1000 {
		return fmt.Sprintf("%dµs", us)
	}
	return fmt.Sprintf("%.1fms", float64(us)/1000.0)
}

func fmtByteSize(b int) string {
	if b >= 1024 {
		return fmt.Sprintf("%.1fKB", float64(b)/1024.0)
	}
	return fmt.Sprintf("%dB", b)
}

func fmtCompactU64(v uint64) string {
	switch {
	case v >= 1_000_000:
		return fmt.Sprintf("%.2fM", float64(v)/1_000_000.0)
	case v >= 1_000:
		return fmt.Sprintf("%.1fk", float64(v)/1_000.0)
	default:
		return fmt.Sprintf("%d", v)
	}
}

func fmtIntCommas(n int) string {
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
	}
	for i := rem; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}
