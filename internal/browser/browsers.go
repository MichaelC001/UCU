package browser

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"
)

// Several browsers, or profiles of one, with the extension at the same time. A user goes from
// one to the other, so the tabs of all are listed, and a page opens in the one they used last.
// A tab is worked in where it is (Hub.tabs). One that does not answer holds up no other.

// othersWait is how long the other browsers get once one has answered.
const othersWait = 2 * time.Second

// Linked is a browser profile with the extension.
type Linked struct {
	Who   string // tells it from the others
	Label string // what agents are told it is called
	App   string // what its browser is called
	PID   int
}

// known is the profile at the other end, once it has said so.
func (l *link) known() (who string, ok bool) {
	select {
	case <-l.named:
		return l.who, true
	default:
		return "", false
	}
}

// coming is whether the link may still say whose it is.
func (l *link) coming() bool {
	_, ok := l.known()
	return !ok && time.Since(l.since) < linkWait
}

// profile waits for the link to say whose it is, as it does before anything else. One that
// does not is nobody's.
func (l *link) profile() string {
	select {
	case <-l.named:
		return l.who
	case <-time.After(linkWait):
		return l.token
	}
}

// numbered is what the browser of a profile is called, and which of the profiles seen of one
// called so it is. It keeps its number while the daemon runs.
func (h *Hub) numbered(who string, pid int) (app string, nth int) {
	if h.Name != nil {
		app = h.Name(pid)
	}
	if app == "" {
		app = "browser"
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if nth = slices.Index(h.profiles[app], who); nth < 0 {
		nth = len(h.profiles[app])
		h.profiles[app] = append(h.profiles[app], who)
	}
	return app, nth + 1
}

// label is what agents are told a browser is called: while another profile of the same browser
// is linked, with the name the user gave the profile, or its number.
func (h *Hub) label(l *link) string {
	if _, ok := l.known(); !ok {
		if h.Name != nil {
			if app := h.Name(l.pid); app != "" {
				return app
			}
		}
		return "browser"
	}
	// Called by the name the user gave it, while another profile of that browser is linked and
	// no other is called the same.
	named := l.user != ""
	several := false
	for _, other := range h.all() {
		if _, ok := other.known(); ok && other != l && other.app == l.app {
			several = true
			named = named && other.user != l.user
		}
	}
	switch {
	case !several:
		return l.app
	case named:
		return fmt.Sprintf("%s (%s)", l.app, l.user)
	}
	return fmt.Sprintf("%s (profile %d)", l.app, l.nth)
}

// Browsers are the linked ones that have said who they are, in the order they linked.
func (h *Hub) Browsers() []Linked {
	var list []Linked
	for _, l := range h.all() {
		if who, ok := l.known(); ok {
			list = append(list, Linked{who, h.label(l), l.app, l.pid})
		}
	}
	return list
}

func (h *Hub) all() []*link {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.links)
}

// Has reports whether a browser process is linked.
func (h *Hub) Has(pid int) bool {
	return pid != 0 && slices.ContainsFunc(h.all(), func(l *link) bool { return l.pid == pid })
}

// Front tells the browsers which window is in front, by its process and title: each whether it
// is one of its own, when that changed. Calls come one after another.
func (h *Hub) Front(pid int, title string) {
	for _, l := range h.all() {
		own := ""
		if l.pid == pid {
			own = title
		}
		if l.front != nil && *l.front == own {
			continue
		}
		l.front = &own
		line, _ := json.Marshal(request{ID: l.token + "-f", Command: "front", Args: map[string]string{"title": own}})
		_ = l.send(append(line, '\n'), time.Now().Add(time.Second))
	}
}

// BrowserOf is what the browser a tab is in is called, "" while there is only one.
func (h *Hub) BrowserOf(tab int) string {
	links := h.all()
	if len(links) < 2 {
		return ""
	}
	h.mu.Lock()
	at := h.tabs[tab]
	h.mu.Unlock()
	for _, l := range links {
		if who, ok := l.known(); ok && who == at.who {
			return h.label(l)
		}
	}
	return ""
}

