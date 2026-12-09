package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/router"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

func text(s string, fg style.Color, attrs ...style.TextAttr) matrix.Node {
	st := style.Style{FG: fg, TextWrap: style.WrapTruncate}
	for _, a := range attrs {
		st.Attrs |= a
	}
	return matrix.Text(s, st)
}

func row(gap int, children ...matrix.Node) matrix.Node {
	return matrix.Row(matrix.HostProps{Style: style.Style{Gap: gap, NoShrink: true}}, children...)
}

func blank() matrix.Node { return matrix.Text(" ", style.Style{}) }

func fill(children ...matrix.Node) matrix.Node {
	return matrix.Col(matrix.HostProps{Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Overflow: style.OverflowHidden}}, children...)
}

func panel(title string, right matrix.Node, children ...matrix.Node) matrix.Node {
	return ui.Panel(ui.PanelProps{
		Title:       title,
		HeaderRight: right,
		Style:       style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden},
	}, children...)
}

func statusVariant(st string) ui.Variant {
	switch st {
	case "active":
		return ui.VariantSuccess
	case "paused":
		return ui.VariantWarning
	}
	return ui.VariantInfo
}

func homeScreen(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	narrow := matrix.UseMediaQuery(c, matrix.MediaQuery{MaxWidth: 99})
	tries := []struct{ to, label string }{
		{"/projects/3/tasks", "A project's tasks"},
		{"/projects?status=active&sort=updated", "Active, newest first"},
		{"/docs/guides/guards.md", "A doc two folders deep"},
		{"/admin/settings", "Settings (sign-in first)"},
		{"/notes", "Notes vs Scratch"},
		{"/no/such/page", "A broken link"},
	}
	links := make([]matrix.Node, 0, len(tries))
	for i, t := range tries {
		links = append(links, row(1,
			router.Link(router.LinkProps{To: t.to, Label: t.label, FocusID: "try-" + strconv.Itoa(i), Style: style.Style{Width: style.Cells(28)}}),
			text(t.to, th.TextMuted),
		))
	}
	keys := []struct{ k, v string }{
		{"Alt+← Alt+→", "back / forward"},
		{"1 … 7", "switch tab"},
		{"Tab Enter", "move / follow links"},
		{"Ctrl+S", "save history as JSON"},
		{"Ctrl+O", "load it back"},
		{"Ctrl+Q", "quit"},
	}
	keyRows := make([]matrix.Node, 0, len(keys))
	for _, k := range keys {
		keyRows = append(keyRows, row(1,
			matrix.Text(k.k, style.Style{FG: th.Accent, Attrs: style.AttrBold, Width: style.Cells(12), TextWrap: style.WrapNone, NoShrink: true}),
			text(k.v, th.TextSecondary),
		))
	}
	// stack panels on narrow terms
	box := style.Style{FlexGrow: 1, Padding: style.PadXY(1, 0)}
	keyBox := style.Style{Width: style.Cells(38), NoShrink: true, Padding: style.PadXY(1, 0)}
	outer := style.Style{FlexGrow: 1, Gap: 1, FlexDirection: style.Row, AlignItems: style.AlignStart}
	if narrow {
		box = style.Style{Padding: style.PadXY(1, 0), NoShrink: true}
		keyBox, outer = box, style.Style{FlexGrow: 1, Gap: 1, FlexDirection: style.Column}
	}
	return matrix.Box(
		matrix.HostProps{Style: outer},
		ui.Panel(ui.PanelProps{Title: "Deep links", Style: box}, links...),
		ui.Panel(ui.PanelProps{Title: "Keys", Style: keyBox}, keyRows...),
	)
}

