// Command examples launches the unified Matrix v1 Interactive Gallery.
//
// Usage:
//
//	go run ./examples                   # launch interactive TUI gallery
//	go run ./examples --demo data       # start directly on a tab (widgets|editor|data|dock|3d)
//	go run ./examples --theme nord      # initial theme (tokyo-night|catppuccin|rose-pine|nord|matrix-neon|github-light)
//	go run ./examples --ssh :2222       # serve the gallery over SSH
//	go run ./examples --web :8080       # serve the gallery over HTTP/WebSocket
//	go run -tags devtools ./examples    # enable built-in F12 DevTools overlay & socket
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/input"
	"github.com/nickheyer/matrix/router"
	"github.com/nickheyer/matrix/serve/ssh"
	"github.com/nickheyer/matrix/serve/web"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

type themeEntry struct {
	slug  string
	theme *style.Theme
}

var themeEntries = []themeEntry{
	{slug: "tokyo-night", theme: &style.TokyoNight},
	{slug: "catppuccin", theme: &style.CatppuccinMocha},
	{slug: "rose-pine", theme: &style.RosePine},
	{slug: "nord", theme: &style.Nord},
	{slug: "matrix-neon", theme: &style.MatrixNeon},
	{slug: "github-light", theme: &style.GitHubLight},
}

func resolveTheme(name string) *style.Theme {
	key := strings.ToLower(strings.TrimSpace(name))
	for _, entry := range themeEntries {
		if entry.slug == key || strings.EqualFold(entry.theme.Name, name) {
			return entry.theme
		}
	}
	return &style.TokyoNight
}

func resolveInitialPath(demo string) string {
	switch strings.ToLower(strings.TrimSpace(demo)) {
	case "", "widgets", "forms", "showcase":
		return "/widgets"
	case "editor", "code":
		return "/editor"
	case "data", "telemetry", "vdom":
		return "/data"
	case "dock", "ide", "workbench":
		return "/dock"
	case "3d", "studio", "render3d":
		return "/3d"
	default:
		return "/widgets"
	}
}

func galleryApp(initialPath string) func(*matrix.Ctx) matrix.Node {
	if initialPath == "" {
		initialPath = "/widgets"
	}
	return func(c *matrix.Ctx) matrix.Node {
		toasts := ui.UseToasts(c, 3*time.Second)
		addToast := func(title, msg string, v ui.Variant) {
			toasts.Push(v, title, msg)
		}

		shellLayout := func(sc *matrix.Ctx) matrix.Node {
			th := matrix.UseTheme(sc)
			app := matrix.UseApp(sc)
			nav := router.UseNavigate(sc)
			paletteOpen, setPaletteOpen := matrix.UseState(sc, false)
			helpOpen, setHelpOpen := matrix.UseState(sc, false)
			themeIdx, setThemeIdx := matrix.UseState(sc, 0)

			cycleTheme := func() {
				next := (themeIdx + 1) % len(themeEntries)
				setThemeIdx(next)
				app.SetTheme(themeEntries[next].theme)
				addToast("Theme Switched", themeEntries[next].theme.Name, ui.VariantInfo)
			}

			reg := matrix.UseMemo(sc, func() *input.Registry {
				r, _ := input.New(
					input.Binding{ID: "tab-1", Keys: []string{"alt+1"}, Category: "Navigate", Title: "Widgets Showcase", ShortLabel: "Widgets", Run: func() { nav("/widgets") }},
					input.Binding{ID: "tab-2", Keys: []string{"alt+2"}, Category: "Navigate", Title: "Code Editor", ShortLabel: "Editor", Run: func() { nav("/editor") }},
					input.Binding{ID: "tab-3", Keys: []string{"alt+3"}, Category: "Navigate", Title: "Telemetry & 1M Data", ShortLabel: "Data", Run: func() { nav("/data") }},
					input.Binding{ID: "tab-4", Keys: []string{"alt+4"}, Category: "Navigate", Title: "Docking Workspace", ShortLabel: "Dock", Run: func() { nav("/dock") }},
					input.Binding{ID: "tab-5", Keys: []string{"alt+5"}, Category: "Navigate", Title: "3D Studio", ShortLabel: "3D", Run: func() { nav("/3d") }},
					input.Binding{ID: "palette", Keys: []string{"ctrl+k"}, Category: "Actions", Title: "Command Palette", ShortLabel: "Palette", Run: func() { setPaletteOpen(true) }},
					input.Binding{ID: "theme", Keys: []string{"alt+t"}, Category: "Actions", Title: "Cycle Theme", ShortLabel: "Theme", Run: cycleTheme},
					input.Binding{ID: "help", Keys: []string{"f1"}, Category: "Actions", Title: "Keyboard Shortcuts", ShortLabel: "Help", Run: func() { setHelpOpen(!helpOpen) }},
					input.Binding{ID: "quit", Keys: []string{"ctrl+q"}, Category: "Actions", Title: "Quit Gallery", ShortLabel: "Quit", Run: func() { app.Quit() }},
				)
				return r
			}, matrix.OnMount)

			km := matrix.UseKeyMap(sc, reg)

			rightHeader := []matrix.Node{
				ui.Badge(ui.BadgeProps{Label: th.Name, Variant: ui.VariantSecondary}),
			}
			if matrix.DevToolsBuiltIn() {
				rightHeader = append(rightHeader, ui.Badge(ui.BadgeProps{Label: "F12 DevTools", Variant: ui.VariantSuccess}))
			}

			header := ui.Toolbar(ui.ToolbarProps{
				Left: []matrix.Node{
					matrix.Text("◆ MATRIX v1", style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true}),
					router.TabBar(router.TabProps{
						Tabs: []router.TabRoute{
							{To: "/widgets", Label: "1 Widgets"},
							{To: "/editor", Label: "2 Editor"},
							{To: "/data", Label: "3 Telemetry"},
							{To: "/dock", Label: "4 Dock"},
							{To: "/3d", Label: "5 3D Studio"},
						},
					}),
				},
				Right: rightHeader,
			})

			footer := ui.StatusBar(ui.StatusBarProps{
				Left: []matrix.Node{
					ui.Badge(ui.BadgeProps{Label: "GALLERY", Variant: ui.VariantPrimary}),
				},
				Hints: km.Hints(6),
			})

			return ui.AppShell(ui.AppShellProps{
				Header: header,
				Body:   router.Outlet(sc),
				Footer: footer,
				Toasts: toasts.Items,
				Overlays: []matrix.Node{
					ui.CommandPalette(ui.CommandPaletteProps{
						Open:     paletteOpen,
						Commands: km.Commands(),
						OnClose:  func() { setPaletteOpen(false) },
						TestID:   "gallery-palette",
					}),
					ui.HelpModal(ui.HelpModalProps{
						Open:    helpOpen,
						Handle:  km,
						OnClose: func() { setHelpOpen(false) },
						TestID:  "gallery-help",
					}),
				},
			})
		}

		return router.Router(router.Props{
			InitialPath: initialPath,
			Routes: []router.Route{
				{
					Path:      "/",
					Component: shellLayout,
					Children: []router.Route{
						{Path: "widgets", Component: func(rc *matrix.Ctx) matrix.Node { return widgetsView(rc, addToast) }},
						{Path: "editor", Component: editorView},
						{Path: "data", Component: dataView},
						{Path: "dock", Component: dockView},
						{Path: "3d", Component: studio3dView},
					},
				},
			},
		})
	}
}