// PIDOf is the browser process a tab is in, 0 when its browser is not linked now.
func (h *Hub) PIDOf(tab int) int {
	h.mu.Lock()
	at, ok := h.tabs[tab]
	h.mu.Unlock()
	for {
		links := h.all()
		if !ok { // given out by nobody: only one browser may have it
			if len(links) != 1 {
				return 0
			}
			return links[0].pid
		}
		for _, l := range links {
			if who, ok := l.known(); ok && who == at.who {
				return l.pid
			}
		}
		if !slices.ContainsFunc(links, (*link).coming) {
			return 0
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// linked returns the link of a profile, or the first one for "", waiting for one that is due.
// One that does not say whose it is holds up nobody for long.
func (h *Hub) linked(ctx context.Context, who string) *link {
	for {
		h.mu.Lock()
		links := slices.Clone(h.links)
		arrived, wait := h.arrived, time.Until(h.due)
		h.mu.Unlock()
		for _, l := range links {
			if is, ok := l.known(); who == "" || ok && is == who {
				return l
			}
		}
		if slices.ContainsFunc(links, (*link).coming) {
			wait = 20 * time.Millisecond
		}
		if wait <= 0 {
			return nil
		}
		select {
		case <-arrived:
		case <-time.After(wait):
		case <-ctx.Done():
			return nil
		}
	}
}

// heard is what one browser answered.
type heard[T any] struct {
	link *link
	got  T
	err  error
}

// ask sends a command to several browsers at once and returns what they answered, in the
// order of links. Once one has, the others get othersWait; silent are those that did not, but
// none that went away meanwhile. A single one has the whole time of a call.
func ask[T any](c Calls, links []*link, command string, args func(*link) any) (got []heard[T], silent []*link, err error) {
	ctx, cancel := context.WithCancel(c.ctx)
	defer cancel()
	c.ctx = ctx
	answers := make(chan heard[T], len(links))
	for _, l := range links {
		go func() {
			h := heard[T]{link: l}
			h.err = c.send(l, command, At{}, args(l), &h.got)
			answers <- h
		}()
	}
	waiting := slices.Clone(links)
	var late <-chan time.Time
	for len(waiting) > 0 {
		select {
		case h := <-answers:
			waiting = slices.DeleteFunc(waiting, func(l *link) bool { return l == h.link })
			switch {
			case h.err == nil:
				got = append(got, h)
				if late == nil {
					late = time.After(othersWait)
				}
			case err == nil:
				err = h.err
			}
			if h.err != nil && Code(h.err) != "no_extension" {
				silent = append(silent, h.link)
			}
		case <-late:
			silent = append(silent, waiting...)
			waiting = nil
		}
	}
	if len(got) == 0 {
		return nil, silent, err
	}
	slices.SortFunc(got, func(a, b heard[T]) int { return slices.Index(links, a.link) - slices.Index(links, b.link) })
	return got, silent, nil
}

// never stands for a browser the user was not seen in.
const never = math.MaxInt

// away is how many seconds ago the user was last in a browser, as it tells.
type away struct {
	Away *int `json:"away"`
}

func (a away) seconds() int {
	if a.Away == nil || *a.Away < 0 {
		return never
	}
	return *a.Away
}

// choose is the browser a new page opens in: of those named by among, or of all for none, the
// one the user was in last.
func (c Calls) choose(among []string) (*link, error) {
	if len(among) == 0 && c.hub.linked(c.ctx, "") == nil {
		return nil, c.hub.errNoExtension()
	}
	links := c.hub.all()
	if len(among) > 0 {
		links = slices.DeleteFunc(links, func(l *link) bool { who, ok := l.known(); return !ok || !slices.Contains(among, who) })
	}
	switch len(links) {
	case 0:
		return nil, &Error{Code: "no_browser", Message: "that browser is no longer connected"}
	case 1:
		return links[0], nil
	}
	got, _, err := ask[away](c, links, "hello", func(*link) any { return struct{}{} })
	if err != nil {
		return nil, err
	}
	return slices.MinFunc(got, func(a, b heard[away]) int { return cmp.Compare(a.got.seconds(), b.got.seconds()) }).link, nil
}

// Tabs lists every tab of every browser, marking those in the session's group there. Only one
// is the tab the user is looking at: that of the browser they were in last. silent names the
// browsers that did not answer.
func (c Calls) Tabs(session string) (tabs []ListedTab, silent []string, err error) {
	type listing struct {
		away
		Tabs []ListedTab `json:"tabs"`
	}
	if c.hub.linked(c.ctx, "") == nil {
		return nil, nil, c.hub.errNoExtension()
	}
	got, mute, err := ask[listing](c, c.hub.all(), "tabs", func(l *link) any {
		return sessionArgs{session, c.hub.ownGroup(l, session)}
	})
	if err != nil {
		return nil, nil, err
	}
	last := slices.MinFunc(got, func(a, b heard[listing]) int { return cmp.Compare(a.got.seconds(), b.got.seconds()) }).link
	for _, h := range got {
		who := h.link.profile()
		for _, t := range h.got.Tabs {
			c.hub.give(h.link, &t.ID)
			t.Who = who
			if len(got)+len(mute) > 1 {
				t.Browser = c.hub.label(h.link)
			}
			if t.Focused && h.link != last {
				t.Focused, t.Idle = false, -1
				if s := h.got.seconds(); s != never {
					t.Idle = s
				}
			}
			tabs = append(tabs, t)
		}
	}
	for _, l := range mute {
		silent = append(silent, c.hub.label(l))
	}
	return tabs, silent, nil
}

// Open opens url in a background tab of the session's group, once it has loaded: in one of the
// browsers named by among (Linked.Who), or any for none, the one the user was in last.
func (c Calls) Open(url string, group Group, among []string) (Opened, error) {
	var o Opened
	l, err := c.choose(among)
	if err != nil {
		return o, err
	}
	err = c.send(l, "open", At{group: &group, Sites: []string{url}}, struct {
		URL string `json:"url"`
	}{url}, &o)
	if err == nil {
		c.hub.giveOpened(l, group.Session, &o)
	}
	return o, err
}

// EndSession closes the tabs the session opened (tabs) that are still in its group, which
// goes with them; other tabs in the group stay open, out of it.
func (c Calls) EndSession(session string, tabs []int) error {
	links := c.hub.all()
	failed := make([]error, len(links))
	var all sync.WaitGroup
	for i, l := range links {
		all.Go(func() {
			failed[i] = c.send(l, "endSession", At{}, struct {
				sessionArgs
				Tabs []int `json:"tabs"`
			}{sessionArgs{session, c.hub.ownGroup(l, session)}, c.hub.idsIn(l, tabs)}, nil)
		})
	}
	all.Wait()
	c.hub.mu.Lock()
	defer c.hub.mu.Unlock()
	for of := range c.hub.groups {
		if of.session == session {
			delete(c.hub.groups, of)
		}
	}
	return errors.Join(failed...)
}

// idsIn are those of tabs that are in the browser of l, by their numbers there.
func (h *Hub) idsIn(l *link, tabs []int) []int {
	who := l.profile()
	h.mu.Lock()
	defer h.mu.Unlock()
	ids := []int{}
	for _, tab := range tabs {
		if at, ok := h.tabs[tab]; ok && at.who == who {
			ids = append(ids, at.id)
		}
	}
	return ids
}
