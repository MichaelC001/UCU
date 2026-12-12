package engine

import (
	"fmt"
	"math"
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

// sessionTabs is what the daemon knows of a session's tabs. The extension forgets its
// groups when it reloads; this copy goes with every group command so the tabs stay
// together.
type sessionTabs struct {
	mu     sync.Mutex
	group  *int  // the session's tab group as last reported; nil when there is none
	opened []int // the tabs it opened, closed when it ends if they are still in the group
}

var webSessions sync.Map // session -> *sessionTabs

// knownGroup is the session's group id as last reported, nil when there is none.
func knownGroup(session string) *int {
	v, ok := webSessions.Load(session)
	if !ok {
		return nil
	}
	s := v.(*sessionTabs)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.group
}

// tabGroup describes the session's group to the extension.
func (e *Engine) tabGroup(session string) browser.Group {
	color := "blue"
	if e.cursor {
		color = groupColor(platform.OverlayColor(session))
	}
	return browser.Group{Session: session, Title: control.Display(e.clientOf(session)), Color: color, ID: knownGroup(session)}
}

// keepTab records a tab the session opened and the group it went into, and says so
// (", in your tab group"), or why it is in none.
func keepTab(session string, opened browser.Opened) string {
	v, _ := webSessions.LoadOrStore(session, &sessionTabs{})
	s := v.(*sessionTabs)
	s.mu.Lock()
	s.opened = append(s.opened, opened.ID)
	if opened.GroupID != nil {
		s.group = opened.GroupID
	}
	s.mu.Unlock()
	switch {
	case opened.GroupID != nil:
		return ", in your tab group"
	case opened.GroupError != "":
		return "; putting it in your tab group failed: " + opened.GroupError
	}
	return ""
}

// newTabsNote tells the agent about the tabs a click or typing opened, which stay in the
// background.
func newTabsNote(session string, opened []browser.Opened) string {
	var b strings.Builder
	for _, tab := range opened {
		fmt.Fprintf(&b, "\nOpened tab %d in the background%s: %q — %s", tab.ID, keepTab(session, tab), clip(tab.Title, 80), tab.URL)
	}
	return b.String()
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
	var group *int
	var opened []int
	if v, ok := webSessions.LoadAndDelete(session); ok {
		s := v.(*sessionTabs)
		s.mu.Lock()
		group, opened = s.group, s.opened
		s.mu.Unlock()
	}
	if e.Browser.Connected() {
		_ = e.Browser.EndSession(session, group, opened)
	}
}