func main() {
	demoFlag := flag.String("demo", "widgets", "initial gallery demo tab (widgets|editor|data|dock|3d)")
	themeFlag := flag.String("theme", "tokyo-night", "initial theme (tokyo-night|catppuccin|rose-pine|nord|matrix-neon|github-light)")
	sshAddr := flag.String("ssh", "", "optional SSH listen address (e.g. :2222)")
	webAddr := flag.String("web", "", "optional HTTP/WebSocket listen address (e.g. :8080)")
	listFlag := flag.Bool("list", false, "list available demos and exit")
	flag.Parse()

	if *listFlag {
		fmt.Println("Available Matrix v1 Gallery demos: widgets, editor, data, dock, 3d")
		return
	}
	demoName := *demoFlag
	if demoName == "widgets" && flag.NArg() > 0 {
		demoName = flag.Arg(0)
	}
	initialPath := resolveInitialPath(demoName)
	initialTheme := resolveTheme(*themeFlag)
	app := galleryApp(initialPath)

	if *sshAddr != "" {
		srv, err := ssh.NewServer(ssh.StaticHandler(app, matrix.WithTheme(initialTheme)), ssh.Config{
			Addr:                *sshAddr,
			AutoGenerateHostKey: true,
			NoClientAuth:        true,
		})
		if err != nil {
			log.Fatalf("ssh server: %v", err)
		}
		fmt.Printf("Serving Matrix v1 Gallery over SSH on %s (demo=%s)\n", *sshAddr, demoName)
		if err := srv.ListenAndServe(); err != nil {
			log.Fatalf("ssh serve: %v", err)
		}
		return
	}

	if *webAddr != "" {
		cfg := web.DefaultConfig()
		cfg.Addr = *webAddr
		cfg.PageTitle = "Matrix v1 Gallery"
		srv, err := web.NewServer(web.StaticHandler(app, matrix.WithTheme(initialTheme)), cfg)
		if err != nil {
			log.Fatalf("web server: %v", err)
		}
		go func() {
			sigCh := make(chan os.Signal, 1)
			signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
			<-sigCh
			_ = srv.Shutdown(context.Background())
		}()
		fmt.Printf("Serving Matrix v1 Gallery over Web at http://localhost%s (demo=%s)\n", *webAddr, demoName)
		if err := srv.ListenAndServe(); err != nil {
			log.Fatalf("web serve: %v", err)
		}
		return
	}

	if err := matrix.RunWith(app, matrix.WithTheme(initialTheme)); err != nil {
		log.Fatal(err)
	}
}
