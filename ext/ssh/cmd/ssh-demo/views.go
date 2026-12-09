package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	matrixssh "github.com/nickheyer/matrix/ext/ssh"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
	"golang.org/x/crypto/ssh"
)

const (
	panelRows = 6
	nameW     = 10
)

func lobby(c *matrix.Ctx, h *hub) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	sess := matrixssh.UseSession(c)
	win := matrix.UseWindowSize(c)
	snap := matrix.UseSyncExternalStoreWithEqual(c, h.subscribe, h.snapshot, func(a, b *snapshot) bool { return a == b })

	now, setNow := matrix.UseState(c, time.Now())
	matrix.UseInterval(c, time.Second, func() { setNow(time.Now()) })

	chatting, setChatting := matrix.UseState(c, false)
	draft, setDraft := matrix.UseState(c, "")

	// others see our size live
	matrix.UseEffect(c, func() matrix.Cleanup {
		h.resize(sess, win.W, win.H)
		return nil
	}, win.W, win.H)

	send := func(text string) {
		h.say(sess, text)
		setDraft("")
		setChatting(false)
	}
	cycleTheme := func() {
		all := style.AllThemes()
		i := slices.IndexFunc(all, func(t *style.Theme) bool { return t.Name == th.Name })
		app.SetTheme(all[(i+1)%len(all)])
	}

	var reg *keymap.Registry
	if chatting {
		reg = keymap.MustNewStrict(
			keymap.Binding{ID: "send", Keys: []string{"enter"}, Title: "Send", Run: func() { send(draft) }},
			keymap.Binding{ID: "cancel", Keys: keymap.KeysCancel(), Title: "Cancel", Run: func() {
				setDraft("")
				setChatting(false)
			}},
		)
	} else {
		reg = keymap.MustNewStrict(
			keymap.Binding{ID: "say", Keys: []string{"enter"}, Title: "Say", Run: func() { setChatting(true) }},
			keymap.Binding{ID: "theme", Keys: []string{"t"}, Title: "Theme", Run: cycleTheme},
			keymap.Binding{ID: "quit", Keys: keymap.KeysQuit(), Title: "Quit", Run: app.Quit},
		)
	}
	km := keymap.UseKeymap(c, reg)

	since := now
	for _, p := range snap.peers {
		if p.sess == sess {
			since = p.since
		}
	}

	// side by side 3:2, stacked on narrow terms
	top, youShare, onlineShare := matrix.Row, 3, 2
	if win.W < 72 {
		top, youShare, onlineShare = matrix.Col, 0, 0
	}
	return matrix.Col(
		matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas}},
		header(th, sess, h, now),
		top(
			matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.PadXY(1, 0), NoShrink: true}},
			youPanel(th, sess, app.Capabilities().ColorProfile, win, now.Sub(since), youShare),
			onlinePanel(th, sess, snap.peers, now, win.W >= 124, onlineShare),
		),
		matrix.FC(feed, feedProps{
			log:      snap.log,
			chatting: chatting,
			draft:    draft,
			onDraft: func(v string) {
				if r := []rune(v); len(r) > maxSay {
					v = string(r[:maxSay])
				}
				setDraft(v)
			},
			onSend: send,
		}),
		ui.StatusBar(ui.StatusBarProps{
			Left:  []matrix.Node{matrix.Text("● live", style.Style{FG: th.Success, NoShrink: true})},
			Hints: km.Hints(0),
			Right: []matrix.Node{matrix.Text(th.Name, style.Style{FG: th.TextMuted, NoShrink: true})},
		}),
	)
}

