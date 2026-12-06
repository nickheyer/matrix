package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

func main() {
	var engRef *matrix.Engine
	eng, err := matrix.NewEngineWith(
		func(_ *matrix.Ctx) matrix.Node {
			return matrix.FC(MissionControl, engRef)
		},
		matrix.WithTitle("Matrix Mission Control — 100k Row Concurrent VDOM TUI"),
		matrix.WithTheme(&style.TokyoNight),
		devtools.Option(),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "matrix init error: %v\n", err)
		os.Exit(1)
	}
	engRef = eng

	if err := eng.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "matrix run error: %v\n", err)
		os.Exit(1)
	}
}

func MissionControl(c *matrix.Ctx, eng *matrix.Engine) matrix.Node {
	th := matrix.UseTheme(c)
	themes := style.AllThemes()

	activeTab, setActiveTab := matrix.UseState(c, "fleet")
	themeIdx, setThemeIdx := matrix.UseState(c, 0)
	paletteOpen, setPaletteOpen := matrix.UseState(c, false)
	modalOpen, setModalOpen := matrix.UseState(c, false)
	toasts, setToasts := matrix.UseStateFunc(c, []ui.Toast{})
	triggerBug, setTriggerBug := matrix.UseState(c, false)

	// Hydrate 100,000-row dataset off the UI thread via UseAsync so even Frame #1 renders in <1ms (0 slow renders!).
	fleetAsync := matrix.UseAsync(c, func(_ context.Context) ([]ServiceRow, error) {
		return generateFleet(totalDatasetRows), nil
	}, matrix.OnMount)
	allRows := fleetAsync.Data

	searchQuery, setSearchQuery := matrix.UseState(c, "")
	deferredQuery := matrix.UseDeferredValue(c, searchQuery)
	sortKey, setSortKey := matrix.UseState(c, "id")
	sortDesc, setSortDesc := matrix.UseState(c, false)
	selectedRow, setSelectedRow := matrix.UseState(c, 0)
	isFiltering, startTransition := matrix.UseTransition(c)

	// Fast O(1) identity path when unfiltered & default-sorted; filtered/sorted index slice otherwise.
	filteredIndices := matrix.UseMemo(c, func() []int {
		if len(allRows) == 0 {
			return nil
		}
		q := strings.ToLower(strings.TrimSpace(deferredQuery))
		if q == "" && sortKey == "id" && !sortDesc {
			return nil
		}
		var idxs []int
		if q == "" {
			idxs = make([]int, len(allRows))
			for i := range allRows {
				idxs[i] = i
			}
		} else {
			for i := range allRows {
				r := &allRows[i]
				if strings.Contains(strings.ToLower(r.Service), q) ||
					strings.Contains(strings.ToLower(r.Region), q) ||
					strings.Contains(strings.ToLower(r.Status), q) {
					idxs = append(idxs, i)
				}
			}
		}
		if sortKey != "id" || sortDesc {
			slices.SortFunc(idxs, func(a, b int) int {
				ra, rb := &allRows[a], &allRows[b]
				var cmp int
				switch sortKey {
				case "service":
					cmp = strings.Compare(ra.Service, rb.Service)
				case "region":
					cmp = strings.Compare(ra.Region, rb.Region)
				case "status":
					cmp = strings.Compare(ra.Status, rb.Status)
				case "cpu":
					if ra.CPU < rb.CPU {
						cmp = -1
					} else if ra.CPU > rb.CPU {
						cmp = 1
					}
				case "mem":
					cmp = ra.MemMB - rb.MemMB
				case "lat":
					if ra.LatencyMs < rb.LatencyMs {
						cmp = -1
					} else if ra.LatencyMs > rb.LatencyMs {
						cmp = 1
					}
				default:
					cmp = ra.ID - rb.ID
				}
				if sortDesc {
					return -cmp
				}
				return cmp
			})
		}
		return idxs
	}, len(allRows), deferredQuery, sortKey, sortDesc)

	visibleRowCount := len(allRows)
	if filteredIndices != nil {
		visibleRowCount = len(filteredIndices)
	}

	targetLoad, setTargetLoad := matrix.UseState(c, 0.62)
	selectedTreeID, setSelectedTreeID := matrix.UseState(c, "arch-fiber")
	editorCode, setEditorCode := matrix.UseState(c, sampleGoCode)
	suspenseRes := matrix.UseMemo(c, func() *matrix.Resource[string] {
		return matrix.NewResource(context.Background(), func(ctx context.Context) (string, error) {
			select {
			case <-time.After(600 * time.Millisecond):
				return "Cluster Consensus: QUORUM OK (5/5 Raft peers synchronized, 0.4ms RTT)", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})
	}, matrix.OnMount)

	dismissToast := func(id string) {
		setToasts(func(prev []ui.Toast) []ui.Toast {
			out := make([]ui.Toast, 0, len(prev))
			for _, t := range prev {
				if t.ID != id {
					out = append(out, t)
				}
			}
			return out
		})
	}

	services := c.Services()
	pushToast := func(title, msg string, v ui.Variant) {
		id := fmt.Sprintf("%d", time.Now().UnixNano())
		setToasts(func(prev []ui.Toast) []ui.Toast {
			next := append([]ui.Toast{}, prev...)
			next = append(next, ui.Toast{
				ID:        id,
				Title:     title,
				Message:   msg,
				Variant:   v,
				OnDismiss: func() { dismissToast(id) },
			})
			if len(next) > 3 {
				next = next[len(next)-3:]
			}
			return next
		})
		if services != nil {
			services.SpawnWorker(context.Background(), func(ctx context.Context) {
				timer := time.NewTimer(3500 * time.Millisecond)
				defer timer.Stop()
				select {
				case <-timer.C:
					dismissToast(id)
				case <-ctx.Done():
				}
			})
		}
	}

	cycleTheme := func() {
		next := (themeIdx + 1) % len(themes)
		setThemeIdx(next)
		if eng != nil {
			eng.SetTheme(themes[next])
		}
		pushToast("Theme Switched", "Active theme: "+themes[next].Name, ui.VariantSuccess)
	}

	// Global keyboard shortcuts (includes ":" and Alt+P fallbacks for VS Code terminal where Ctrl+K is intercepted).
	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		switch {
		case ev.Matches("ctrl+k") || ev.Matches("alt+p") || (ev.Key == term.KeyRune && ev.Rune == ':'):
			ev.StopPropagation()
			setPaletteOpen(!paletteOpen)
		case ev.Matches("ctrl+t"):
			ev.StopPropagation()
			cycleTheme()
		case ev.Matches("ctrl+q"):
			ev.StopPropagation()
			if s := c.Services(); s != nil {
				s.Quit()
			}
		case ev.Key == term.KeyF1:
			ev.StopPropagation()
			setActiveTab("fleet")
		case ev.Key == term.KeyF2:
			ev.StopPropagation()
			setActiveTab("telemetry")
		case ev.Key == term.KeyF3:
			ev.StopPropagation()
			setActiveTab("explorer")
		case ev.Key == term.KeyF4:
			ev.StopPropagation()
			setActiveTab("lab")
		}
	})

	commands := []ui.Command{
		{ID: "tab-fleet", Category: "View", Title: "100,000-Row Virtualized Fleet Grid", Shortcut: "F1", Run: func() { setActiveTab("fleet") }},
		{ID: "tab-tel", Category: "View", Title: "Real-Time Braille Telemetry & Log Stream", Shortcut: "F2", Run: func() { setActiveTab("telemetry") }},
		{ID: "tab-exp", Category: "View", Title: "SplitPane Explorer, Markdown & Editor", Shortcut: "F3", Run: func() { setActiveTab("explorer") }},
		{ID: "tab-lab", Category: "View", Title: "React Fiber Lab (ErrorBoundary, Suspense, Springs)", Shortcut: "F4", Run: func() { setActiveTab("lab") }},
		{ID: "devtools", Category: "Debug", Title: "Toggle Live F12 Fiber DevTools", Shortcut: "F12", Run: func() {
			if eng != nil {
				eng.ToggleDevTools()
			}
		}},
		{ID: "modal", Category: "UI", Title: "Open Deployment Confirmation Modal", Run: func() { setModalOpen(true) }},
		{ID: "toast", Category: "UI", Title: "Emit Live Toast Notification", Run: func() { pushToast("Deployment Verified", "Canary rollout reached 100% traffic", ui.VariantSuccess) }},
		{ID: "panic", Category: "Fiber", Title: "Trigger ErrorBoundary Panic Recovery Demo", Run: func() {
			setActiveTab("lab")
			setTriggerBug(true)
		}},
		{ID: "quit", Category: "App", Title: "Quit Matrix Mission Control", Shortcut: "Ctrl+Q", Run: func() {
			if s := c.Services(); s != nil {
				s.Quit()
			}
		}},
	}
	for idx, themeOpt := range themes {
		i := idx
		tOpt := themeOpt
		commands = append(commands, ui.Command{
			ID:       "theme-" + strings.ToLower(tOpt.Name),
			Category: "Theme",
			Title:    "Switch Theme → " + tOpt.Name,
			Run: func() {
				setThemeIdx(i)
				if eng != nil {
					eng.SetTheme(tOpt)
				}
				pushToast("Theme Activated", tOpt.Name, ui.VariantInfo)
			},
		})
	}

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
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 2}},
			matrix.Text("◆ MATRIX MISSION CONTROL", style.Style{
				GradientFrom: th.GradientStart,
				GradientTo:   th.GradientEnd,
				Attrs:        style.AttrBold,
			}),
			ui.Badge(ui.BadgeProps{Label: "React Fiber VDOM", Variant: ui.VariantPrimary}),
			func() matrix.Node {
				if fleetAsync.Loading {
					return ui.Spinner(ui.SpinnerProps{Label: "Loading 100k rows..."})
				}
				return ui.Badge(ui.BadgeProps{Label: fmt.Sprintf("%d Rows", visibleRowCount), Variant: ui.VariantSuccess})
			}(),
			func() matrix.Node {
				if !isFiltering {
					return nil
				}
				return ui.Spinner(ui.SpinnerProps{Label: "Filtering..."})
			}(),
		),
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1}},
			ui.Badge(ui.BadgeProps{Label: th.Name, Variant: ui.VariantInfo}),
			ui.Button(ui.ButtonProps{
				Label:   "⌘ Palette",
				Variant: ui.VariantSecondary,
				OnClick: func() { setPaletteOpen(true) },
			}),
		),
	)

	tabs := ui.Tabs(ui.TabsProps{
		ActiveID: activeTab,
		OnChange: setActiveTab,
		Items: []ui.TabItem{
			{ID: "fleet", Label: "Fleet Grid", Badge: "100k"},
			{ID: "telemetry", Label: "Telemetry & Logs", Badge: "LIVE"},
			{ID: "explorer", Label: "Explorer & Editor"},
			{ID: "lab", Label: "Fiber Lab"},
		},
	})

	var content matrix.Node
	switch activeTab {
	case "fleet":
		if fleetAsync.Loading {
			content = matrix.Box(
				matrix.HostProps{Style: style.Style{FlexGrow: 1, JustifyContent: style.JustifyCenter, AlignItems: style.AlignCenter}},
				ui.Spinner(ui.SpinnerProps{Label: "Hydrating 100,000 service records off-UI thread..."}),
			)
		} else {
			content = renderFleetTab(th, allRows, filteredIndices, visibleRowCount, searchQuery, func(q string) {
				setSearchQuery(q)
				startTransition(func() { setSelectedRow(0) })
			}, sortKey, sortDesc, func(k string, d bool) {
				startTransition(func() {
					setSortKey(k)
					setSortDesc(d)
				})
			}, selectedRow, setSelectedRow, func(row ServiceRow) {
				pushToast("Inspecting "+row.Service, fmt.Sprintf("Region %s • CPU %.1f%% • %.1fms", row.Region, row.CPU, row.LatencyMs), ui.VariantInfo)
			})
		}

	case "telemetry":
		content = matrix.FC0(telemetryTabComponent)

	case "explorer":
		content = renderExplorerTab(th, selectedTreeID, setSelectedTreeID, editorCode, setEditorCode)

	case "lab":
		content = renderFiberLabTab(th, targetLoad, setTargetLoad, triggerBug, setTriggerBug, suspenseRes, func() { setModalOpen(true) }, pushToast, cycleTheme)
	}

	footer := ui.StatusBar(ui.StatusBarProps{
		Left: []matrix.Node{
			matrix.Text("● ONLINE", style.Style{FG: th.Success, Attrs: style.AttrBold, NoShrink: true}),
		},
		Hints: []ui.KeyHint{
			{Key: "Ctrl+K", Label: "Palette"},
			{Key: "Ctrl+T", Label: "Theme"},
			{Key: "Tab", Label: "Focus"},
			{Key: "F1-F4", Label: "Views"},
			{Key: "F12", Label: "DevTools"},
			{Key: "Ctrl+Q", Label: "Quit"},
		},
		Right: []matrix.Node{
			matrix.FC(footerStatsComponent, eng),
		},
	})

	return matrix.Col(
		matrix.HostProps{
			Style: style.Style{
				Width:  style.Pct(100),
				Height: style.Pct(100),
				BG:     th.Canvas,
			},
		},
		header,
		tabs,
		matrix.Box(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden}},
			content,
		),
		footer,
		ui.CommandPalette(ui.CommandPaletteProps{
			Open:     paletteOpen,
			Commands: commands,
			OnClose:  func() { setPaletteOpen(false) },
		}),
		ui.Modal(
			ui.ModalProps{
				Open:    modalOpen,
				Title:   "Confirm Rolling Cluster Upgrade",
				Width:   style.Cells(58),
				OnClose: func() { setModalOpen(false) },
				Footer: matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1}},
					ui.Button(ui.ButtonProps{Label: "Cancel", Variant: ui.VariantGhost, OnClick: func() { setModalOpen(false) }}),
					ui.Button(ui.ButtonProps{Label: "Deploy Now", Variant: ui.VariantPrimary, OnClick: func() {
						setModalOpen(false)
						pushToast("Rollout Initiated", "Upgrading 100,000 services via canary waves", ui.VariantSuccess)
					}}),
				),
			},
			matrix.Text("This modal is rendered inside a React Portal with real RGB alpha backdrop compositing, drop shadow, and automatic Tab focus trapping.", style.Style{
				FG:       th.TextSecondary,
				TextWrap: style.WrapWord,
			}),
		),
		ui.ToastStack(toasts),
	)
}

func footerStatsComponent(c *matrix.Ctx, eng *matrix.Engine) matrix.Node {
	th := matrix.UseTheme(c)
	_, setTick := matrix.UseStateFunc(c, 0)
	matrix.UseInterval(c, 100*time.Millisecond, func() {
		setTick(func(prev int) int { return prev + 1 })
	})
	var fpsText string
	if eng != nil {
		ms := eng.MetricsSnapshot()
		totalW := len(fmt.Sprintf("%d", max(1, ms.LastFrame.TotalCells)))
		if totalW < 4 {
			totalW = 4
		}
		fpsText = fmt.Sprintf("Frame #%6d • P50 %5dµs • Diff %*d/%*d",
			ms.FrameCount, ms.P50FrameTime.Microseconds(), totalW, ms.LastFrame.CellsChanged, totalW, ms.LastFrame.TotalCells)
	}
	return matrix.Text(fpsText, style.Style{
		FG:        th.TextMuted,
		Width:     style.Cells(44),
		TextAlign: style.TextRight,
		NoShrink:  true,
	})
}