func projectsLayout(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	r := router.UseRouter(c)
	loc := router.UseLocation(c)
	q := loc.Query
	status := q.Get("status")
	sortBy := q.Default("sort", "name")
	list := filterProjects(status, sortBy, q.Get("q"))

	// query-only target with one key swapped
	with := func(key, val string) string {
		v := q.Values()
		if val == "" {
			v.Del(key)
		} else {
			v.Set(key, val)
		}
		return "?" + v.Encode()
	}

	tabs := make([]router.TabRoute, 0, len(statuses))
	next := statuses[0]
	for i, st := range statuses {
		label := "All"
		if st != "" {
			label = strings.ToUpper(st[:1]) + st[1:]
		}
		tabs = append(tabs, router.TabRoute{To: with("status", st), Label: label})
		if st == status {
			next = statuses[(i+1)%len(statuses)]
		}
	}
	keymap.UseKeymap(c, keymap.MustNewStrict(keymap.Binding{
		ID: "filter", Keys: []string{"f"}, Title: "Next status filter",
		Run: func() { r.Navigate(with("status", next)) },
	}))

	sortLinks := []matrix.Node{text("sort", th.TextMuted)}
	for _, s := range sorts {
		sortLinks = append(sortLinks, router.Link(router.LinkProps{To: with("sort", s), Label: s, Style: style.Style{Padding: style.PadXY(1, 0)}}))
	}

	rows := make([]matrix.Node, 0, len(list))
	for _, p := range list {
		to := "/projects/" + strconv.Itoa(p.ID)
		on := loc.Path == to || strings.HasPrefix(loc.Path, to+"/")
		if enc := q.Encode(); enc != "" {
			to += "?" + enc
		}
		nameFG, attrs := th.TextPrimary, style.AttrNone
		if on {
			nameFG, attrs = th.Accent, style.AttrBold
		}
		rows = append(rows, matrix.Fragment(router.Link(router.LinkProps{
			To:      to,
			FocusID: "project-" + strconv.Itoa(p.ID),
			Style:   style.Style{Width: style.Pct(100), Gap: 1, Padding: style.PadXY(1, 0)},
			Children: []matrix.Node{
				matrix.Text(fmt.Sprintf("#%d", p.ID), style.Style{FG: th.TextMuted, NoShrink: true, TextWrap: style.WrapNone}),
				matrix.Text(p.Name, style.Style{FG: nameFG, Attrs: attrs, FlexGrow: 1, TextWrap: style.WrapTruncate}),
				ui.Badge(ui.BadgeProps{Label: p.Status, Variant: statusVariant(p.Status)}),
			},
		})).WithKey("p"+strconv.Itoa(p.ID)))
	}
	if len(rows) == 0 {
		rows = append(rows, text("No match. Clear the search or pick All.", th.TextMuted))
	}

	listW := 38
	if matrix.UseMediaQuery(c, matrix.MediaQuery{MaxWidth: 99}) {
		listW = 34
	}
	return matrix.Row(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1}},
		ui.Panel(ui.PanelProps{
			Title: fmt.Sprintf("Projects · %d shown", len(list)),
			Style: style.Style{Width: style.Cells(listW), NoShrink: true, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden},
		},
			router.TabRouter(router.TabRouterProps{Tabs: tabs, TestID: "status"}),
			row(0, sortLinks...),
			ui.TextInput(ui.TextInputProps{
				Value:       q.Get("q"),
				Placeholder: "search  (f cycles status)",
				Prefix:      "?q=",
				TestID:      "search",
				OnChange:    func(v string) { r.Replace(with("q", v)) },
			}),
			matrix.Col(matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}}, rows...),
		),
		fill(router.Outlet(c)),
	)
}

func projectsIndex(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	loc := router.UseLocation(c)
	lines := []matrix.Node{
		text("Pick a project. Filter, sort and search live in the location:", th.TextSecondary),
		text(loc.String(), th.Accent, style.AttrBold),
		blank(),
	}
	for _, k := range []string{"status", "sort", "q"} {
		v := loc.Query.Get(k)
		if v == "" {
			v = "—"
		}
		lines = append(lines, row(1,
			matrix.Text(k, style.Style{FG: th.TextMuted, Width: style.Cells(8), NoShrink: true}),
			text(v, th.TextPrimary, style.AttrBold),
		))
	}
	lines = append(lines, blank(), text("Change them, then Alt+← steps back through each.", th.TextMuted))
	return panel("UseQuery", nil, lines...)
}

func querySuffix(q router.QueryParams) string {
	if enc := q.Encode(); enc != "" {
		return "?" + enc
	}
	return ""
}

func projectLayout(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	id := router.UseParams(c).Get("id")
	suffix := querySuffix(router.UseQuery(c))
	p, ok := findProject(id)
	if !ok {
		return panel("Unknown project", nil,
			text("No project #"+id+". The :id route matched, the data did not.", th.Danger),
			router.Link(router.LinkProps{To: "/projects" + suffix, Label: "All projects"}),
		)
	}
	done := p.done()
	return panel(p.Name, ui.Badge(ui.BadgeProps{Label: p.Status, Variant: statusVariant(p.Status)}),
		text(fmt.Sprintf("%s · %s · :id = %s", p.Summary, p.Owner, id), th.TextSecondary),
		router.TabRouter(router.TabRouterProps{Tabs: []router.TabRoute{
			{To: "." + suffix, Label: "Overview", Exact: true},
			{To: "tasks" + suffix, Label: "Tasks", Badge: fmt.Sprintf("%d/%d", done, len(p.Tasks))},
		}}),
		fill(router.Outlet(c)),
	)
}

