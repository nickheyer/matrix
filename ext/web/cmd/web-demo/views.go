package main

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/web"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

func lobby(c *matrix.Ctx, h *hub) matrix.Node {
	sess := web.UseSession(c)
	r := matrix.UseSyncExternalStore(c, h.subscribe, h.snapshot)
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	clip := matrix.UseClipboard(c)
	win := matrix.UseWindowSize(c)

	now, setNow := matrix.UseState(c, time.Now())
	matrix.UseInterval(c, time.Second, func() { setNow(time.Now()) })
	mountSeq := matrix.UseRef(c, r.lastSeq()) // no replay of old news
	copiedAt, setCopiedAt := matrix.UseState(c, time.Time{})
	dismissed, setDismissed := matrix.UseState(c, 0)

	me := r.find(sess)
	invite := inviteLink(sess, suggestName(r))
	title := fmt.Sprintf("%s · %d online", me.name, r.online)

	matrix.UseEffect(c, func() matrix.Cleanup {
		app.SetTitle(title)
		return nil
	}, title)

	copyInvite := func() {
		clip.Copy(invite)
		setCopiedAt(time.Now())
	}
	km := keymap.UseKeymap(c, keymap.MustNew(
		keymap.Binding{ID: "copy", Keys: []string{"c"}, Category: "Session", Title: "Copy invite link", ShortLabel: "Copy link", Priority: 30, Run: copyInvite},
		keymap.Binding{ID: "wave", Keys: []string{"w"}, Category: "Session", Title: "Wave at everyone", ShortLabel: "Wave", Priority: 20, Run: func() { h.wave(sess) }},
		keymap.Binding{ID: "leave", Keys: keymap.KeysQuit(), Category: "Session", Title: "Leave", ShortLabel: "Leave", Priority: 10, Run: app.Quit},
	))

	scheme := "light"
	if th.IsDark {
		scheme = "dark"
	}
	copied := !copiedAt.IsZero() && now.Sub(copiedAt) < 3*time.Second

	// someone else waved just now
	var wave *event
	if n := len(r.events); n > 0 {
		e := r.events[n-1]
		if e.wave && e.seq > max(mountSeq.Current, dismissed) && e.from != sess && now.Sub(e.at) < 3*time.Second {
			wave = &e
		}
	}

	v := view{th: th}
	header := matrix.Row(
		matrix.HostProps{Style: style.Style{
			Height: style.Cells(1), BG: th.SurfaceElevated, Padding: style.PadXY(1, 0), Gap: 1, NoShrink: true,
		}},
		matrix.Text("◆ matrix-web", style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		matrix.Text("Hello, "+me.name, style.Style{FG: th.TextPrimary, FlexGrow: 1, TextWrap: style.WrapTruncate}),
		ui.Badge(ui.BadgeProps{Label: fmt.Sprintf("%d online", r.online), Variant: ui.VariantSuccess}),
		ui.Badge(ui.BadgeProps{Label: scheme, Variant: ui.VariantInfo}),
	)
	footer := ui.StatusBar(ui.StatusBarProps{Hints: km.Hints(3)})

	// tiny window: plain lines, no panels
	if win.W < 64 || win.H < 20 {
		var others []string
		for _, p := range r.peers {
			if p.sess != sess {
				others = append(others, p.name)
			}
		}
		with := "nobody else yet"
		if len(others) > 0 {
			with = "with " + strings.Join(others, ", ")
		}
		lines := []matrix.Node{
			v.line(fmt.Sprintf("%d × %d · %s", win.W, win.H, scheme), th.TextSecondary),
			v.line(with, th.TextPrimary),
			v.line(invite, th.Info),
		}
		switch {
		case copied:
			lines = append(lines, v.line("✓ invite link copied", th.Success))
		case wave != nil:
			lines = append(lines, v.line("» "+wave.text, th.Accent))
		}
		return v.screen(header, matrix.Col(matrix.HostProps{Style: style.Style{FlexGrow: 1, Padding: style.PadXY(1, 0)}}, lines...), footer)
	}

	you := v.panel("You", 0,
		v.kv("name", me.name),
		v.kv("from", me.addr),
		v.kv("here", ago(now.Sub(me.since))),
		v.kv("query", queryHint(sess)),
	)

	caps := app.Capabilities()
	px := "cell size pending"
	if cw, ch := caps.CellWidthPx, caps.CellHeightPx; cw > 0 && ch > 0 {
		px = fmt.Sprintf("%d×%d px cells, %d×%d px", cw, ch, cw*win.W, ch*win.H)
	}
	follow := scheme + ", " + th.Name
	if !caps.HasBackground {
		follow += " (default)"
	}
	browser := v.panel("Browser", 0,
		matrix.Text(fmt.Sprintf("%d × %d", win.W, win.H), style.Style{FG: th.Accent, Attrs: style.AttrBold}),
		matrix.Text(px, style.Style{FG: th.TextMuted, TextWrap: style.WrapTruncate}),
		v.kv("theme", follow),
		v.kv("tab", title),
	)

	rows := make([]matrix.Node, 0, len(r.peers))
	for _, p := range r.peers {
		name, fg := p.name, th.TextPrimary
		if p.sess == sess {
			name, fg = p.name+" (you)", th.Accent
		}
		rows = append(rows, matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1}},
			matrix.Text("●", style.Style{FG: th.Success, NoShrink: true}),
			matrix.Text(name, style.Style{FG: fg, FlexGrow: 1, TextWrap: style.WrapTruncate}),
			matrix.Text(ago(now.Sub(p.since)), style.Style{FG: th.TextMuted, NoShrink: true}),
		).WithKey(fmt.Sprint(p.id)))
	}
	online := v.panel(fmt.Sprintf("Online · %d", r.online), 1, rows...)

	note := matrix.Text("open it in another tab, or send it to a friend", style.Style{FG: th.TextMuted, TextWrap: style.WrapTruncate})
	if copied {
		note = matrix.Text("✓ copied to your clipboard", style.Style{FG: th.Success})
	}
	share := v.panel("Invite", 0,
		matrix.Text(invite, style.Style{FG: th.Info, LinkURL: invite, TextWrap: style.WrapChar}),
		note,
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, Margin: style.Edges{Top: 1}}},
			ui.Button(ui.ButtonProps{Label: "Copy link", Variant: ui.VariantPrimary, FocusID: "copy", OnClick: copyInvite}),
			ui.Button(ui.ButtonProps{Label: "Wave", Variant: ui.VariantSecondary, FocusID: "wave", OnClick: func() { h.wave(sess) }}),
		),
	)

	feed := make([]matrix.Node, 0, len(r.events))
	for i := len(r.events) - 1; i >= 0; i-- {
		e := r.events[i]
		feed = append(feed, matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 2}},
			matrix.Text(e.at.Format("15:04:05"), style.Style{FG: th.TextMuted, NoShrink: true}),
			matrix.Text(e.text, style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate}),
		).WithKey(fmt.Sprint(e.seq)))
	}
	activity := v.panel("Activity", 1, feed...)

	// cards sized to content, lists take the rest
	var body matrix.Node
	if win.W >= 110 && win.H >= 28 {
		body = v.col(
			v.row(0, v.grow(you), v.grow(browser), v.grow(share)),
			v.row(1, v.grow(online), v.grow(activity)),
		)
	} else {
		body = v.row(1, v.col(you, browser, activity), v.col(online, share))
	}

	var toasts []ui.Toast
	if wave != nil {
		seq := wave.seq
		toasts = append(toasts, ui.Toast{ID: fmt.Sprint("wave-", seq), Title: wave.text, Variant: ui.VariantInfo,
			OnDismiss: func() { setDismissed(seq) }})
	}
	return v.screen(header, body, footer, ui.ToastStack(toasts))
}

