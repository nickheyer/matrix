package main

import (
	"fmt"
	"math/rand"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

type ServiceRow struct {
	ID        int
	Service   string
	Region    string
	Status    string
	CPU       float64
	MemMB     int
	LatencyMs float64
}

const totalDatasetRows = 100_000

func generateFleet(n int) []ServiceRow {
	services := []string{"api-gateway", "auth-edge", "fiber-worker", "ledger-core", "search-idx", "stream-ingest", "ml-ranker", "cache-mesh", "telemetry-agg", "billing-sync"}
	regions := []string{"us-west-2", "us-east-1", "eu-central-1", "ap-northeast-1", "sa-east-1"}
	statuses := []string{"HEALTHY", "HEALTHY", "HEALTHY", "HEALTHY", "DEGRADED", "SCALING", "CRITICAL"}
	rng := rand.New(rand.NewSource(42))
	rows := make([]ServiceRow, n)
	for i := 0; i < n; i++ {
		st := statuses[rng.Intn(len(statuses))]
		cpu := 4.0 + rng.Float64()*65.0
		lat := 1.2 + rng.Float64()*24.0
		if st == "CRITICAL" {
			cpu = 82.0 + rng.Float64()*17.5
			lat = 95.0 + rng.Float64()*250.0
		} else if st == "DEGRADED" {
			cpu = 55.0 + rng.Float64()*28.0
			lat = 35.0 + rng.Float64()*60.0
		}
		rows[i] = ServiceRow{
			ID:        100000 + i,
			Service:   fmt.Sprintf("%s-%03d", services[i%len(services)], i%256),
			Region:    regions[i%len(regions)],
			Status:    st,
			CPU:       cpu,
			MemMB:     128 + rng.Intn(3968),
			LatencyMs: lat,
		}
	}
	return rows
}

func renderFleetTab(
	th *style.Theme,
	all []ServiceRow,
	idxs []int,
	rowCount int,
	query string,
	onQuery func(string),
	sortKey string,
	sortDesc bool,
	onSort func(string, bool),
	selected int,
	onSelect func(int),
	onActivate func(ServiceRow),
) matrix.Node {
	rowAt := func(r int) *ServiceRow {
		if idxs == nil {
			return &all[r]
		}
		return &all[idxs[r]]
	}
	cols := []ui.Column{
		{Key: "id", Title: "PID", Width: style.Cells(10), Sortable: true},
		{Key: "service", Title: "SERVICE", FlexGrow: 2, Sortable: true},
		{Key: "region", Title: "REGION", Width: style.Cells(16), Sortable: true},
		{Key: "status", Title: "STATUS", Width: style.Cells(12), Sortable: true},
		{Key: "cpu", Title: "CPU %", Width: style.Cells(10), Align: style.TextRight, Sortable: true},
		{Key: "mem", Title: "MEM", Width: style.Cells(11), Align: style.TextRight, Sortable: true},
		{Key: "lat", Title: "P99 LAT", Width: style.Cells(11), Align: style.TextRight, Sortable: true},
	}

	return matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1, Overflow: style.OverflowHidden}},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, Height: style.Cells(3), NoShrink: true}},
			ui.TextInput(ui.TextInputProps{
				Value:       query,
				Placeholder: "Filter 100,000 services by name, region, or status (non-blocking UseDeferredValue)...",
				Prefix:      "🔍",
				FocusID:     "fleet-search",
				Style:       style.Style{FlexGrow: 1},
				OnChange:    onQuery,
			}),
		),
		ui.VirtualTable(ui.VirtualTableProps{
			Columns:   cols,
			RowCount:  rowCount,
			Selected:  selected,
			SortKey:   sortKey,
			SortDesc:  sortDesc,
			FocusID:   "fleet-table",
			AutoFocus: true,
			Zebra:     true,
			Style: style.Style{
				FlexGrow:    1,
				Border:      th.BorderPreset,
				BorderColor: th.Border,
			},
			OnSelect: onSelect,
			OnSort:   onSort,
			OnActivate: func(r int) {
				if r >= 0 && r < rowCount {
					onActivate(*rowAt(r))
				}
			},
			CellValue: func(row int, colKey string) (string, style.Color, style.TextAttr) {
				item := rowAt(row)
				switch colKey {
				case "id":
					return fmt.Sprintf("#%d", item.ID), th.TextMuted, style.AttrNone
				case "service":
					return item.Service, th.TextPrimary, style.AttrBold
				case "region":
					return item.Region, th.Info, style.AttrNone
				case "status":
					switch item.Status {
					case "HEALTHY":
						return "● HEALTHY", th.Success, style.AttrBold
					case "DEGRADED":
						return "▲ DEGRADED", th.Warning, style.AttrBold
					case "CRITICAL":
						return "✕ CRITICAL", th.Danger, style.AttrBold
					default:
						return "◌ SCALING", th.Secondary, style.AttrBold
					}
				case "cpu":
					col := th.Success
					if item.CPU > 80 {
						col = th.Danger
					} else if item.CPU > 55 {
						col = th.Warning
					}
					return fmt.Sprintf("%.1f%%", item.CPU), col, style.AttrNone
				case "mem":
					return fmt.Sprintf("%d MB", item.MemMB), th.TextSecondary, style.AttrNone
				case "lat":
					col := th.TextSecondary
					if item.LatencyMs > 80 {
						col = th.Danger
					} else if item.LatencyMs > 30 {
						col = th.Warning
					}
					return fmt.Sprintf("%.1fms", item.LatencyMs), col, style.AttrNone
				default:
					return "", th.TextPrimary, style.AttrNone
				}
			},
		}),
	)
}
