package main

import (
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nickheyer/matrix"
	matrixssh "github.com/nickheyer/matrix/ext/ssh"
)

const (
	maxLog = 200
	maxSay = 160
)

type kind int

const (
	joined kind = iota
	left
	said
	notice
)

type peer struct {
	sess  *matrixssh.Session
	seq   int
	user  string
	from  string
	term  string
	w, h  int
	since time.Time
}

type entry struct {
	at   time.Time
	kind kind
	who  string
	text string
}

type snapshot struct {
	peers []peer
	log   []entry
}

// shared room state, one per server
type hub struct {
	srv   *matrixssh.Server
	start time.Time

	mu      sync.Mutex
	seq     int
	peers   map[*matrixssh.Session]*peer
	log     []entry
	subs    map[int]func()
	nextSub int
	snap    *snapshot
}

func newHub() *hub {
	return &hub{
		start: time.Now(),
		peers: map[*matrixssh.Session]*peer{},
		subs:  map[int]func(){},
		snap:  &snapshot{},
	}
}

func (h *hub) subscribe(fn func()) matrix.Cleanup {
	h.mu.Lock()
	id := h.nextSub
	h.nextSub++
	h.subs[id] = fn
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.subs, id)
		h.mu.Unlock()
	}
}

func (h *hub) snapshot() *snapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.snap
}

// mutate, publish a fresh snapshot, wake every session
func (h *hub) update(fn func()) {
	h.mu.Lock()
	fn()
	peers := make([]peer, 0, len(h.peers))
	for _, p := range h.peers {
		peers = append(peers, *p)
	}
	slices.SortFunc(peers, func(a, b peer) int { return a.seq - b.seq })
	h.snap = &snapshot{peers: peers, log: slices.Clone(h.log)}
	subs := slices.Collect(maps.Values(h.subs))
	h.mu.Unlock()
	for _, wake := range subs {
		wake()
	}
}

func (h *hub) addLocked(k kind, who, text string) {
	h.log = append(h.log, entry{at: time.Now(), kind: k, who: who, text: text})
	if len(h.log) > maxLog {
		h.log = slices.Delete(h.log, 0, len(h.log)-maxLog)
	}
}

func (h *hub) join(s *matrixssh.Session) {
	w, ht, _ := s.Terminal.Size()
	from := hostOf(s.RemoteAddr)
	h.update(func() {
		h.seq++
		h.peers[s] = &peer{sess: s, seq: h.seq, user: s.User, from: from, term: s.Term, w: w, h: ht, since: time.Now()}
		h.addLocked(joined, s.User, "joined from "+from)
	})
}

func (h *hub) leave(s *matrixssh.Session) {
	h.update(func() {
		p, ok := h.peers[s]
		if !ok {
			return
		}
		delete(h.peers, s)
		h.addLocked(left, s.User, "left after "+ago(time.Since(p.since)))
	})
}

func (h *hub) resize(s *matrixssh.Session, w, ht int) {
	h.mu.Lock()
	p, ok := h.peers[s]
	same := !ok || (p.w == w && p.h == ht)
	h.mu.Unlock()
	if same {
		return
	}
	h.update(func() {
		if p, ok := h.peers[s]; ok {
			p.w, p.h = w, ht
		}
	})
}

func (h *hub) say(s *matrixssh.Session, text string) {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return
	}
	if r := []rune(text); len(r) > maxSay {
		text = string(r[:maxSay])
	}
	h.update(func() { h.addLocked(said, s.User, text) })
}

func (h *hub) announce(text string) {
	h.update(func() { h.addLocked(notice, "server", text) })
}

func hostOf(a net.Addr) string {
	if a == nil {
		return "?"
	}
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return a.String()
	}
	return host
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
