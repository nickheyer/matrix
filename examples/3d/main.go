// Command 3d-renderer-demo is a model viewer on ext/3d-renderer: a library of built-in and
// imported models, every output method and shading, and a side-by-side compare view.
package main

import (
	"context"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/examples/3d/render3d"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

func main() {
	dir := flag.String("store", defaultStoreDir(), "directory that keeps imported models")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: 3d-renderer-demo [-store DIR] [model files...]")
		flag.PrintDefaults()
	}
	flag.Parse()
	store, err := render3d.NewStore(*dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "3d-renderer-demo: %v\n", err)
		os.Exit(1)
	}
	root := func(c *matrix.Ctx) matrix.Node {
		return matrix.FC(App, appProps{store: store, files: flag.Args()})
	}
	if err := matrix.RunWith(root,
		matrix.WithTitle("Matrix 3D Renderer"),
		matrix.WithTheme(&style.TokyoNight),
		devtools.Option(),
	); err != nil {
		fmt.Fprintf(os.Stderr, "3d-renderer-demo: %v\n", err)
		os.Exit(1)
	}
}

type appProps struct {
	store *render3d.Store
	files []string
}

type dialogKind uint8

const (
	dialogNone dialogKind = iota
	dialogOpen
	dialogRename
	dialogRemove
	dialogHelp
)

// picker, viewport or compare grid, controls, readout
func App(c *matrix.Ctx, p appProps) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	win := matrix.UseWindowSize(c)
	caps := app.Capabilities()

	version := matrix.UseSyncExternalStore(c, p.store.Subscribe, p.store.Version)
	models := matrix.UseMemo(c, p.store.Models, version)
	selected, setSelected := matrix.UseState(c, "torus")
	method, setMethod := matrix.UseState(c, render3d.MethodAuto)
	shading, setShading := matrix.UseState(c, render3d.Solid)
	spinning, setSpinning := matrix.UseState(c, false)
	compare, setCompare := matrix.UseState(c, false)
	cam, setCam := matrix.UseState(c, render3d.DefaultCamera())
	ups, setUps := matrix.UseState(c, map[string]render3d.UpAxis{})
	statsRef := matrix.UseRef(c, &atomic.Pointer[render3d.ViewportStats]{}).Current
	dialog, setDialog := matrix.UseState(c, dialogNone)
	toasts, toast := useToasts(c)
	imp := useImporter(c, p, toast, setSelected)

	idx := max(0, slices.IndexFunc(models, func(m render3d.Model) bool { return m.ID == selected }))
	model := models[idx]
	up := model.Up
	if model.Builtin {
		up = ups[model.ID]
	}
	mesh := useMesh(c, p.store, model.ID, version)

	pick := func(i int) {
		if i >= 0 && i < len(models) {
			setSelected(models[i].ID)
		}
	}
	editImport := func(kind dialogKind) func() {
		return func() {
			if model.Builtin {
				toast(ui.VariantInfo, "Built-in model", "import a file to rename or remove it")
				return
			}
			setDialog(kind)
		}
	}
	act := actions{
		pick: setSelected, step: func(d int) { pick(idx + d) }, dialog: setDialog, edit: editImport, quit: app.Quit,
		shading: func() { setShading(nextShading(shading)) },
		method: func() {
			setMethod(nextMethod(method, func(m render3d.Method) bool { return m.Available(caps) == nil }))
		},
		compare: func() { setCompare(!compare) },
		spin:    func() { setSpinning(!spinning) },
		reset:   func() { setCam(render3d.DefaultCamera()) },
		zoom: func(f float64) {
			next := cam
			next.Distance = min(max(next.Distance*f, render3d.MinDistance), render3d.MaxDistance)
			setCam(next)
		},
		flipUp: func() {
			if model.Builtin {
				next := maps.Clone(ups)
				next[model.ID] = flip(up)
				setUps(next)
			} else if err := p.store.SetUp(model.ID, flip(up)); err != nil {
				toast(ui.VariantDanger, "Up axis not saved", err.Error())
			}
		},
	}
	km := keymap.UseKeymap(c, bindings(act), keymap.WithEnabled(dialog == dialogNone))

	narrow := win.W < 110
	view := viewState{
		model: model, mesh: mesh, method: method, shading: shading, up: up, cam: cam,
		spin: spinning, compare: compare, statsRef: statsRef, caps: caps, narrow: narrow,
		setCam: setCam, setMethod: setMethod, setShading: setShading,
		setSpinning: setSpinning, flipUp: act.flipUp, reset: act.reset,
	}
	closeDialog := func() { setDialog(dialogNone) }

	return matrix.Col(
		matrix.HostProps{
			TestID:   "app",
			Style:    style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas},
			Handlers: matrix.EventHandlers{OnPaste: func(ev matrix.PasteEvent) { imp.run(droppedPaths(ev.Text)) }},
		},
		header(c, headerProps{model: model, busy: imp.busy, busyName: imp.name, compare: compare, onOpen: func() { setDialog(dialogOpen) }, onCompare: act.compare, onHelp: func() { setDialog(dialogHelp) }}),
		matrix.Row(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1, Padding: style.PadXY(1, 0)}},
			matrix.FC(picker, pickerProps{
				store: p.store, models: models, selected: idx, narrow: narrow, ups: ups,
				onSelect: pick, onOpen: func() { setDialog(dialogOpen) },
				onRename: editImport(dialogRename), onRemove: editImport(dialogRemove),
			}),
			matrix.FC(stage, view),
		),
		matrix.FC(statusBarReadout, statusBarProps{model: model, method: method, caps: caps, statsRef: statsRef, spinning: spinning, narrow: narrow, hints: km.Hints(12), winW: win.W}),
		dialogs(dialogState{
			store: p.store, open: dialog, model: model, keys: km, imp: imp, toast: toast,
			close: closeDialog, removed: func() { pick(idx - 1) },
		}),
		ui.ToastStack(toasts),
	)
}

