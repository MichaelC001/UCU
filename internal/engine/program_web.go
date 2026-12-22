package engine

import (
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"time"

	"ucu/internal/browser"
	"ucu/internal/platform"
)

// Web pages in a program: tab(…) has the functions app(…) has, and each is a browser tool
// call, with the sites, questions, pausing and log of any other. What it looks for is found
// in the page as in a window (choose), so targets and messages are the same.

// webRun is what a program's page calls leave for it.
type webRun struct {
	tab       int // the one it worked in last, 0 once it went on in an app
	actedAt   time.Time
	settled   bool                // what the last action does to the page was waited for (webSettled)
	done      webDone             // of the last action
	dialog    *pageDialog         // the one open in the page, as last seen
	tabs      []browser.ListedTab // of browser_tabs
	opened    int                 // of browser_open
	window    uint32              // of browser_show
	scrolled  *browser.Scrolled
	items     map[int]browser.Item
	rowText   map[int]string // what the rows elements are in show
	rows      []browser.Row
	rowWithin map[int]int // row element id -> container id used when reading it
	used      bool        // the program went to a page
	popped    []int       // tabs its actions opened
	recentAt  browser.At
	recentTab browser.TabNow
	recentTs  time.Time
	ambiguous map[int]ambiguousTab // tabs resolved from a duplicate title/keyword in this program
}

type ambiguousTab struct {
	query      string
	candidates []browser.ListedTab
}

func (w *webRun) noteTab(at browser.At, tab browser.TabNow) {
	w.recentAt, w.recentTab, w.recentTs = at, tab, time.Now()
}

func (w *webRun) reuseTab(e *Engine, session string, tabID int, at *browser.At, tab *browser.TabNow) bool {
	if w.recentAt.TabID != tabID || time.Since(w.recentTs) > 150*time.Millisecond {
		return false
	}
	if w.recentAt.ExpectOrigin == "" || !e.siteAllowed(session, w.recentAt.ExpectOrigin) {
		return false
	}
	*at, *tab = w.recentAt, w.recentTab
	return true
}

func (w *webRun) did(d webDone) {
	w.actedAt, w.settled, w.done = time.Now(), d.in.TabID == 0 || d.settled, d
	w.recentTs = time.Time{}
	for _, o := range d.Opened {
		w.popped = append(w.popped, o.ID)
	}
}

type webLookArgs struct {
	TabID flexInt `json:"tab_id"`
	lookArgs
}

func init() {
	programTools["web_hover"] = ToolSpec{Name: "browser_hover", run: bind((*Engine).webHover), admitBy: bySelf}
	programTools["web_look"] = ToolSpec{Name: "browser_find", run: bind((*Engine).webLook), admitBy: bySelf, waits: true}
	programTools["web_rows"] = ToolSpec{Name: "browser_rows", run: bind((*Engine).webRows), admitBy: bySelf}
}

