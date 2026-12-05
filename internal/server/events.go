package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/babarot/gh-mini/internal/workspace"
)

// change is what the browser is told after files of a directory change.
// Pages reload only for changes that affect them; Structure refreshes the
// sidebar.
type change struct {
	// Dir is the key of the directory that changed, and Gen the
	// generation of the server serving it: a page of another one reads
	// everything again, as the numbers below are not its
	Dir   string   `json:"dir"`
	Gen   string   `json:"gen"`
	Paths []string `json:"paths"`
	// Dirs are directories where changes were too many to list
	Dirs      []string `json:"dirs,omitempty"`
	Structure bool     `json:"structure"`
	// Status tells that what changed since the last commit changed
	Status bool `json:"status,omitempty"`
	// Head tells that HEAD or a branch of origin moved, which changes
	// where the branch stands against its base
	Head bool `json:"head,omitempty"`
	// Resync tells that changes may have been missed: read everything
	Resync bool `json:"resync,omitempty"`
	// Seq numbers the changes, the latest one merged into this
	Seq uint64 `json:"seq"`
}

// maxHistory bounds the changes kept for pages catching up.
const maxHistory = 256

// A page is rendered before it subscribes, is left in the back/forward
// cache unsubscribed, and loses the stream while the server restarts. So
// that it misses no change in between, the hub numbers its changes and
// keeps the latest; a page is rendered with the number of the latest
// change it shows, and asks for those after it on each of these.
type hub struct {
	mu      sync.Mutex
	seq     uint64
	history []change
}

func newHub() *hub {
	return &hub{}
}

// current is the number of the latest change.
func (h *hub) current() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.seq
}

// since merges the changes after seq; a resync when they are not all
// kept.
func (h *hub) since(seq uint64) change {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case seq > h.seq, len(h.history) > 0 && seq < h.history[0].Seq-1:
		return change{Resync: true, Seq: h.seq}
	}
	merged := &subscriber{ready: make(chan struct{}, 1)}
	for _, c := range h.history {
		if c.Seq > seq {
			merged.add(c)
		}
	}
	c, _ := merged.take()
	c.Seq = h.seq
	return c
}

// subscriber merges the changes of one directory into one pending change,
// for a stream to write or a page catching up.
type subscriber struct {
	mu      sync.Mutex
	pending *change
	seen    map[string]bool
	// ready has a value while pending is set
	ready chan struct{}
}

// publish numbers a change and keeps it, and returns it numbered.
func (h *hub) publish(c change) change {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	c.Seq = h.seq
	h.history = append(h.history, c)
	if len(h.history) > maxHistory {
		h.history = append(h.history[:0:0], h.history[len(h.history)-maxHistory:]...)
	}
	return c
}

func (sub *subscriber) add(c change) {
	sub.mu.Lock()
	defer sub.mu.Unlock()
	if sub.pending == nil {
		sub.pending = &change{}
		sub.seen = map[string]bool{}
	}
	for _, p := range c.Paths {
		if !sub.seen[p] {
			sub.seen[p] = true
			sub.pending.Paths = append(sub.pending.Paths, p)
		}
	}
	for _, d := range c.Dirs {
		if !sub.seen["dir:"+d] {
			sub.seen["dir:"+d] = true
			sub.pending.Dirs = append(sub.pending.Dirs, d)
		}
	}
	sub.pending.Dir, sub.pending.Gen = c.Dir, c.Gen
	sub.pending.Structure = sub.pending.Structure || c.Structure
	sub.pending.Status = sub.pending.Status || c.Status
	sub.pending.Head = sub.pending.Head || c.Head
	sub.pending.Resync = sub.pending.Resync || c.Resync
	sub.pending.Seq = max(sub.pending.Seq, c.Seq)
	select {
	case sub.ready <- struct{}{}:
	default:
	}
}

// take returns the pending change and clears it.
func (sub *subscriber) take() (change, bool) {
	sub.mu.Lock()
	defer sub.mu.Unlock()
	if sub.pending == nil {
		return change{}, false
	}
	c := *sub.pending
	sub.pending = nil
	return c, true
}

// stream is one browser's event stream, which tells the changes of every
// directory the site serves. Changes that come while it is still writing
// an earlier one are merged, a pending change for each directory, rather
// than queued, so none is lost however slow the browser is.
type stream struct {
	mu sync.Mutex
	// dirs are the pending changes by directory and generation: those of
	// a server of the directory before this one are numbered on their own
	// and are not merged with this one's
	dirs map[dirGen]*subscriber
	// order is the directories with a change pending, the first changed
	// first
	order []dirGen
	// theme tells that a theme changed, which is no directory's
	theme bool
	// ready has a value while anything is pending
	ready chan struct{}
}

// dirGen is a directory and the generation of the server of it.
type dirGen struct{ dir, gen string }