type dialogState struct {
	store   *render3d.Store
	open    dialogKind
	model   render3d.Model
	keys    keymap.Handle
	imp     importer
	toast   toastFunc
	close   func()
	removed func()
}

func dialogs(d dialogState) matrix.Node {
	return matrix.Fragment(
		matrix.FC(openDialog, openProps{open: d.open == dialogOpen, onClose: d.close, onImport: func(paths []string) {
			d.close()
			d.imp.run(paths)
		}}),
		matrix.FC(renameDialog, renameProps{open: d.open == dialogRename, model: d.model, onClose: d.close, onRename: func(name string) {
			d.close()
			if err := d.store.Rename(d.model.ID, name); err != nil {
				d.toast(ui.VariantDanger, "Rename failed", err.Error())
			}
		}}),
		matrix.FC(removeDialog, removeProps{open: d.open == dialogRemove, model: d.model, onClose: d.close, onRemove: func() {
			d.close()
			if err := d.store.Remove(d.model.ID); err != nil {
				d.toast(ui.VariantDanger, "Remove failed", err.Error())
				return
			}
			d.removed()
			d.toast(ui.VariantInfo, "Removed "+d.model.Name, "its stored copy is deleted")
		}}),
		keymap.HelpModal(keymap.HelpModalProps{Open: d.open == dialogHelp, Title: "3D renderer keys", Handle: d.keys, OnClose: d.close}),
	)
}

type toastFunc func(v ui.Variant, title, msg string)

// one toast at a time, gone after 4s
func useToasts(c *matrix.Ctx) ([]ui.Toast, toastFunc) {
	svc := c.Services()
	toasts, setToasts := matrix.UseState(c, []ui.Toast(nil))
	seq, setSeq := matrix.UseStateFunc(c, 0)
	matrix.UseEffect(c, func() matrix.Cleanup {
		if seq == 0 || svc == nil || svc.Clock() == nil {
			return nil
		}
		return svc.Clock().AfterFunc(4*time.Second, func() { setToasts(nil) })
	}, seq)
	return toasts, func(v ui.Variant, title, msg string) {
		setToasts([]ui.Toast{{ID: title, Title: title, Message: msg, Variant: v, OnDismiss: func() { setToasts(nil) }}})
		setSeq(func(n int) int { return n + 1 })
	}
}

type importer struct {
	busy int
	name string
	run  func(paths []string)
}

// imports off ui goroutine, cli files at start
func useImporter(c *matrix.Ctx, p appProps, toast toastFunc, selectModel func(string)) importer {
	busy, setBusy := matrix.UseStateFunc(c, 0)
	name, setName := matrix.UseState(c, "")
	run := func(paths []string) {
		if len(paths) == 0 {
			toast(ui.VariantWarning, "Nothing to import", "no readable model file in that")
			return
		}
		setBusy(func(n int) int { return n + len(paths) })
		setName(filepath.Base(paths[0]))
		importAll(p.store, paths, func(path string, m render3d.Model, err error) {
			setBusy(func(n int) int { return n - 1 })
			if err != nil {
				toast(ui.VariantDanger, "Import failed: "+filepath.Base(path), err.Error())
				return
			}
			selectModel(m.ID)
			toast(ui.VariantSuccess, "Imported "+m.Name, fmt.Sprintf("%s vertices · %s triangles · %s", count(m.Stats.Vertices), count(m.Stats.Triangles), source(m)))
		})
	}
	matrix.UseEffect(c, func() matrix.Cleanup {
		if len(p.files) > 0 {
			run(p.files)
		}
		return nil
	}, matrix.OnMount)
	return importer{busy: busy, name: name, run: run}
}

type actions struct {
	pick                                  func(id string)
	step                                  func(d int)
	dialog                                func(dialogKind)
	edit                                  func(dialogKind) func()
	shading, method, compare, spin, reset func()
	flipUp, quit                          func()
	zoom                                  func(f float64)
}