func header(th *style.Theme, s *matrixssh.Session, h *hub, now time.Time) matrix.Node {
	stats := fmt.Sprintf("%d online · server up %s", h.srv.ActiveSessions(), ago(now.Sub(h.start)))
	return matrix.Row(
		matrix.HostProps{Style: style.Style{
			Height:         style.Cells(1),
			BG:             th.SurfaceElevated,
			Padding:        style.PadXY(1, 0),
			Gap:            2,
			JustifyContent: style.JustifySpaceBetween,
			NoShrink:       true,
		}},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 2, Overflow: style.OverflowHidden}},
			matrix.Text("◆ matrix-ssh", style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true, TextWrap: style.WrapNone}),
			matrix.Text(clip(s.User, 20)+" @ "+s.LocalAddr.String(), style.Style{FG: th.TextSecondary, TextWrap: style.WrapTruncate}),
		),
		matrix.Text(stats, style.Style{FG: th.TextMuted, NoShrink: true, TextWrap: style.WrapNone}),
	)
}

func panelStyle(share int) style.Style {
	st := style.Style{Height: style.Cells(panelRows + 2), Padding: style.PadXY(1, 0)}
	if share > 0 {
		st.FlexGrow, st.FlexBasis = float64(share), style.Cells(0)
	}
	return st
}

func youPanel(th *style.Theme, s *matrixssh.Session, profile style.ColorProfile, win matrix.Rect, up time.Duration, share int) matrix.Node {
	termName := s.Term
	if termName == "" {
		termName = "no pty"
	}
	mode := "shell"
	if len(s.Command) > 0 {
		mode = "exec " + strings.Join(s.Command, " ")
	}
	rows := [][2]string{
		{"user", s.User},
		{"from", s.RemoteAddr.String()},
		{"auth", authLabel(s)},
		{"term", termName + ", " + colorLabel(profile)},
		{"size", fmt.Sprintf("%d×%d", win.W, win.H)},
		{"session", mode + " · " + ago(up)},
	}
	kids := make([]matrix.Node, 0, len(rows))
	for _, r := range rows {
		kids = append(kids, matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1)}},
			matrix.Text(r[0], style.Style{FG: th.TextMuted, Width: style.Cells(9), NoShrink: true}),
			matrix.Text(r[1], style.Style{FG: th.TextPrimary, FlexGrow: 1, TextWrap: style.WrapTruncate}),
		).WithKey(r[0]))
	}
	return ui.Panel(ui.PanelProps{Title: "You", Style: panelStyle(share)}, kids...)
}

func onlinePanel(th *style.Theme, me *matrixssh.Session, peers []peer, now time.Time, wide bool, share int) matrix.Node {
	shown := peers
	more := 0
	if len(peers) > panelRows {
		shown, more = peers[:panelRows-1], len(peers)-(panelRows-1)
	}
	kids := make([]matrix.Node, 0, len(shown)+1)
	for _, p := range shown {
		dot, name := th.Success, th.TextPrimary
		if p.sess == me {
			dot, name = th.Accent, th.Accent
		}
		cols := []matrix.Node{
			matrix.Text("●", style.Style{FG: dot, Width: style.Cells(2), NoShrink: true}),
			matrix.Text(clip(p.user, nameW), style.Style{FG: name, Width: style.Cells(nameW + 1), NoShrink: true, TextWrap: style.WrapNone}),
		}
		if wide {
			cols = append(cols, matrix.Text(clip(p.from, 15), style.Style{FG: th.TextSecondary, Width: style.Cells(16), NoShrink: true, TextWrap: style.WrapNone}))
		}
		cols = append(cols,
			matrix.Text(fmt.Sprintf("%d×%d", p.w, p.h), style.Style{FG: th.TextSecondary, Width: style.Cells(9), NoShrink: true, TextWrap: style.WrapNone}),
			matrix.Text(ago(now.Sub(p.since)), style.Style{FG: th.TextMuted, TextWrap: style.WrapTruncate}),
		)
		kids = append(kids, matrix.Row(matrix.HostProps{Style: style.Style{Height: style.Cells(1)}}, cols...).WithKey(fmt.Sprint(p.seq)))
	}
	if more > 0 {
		kids = append(kids, matrix.Text(fmt.Sprintf("  +%d more", more), style.Style{FG: th.TextMuted}))
	}
	return ui.Panel(ui.PanelProps{
		Title: fmt.Sprintf("Online · %d", len(peers)),
		Style: panelStyle(share),
	}, kids...)
}