func projectOverview(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	id := router.UseParams(c).Get("id")
	q := router.UseQuery(c)
	suffix := querySuffix(q)
	p, _ := findProject(id)
	done := p.done()
	list := filterProjects(q.Get("status"), q.Default("sort", "name"), q.Get("q"))
	var prev, next matrix.Node
	for i, x := range list {
		if x.ID != p.ID {
			continue
		}
		if i > 0 {
			prev = router.Link(router.LinkProps{To: fmt.Sprintf("/projects/%d%s", list[i-1].ID, suffix), Label: "← " + list[i-1].Name})
		}
		if i < len(list)-1 {
			next = router.Link(router.LinkProps{To: fmt.Sprintf("/projects/%d%s", list[i+1].ID, suffix), Label: list[i+1].Name + " →"})
		}
	}
	return matrix.Col(
		matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.PadTRBL(1, 0, 0, 0)}},
		ui.ProgressBar(ui.ProgressBarProps{Value: float64(done) / float64(max(1, len(p.Tasks))), Label: "Done", ShowPercent: true}),
		text(fmt.Sprintf("Updated %d days ago. %d of %d tasks done.", p.Updated, done, len(p.Tasks)), th.TextSecondary),
		row(1, router.Link(router.LinkProps{To: "tasks" + suffix, Label: "Open tasks"}), prev, next),
	)
}

func projectTasks(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	p, _ := findProject(router.UseParams(c).Get("id"))
	nodes := []matrix.Node{}
	for _, t := range p.Tasks {
		mark, fg := "○", th.TextPrimary
		if t.Done {
			mark, fg = "✓", th.Success
		}
		nodes = append(nodes, row(1, text(mark, fg, style.AttrBold), text(t.Title, fg)))
	}
	nodes = append(nodes, router.Link(router.LinkProps{To: ".." + querySuffix(router.UseQuery(c)), Label: "← Overview"}))
	return matrix.Col(matrix.HostProps{Style: style.Style{Padding: style.PadTRBL(1, 0, 0, 0)}}, nodes...)
}

func docsScreen(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	rel := strings.Trim(router.UseParams(c).Get("path"), "/")
	body, isFile := docFiles[rel]
	parent := func(p string) string {
		if i := strings.LastIndex(p, "/"); i >= 0 {
			return p[:i]
		}
		return ""
	}
	dir := rel
	if isFile {
		dir = parent(rel)
	}
	// list nearest real folder
	entries, ok := docList(dir)
	for !ok {
		dir = parent(dir)
		entries, ok = docList(dir)
	}
	isDir := !isFile && dir == rel

	items := []router.BreadcrumbItem{{Label: "docs", To: "/docs"}}
	acc := "/docs"
	if rel != "" {
		for _, seg := range strings.Split(rel, "/") {
			acc += "/" + seg
			items = append(items, router.BreadcrumbItem{Label: seg, To: acc})
		}
	}

	var listing []matrix.Node
	if dir != "" {
		listing = append(listing, router.Link(router.LinkProps{To: strings.TrimSuffix("/docs/"+parent(dir), "/"), Label: "..", Exact: true}))
	}
	for _, e := range entries {
		to := "/docs/" + strings.TrimPrefix(dir+"/"+e.Name, "/")
		label := "  " + e.Name
		if e.Dir {
			label = "▸ " + e.Name + "/"
		}
		listing = append(listing, matrix.Fragment(router.Link(router.LinkProps{To: to, Label: label, Exact: !e.Dir, FocusID: "doc:" + to})).WithKey(to))
	}

	var view matrix.Node
	switch {
	case isFile:
		view = panel(rel, nil, ui.ScrollView(ui.ScrollViewProps{Style: style.Style{FlexGrow: 1}}, ui.Markdown(body)))
	case isDir:
		view = panel(strings.TrimSuffix("/docs/"+dir, "/"), nil,
			text(fmt.Sprintf("%d items, all served by one docs/*path route.", len(entries)), th.TextSecondary),
			text("Try a path that does not exist:", th.TextMuted),
			router.Link(router.LinkProps{To: "/docs/guides/missing.md", Label: "/docs/guides/missing.md"}),
		)
	default:
		view = panel("No such doc", nil,
			text("Nothing at docs/"+rel, th.Danger, style.AttrBold),
			text("The wildcard matched; the lookup did not.", th.TextSecondary),
			router.Link(router.LinkProps{To: "/docs", Label: "Docs home"}),
		)
	}

	return matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1}},
		row(2,
			router.Breadcrumbs(router.BreadcrumbsProps{Items: items, Separator: " / ", TestID: "doc-path"}),
			text(fmt.Sprintf("*path = %q", rel), th.TextMuted),
		),
		matrix.Row(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1}},
			ui.Panel(ui.PanelProps{
				Title: "Files",
				Style: style.Style{Width: style.Cells(26), NoShrink: true, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden},
			}, listing...),
			view,
		),
	)
}

