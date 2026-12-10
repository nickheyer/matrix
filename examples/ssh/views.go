package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/keymap"
	matrixssh "github.com/nickheyer/matrix/ssh"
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
	snap := matrix.UseStore(c, h.store)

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

	top, youShare, onlineShare := matrix.Row, 3, 2
	if win.W < 72 {
		top, youShare, onlineShare = matrix.Col, 0, 0
	}
	return ui.AppShell(ui.AppShellProps{
		Header: header(th, sess, h, now),
		Body: matrix.Col(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}},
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
		),
		Footer: ui.StatusBar(ui.StatusBarProps{
			Left:  []matrix.Node{matrix.Text("● live", style.Style{FG: th.Success, NoShrink: true})},
			Hints: km.Hints(0),
			Right: []matrix.Node{matrix.Text(th.Name, style.Style{FG: th.TextMuted, NoShrink: true})},
		}),
	})
}

func header(th *style.Theme, s *matrixssh.Session, h *hub, now time.Time) matrix.Node {
	stats := fmt.Sprintf("%d online · server up %s", h.srv.ActiveSessions(), ago(now.Sub(h.start)))
	return ui.Toolbar(ui.ToolbarProps{
		Left: []matrix.Node{
			matrix.Text("◆ matrix-ssh", style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true, TextWrap: style.WrapNone}),
			matrix.Text(clip(s.User, 20)+" @ "+s.LocalAddr.String(), style.Style{FG: th.TextSecondary, TextWrap: style.WrapTruncate}),
		},
		Right: []matrix.Node{
			matrix.Text(stats, style.Style{FG: th.TextMuted, NoShrink: true, TextWrap: style.WrapNone}),
		},
	})
}

func panelStyle(share int) style.Style {
	st := style.Style{Height: style.Cells(panelRows + 2), Padding: style.PadXY(1, 0)}
	if share > 0 {
		st.FlexGrow, st.FlexBasis = float64(share), style.Cells(0)
	}
	return st
}

func youPanel(_ *style.Theme, s *matrixssh.Session, profile style.ColorProfile, win matrix.Rect, up time.Duration, share int) matrix.Node {
	termName := s.Term
	if termName == "" {
		termName = "no pty"
	}
	mode := "shell"
	if len(s.Command) > 0 {
		mode = "exec " + strings.Join(s.Command, " ")
	}
	return ui.Panel(
		ui.PanelProps{Title: "You", Style: panelStyle(share)},
		ui.KeyValueList(ui.KeyValueListProps{
			KeyWidth: 9,
			Gap:      0,
			Items: []ui.KeyValueItem{
				{Key: "user", Value: s.User},
				{Key: "from", Value: s.RemoteAddr.String()},
				{Key: "auth", Value: authLabel(s)},
				{Key: "term", Value: termName + ", " + colorLabel(profile)},
				{Key: "size", Value: fmt.Sprintf("%d×%d", win.W, win.H)},
				{Key: "session", Value: mode + " · " + ago(up)},
			},
		}),
	)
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
	entries := make([]ui.LogEntry, len(p.log))
	for i, e := range p.log {
		variant := ui.VariantDefault
		whoFG := th.Accent
		switch e.kind {
		case joined:
			variant = ui.VariantSuccess
		case left:
			variant = ui.VariantDefault
		case notice:
			variant = ui.VariantWarning
			whoFG = th.Warning
		}
		entries[i] = ui.LogEntry{
			Timestamp:   e.at.Format("15:04"),
			Prefix:      clip(e.who, nameW),
			PrefixWidth: nameW + 1,
			PrefixFG:    whoFG,
			Text:        e.text,
			Variant:     variant,
		}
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
			ui.LogView(ui.LogViewProps{
				Entries:   entries,
				EmptyText: "nobody has said anything yet",
				Style:     style.Style{FlexGrow: 1, Padding: style.PadXY(0, 0)},
			}),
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
