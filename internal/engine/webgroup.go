package engine

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"ucu/internal/browser"
	"ucu/internal/control"
	"ucu/internal/platform"
)

// The tabs an agent opens with browser_open go into a Chrome tab group of its session,
// titled with the agent's name and colored like its cursor, as Codex's extension does;
// a tab of the user's that an agent operates stays where it is. So do the tabs a page
// opens when the agent clicks in it, kept behind the tab the user is looking at (the
// extension's click in background.js). When the session ends, the tabs it opened that
// are still in its group are closed, and the group goes with them; a tab the user dragged
// out of the group stays (integrations/chrome/groups.js).

// sessionTabs is what the daemon knows of a session's tabs; its groups are in the hub.
type sessionTabs struct {
	mu     sync.Mutex
	opened []int // the tabs it opened, closed when it ends if they are still in the group
}

var webSessions sync.Map // session -> *sessionTabs

// tabGroup describes the session's group to the extension.
func (e *Engine) tabGroup(session string) browser.Group {
	color := "blue"
	if e.cursor {
		color = groupColor(platform.OverlayColor(session))
	}
	return browser.Group{Session: session, Title: control.Display(e.clientOf(session)), Color: color}
}

// keepTab records a tab the session opened and the group it went into, and says so
// (", in your tab group"), or why it is in none.
func keepTab(session string, opened browser.Opened) string {
	v, _ := webSessions.LoadOrStore(session, &sessionTabs{})
	s := v.(*sessionTabs)
	s.mu.Lock()
	s.opened = append(s.opened, opened.ID)
	s.mu.Unlock()
	switch {
	case opened.GroupID != nil:
		return ", in your tab group"
	case opened.GroupError != "":
		return "; putting it in your tab group failed: " + opened.GroupError
	}
	return ""
}

// openedBy reports whether the session opened the tab (keepTab).
func openedBy(session string, tab int) bool {
	v, ok := webSessions.Load(session)
	if !ok {
		return false
	}
	s := v.(*sessionTabs)
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.opened, tab)
}

// newTabsNote tells the agent about the tabs a click or typing opened, which stay in the
// background.
func (e *Engine) newTabsNote(session string, opened []browser.Opened) string {
	var b strings.Builder
	for _, tab := range opened {
		fmt.Fprintf(&b, "\nOpened tab %d in the background%s: %s", tab.ID, keepTab(session, tab), e.tabNamed(session, tab.Tab))
	}
	return b.String()
}

// tabNamed is as much of a tab as this client may know without having asked for its site, as
// in the list of tabs (webTabs): a click may have led anywhere.
func (e *Engine) tabNamed(session string, tab browser.Tab) string {
	s, ok := siteOf(tab.Origin)
	switch {
	case !ok:
		return "no web page yet"
	case e.siteAllowed(session, tab.Origin):
		return fmt.Sprintf("%q — %s", clip(tab.Title, 80), tab.URL)
	case e.siteRefused(session, tab.Origin):
		return "on a site the user keeps agents out of"
	case e.ctl.Allowed(session, control.WindowTitles.ID):
		return fmt.Sprintf("%q — %s (using it asks the user for the site)", clip(tab.Title, 80), s.name())
	}
	return "on a site this client was not given yet; using it asks the user"
}

// groupHues are the hues (degrees) of Chrome's tab group colors besides grey.
var groupHues = []struct {
	name string
	hue  float64
}{
	{"red", 4}, {"orange", 26}, {"yellow", 41}, {"green", 137},
	{"cyan", 184}, {"blue", 214}, {"purple", 272}, {"pink", 327},
}

// groupColor is the tab group color nearest a cursor's fog (hue and saturation, 0–1).
func groupColor(hue, saturation float64) string {
	if saturation < 0.12 {
		return "grey"
	}
	best, bestDist := "blue", 360.0
	for _, c := range groupHues {
		d := math.Abs(hue*360 - c.hue)
		d = math.Min(d, 360-d)
		if d < bestDist {
			best, bestDist = c.name, d
		}
	}
	return best
}

// closeSessionTabs forgets the session's tabs and has the extension close those it opened
// that are still in its group, which goes with them; other tabs in the group stay open.
func (e *Engine) closeSessionTabs(session string) {
	var opened []int
	if v, ok := webSessions.LoadAndDelete(session); ok {
		s := v.(*sessionTabs)
		s.mu.Lock()
		opened = s.opened
		s.mu.Unlock()
	}
	if e.Browser.Connected() {
		e.unshow(shownBy(session, false), 0)
		e.unshow(shownBy(session, true), 0)
		e.unstageSession(session)
		_ = e.Browser.For(context.Background(), nil, nil).EndSession(session, opened)
	}
}