var padMounts = map[bool]int{}

var padWords = []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel", "india", "juliet", "kilo", "lima"}

func notesScreen(c *matrix.Ctx) matrix.Node   { return padScreen(c, true) }
func scratchScreen(c *matrix.Ctx) matrix.Node { return padScreen(c, false) }

func padScreen(c *matrix.Ctx, kept bool) matrix.Node {
	th := matrix.UseTheme(c)
	mount := matrix.UseRef(c, 0)
	if mount.Current == 0 {
		padMounts[kept]++
		mount.Current = padMounts[kept]
	}
	note, setNote := matrix.UseState(c, "")
	count, setCount := matrix.UseState(c, 0)
	line, setLine := matrix.UseState(c, 0)

	title, blurb, variant, other, otherLabel := "Notes · KeepAlive", "Leave and come back: text, count and scroll are kept.", ui.VariantSuccess, "/scratch", "compare Scratch →"
	if !kept {
		title, blurb, variant, other, otherLabel = "Scratch · plain route", "Leaving unmounts it. Come back and it starts over.", ui.VariantWarning, "/notes", "compare Notes →"
	}
	const lines = 60
	return panel(title, ui.Badge(ui.BadgeProps{Label: fmt.Sprintf("mount #%d", mount.Current), Variant: variant, TestID: "mounts"}),
		row(2, text(blurb, th.TextSecondary), router.Link(router.LinkProps{To: other, Label: otherLabel})),
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter, NoShrink: true}},
			matrix.Box(matrix.HostProps{Style: style.Style{FlexGrow: 1}}, ui.TextInput(ui.TextInputProps{
				Value: note, Placeholder: "type here, switch tabs, come back", OnChange: setNote, TestID: "pad-input",
			})),
			ui.Button(ui.ButtonProps{Label: "+1", Variant: ui.VariantPrimary, OnClick: func() { setCount(count + 1) }, TestID: "pad-inc",
				Style: style.Style{AlignSelf: style.AlignCenter, HasAlignSelf: true}}),
			matrix.Text(fmt.Sprintf("count %d", count), style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		),
		text(fmt.Sprintf("line %d of %d selected · wheel or ↑↓ to scroll", line+1, lines), th.TextMuted),
		ui.VirtualList(ui.VirtualListProps{
			ItemCount:  lines,
			Selected:   line,
			OnSelect:   setLine,
			ShowScroll: true,
			TestID:     "pad-list",
			Style:      style.Style{FlexGrow: 1},
			RenderRow: func(i int, sel bool) matrix.Node {
				fg, bg := th.TextSecondary, style.NoColor
				if sel {
					fg, bg = th.SelectionFG, th.SelectionBG
				}
				return matrix.Row(matrix.HostProps{Style: style.Style{BG: bg, Padding: style.PadXY(1, 0)}},
					text(fmt.Sprintf("%02d  %s %s", i+1, padWords[i%len(padWords)], padWords[(i*7+3)%len(padWords)]), fg))
			},
		}),
	)
}

func adminLayout(c *matrix.Ctx) matrix.Node {
	return matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1}},
		router.TabRouter(router.TabRouterProps{Tabs: []router.TabRoute{
			{To: ".", Label: "Dashboard", Exact: true},
			{To: "settings", Label: "Settings"},
		}, TestID: "admin"}),
		fill(router.Outlet(c)),
	)
}