func bindings(a actions) *keymap.Registry {
	b := func(id string, keys []string, cat, title, short string, prio int, run func()) keymap.Binding {
		return keymap.Binding{ID: id, Keys: keys, Category: cat, Title: title, ShortLabel: short, Priority: prio, HideFromHints: short == "", Run: run}
	}
	return keymap.MustNewStrict(
		b("torus", []string{"1"}, "Models", "Torus", "", 40, func() { a.pick("torus") }),
		b("cube", []string{"2"}, "Models", "Cube", "", 40, func() { a.pick("cube") }),
		b("octa", []string{"3"}, "Models", "Octahedron", "", 40, func() { a.pick("octahedron") }),
		b("bunny", []string{"4"}, "Models", "Bunny", "", 40, func() { a.pick("bunny") }),
		b("prev", []string{"["}, "Models", "Previous model", "", 35, func() { a.step(-1) }),
		b("next", []string{"]"}, "Models", "Next model", "", 35, func() { a.step(1) }),
		b("open", []string{"o"}, "Models", "Open model file", "Open", 95, func() { a.dialog(dialogOpen) }),
		b("rename", []string{"f2", "n"}, "Models", "Rename imported model", "Rename", 30, a.edit(dialogRename)),
		b("remove", []string{"delete", "x"}, "Models", "Remove imported model", "Remove", 30, a.edit(dialogRemove)),
		b("shading", []string{"w"}, "View", "Cycle shading", "Shading", 85, a.shading),
		b("method", []string{"m"}, "View", "Cycle output method", "Method", 80, a.method),
		b("compare", []string{"c"}, "View", "Compare methods side by side", "Compare", 75, a.compare),
		b("up", []string{"u"}, "View", "Toggle Y / Z up", "Up", 45, a.flipUp),
		b("spin", []string{"space"}, "Camera", "Pause / resume spin", "Spin", 70, a.spin),
		b("zoom-in", []string{"+", "="}, "Camera", "Zoom in", "Zoom", 60, func() { a.zoom(1 / 1.15) }),
		b("zoom-out", []string{"-"}, "Camera", "Zoom out", "", 55, func() { a.zoom(1.15) }),
		b("reset", []string{"r"}, "Camera", "Reset camera", "Reset", 50, a.reset),
		b("help", []string{"?", "f1"}, "App", "Show every key", "Help", 20, func() { a.dialog(dialogHelp) }),
		b("quit", []string{"q", "ctrl+q"}, "App", "Quit", "Quit", 10, a.quit),
	)
}

// selected mesh, imports decode off ui goroutine
func useMesh(c *matrix.Ctx, store *render3d.Store, id string, version uint64) *render3d.Mesh {
	last := matrix.UseRef(c, (*render3d.Mesh)(nil))
	res := matrix.UseAsync(c, func(context.Context) (*render3d.Mesh, error) { return store.Mesh(id) }, id, version)
	if m, _ := store.Get(id); m.Builtin {
		last.Current, _ = store.Mesh(id)
	} else if res.Data != nil {
		last.Current = res.Data
	}
	return last.Current
}

type statusBarProps struct {
	model    render3d.Model
	method   render3d.Method
	caps     term.Capabilities
	statsRef *atomic.Pointer[render3d.ViewportStats]
	spinning bool
	narrow   bool
	hints    []ui.KeyHint
	winW     int
}

func statusBarReadout(c *matrix.Ctx, p statusBarProps) matrix.Node {
	th := matrix.UseTheme(c)
	_, bump := matrix.UseStateFunc(c, 0)
	every := time.Duration(0)
	if p.spinning {
		every = 250 * time.Millisecond
	}
	matrix.UseInterval(c, every, func() { bump(func(n int) int { return n + 1 }) })
	var stats render3d.ViewportStats
	if ptr := p.statsRef.Load(); ptr != nil {
		stats = *ptr
	} else {
		stats.Method = p.method.Resolve(p.caps)
	}
	info := readout(p.model, stats, p.narrow)
	return ui.StatusBar(ui.StatusBarProps{
		Hints: fitHints(p.hints, p.winW-utf8.RuneCountInString(info)-10),
		Right: []matrix.Node{matrix.Text(info, style.Style{FG: th.TextMuted, TextWrap: style.WrapNone})},
	})
}

func readout(m render3d.Model, s render3d.ViewportStats, narrow bool) string {
	geo := fmt.Sprintf("%s vertices · %s triangles", count(m.Stats.Vertices), count(m.Stats.Triangles))
	if narrow {
		geo = fmt.Sprintf("%s v · %s △", count(m.Stats.Vertices), count(m.Stats.Triangles))
	}
	if s.Width == 0 {
		return geo
	}
	return fmt.Sprintf("%s · %s · %d×%d px · %s", geo, s.Method, s.Width, s.Height, renderTime(s.Duration))
}