// webLook is look in a page.
func (e *Engine) webLook(session string, a webLookArgs) Result {
	p := e.prog
	if a.Aim != nil {
		for _, w := range []*wording{a.Aim.Name, a.Aim.Value, a.Aim.TextMatch} {
			if err := w.compile(); err != nil {
				return errorResult("%v", err)
			}
		}
		if a.Aim.ID != 0 && !a.Gone {
			a.Timeout = min(a.Timeout, 300)
		}
	}
	rows := a.Aim != nil && strings.EqualFold(strings.TrimSpace(a.Aim.Role), "row")
	if a.Read {
		e.webSettled(session)
	}
	start := time.Now()
	deadline := start.Add(time.Duration(a.Timeout) * time.Millisecond)
	for {
		at, tab, err := e.webTab(session, a.TabID)
		var nodes []platform.Node
		var whole browser.Whole
		if err == nil {
			p.web.noteTab(at, tab)
			if rows {
				within := 0
				if a.Aim != nil && a.Aim.ID != 0 {
					within = p.web.rowWithin[a.Aim.ID]
				}
				if within != 0 {
					at, err = e.webFrameRead(session, at, within)
				}
				if err == nil {
					nodes, whole, err = e.rowNodes(session, at, within)
				}
				a.cells = map[int][]string{}
				for _, r := range p.web.rows {
					a.cells[r.ID] = r.Cells
				}
			} else {
				nodes, whole, err = e.webNodes(session, at)
			}
			if err == nil {
				err = e.readShut(session, at)
			}
		}
		if err != nil && browser.Code(err) != browser.OriginChanged && browser.Code(err) != "failed" && browser.Code(err) != "no_result" {
			return e.webFailed(err)
		}
		if err == nil && a.All && whole.Unread > 0 && time.Since(start) < unreadWait && p.over() == "" {
			time.Sleep(60 * time.Millisecond)
			continue
		}
		absent := false
		if err == nil {
			found, why := choose(nodes, a.lookArgs)
			if a.Aim != nil && a.Aim.ID != 0 && len(found) > 1 {
				found, why = found[:1], "" // a passage in several parts
			}
			if len(found) > 1 && why != "" && a.Want != "" && !a.All && !a.Any && !a.Gone {
				usable, cover := e.usableOnly(session, at, found)
				switch {
				case len(usable) == 1:
					found, why = usable, ""
				case len(usable) == 0 && cover != "":
					return errorResult("%s lies over every element that fits %s, so nothing was done", cover, a.Aim)
				}
			}
			absent = len(found) == 0 && !a.Gone
			if a.Aim != nil && a.Aim.Ref != 0 && len(found) == 1 && p.web.refOf(found[0].ID) != a.Aim.Ref {
				return errorResult("the row element %d was in shows something else now: look for it anew", a.Aim.ID)
			}
			missing := ""
			if whole.Unread > 0 || whole.Loading && a.Gone {
				missing = "the page has not loaded whole, so what is not found may still be there"
			}
			actual := ""
			if len(found) == 0 && !a.Gone {
				actual = containsText(a.Aim, nodes)
			}
			if a.All && actual != "" {
				p.tell("nothing reads exactly %s; the page shows %q. A regex fits a text that has more to it", a.Aim, clip(actual, 120))
			}
			if missing != "" && len(found) == 0 && (a.Gone || a.All && a.Aim != nil) {
				why = missing
			} else if a.All || len(found) > 0 && (why == "" || a.Any) && !a.Gone || a.Gone && len(found) == 0 {
				if a.All && missing != "" {
					p.tell("%d embedded page(s) could not be read yet: what is in them is not among the elements", whole.Unread)
				}
				p.found = found
				e.noteTabRead(session, at.TabID)
				return Result{Text: fmt.Sprintf("%d of %d elements", len(found), len(nodes))}
			}
			p.found = found
			if len(found) > 1 && !a.Gone {
				return errorResult("%s", why)
			}
			err = errors.New(why)
			if actual != "" {
				err = fmt.Errorf("nothing reads exactly %s. The page shows %q: if that is it, use a regex", a.Aim, clip(actual, 120))
			}
			if a.Gone && len(found) > 0 {
				err = fmt.Errorf("%s is still there", a.Aim)
			}
			if a.All {
				return errorResult("%v", err)
			}
		}
		if why := p.over(); why != "" {
			return errorResult("%s", why)
		}
		if absent && a.Quick && time.Since(start) >= stillFor && time.Since(p.web.actedAt) >= time.Second {
			if q, qerr := e.web(session).Quiet(at); qerr == nil && q.Ready && q.Quiet >= stillness(q) {
				return errorResult("%v (the page is loaded and has not changed for %.1f s)", err, q.Quiet/1000)
			}
		}
		if !time.Now().Before(deadline) {
			if a.Timeout > 0 {
				return errorResult("%v (waited %.1f s)", err, a.Timeout/1000)
			}
			return errorResult("%v", err)
		}
		time.Sleep(60 * time.Millisecond)
	}
}

// stillFor is how long a loaded page that shows no target has to be still, without a change or
// a request ending, before an action stops waiting for the target. Right after an action of the
// program a second goes by first, for a request that answers late.
const stillFor = 700 * time.Millisecond

// stillness is how many ms the page has to have been still. A tab no window shows, as the
// agent's own are, has its timers go off up to a second late.
func stillness(q browser.Quiet) float64 {
	if q.Hidden {
		return float64(2 * stillFor.Milliseconds())
	}
	return float64(stillFor.Milliseconds())
}

// usableOnly is, of elements that fit a name, those someone could use now: of a hidden copy, a
// disabled one, one under a cover and the real one, the real one.
// cover names a modal dialog that lies over all of them.
func (e *Engine) usableOnly(session string, at browser.At, found []platform.Node) (usable []platform.Node, cover string) {
	usable = slices.DeleteFunc(slices.Clone(found), func(n platform.Node) bool { return n.Disabled })
	if len(usable) < 2 {
		return usable, ""
	}
	ids := make([]int, len(usable))
	for i, n := range usable {
		ids[i] = n.ID
	}
	out, err := e.web(session).Unusable(at, ids)
	if err != nil {
		return found, ""
	}
	return slices.DeleteFunc(usable, func(n platform.Node) bool { return slices.Contains(out.Unusable, n.ID) }), out.Modal
}

type webHoverArgs struct {
	TabID   flexInt `json:"tab_id"`
	Element flexInt `json:"element"`
}