func adminHome(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	s := matrix.UseContext(c, demoCtx)
	return panel("Signed in as "+s.user, nil,
		text("You got past the enter Guard on /admin.", th.TextSecondary),
		text("Sign out and the Admin tab sends you to /login again.", th.TextSecondary),
		blank(),
		row(2,
			router.Link(router.LinkProps{To: "settings", Label: "Edit settings"}),
			ui.Button(ui.ButtonProps{Label: "Sign out", Variant: ui.VariantGhost, OnClick: s.signOut}),
		),
	)
}

func field(th *matrix.Theme, label string, input matrix.Node) matrix.Node {
	return matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, AlignItems: style.AlignCenter, NoShrink: true}},
		matrix.Text(label, style.Style{FG: th.TextSecondary, Width: style.Cells(7), NoShrink: true}),
		matrix.Box(matrix.HostProps{Style: style.Style{FlexGrow: 1, MaxWidth: 48}}, input),
	)
}

func settingsScreen(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	s := matrix.UseContext(c, demoCtx)
	saved, setSaved := matrix.UseState(c, s.saved)
	draft, setDraft := matrix.UseState(c, s.saved)
	pending, setPending := matrix.UseState(c, (*leave)(nil))
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		s.ask = func(l leave) { setPending(&l) }
		return func() {
			s.ask = nil
			s.dirty = false
		}
	}, matrix.OnMount)

	dirty := draft != saved
	edit := func(next profile) {
		setDraft(next)
		s.dirty = next != saved
	}
	save := func() {
		s.saved = draft
		setSaved(draft)
		s.dirty = false
		s.toast("Saved", "Settings stored", ui.VariantSuccess)
	}
	proceed := func(l leave) {
		setPending(nil)
		s.resume(l)
	}

	state := text("✓ all saved", th.Success)
	if dirty {
		state = text("● unsaved, now try to leave", th.Warning, style.AttrBold)
	}

	var modal matrix.Node
	if pending != nil {
		l := *pending
		modal = ui.Modal(ui.ModalProps{
			Open:    true,
			Title:   "Unsaved changes",
			Width:   style.Cells(52),
			OnClose: func() { setPending(nil) },
			TestID:  "leave-modal",
			Footer: row(1,
				ui.Button(ui.ButtonProps{Label: "Stay", Variant: ui.VariantGhost, OnClick: func() { setPending(nil) }}),
				ui.Button(ui.ButtonProps{Label: "Discard", Variant: ui.VariantDanger, OnClick: func() {
					s.dirty = false
					proceed(l)
				}}),
				ui.Button(ui.ButtonProps{Label: "Save & go", Variant: ui.VariantPrimary, OnClick: func() {
					save()
					proceed(l)
				}}),
			),
		},
			text("BeforeLeave stopped a "+l.action.String()+" to", th.TextSecondary),
			text(l.to.String(), th.Accent, style.AttrBold),
		)
	}

	return matrix.Fragment(
		panel("Profile", state,
			field(th, "Name", ui.TextInput(ui.TextInputProps{Value: draft.Name, Placeholder: "display name", TestID: "name",
				OnChange: func(v string) { n := draft; n.Name = v; edit(n) }})),
			field(th, "Email", ui.TextInput(ui.TextInputProps{Value: draft.Email, Placeholder: "you@example.com", TestID: "email",
				OnChange: func(v string) { n := draft; n.Email = v; edit(n) }})),
			field(th, "", ui.Checkbox(ui.CheckboxProps{Label: "Weekly digest", Checked: draft.Digest,
				OnChange: func(v bool) { n := draft; n.Digest = v; edit(n) }})),
			blank(),
			field(th, "", row(1,
				ui.Button(ui.ButtonProps{Label: "Save", Variant: ui.VariantPrimary, Disabled: !dirty, OnClick: save, TestID: "save"}),
				ui.Button(ui.ButtonProps{Label: "Revert", Variant: ui.VariantGhost, Disabled: !dirty, OnClick: func() { edit(saved) }}),
			)),
		),
		modal,
	)
}