type feedProps struct {
	log      []entry
	chatting bool
	draft    string
	onDraft  func(string)
	onSend   func(string)
}

func feed(c *matrix.Ctx, p feedProps) matrix.Node {
	th := matrix.UseTheme(c)
	onLayout, box := matrix.UseMeasure(c)

	// newest last, fill the box from the bottom
	msgW := max(1, box.W-6-(nameW+1))
	var rows []matrix.Node
	for i := len(p.log) - 1; i >= 0 && len(rows) < box.H; i-- {
		e := p.log[i]
		fg, who := th.TextPrimary, th.Accent
		switch e.kind {
		case joined:
			fg = th.Success
		case left:
			fg = th.TextMuted
		case notice:
			fg, who = th.Warning, th.Warning
		}
		lines := wrap(e.text, msgW)
		for j := len(lines) - 1; j >= 0 && len(rows) < box.H; j-- {
			at, name := "", ""
			if j == 0 {
				at, name = e.at.Format("15:04"), clip(e.who, nameW)
			}
			rows = append(rows, matrix.Row(
				matrix.HostProps{Style: style.Style{Height: style.Cells(1)}},
				matrix.Text(at, style.Style{FG: th.TextMuted, Width: style.Cells(6), NoShrink: true}),
				matrix.Text(name, style.Style{FG: who, Attrs: style.AttrBold, Width: style.Cells(nameW + 1), NoShrink: true, TextWrap: style.WrapNone}),
				matrix.Text(lines[j], style.Style{FG: fg, FlexGrow: 1, TextWrap: style.WrapTruncate}),
			))
		}
	}
	slices.Reverse(rows)
	if len(p.log) == 0 {
		rows = append(rows, matrix.Text("nobody has said anything yet", style.Style{FG: th.TextMuted}))
	}

	var input matrix.Node = matrix.Text("press enter to say something", style.Style{FG: th.TextMuted, Height: style.Cells(1), NoShrink: true})
	if p.chatting {
		input = ui.TextInput(ui.TextInputProps{
			Value:       p.draft,
			Placeholder: "say something to everyone",
			Prefix:      "› ",
			AutoFocus:   true,
			OnChange:    p.onDraft,
			OnSubmit:    p.onSend,
		})
	}
	return matrix.Box(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Padding: style.PadXY(1, 0)}},
		ui.Panel(
			ui.PanelProps{Title: "Activity", Style: style.Style{FlexGrow: 1, Padding: style.PadXY(1, 0)}},
			matrix.Col(matrix.HostProps{OnLayout: onLayout, Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}}, rows...),
			input,
		),
	)
}

func authLabel(s *matrixssh.Session) string {
	switch {
	case s.PublicKey != nil:
		return "key " + ssh.FingerprintSHA256(s.PublicKey)
	case s.Permissions != nil && s.Permissions.Extensions["auth"] == "password":
		return "password"
	default:
		return "none"
	}
}

func colorLabel(p style.ColorProfile) string {
	switch p {
	case style.ProfileTrueColor:
		return "24-bit"
	case style.ProfileANSI256:
		return "256 colors"
	case style.ProfileANSI16:
		return "16 colors"
	default:
		return "mono"
	}
}

func clip(s string, w int) string {
	return term.Truncate(s, w, "…")
}

// word wrap, hard break long words
func wrap(s string, w int) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		for term.StringWidth(word) > w {
			if line != "" {
				out = append(out, line)
				line = ""
			}
			head := term.Truncate(word, w, "")
			if head == "" {
				head = string([]rune(word)[:1])
			}
			out = append(out, head)
			word = word[len(head):]
		}
		switch {
		case word == "":
		case line == "":
			line = word
		case term.StringWidth(line)+1+term.StringWidth(word) <= w:
			line += " " + word
		default:
			out = append(out, line)
			line = word
		}
	}
	if line != "" || len(out) == 0 {
		out = append(out, line)
	}
	return out
}
