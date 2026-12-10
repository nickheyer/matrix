package main

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/web"
)

type peer struct {
	id    int
	sess  *web.Session
	name  string
	addr  string
	since time.Time
}

type event struct {
	seq  int
	at   time.Time
	from *web.Session
	text string
	wave bool
}

// one immutable snapshot, swapped whole
type roster struct {
	peers  []peer
	events []event // newest last
	online int
}

func (r *roster) find(s *web.Session) peer {
	for _, p := range r.peers {
		if p.sess == s {
			return p
		}
	}
	return peer{name: "guest", since: time.Now()}
}

func (r *roster) lastSeq() int {
	if len(r.events) == 0 {
		return 0
	}
	return r.events[len(r.events)-1].seq
}

func (r *roster) taken(name string) bool {
	for _, p := range r.peers {
		if p.name == name {
			return true
		}
	}
	return false
}

const keepEvents = 8

// every session reads it, joins and waves write it
type hub struct {
	srv    *web.Server
	store  *matrix.Store[*roster]
	seq    int
	ids    int
	guests int
}

func newHub() *hub {
	return &hub{store: matrix.NewStore(&roster{})}
}

func (h *hub) online() int {
	return h.store.Get().online
}

// copy, change, swap, wake everyone
func (h *hub) update(change func(r *roster)) {
	h.store.Update(func(cur *roster) *roster {
		next := &roster{peers: slices.Clone(cur.peers), events: slices.Clone(cur.events)}
		change(next)
		if len(next.events) > keepEvents {
			next.events = next.events[len(next.events)-keepEvents:]
		}
		if h.srv != nil {
			next.online = h.srv.ActiveSessions()
		}
		return next
	})
}

// caller holds mu
func (h *hub) note(r *roster, from *web.Session, text string, wave bool) {
	h.seq++
	r.events = append(r.events, event{seq: h.seq, at: time.Now(), from: from, text: text, wave: wave})
}

func (h *hub) join(s *web.Session) (name string) {
	h.update(func(r *roster) {
		name = cleanName(s.Query.Get("user"))
		if name == "" {
			h.guests++
			name = fmt.Sprintf("guest-%d", h.guests)
		}
		h.ids++
		r.peers = append(r.peers, peer{id: h.ids, sess: s, name: name, addr: s.RemoteAddr, since: time.Now()})
		h.note(r, s, name+" joined", false)
	})
	return name
}

func (h *hub) leave(s *web.Session) (name string) {
	h.update(func(r *roster) {
		i := slices.IndexFunc(r.peers, func(p peer) bool { return p.sess == s })
		if i < 0 {
			return
		}
		name = r.peers[i].name
		r.peers = slices.Delete(r.peers, i, i+1)
		h.note(r, s, name+" left", false)
	})
	return name
}

func (h *hub) wave(s *web.Session) {
	h.update(func(r *roster) {
		h.note(r, s, r.find(s).name+" waves o/", true)
	})
}

// printable, short, no surprises
func cleanName(raw string) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.TrimSpace(raw) {
		if n == 20 {
			break
		}
		if unicode.IsPrint(r) {
			b.WriteRune(r)
			n++
		}
	}
	return strings.TrimSpace(b.String())
}

var inviteNames = []string{"ada", "grace", "alan", "linus", "barbara", "dennis", "margaret", "ken"}

func suggestName(r *roster) string {
	for _, n := range inviteNames {
		if !r.taken(n) {
			return n
		}
	}
	return "friend"
}

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	default:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
}