type view struct {
	th *style.Theme
}

func (v view) screen(children ...matrix.Node) matrix.Node {
	return matrix.Col(
		matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: v.th.Canvas}},
		children...,
	)
}

// grow 0 keeps a panel to its content
func (v view) panel(title string, grow float64, children ...matrix.Node) matrix.Node {
	st := style.Style{Padding: style.PadXY(1, 0)}
	if grow > 0 {
		st.FlexGrow, st.FlexBasis = grow, style.Cells(0)
	}
	return ui.Panel(ui.PanelProps{Title: title, Style: st}, children...)
}

// equal share of a row
func (v view) grow(n matrix.Node) matrix.Node {
	return matrix.Col(matrix.HostProps{Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0)}}, n)
}

func (v view) row(grow float64, children ...matrix.Node) matrix.Node {
	st := style.Style{Gap: 1, Padding: style.PadXY(1, 0), NoShrink: grow == 0}
	if grow > 0 {
		st.FlexGrow, st.FlexBasis = grow, style.Cells(0)
	}
	return matrix.Row(matrix.HostProps{Style: st}, children...)
}

func (v view) col(children ...matrix.Node) matrix.Node {
	return matrix.Col(matrix.HostProps{Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0)}}, children...)
}

func (v view) kv(key, value string) matrix.Node {
	return matrix.Row(
		matrix.HostProps{Style: style.Style{Gap: 1}},
		matrix.Text(key, style.Style{FG: v.th.TextMuted, Width: style.Cells(5), NoShrink: true}),
		matrix.Text(value, style.Style{FG: v.th.TextPrimary, TextWrap: style.WrapTruncate}),
	)
}

func (v view) line(text string, fg style.Color) matrix.Node {
	return matrix.Text(text, style.Style{FG: fg, TextWrap: style.WrapTruncate})
}

func queryHint(s *web.Session) string {
	if s == nil || s.Query.Get("user") == "" {
		return "none, add ?user=you"
	}
	return "?user=" + s.Query.Get("user")
}

func inviteLink(s *web.Session, name string) string {
	u := url.URL{Scheme: "http", Host: "localhost", Path: "/", RawQuery: url.Values{"user": {name}}.Encode()}
	if s != nil && s.Request != nil {
		u.Host = s.Request.Host
		if s.Request.TLS != nil {
			u.Scheme = "https"
		}
	}
	return u.String()
}
