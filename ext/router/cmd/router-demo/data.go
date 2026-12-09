package main

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

type task struct {
	Title string
	Done  bool
}

type project struct {
	ID      int
	Name    string
	Status  string
	Owner   string
	Updated int // days ago
	Summary string
	Tasks   []task
}

var projects = []project{
	{1, "Atlas", "active", "Ada", 1, "Billing service rewrite", []task{{"Split invoices out", true}, {"Retry webhooks", false}, {"Load test", false}}},
	{2, "Beacon", "paused", "Linus", 12, "Mobile onboarding", []task{{"Welcome flow", true}, {"Push opt-in", false}}},
	{3, "Cobalt", "active", "Grace", 3, "Search relevance", []task{{"Collect queries", true}, {"Tune ranking", true}, {"A/B test", false}, {"Ship", false}}},
	{4, "Delta", "done", "Ken", 30, "Warehouse migration", []task{{"Copy tables", true}, {"Switch readers", true}}},
	{5, "Ember", "active", "Barbara", 0, "Design system", []task{{"Tokens", true}, {"Buttons", false}, {"Forms", false}}},
	{6, "Fjord", "paused", "Dennis", 21, "Status page", []task{{"Uptime probes", false}}},
	{7, "Garnet", "done", "Margaret", 45, "Edge cache", []task{{"Purge API", true}, {"Warmup", true}, {"Dashboards", true}}},
	{8, "Harbor", "active", "Rob", 5, "Docs site", []task{{"Content audit", true}, {"New nav", false}}},
}

func (p project) done() int {
	n := 0
	for _, t := range p.Tasks {
		if t.Done {
			n++
		}
	}
	return n
}

var statuses = []string{"", "active", "paused", "done"}

var sorts = []string{"name", "updated", "status"}

func findProject(id string) (project, bool) {
	for _, p := range projects {
		if strconv.Itoa(p.ID) == id {
			return p, true
		}
	}
	return project{}, false
}

func filterProjects(status, sortBy, q string) []project {
	q = strings.ToLower(strings.TrimSpace(q))
	var out []project
	for _, p := range projects {
		if status != "" && p.Status != status {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(p.Name+" "+p.Summary+" "+p.Owner), q) {
			continue
		}
		out = append(out, p)
	}
	slices.SortStableFunc(out, func(a, b project) int {
		switch sortBy {
		case "updated":
			return cmp.Compare(a.Updated, b.Updated)
		case "status":
			return cmp.Or(cmp.Compare(a.Status, b.Status), cmp.Compare(a.Name, b.Name))
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return out
}

var docFiles = map[string]string{
	"readme.md":            "# Docs\n\nA fake tree served by one route: **docs/*path**.\n\nThe wildcard takes the rest of the path, so every folder and file below is the same screen with a different **path** param.",
	"changelog.md":         "# Changelog\n\n- KeepAlive instances are bounded per Outlet (**MaxKeepAlive**).\n- **BeforeLeave** is asked once per navigation, leaf to root.\n- Route tables are compiled only when their paths change.",
	"guides/routing.md":    "# Routing\n\nRoutes nest. A layout renders **router.Outlet(c)** where its child goes.\n\n- static **projects** beats\n- param **:id** beats\n- optional **:tab?** beats\n- wildcard ***path**\n\nThis app nests four deep: shell → projects → project → tab.",
	"guides/guards.md":     "# Guards\n\n**Guard** runs before a route is entered, **BeforeLeave** before it is left. Each returns **Allow()**, **Deny(reason)** or **Redirect(to)**.\n\nHere **Admin** redirects to **/login?next=…** until you sign in, and **Settings** denies leaving while the form has unsaved edits.",
	"guides/keep-alive.md": "# KeepAlive\n\nA **KeepAlive** route stays mounted, hidden, when you leave it. Its hooks keep their state: text, counters, scroll.\n\n**Notes** is kept alive. **Scratch** is the same screen without it.",
	"guides/query.md":      "# Query params\n\n**router.UseQuery(c)** reads **?status=active&sort=name**.\n\nThe project list keeps its filter, sort and search in the location, so Back and Forward replay them and a saved session restores them.",
	"api/history.md":       "# History\n\n**Push**, **Replace**, **Back**, **Forward**, **Go(n)**.\n\n**EncodeState()** writes the whole stack as JSON and **RestoreState(data)** loads it back. Ctrl+S and Ctrl+O do that here.",
	"api/link.md":          "# Link\n\n**router.Link{To: \"/projects/3\"}** is focusable and clickable. Enter or a click navigates.\n\nRelative targets resolve against the route that renders the link; **?q=x** keeps the path.",
	"api/tabs.md":          "# TabRouter & Breadcrumbs\n\n**TabRouter** marks the most specific tab for the location. **Breadcrumbs** builds its trail from the matched routes, or takes **Items**.",
}

type docEntry struct {
	Name string
	Dir  bool
}

// docList returns the entries of folder dir ("" is the root), or false if there is no such folder.
func docList(dir string) ([]docEntry, bool) {
	prefix := ""
	if dir != "" {
		prefix = dir + "/"
	}
	seen := map[string]bool{}
	var out []docEntry
	for p := range docFiles {
		rest, ok := strings.CutPrefix(p, prefix)
		if !ok {
			continue
		}
		name, _, isDir := strings.Cut(rest, "/")
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, docEntry{Name: name, Dir: isDir})
	}
	slices.SortFunc(out, func(a, b docEntry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return out, len(out) > 0 || dir == ""
}