// webHover has the pointer come over an element, as far as the page's script hears of it: what
// shows on CSS :hover alone needs the window (tab.window().hover).
func (e *Engine) webHover(session string, a webHoverArgs) Result {
	return e.webAct(session, webStep{tab: a.TabID, element: a.Element, kind: actScroll, act: func(web browser.Calls, at browser.At) (webDone, error) {
		return webDone{note: fmt.Sprintf("The pointer is over element %d.", a.Element)}, web.Hover(at, int(a.Element))
	}})
}

// tabsLine is a line on the session's tabs at the end of a program that went to pages: which
// its actions opened, and a word when it keeps many open.
func (p *program) tabsLine() string {
	if !p.web.used {
		return ""
	}
	tabs, _, err := p.e.web(p.session).Tabs(p.session)
	if err != nil {
		return ""
	}
	var own []string
	for _, t := range tabs {
		if !openedBy(p.session, t.ID) && !t.OwnGroup {
			continue
		}
		mark := ""
		switch {
		case slices.Contains(p.web.popped, t.ID):
			mark = " (new, opened by the page)"
		case t.ID == p.web.tab:
			mark = " (worked in last)"
		}
		own = append(own, fmt.Sprintf("%d %q%s", t.ID, clip(t.Title, 40), mark))
	}
	if len(own) == 0 {
		return ""
	}
	line := "Your tabs: " + strings.Join(own[:min(len(own), 6)], ", ")
	if len(own) > 6 {
		line += fmt.Sprintf(", and %d more", len(own)-6)
	}
	if len(own) >= 5 {
		line += ". That is many: close the ones you are done with, or go on in one with goto"
	}
	return line + "."
}

// unreadWait is how long a list waits for embedded pages that cannot be read yet.
const unreadWait = 2 * time.Second

// What an action does to its page shows after it: results that come from a server, say. So
// the first thing a program reads after one waits until the page has changed and is quiet
// again, at most pageShows from the action. A change made at once may be no more than the
// field's own, or a "Searching…": then another is waited for as long as pageFollows. A page
// that set a timer as it was typed in, as a search box does until typing has stopped, has
// begun only once that has gone off, whatever it showed before. What a program acts on next is
// looked for as it is, without a wait.
const (
	pageShows   = 450
	pageFollows = 120
	pageQuiet   = 60
	pageAtOnce  = 30
)

func (e *Engine) webSettled(session string) {
	w := &e.prog.web
	if w.settled || w.actedAt.IsZero() {
		return
	}
	w.settled = true
	at, later := w.done.in, w.done.Later
	at.Expect = nil
	for e.prog.over() == "" {
		c, err := e.web(session).Changes(at)
		if err != nil || settled(c, float64(time.Since(w.actedAt).Milliseconds()), later, w.done.typed) {
			return // an error, too, is the next read's to tell
		}
		time.Sleep(15 * time.Millisecond)
	}
}

// settled is whether a page is done with an action that ended `since` milliseconds ago and
// left a timer due `later` after that.
func settled(c browser.Changes, since, later float64, typed bool) bool {
	slack := 0.0
	if c.Hidden && later > 0 {
		slack = 1000
	}
	if since >= later+slack+pageShows || c.Since > 1e8 { // or the page came after the action
		return true
	}
	quiet := c.Changed && c.Last >= pageQuiet
	switch {
	case later == 0:
		return c.Since >= pageShows || quiet && (c.After > pageAtOnce || c.Since >= pageFollows)
	case !typed: // a click's timers are mostly not about what it shows
		return quiet && c.After > pageAtOnce
	}
	// Hints and the like may show along with it, before the answer does.
	return quiet && c.Last >= pageFollows && since-c.Last >= later
}

var webRoles = map[string]string{"button": "AXButton", "link": "AXLink", "textfield": "AXTextField", "securefield": "AXTextField", "textarea": "AXTextArea",
	"popup": "AXPopUpButton", "checkbox": "AXCheckBox", "radio": "AXRadioButton", "switch": "AXCheckBox", "tab": "AXTab", "menuitem": "AXMenuItem",
	"option": "AXOption", "table": "AXTable", "scrollarea": "AXScrollArea"}

