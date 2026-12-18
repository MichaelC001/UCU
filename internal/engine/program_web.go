package engine

import (
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strconv"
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
	tab      int // the one it worked in last, 0 once it went on in an app
	actedAt  time.Time
	settled  bool                // what the last action does to the page was waited for (webSettled)
	done     webDone             // of the last action
	dialog   *pageDialog         // the one open in the page, as last seen
	tabs     []browser.ListedTab // of browser_tabs
	opened   int                 // of browser_open
	window   uint32              // of browser_show
	scrolled *browser.Scrolled
	items     map[int]browser.Item
	rowText   map[int]string // what the rows elements are in show
	rows      []browser.Row
	rowWithin map[int]int // row element id -> container id used when reading it
}

func (w *webRun) did(d webDone) { w.actedAt, w.settled, w.done = time.Now(), d.in.TabID == 0, d }

type webLookArgs struct {
	TabID flexInt `json:"tab_id"`
	lookArgs
}

func init() {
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
		at, _, err := e.webTab(session, a.TabID)
		var nodes []platform.Node
		var whole browser.Whole
		if err == nil {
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
		if err == nil {
			found, why := choose(nodes, a.lookArgs)
			if a.Aim != nil && a.Aim.ID != 0 && len(found) > 1 {
				found, why = found[:1], "" // a passage in several parts
			}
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
		if !time.Now().Before(deadline) {
			if a.Timeout > 0 {
				return errorResult("%v (waited %.1f s)", err, a.Timeout/1000)
			}
			return errorResult("%v", err)
		}
		time.Sleep(60 * time.Millisecond)
	}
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
	pageFollows = 250
	pageQuiet   = 80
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
		time.Sleep(30 * time.Millisecond)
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

// webElement is an element of a page as a program gets it, placed in CSS pixels.
type webElement struct {
	ID       int    `json:"id"`
	Ref      int64  `json:"ref,omitempty"`
	Role     string `json:"role"`
	Name     string `json:"name"`
	Value    any    `json:"value,omitempty"`
	Checked  *bool  `json:"checked,omitempty"`
	Selected bool   `json:"selected,omitempty"`
	Focused  bool   `json:"focused,omitempty"`
	Enabled  bool   `json:"enabled"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	W        int    `json:"w"`
	H        int    `json:"h"`
	Row      int    `json:"row,omitempty"` // the id of the row it is in
}

func (p *program) webElement(n platform.Node) webElement {
	it := p.web.items[n.ID]
	el := webElement{ID: n.ID, Ref: p.web.refOf(n.ID), Role: roleName(n), Name: shownName(n), Checked: it.On, Selected: n.Selected, Focused: n.Focused,
		Enabled: !n.Disabled, X: int(n.X + n.W/2), Y: int(n.Y + n.H/2), W: int(n.W), H: int(n.H), Row: it.Row}
	if v := listedValue(n); v != "" || n.Value != nil && !turnsOn(n) {
		el.Value = v
	}
	return el
}

type webRow struct {
	ID       int      `json:"id"`
	Role     string   `json:"role"`
	Name     string   `json:"name"`
	Cells    []string `json:"cells"`
	Selected bool     `json:"selected"`
	Header   bool     `json:"header,omitempty"`
	X        int      `json:"x"`
	Y        int      `json:"y"`
}

type webTabInfo struct {
	ID      int    `json:"id"`
	Title   string `json:"title"`
	Site    string `json:"site"`
	URL     string `json:"url,omitempty"`
	Used    int    `json:"used"` // minutes ago, -1 for never
	Looking bool   `json:"looking"`
	Mine    bool   `json:"mine"`
	Browser string `json:"browser,omitempty"` // while several are connected
}

type webDialogInfo struct {
	Kind    string   `json:"kind"`
	Text    string   `json:"text"`
	Value   string   `json:"value,omitempty"`
	Buttons []string `json:"buttons"`
}

func dialogInfo(d *pageDialog) *webDialogInfo {
	if d == nil {
		return nil
	}
	return &webDialogInfo{d.kind, d.text, d.value, d.buttons}
}

// onPage does what a program asks of a page.
func (p *program) onPage(op string, a programArgs) (any, error) {
	tab := int(a.Tab)
	args := func(extra map[string]any) map[string]any {
		out := map[string]any{"tab_id": tab}
		for k, v := range a.Args {
			if k != "timeout" {
				out[k] = v
			}
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	call := func(tool string, extra map[string]any, what string) (map[string]any, error) {
		p.web.done, p.web.dialog = webDone{}, nil
		c, err := p.call(tool, args(extra), what)
		if err != nil {
			return nil, err
		}
		return p.webOutcome(c), nil
	}
	look := func(target *aim, want string, wait float64, more func(*lookArgs)) ([]platform.Node, error) {
		l := lookArgs{Aim: target, Want: want, Timeout: wait}
		if more != nil {
			more(&l)
		}
		_, err := p.call("web_look", map[string]any{"tab_id": tab, "aim": l.Aim, "want": l.Want, "timeout": l.Timeout, "gone": l.Gone, "any": l.Any, "all": l.All, "read": l.Read}, "")
		return p.found, err
	}
	one := func(target *aim, want string) (platform.Node, error) {
		if target == nil || target.point() {
			return platform.Node{}, errors.New("this needs an element of the page: \"its name\", {role, name, value, nth}, or one of elements() or rows(). A place in the picture is for the window: tab.window().click([x, y])")
		}
		wait := 3000.0
		if t, ok := a.Args["timeout"].(float64); ok {
			wait = min(max(t, 0), 60000)
		}
		nodes, err := look(target, want, wait, nil)
		if err != nil {
			return platform.Node{}, err
		}
		return nodes[0], nil
	}
	switch op {
	case "tabs":
		if _, err := p.call("browser_tabs", a.Args, ""); err != nil {
			return nil, err
		}
		out := make([]webTabInfo, len(p.web.tabs))
		for i, t := range p.web.tabs {
			out[i] = tabInfo(t)
		}
		return out, nil
	case "tab":
		return p.findTab(a.Value)
	case "open":
		if _, err := p.call("browser_open", map[string]any{"url": a.Value, "browser": a.Args["browser"]}, "open "+clip(a.Value, 80)); err != nil {
			return nil, err
		}
		p.web.tab = p.web.opened
		return p.web.opened, nil
	case "elements":
		nodes, err := look(a.Target, "", 0, func(l *lookArgs) { l.All, l.Read = true, true })
		if err != nil {
			return nil, err
		}
		out := make([]webElement, len(nodes))
		for i, n := range nodes {
			out[i] = p.webElement(n)
		}
		return out, nil
	case "exists":
		nodes, err := look(a.Target, "", 0, func(l *lookArgs) { l.All, l.Read = true, true })
		return len(nodes) > 0, err
	case "find":
		if a.Target == nil || a.Target.point() {
			return nil, errors.New("pass what to look for: \"its name\" or {role, name, value, nth}")
		}
		wait := 3000.0
		if a.Timeout != nil {
			wait = min(max(*a.Timeout, 0), 60000)
		}
		nodes, err := look(a.Target, "", wait, func(l *lookArgs) { l.Gone, l.Any, l.Read = a.Gone, a.Any, true })
		if err != nil || a.Gone {
			return err == nil, err
		}
		if len(nodes) > 1 {
			return nil, nil
		}
		return p.webElement(nodes[0]), nil
	case "rows":
		within := 0
		if a.Target != nil {
			n, err := one(a.Target, "")
			if err != nil {
				return nil, err
			}
			within = n.ID
		}
		if _, err := p.call("web_rows", map[string]any{"tab_id": tab, "element": within}, ""); err != nil {
			return nil, err
		}
		out := make([]webRow, len(p.web.rows))
		for i, r := range p.web.rows {
			out[i] = webRow{r.ID, "row", webRowName(r), r.Cells, r.Selected, r.Header, int(r.X), int(r.Y)}
		}
		return out, nil
	case "click":
		n, err := one(a.Target, "act")
		if err != nil {
			return nil, err
		}
		return call("browser_click", map[string]any{"element": n.ID}, "click "+named(n))
	case "fill":
		n, err := one(a.Target, "write")
		if err != nil {
			return nil, err
		}
		return p.webFill(n, a, args)
	case "select":
		n, err := one(a.Target, "choose")
		if err != nil {
			return nil, err
		}
		if !n.Choice {
			return nil, fmt.Errorf("%s is not a list of the browser's own: click it, then click the option", brief(n))
		}
		return p.webFill(n, a, args)
	case "check":
		return p.webCheck(a, one, args)
	case "scroll":
		extra := map[string]any{}
		if a.Target != nil {
			n, err := one(a.Target, "")
			if err != nil {
				return nil, err
			}
			extra["element"] = n.ID
		}
		p.web.scrolled = nil
		if _, err := call("browser_scroll", extra, ""); err != nil {
			return nil, err
		}
		if s := p.web.scrolled; s != nil {
			return map[string]any{"moved": s.Moved, "up": s.Up, "down": s.Down, "left": s.Left, "right": s.Right}, nil
		}
		return map[string]any{"dialog": dialogInfo(p.web.dialog)}, nil
	case "drag":
		from, err := one(a.Target, "")
		if err != nil {
			return nil, err
		}
		extra, to := map[string]any{"element": from.ID}, ""
		if a.To.point() {
			extra["dx"], extra["dy"] = *a.To.X, *a.To.Y
			to = fmt.Sprintf("by %.0f,%.0f", *a.To.X, *a.To.Y)
		} else {
			n, err := one(a.To, "")
			if err != nil {
				return nil, err
			}
			extra["to_element"], to = n.ID, "to "+named(n)
		}
		return call("browser_drag", extra, "drag "+named(from)+" "+to)
	case "read":
		c, err := p.call("browser_read", args(nil), "")
		return strings.TrimSpace(c.full), err
	case "goto":
		return call("browser_navigate", map[string]any{"url": a.Value}, "go to "+clip(a.Value, 80))
	case "close":
		return call("browser_close", nil, "close tab "+strconv.Itoa(tab))
	case "dialog":
		_, err := p.call("browser_dialog", map[string]any{"tab_id": tab}, "")
		if err != nil && strings.HasPrefix(err.Error(), "No dialog") {
			return nil, nil
		}
		return dialogInfo(p.web.dialog), err
	case "answer":
		p.web.done, p.web.dialog = webDone{}, nil
		c, err := p.call("browser_dialog", args(map[string]any{"action": a.Value}), a.Value+" the page's dialog")
		if err != nil {
			return nil, err
		}
		return p.written(c)
	case "window":
		if _, err := p.call("browser_show", args(nil), ""); err != nil {
			return nil, err
		}
		p.web.tab = 0
		return map[string]string{"app": strconv.Itoa(p.e.Browser.PIDOf(tab)), "window": strconv.Itoa(int(p.web.window))}, nil
	}
	return nil, fmt.Errorf("unknown request %q", "web."+op)
}

// webOutcome is what an action in a page gives the program.
func (p *program) webOutcome(c called) map[string]any {
	opened := []int{}
	for _, t := range p.web.done.Opened {
		opened = append(opened, t.ID)
	}
	out := map[string]any{"text": strings.TrimSpace(c.full), "opened": opened}
	if d := dialogInfo(p.web.dialog); d != nil {
		out["dialog"] = d
	}
	if len(p.web.done.Dialogs) > 0 {
		out["unseen"] = p.web.done.Dialogs
		p.tell("%s", strings.TrimSuffix(strings.TrimSpace(strings.ReplaceAll(unseenNote(p.web.done.Dialogs, false), "\n", " ")), "."))
	}
	return out
}

// webFill has a page's field hold just this text, or a list this option.
func (p *program) webFill(n platform.Node, a programArgs, args func(map[string]any) map[string]any) (any, error) {
	if turnsOn(n) {
		return nil, fmt.Errorf("%s is on or off: use check", brief(n))
	}
	submit, _ := a.Args["submit"].(bool)
	// Of a list, the options may read alike: the page tells which it is.
	if !secret(&n) && !submit && !n.Choice && holdsNow(n, a.Value) {
		return nil, nil
	}
	what := fmt.Sprintf("fill %s with %d characters", named(n), len([]rune(a.Value)))
	if n.Choice {
		what = fmt.Sprintf("select %q in %s", clip(a.Value, 40), named(n))
	} else if secret(&n) {
		what = "fill " + named(n) + " with a password"
	}
	p.web.done, p.web.dialog = webDone{}, nil
	c, err := p.call("browser_type", args(map[string]any{"element": n.ID, "text": a.Value}), what)
	if err != nil {
		return nil, err
	}
	return p.written(c)
}

// written is the outcome of an action that may have written into a field, at once or after a
// dialog: the field then has to hold it.
func (p *program) written(c called) (any, error) {
	out := p.webOutcome(c)
	if out["dialog"] == nil && p.web.done.typed && !p.web.done.took {
		return nil, errors.New(strings.TrimSpace(c.full))
	}
	return out, nil
}

// webCheck has a check box, radio button or switch on or off, and reads it back.
func (p *program) webCheck(a programArgs, one func(*aim, string) (platform.Node, error), args func(map[string]any) map[string]any) (any, error) {
	n, err := one(a.Target, "check")
	if err != nil {
		return nil, err
	}
	is, ok := checked(n)
	if !ok {
		return nil, fmt.Errorf("%s is neither on nor off", brief(n))
	}
	if (is == "on") == a.On {
		return nil, nil
	}
	if n.Role == "AXRadioButton" && !a.On {
		return nil, fmt.Errorf("%s goes off only when another of its group is chosen: check that one", brief(n))
	}
	word := map[bool]string{true: "on", false: "off"}[a.On]
	p.web.done, p.web.dialog = webDone{}, nil
	c, err := p.call("browser_click", args(map[string]any{"element": n.ID}), "turn "+word+" "+named(n))
	if err != nil {
		return nil, err
	}
	if p.web.dialog != nil {
		return p.webOutcome(c), nil
	}
	byID := &aim{ID: n.ID}
	for deadline := time.Now().Add(time.Second); ; time.Sleep(50 * time.Millisecond) {
		now, err := one(byID, "")
		if err != nil {
			return nil, fmt.Errorf("%s was clicked and is gone, so it could not be read back: %w", brief(n), err)
		}
		if is, _ := checked(now); is == word {
			return p.webOutcome(c), nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%s was clicked and is still not %s", brief(n), word)
		}
	}
}

// findTab is the tab a program names by a part of its title, site or address, the last used
// of several, or the one the user is looking at when it names none.
func (p *program) findTab(words string) (any, error) {
	args := map[string]any{}
	if words == "" {
		args["active"] = true
	}
	if _, err := p.call("browser_tabs", args, ""); err != nil {
		return nil, err
	}
	var fit []browser.ListedTab
	word := plainWords(words)
	for _, t := range p.web.tabs {
		if words == "" && t.Focused || words != "" && strings.Contains(plainWords(t.Title+" "+t.Origin+" "+t.URL), word) {
			fit = append(fit, t)
		}
	}
	if len(fit) == 0 && words == "" {
		return nil, errors.New("the user is not looking at a web page in this browser; tabs() lists what is open")
	}
	if len(fit) == 0 {
		return nil, fmt.Errorf("no open tab has %q in its title or address; tabs() lists them, openTab(url) opens one", words)
	}
	if len(fit) > 1 {
		in := ""
		if slices.ContainsFunc(fit, func(t browser.ListedTab) bool { return t.Browser != fit[0].Browser }) {
			in = " in " + fit[0].Browser + ", others are in another browser"
		}
		p.tell("%d tabs fit %q; the last used was taken: tab %d %q%s", len(fit), words, fit[0].ID, clip(fit[0].Title, 60), in)
	}
	return tabInfo(fit[0]), nil
}

func tabInfo(t browser.ListedTab) webTabInfo {
	used := t.Idle
	if used > 0 {
		used /= 60
	}
	s, _ := siteOf(t.Origin)
	return webTabInfo{ID: t.ID, Title: t.Title, Site: s.name(), URL: t.URL, Used: used, Looking: t.Focused, Mine: t.OwnGroup, Browser: t.Browser}
}

// pageAfter is what changed in the page the program last worked in, since the agent read it;
// all of it only when the program failed, and else how to read it.
func (p *program) pageAfter(e *Engine, failed bool) string {
	at, tab, err := e.tabAt(p.session, p.web.tab)
	if err != nil {
		if browser.Code(err) == "no_tab" {
			return ""
		}
		return err.Error() + "\n"
	}
	page, err := e.webReading(p.session, at, browser.Reading{Session: p.session, MaxChars: webChars, ChangesOnly: true, Peek: !failed})
	if err != nil {
		return e.webFailed(err).Text + "\n"
	}
	if page.Mode == "full" && !failed {
		return fmt.Sprintf("Tab %d: %q — %s\n", tab.ID, clip(page.Title, 80), page.URL)
	}
	return pageText(tab.ID, page, "")
}