func loginScreen(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	s := matrix.UseContext(c, demoCtx)
	q := router.UseQuery(c)
	next := q.Default("next", "/admin")
	name, setName := matrix.UseState(c, "")
	errMsg, setErr := matrix.UseState(c, "")

	var body []matrix.Node
	if s.user != "" {
		body = []matrix.Node{
			text("Signed in as "+s.user+".", th.Success, style.AttrBold),
			row(2, router.Link(router.LinkProps{To: next, Label: "Continue to " + next}),
				ui.Button(ui.ButtonProps{Label: "Sign out", Variant: ui.VariantGhost, OnClick: s.signOut})),
		}
	} else {
		submit := func() {
			n := strings.TrimSpace(name)
			if n == "" {
				setErr("Type any name.")
				return
			}
			s.signIn(n)
			s.hist.Replace(next)
		}
		from := "Admin is behind an enter Guard."
		if q.Has("next") {
			from = "The Guard on /admin sent you here from " + next
		}
		body = []matrix.Node{
			text(from, th.TextSecondary),
			text("Any name works.", th.TextMuted),
			ui.TextInput(ui.TextInputProps{Value: name, Placeholder: "your name", AutoFocus: true, TestID: "login-name",
				OnChange: setName, OnSubmit: func(string) { submit() }}),
			row(2, ui.Button(ui.ButtonProps{Label: "Sign in", Variant: ui.VariantPrimary, OnClick: submit, TestID: "login-btn"}), text(errMsg, th.Danger)),
		}
	}
	return matrix.Row(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, JustifyContent: style.JustifyCenter, AlignItems: style.AlignStart, Padding: style.PadTRBL(1, 0, 0, 0)}},
		ui.Panel(ui.PanelProps{
			Title: "Sign in",
			Style: style.Style{Width: style.Cells(60), Padding: style.PadXY(1, 0)},
		}, body...),
	)
}

func sessionScreen(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	s := matrix.UseContext(c, demoCtx)
	router.UseRouter(c) // rerender on navigation
	entries := s.hist.Entries()
	idx := s.hist.Index()
	saved := matrix.UseMemo(c, func() string {
		data, err := os.ReadFile(savePath)
		if err != nil {
			return ""
		}
		return string(data)
	}, s.saveRev)

	rows := make([]matrix.Node, 0, len(entries))
	for i, e := range entries {
		v, mark := ui.VariantGhost, "  "
		if i == idx {
			v, mark = ui.VariantSecondary, "▶ "
		}
		rows = append(rows, ui.Button(ui.ButtonProps{
			Label:   fmt.Sprintf("%s%2d  %s", mark, i+1, e.Location.String()),
			Variant: v,
			TestID:  fmt.Sprintf("entry-%d", i+1),
			OnClick: func() { s.hist.Go(i - idx) },
		}))
	}

	if saved == "" {
		saved = "Nothing saved yet. Ctrl+S writes the stack here."
	}
	return matrix.Row(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1}},
		panel(fmt.Sprintf("History · %d entries", len(entries)), nil,
			text("Click an entry to jump there with Go(n).", th.TextMuted),
			ui.ScrollView(ui.ScrollViewProps{Style: style.Style{FlexGrow: 1}}, rows...),
		),
		panel("Saved JSON", nil,
			matrix.Text(savePath, style.Style{FG: th.TextMuted, TextWrap: style.WrapChar}),
			row(1,
				ui.Button(ui.ButtonProps{Label: "Save", Variant: ui.VariantPrimary, OnClick: s.save, TestID: "btn-save"}),
				ui.Button(ui.ButtonProps{Label: "Load", OnClick: s.load, TestID: "btn-load"}),
				ui.Button(ui.ButtonProps{Label: "Forget", Variant: ui.VariantGhost, OnClick: s.forget, TestID: "btn-forget"}),
			),
			ui.ScrollView(ui.ScrollViewProps{Style: style.Style{FlexGrow: 1}, TestID: "saved-json"},
				matrix.Text(saved, style.Style{FG: th.TextSecondary, TextWrap: style.WrapChar})),
		),
	)
}

func notFoundScreen(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	r := router.UseRouter(c)
	loc := router.UseLocation(c)
	return panel("404", nil,
		text("Nothing at "+loc.Path, th.Danger, style.AttrBold),
		text(fmt.Sprintf("The catch-all route * matched it: * = %q", router.UseParams(c).Get("*")), th.TextSecondary),
		blank(),
		row(2,
			ui.Button(ui.ButtonProps{Label: "◀ Back", Disabled: !r.CanGoBack, OnClick: func() { r.Back() }}),
			router.Link(router.LinkProps{To: "/", Label: "Home"}),
		),
	)
}