// webNodes are a page's elements, as those of a window are described.
func (e *Engine) webNodes(session string, at browser.At) ([]platform.Node, browser.Whole, error) {
	items, whole, err := e.web(session).Elements(at)
	if err != nil {
		return nil, whole, err
	}
	w := &e.prog.web
	w.items, w.rowText = map[int]browser.Item{}, map[int]string{}
	nodes := make([]platform.Node, 0, len(items))
	for _, it := range items {
		n := platform.Node{ID: it.ID, Web: true, X: it.X, Y: it.Y, W: it.W, H: it.H, Focused: it.Focused, Selected: it.Selected, Disabled: it.Disabled, Rich: it.Rich, Choice: it.Choice}
		shown := it.Name
		if it.Text != nil {
			shown = *it.Text
			n.Role, n.Value = "AXStaticText", shown
			if title := strings.TrimLeft(shown, "#"); title != shown && strings.HasPrefix(title, " ") {
				n.Role, n.Label, n.Value = "AXHeading", strings.TrimSpace(title), nil
			}
		} else {
			n.Role, n.Label = webRoles[it.Role], it.Name
			n.TextInput = it.Role == "textfield" || it.Role == "securefield" || it.Role == "textarea"
			switch {
			case it.Role == "switch":
				n.Sub = "AXSwitch"
			case it.Role == "securefield":
				n.Sub = "AXSecureTextField"
			}
			if it.Value != nil {
				n.Value = *it.Value
			}
			if it.On != nil {
				n.Value = *it.On
			}
			if it.Role != "table" && it.Role != "scrollarea" {
				n.Actions = []string{"AXPress"}
			}
		}
		if _, known := w.items[it.ID]; !known || it.Text == nil {
			w.items[it.ID] = it
		}
		if it.Row != 0 {
			w.rowText[it.Row] += shown + "\n"
		}
		nodes = append(nodes, n)
	}
	return nodes, whole, nil
}

// refOf stands for what the row an element is in shows, 0 for an element in none: a page
// may use the element for another row by the time the program acts on it.
func (w *webRun) refOf(id int) int64 {
	row := w.items[id].Row
	if row == 0 {
		return 0
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(w.rowText[row]))
	return int64(h.Sum64()>>12) | 1 // a number JavaScript holds exactly
}

// rowNodes are the rows of a page's tables and lists, each named by its cells.
func (e *Engine) rowNodes(session string, at browser.At, within int) ([]platform.Node, browser.Whole, error) {
	rows, whole, err := e.web(session).Rows(at, within)
	if err != nil {
		return nil, whole, err
	}
	e.prog.web.rows = rows
	e.prog.web.items = nil
	if e.prog.web.rowWithin == nil {
		e.prog.web.rowWithin = map[int]int{}
	}
	nodes := make([]platform.Node, len(rows))
	for i, r := range rows {
		e.prog.web.rowWithin[r.ID] = within
		nodes[i] = platform.Node{ID: r.ID, Role: "AXRow", Label: webRowName(r), X: r.X, Y: r.Y, W: 1, H: 1, Web: true, Selected: r.Selected, Actions: []string{"AXPress"}}
	}
	return nodes, whole, nil
}

func webRowName(r browser.Row) string { return strings.Join(r.Cells, " · ") }

func (e *Engine) webRows(session string, a webScrollArgs) Result {
	e.webSettled(session)
	for start := time.Now(); ; time.Sleep(60 * time.Millisecond) {
		at, _, err := e.webTab(session, a.TabID)
		if err == nil && a.Element != 0 {
			at, err = e.webFrameRead(session, at, int(a.Element))
		}
		var whole browser.Whole
		if err == nil {
			_, whole, err = e.rowNodes(session, at, int(a.Element))
		}
		if err == nil {
			err = e.readShut(session, at)
		}
		if browser.Code(err) == browser.OriginChanged && time.Since(start) < unreadWait {
			continue
		}
		if err != nil {
			return e.webFailed(err)
		}
		if whole.Unread == 0 {
			break
		}
		if time.Since(start) >= unreadWait || e.prog.over() != "" {
			if len(e.prog.web.rows) == 0 {
				return errorResult("no rows were found, but %d embedded page(s) could not be read yet: there may be some in them", whole.Unread)
			}
			e.prog.tell("%d embedded page(s) could not be read yet: rows in them are not among these", whole.Unread)
			break
		}
	}
	if len(e.prog.web.rows) > 0 || a.TabID != 0 {
		e.noteTabRead(session, int(a.TabID))
	}
	return Result{Text: fmt.Sprintf("%d rows", len(e.prog.web.rows))}
}

// webFrameRead is webFrame for what only reads: a site embedded here needs no approval of
// its own for that, as long as the user does not keep agents out of it.
func (e *Engine) webFrameRead(session string, at browser.At, element int) (browser.At, error) {
	if element < browser.FrameSlot {
		return at, nil
	}
	f, err := e.web(session).Frame(at, element)
	if err != nil {
		return at, err
	}
	for _, site := range f.Chain {
		if site != at.ExpectOrigin && (site == "" || e.siteRefused(session, site)) {
			return at, errors.New("the user does not let agents use the site embedded there")
		}
	}
	at.DocumentID = f.DocumentID
	return at, nil
}