func (st *stream) add(c change) {
	st.mu.Lock()
	defer st.mu.Unlock()
	k := dirGen{c.Dir, c.Gen}
	sub := st.dirs[k]
	if sub == nil {
		sub = &subscriber{ready: make(chan struct{}, 1)}
		st.dirs[k] = sub
		st.order = append(st.order, k)
	}
	sub.add(c)
	st.signal()
}

func (st *stream) addTheme() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.theme = true
	st.signal()
}

func (st *stream) signal() {
	select {
	case st.ready <- struct{}{}:
	default:
	}
}

// take returns what is pending and clears it.
func (st *stream) take() (changes []change, theme bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, k := range st.order {
		if c, ok := st.dirs[k].take(); ok {
			changes = append(changes, c)
		}
	}
	clear(st.dirs)
	st.order = st.order[:0]
	theme, st.theme = st.theme, false
	return changes, theme
}

// streams are the browsers' event streams, which every directory of the
// site tells its changes to.
type streams struct {
	mu   sync.Mutex
	subs map[*stream]struct{}
}

func (ss *streams) subscribe() *stream {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	st := &stream{dirs: map[dirGen]*subscriber{}, ready: make(chan struct{}, 1)}
	if ss.subs == nil {
		ss.subs = map[*stream]struct{}{}
	}
	ss.subs[st] = struct{}{}
	return st
}

func (ss *streams) unsubscribe(st *stream) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	delete(ss.subs, st)
}

// publish tells every stream a directory's change.
func (ss *streams) publish(c change) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	for st := range ss.subs {
		st.add(c)
	}
}

// publishTheme tells every stream that a theme changed.
func (ss *streams) publishTheme() {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	for st := range ss.subs {
		st.addTheme()
	}
}

// serveEvents is the event stream of the site: the changes of every
// directory it serves, each with the directory's key, as data events, and
// a theme saved as a theme event.
func (site *Site) serveEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	st := site.streams.subscribe()
	defer site.streams.unsubscribe(st)
	fmt.Fprint(w, ": connected\n\n")
	// Sent on every connection, so that a browser that lost the stream
	// learns whether the server it reached is the one it had
	fmt.Fprintf(w, "event: boot\ndata: %s\n\n", site.boot)
	flusher.Flush()
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case <-st.ready:
			changes, theme := st.take()
			for _, c := range changes {
				b, _ := json.Marshal(c)
				fmt.Fprintf(w, "data: %s\n\n", b)
			}
			if theme {
				fmt.Fprint(w, "event: theme\ndata: {}\n\n")
			}
			flusher.Flush()
		}
	}
}

// serveChanges tells a page the changes after ?since=, which it missed.
func (s *Server) serveChanges(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	seq, err := strconv.ParseUint(q.Get("since"), 10, 64)
	if err != nil {
		http.Error(w, "bad since", http.StatusBadRequest)
		return
	}
	// Not no-store, which would keep the page out of the back/forward
	// cache
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "application/json")
	c := change{Resync: true, Seq: s.hub.current()}
	// The numbers of another server, started before this one or serving
	// the directory before this one, are not this one's
	if q.Get("boot") == s.site.boot && q.Get("gen") == s.gen {
		c = s.hub.since(seq)
	}
	c.Dir, c.Gen = s.key, s.gen
	_ = json.NewEncoder(w).Encode(c)
}

type seqKey struct{}

// withSeq notes on a request the number of the latest change, before
// anything the page shows is read: a change told after it may then be
// shown already, and reload the page once more, but none is missed.
func (s *Server) withSeq(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), seqKey{}, s.hub.current()))
}

func seqOf(r *http.Request) uint64 {
	seq, _ := r.Context().Value(seqKey{}).(uint64)
	return seq
}

// notify tells the browsers what changed. HEAD or a branch of origin
// moving changes where the branch stands, which Head tells; when it
// changes what is uncommitted, Status tells that too. A theme saved is
// told on its own, as it is no directory's.
func (s *Server) notify(e workspace.Event) {
	if e.Theme {
		s.site.streams.publishTheme()
	}
	if len(e.Paths) == 0 && len(e.Dirs) == 0 && !e.Structure && !e.Resync && !e.Status && !e.GitHead {
		return
	}
	c := s.hub.publish(change{Dir: s.key, Gen: s.gen, Paths: e.Paths, Dirs: e.Dirs, Structure: e.Structure, Resync: e.Resync, Status: e.Status, Head: e.GitHead})
	s.site.streams.publish(c)
}

// TellOpened tells the pages of the directory that this server serves it
// now: those of a server of it before this one read everything again, as
// their changes were numbered on their own.
func (s *Server) TellOpened() {
	s.site.streams.publish(s.hub.publish(change{Dir: s.key, Gen: s.gen, Resync: true}))
}
