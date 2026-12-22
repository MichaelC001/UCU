package engine

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"ucu/internal/browser"
	"ucu/internal/control"
	"ucu/internal/platform"
)

// Finding and opening tabs. A user often looks at a page, or fills in half a form, and then
// hands it over: the tab they mean is one they used last. So the list goes by when they last
// used each. An address open already in another of their tabs is handed back with what they
// filled in, and said to be theirs; the one they are looking at is not: an agent that only
// meant to look something up scrolled and clicked in it before their eyes (2026-12-18).

type webTabsArgs struct {
	Site   string `json:"site"`
	Active bool   `json:"active"`
}

// webTabs lists the open tabs, the last used first: those on sites this client may use with
// their address, the others by title and site once the user lets agents see the titles of
// windows (control.WindowTitles), which a tab's title is. site or active asks the user for
// one more site: the one named, or the one the user is looking at.
func (e *Engine) webTabs(session string, a webTabsArgs) Result {
	if err := e.webReady(); err != nil {
		return errorResult("%v", err)
	}
	tabs, silent, err := e.web(session).Tabs(session)
	if err != nil {
		return errorResult("%v", err)
	}

	var wanted []string
	want := func(origin string) {
		if origin != "" && !slices.Contains(wanted, origin) {
			wanted = append(wanted, origin)
		}
	}
	missing := ""
	if host := hostOfFilter(a.Site); host != "" {
		for _, tab := range tabs {
			if s, ok := siteOf(tab.Origin); ok && s.host == host {
				want(s.origin)
			}
		}
		if len(wanted) == 0 {
			missing = host
		}
	}
	if a.Active {
		for _, tab := range tabs {
			if tab.Focused {
				want(tab.Origin)
			}
		}
	}
	slices.Sort(wanted)
	for _, origin := range wanted {
		if _, err := e.approveFound(session, origin); err != nil {
			return errorResult("%v", err)
		}
	}

	sortByUse(tabs)
	locked := func(tab browser.ListedTab) bool { return !e.siteAllowed(session, tab.Origin) }
	kept := func(tab browser.ListedTab) bool { return tab.Origin == "" || e.siteRefused(session, tab.Origin) }
	titles := false
	if a.Site == "" && !a.Active && slices.ContainsFunc(tabs, func(tab browser.ListedTab) bool { return locked(tab) && !kept(tab) }) {
		titles = e.mayReadTitles(session)
		if err := e.ended(); err != nil {
			return errorResult("%v", err)
		}
	}

	var b strings.Builder
	var listed []browser.ListedTab
	for _, tab := range tabs {
		unread := locked(tab)
		if kept(tab) || unread && !titles {
			continue
		}
		var marks []string
		if tab.Browser != "" {
			marks = append(marks, "in "+tab.Browser)
		}
		if tab.OwnGroup {
			marks = append(marks, "opened by you, in your tab group")
		} else if tab.Group != "" {
			marks = append(marks, fmt.Sprintf("in the tab group %q", clip(tab.Group, 40)))
		}
		if use := usedAgo(tab); use != "" {
			marks = append(marks, use)
		}
		where := tab.URL
		if unread {
			s, _ := siteOf(tab.Origin)
			where = s.name()
			tab.URL = ""
			marks = append(marks, "using it asks the user for the site")
		}
		listed = append(listed, tab)
		mark := ""
		if len(marks) > 0 {
			mark = " (" + strings.Join(marks, "; ") + ")"
		}
		fmt.Fprintf(&b, "tab %d: %q — %s%s\n", tab.ID, clip(tab.Title, 80), where, mark)
	}
	if e.prog != nil {
		e.prog.web.tabs = listed
		for _, name := range silent {
			e.prog.tell("%s did not answer: its tabs are not listed", name)
		}
	}
	if len(listed) == 0 {
		b.WriteString("No tabs on sites this client may use.\n")
	}
	for _, name := range silent {
		fmt.Fprintf(&b, "%s did not answer: its tabs are not listed.\n", name)
	}
	if missing != "" {
		fmt.Fprintf(&b, "No tab is open on %s; browser_open opens one.\n", missing)
	}
	if hidden := len(tabs) - len(listed); hidden > 0 {
		fmt.Fprintf(&b, "%d more tab(s) are not listed: browser pages, or sites this client was not given. You can still go on: active=true asks the user for the tab they are looking at alone, "+
			"site=\"example.com\" for one you can name, and browser_open takes an address you know; or ask them which page it is.\n", hidden)
	}
	return Result{Text: b.String()}
}

// mayReadTitles asks the user once for the titles of windows, tabs included. Without it the
// list is shorter; a no ends nothing.
func (e *Engine) mayReadTitles(session string) bool {
	if e.ctl == nil {
		return true
	}
	start := time.Now()
	err := e.ctl.Approve(e.ctx, session, e.clientOf(session), control.WindowTitles)
	if e.prog != nil {
		e.prog.asked += time.Since(start)
	}
	return err == nil
}

// sortByUse puts the tab the user is looking at first, then the others by when they last
// used them; those they never did, as an agent's own, come last.
func sortByUse(tabs []browser.ListedTab) {
	rank := func(t browser.ListedTab) int {
		switch {
		case t.Focused:
			return -1
		case t.Idle < 0:
			return int(^uint(0) >> 1)
		}
		return t.Idle
	}
	slices.SortStableFunc(tabs, func(a, b browser.ListedTab) int {
		switch ra, rb := rank(a), rank(b); {
		case ra < rb:
			return -1
		case ra > rb:
			return 1
		}
		return 0
	})
}

// usedAgo says when the user last used a tab, "" when they never did.
func usedAgo(t browser.ListedTab) string {
	switch m := t.Idle / 60; {
	case t.Focused:
		return "the tab the user is looking at"
	case t.Idle < 0:
		return ""
	case m < 1:
		return "used just now"
	case m < 60:
		return fmt.Sprintf("used %d min ago", m)
	case m < 48*60:
		return fmt.Sprintf("used %d h ago", m/60)
	default:
		return fmt.Sprintf("used %d days ago", m/60/24)
	}
}

type webOpenArgs struct {
	URL     string `json:"url"`
	NewTab  bool   `json:"new_tab"`
	Browser string `json:"browser"`
}

// browsersNamed are the linked browser profiles an agent means by a name: as they are called
// in the list of tabs, a part of that, or the app's.
func (e *Engine) browsersNamed(name string) ([]string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	linked := e.Browser.Browsers()
	app, err := resolveApp(name)
	for _, fits := range []func(browser.Linked) bool{
		func(l browser.Linked) bool { return strings.EqualFold(l.Label, name) },
		func(l browser.Linked) bool { return strings.EqualFold(l.App, name) },
		func(l browser.Linked) bool { return strings.Contains(strings.ToLower(l.Label), strings.ToLower(name)) },
		func(l browser.Linked) bool { return err == nil && l.PID == app.PID },
	} {
		var who []string
		for _, l := range linked {
			if fits(l) {
				who = append(who, l.Who)
			}
		}
		if len(who) > 0 {
			return who, nil
		}
	}
	var names []string
	for _, l := range linked {
		names = append(names, l.Label)
	}
	return nil, fmt.Errorf("no browser %q is connected with the UCU extension; connected: %s", name, strings.Join(names, ", "))
}

// webOpen opens an address in a background tab. One the user has open is gone on with
// instead, as it is, unless another is asked for; a program is told of it, as it may close
// the tab it asked for.
func (e *Engine) webOpen(session string, a webOpenArgs) Result {
	if err := e.webReady(); err != nil {
		return errorResult("%v", err)
	}
	if _, ok := siteOf(a.URL); !ok {
		return errorResult("%q cannot be opened here: the page tools work with full http or https addresses only", a.URL)
	}
	among, err := e.browsersNamed(a.Browser)
	if err != nil {
		return errorResult("%v", err)
	}
	if _, err := e.approveSite(session, a.URL); err != nil {
		return errorResult("%v", err)
	}
	tabs := e.tabsByUse(session)
	// A page opens where the user is likely signed in to its site: the browser profile named, or
	// the one with a tab on that site, or the one they used last.
	where := ""
	if len(among) == 0 && len(e.Browser.Browsers()) > 1 {
		if who := profileWithSite(tabs, a.URL); who != "" {
			among, where = []string{who}, ", where the user has this site open"
		} else {
			where = ", the one the user used last"
		}
	}
	already := ""
	if tab := openAlready(tabs, a.URL, among); tab != nil {
		in := ""
		if tab.Browser != "" {
			in = " in " + tab.Browser
		}
		if e.prog == nil && !a.NewTab && !tab.Focused {
			at, _, err := e.tabAt(session, tab.ID)
			if err != nil {
				return e.webFailed(err)
			}
			page, err := e.webPage(session, at, 0, false, false)
			if err != nil {
				return e.webFailed(err)
			}
			e.noteTabRead(session, tab.ID)
			use := usedAgo(*tab)
			if use != "" {
				use = ", " + use
			}
			if tab.OwnGroup {
				return Result{Text: pageText(tab.ID, page, fmt.Sprintf("This address is open already in tab %d%s, which you opened: here it is as it stands. "+
					"new_tab=true opens another.", tab.ID, in))}
			}
			return Result{Text: pageText(tab.ID, page, fmt.Sprintf("This address is open already in tab %d%s, one of the user's tabs%s: here it is as it stands, with what they filled in. "+
				"Scrolling, clicking or going to other pages there changes their page. That suits going on with what they started; "+
				"to only look something up, new_tab=true opens a tab of your own.", tab.ID, in, use))}
		}
		already = fmt.Sprintf(" The same address is also open in tab %d%s, the user's.", tab.ID, in)
		if tab.Focused {
			already = fmt.Sprintf(" The user has the same address open in tab %d%s, the one they are looking at; this tab is yours.", tab.ID, in)
		}
		if tab.OwnGroup {
			already = fmt.Sprintf(" The same address is also open in tab %d%s, opened by you.", tab.ID, in)
		}
	}
	opened, err := e.web(session).Open(a.URL, e.tabGroup(session), among)
	if err != nil {
		return errorResult("%v", err)
	}
	e.noteTabRead(session, opened.ID)
	in := ""
	if name := e.Browser.BrowserOf(opened.ID); name != "" {
		in = " of " + name
	}
	if in == "" {
		where = ""
	}
	note := "Opened in a background tab" + in + where + keepTab(session, opened) + "." + already
	if e.prog != nil {
		e.prog.web.did(webDone{})
		e.prog.web.opened = opened.ID
		if already != "" {
			e.prog.tell("%s", strings.TrimSuffix(strings.TrimSpace(already), "."))
		}
		return Result{Text: note}
	}
	at, _, err := e.tabAt(session, opened.ID)
	if err != nil {
		return e.webFailed(err)
	}
	page, err := e.webPage(session, at, 0, false, false)
	if err != nil {
		return e.webFailed(err)
	}
	return Result{Text: pageText(at.TabID, page, note)}
}

// tabsByUse are the tabs of every browser, the last used first; none when they cannot be listed.
func (e *Engine) tabsByUse(session string) []browser.ListedTab {
	tabs, _, err := e.web(session).Tabs(session)
	if err != nil {
		return nil
	}
	sortByUse(tabs)
	return tabs
}

// profileWithSite is the browser profile with a tab on the site of address, the last used of
// several; "" for none.
func profileWithSite(tabs []browser.ListedTab, address string) string {
	s, ok := siteOf(address)
	if !ok {
		return ""
	}
	for _, tab := range tabs {
		if t, ok := siteOf(tab.URL); ok && t.origin == s.origin {
			return tab.Who
		}
	}
	return ""
}

// openAlready is the tab that shows an address in one of the browsers among, or any for none:
// the last used of several (tabsByUse).
func openAlready(tabs []browser.ListedTab, address string, among []string) *browser.ListedTab {
	for i, tab := range tabs {
		if sameURL(tab.URL, address) && (len(among) == 0 || slices.Contains(among, tab.Who)) {
			return &tabs[i]
		}
	}
	return nil
}

// sameURL is whether a browser goes to the same page for both addresses: "https://A.com" and
// "https://a.com/" are one, "/list" and "/list/" are two.
func sameURL(a, b string) bool {
	plain := func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil {
			return raw
		}
		u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
		if port := u.Port(); u.Scheme == "https" && port == "443" || u.Scheme == "http" && port == "80" {
			u.Host = strings.TrimSuffix(u.Host, ":"+port)
		}
		if u.Path == "" {
			u.Path = "/"
		}
		return strings.TrimSuffix(u.String(), "#")
	}
	return plain(a) == plain(b)
}

// throughExtension is whether open_url leaves an address to the extension, which opens it
// behind what the user has in front: always when it is there, unless the call names another
// browser, a window of it, or the foreground.
func (e *Engine) throughExtension(a urlArgs) bool {
	if _, ok := siteOf(withScheme(a.URL)); !ok || a.Window != "" || a.Foreground || !e.Browser.Connected() {
		return false
	}
	if strings.TrimSpace(a.App) == "" {
		return true
	}
	app, err := resolveApp(a.App)
	return err == nil && e.Browser.Has(app.PID)
}

// shownWindow is a window browser_show turned to other tabs, with the one the user had it at.
type shownWindow struct {
	pid, id int
	before  int
	tabs    []int
}

var webShown = struct {
	sync.Mutex
	of map[string][]shownWindow // by shownBy
}{of: map[string][]shownWindow{}}

// shownBy is whose the windows turned to other tabs are: those of a program are turned back
// when it ends, the agent's own with its session.
func shownBy(session string, program bool) string { return fmt.Sprint(session, "|", program) }

func noteShown(by string, tab browser.TabNow, pid, before int) {
	webShown.Lock()
	defer webShown.Unlock()
	for i, w := range webShown.of[by] {
		if w.pid == pid && w.id == tab.WindowID {
			webShown.of[by][i].tabs = append(w.tabs, tab.ID)
			return
		}
	}
	webShown.of[by] = append(webShown.of[by], shownWindow{pid, tab.WindowID, before, []int{tab.ID}})
}

type webShowArgs struct {
	TabID flexInt `json:"tab_id"`
	Tab   flexTab `json:"tab"`
}

// webShow turns the tab's window to the tab, so that the tools for apps can work in it. The
// window stays where it is, behind the user's; a window the user is in is left alone. In the
// window a page is whole: one that shows a site the user keeps agents out of stays with the
// page tools, which leave that out.
func (e *Engine) webShow(session string, a webShowArgs) Result {
	at, tab, err := e.webTabFor(session, a.TabID, a.Tab, true)
	if err != nil {
		return e.webFailed(err)
	}
	if err := e.webKept(session, at); err != nil {
		return e.webFailed(err)
	}
	pid := e.Browser.PIDOf(at.TabID)
	notFound := errorResult("the window of tab %d was not found: it may be minimized, or another window of the browser lies in the same place with a tab of the same title. list_windows shows the browser's windows", at.TabID)
	if e.inProgram() {
		notFound = errorResult("the window of tab %d was not found: it may be minimized, or another window of the browser lies in the same place with a tab of the same title. app(...).windows() lists the browser's windows", at.TabID)
	}
	v := tabWindow(at.TabID, pid, tab.Window)
	// Windows in the same place with the same title are told apart once the tab shows, by its
	// own title: two full-screen windows of the user's on another desktop were (2026-12-19).
	if v.win.ID == 0 && (tab.Active || inFront(pid)) {
		return notFound
	}
	if !tab.Active {
		if v.win.ID != 0 && inFront(pid) && frontWindow(pid) == v.win.ID {
			return errorResult("the user is looking at another tab of this window, so it was left as it is. Go on with the page tools, try again when they are elsewhere, or ask them to show tab %d", at.TabID)
		}
		before, err := e.web(session).Show(at)
		if err != nil {
			return e.webFailed(err)
		}
		if before != 0 {
			noteShown(shownBy(session, e.prog != nil), tab, pid, before)
		}
		// What the page loads only once it shows is there now.
		now, shown, err := e.tabAt(session, at.TabID)
		if err == nil {
			err = e.webKept(session, now)
		}
		if err == nil && v.win.ID == 0 {
			if v = tabWindow(at.TabID, pid, shown.Window); v.win.ID == 0 {
				e.unshow(shownBy(session, e.prog != nil), at.TabID)
				return notFound
			}
		}
		if err != nil {
			e.unshow(shownBy(session, e.prog != nil), at.TabID)
			return e.webFailed(err)
		}
	}
	if e.prog != nil {
		e.prog.web.window = v.win.ID
	}
	app := platform.App{PID: pid, Name: "the browser"}
	if found, err := resolveApp(fmt.Sprint(pid)); err == nil {
		app = found
	}
	return Result{Text: fmt.Sprintf("Tab %d shows in window %d of %s, which stays in the background. Work in it with app=\"%d\", window=\"%d\": get_app_state lists its elements, "+
		"then click, type_text, set_value and the rest. The page tools go on working too.", at.TabID, v.win.ID, app.Name, pid, v.win.ID)}
}

// webKept is why a tab is not shown to an agent in its window: its page shows a site the user
// keeps agents out of.
func (e *Engine) webKept(session string, at browser.At) error {
	if len(at.Kept) == 0 {
		return nil
	}
	in, err := e.web(session).KeptInView(at)
	if err == nil && in {
		err = fmt.Errorf("the page has a page embedded in it from a site the user keeps agents out of, and the window would show that too, so tab %d is not worked in there. Go on with the page tools, which leave it out, or leave this part to the user", at.TabID)
	}
	return err
}

// shownKept is webKept for the tabs the session has turned the windows of this app to, if it is
// the browser: a page may load an embedded one long after it was shown.
func (e *Engine) shownKept(session, app string) error {
	webShown.Lock()
	shown := slices.Concat(webShown.of[shownBy(session, false)], webShown.of[shownBy(session, true)])
	webShown.Unlock()
	for _, w := range shown {
		if found, err := resolveApp(fmt.Sprint(w.pid)); app == "" || err != nil || appKey(found) != app {
			continue
		}
		ctx, cancel := context.WithTimeout(e.ctx, 2*time.Second)
		look := e.For(ctx, false)
		for _, id := range w.tabs {
			tab, err := look.Browser.For(ctx, nil, nil).Tab(id)
			if err != nil || !tab.Active {
				continue
			}
			at := browser.At{TabID: id, ExpectOrigin: tab.Origin}
			for _, site := range tab.Frames {
				if e.siteRefused(session, site) {
					at.Kept = append(at.Kept, site)
				}
			}
			if err := look.webKept(session, at); err != nil {
				cancel()
				return err
			}
		}
		cancel()
	}
	return nil
}

// unshow turns windows back to the tabs they showed before browser_show: the one that was
// turned to tab, or all of them for 0. It tells whether there was one. Nobody has to wait for
// the call any more, as at its end.
func (e *Engine) unshow(by string, tab int) bool {
	webShown.Lock()
	var back, keep []shownWindow
	for _, w := range webShown.of[by] {
		switch {
		case tab == 0:
			back = append(back, w)
		case slices.Contains(w.tabs, tab):
			back = append(back, shownWindow{w.pid, w.id, w.before, []int{tab}})
			if w.tabs = slices.DeleteFunc(slices.Clone(w.tabs), func(t int) bool { return t == tab }); len(w.tabs) > 0 {
				keep = append(keep, w)
			}
		default:
			keep = append(keep, w)
		}
	}
	if len(keep) == 0 {
		delete(webShown.of, by)
	} else {
		webShown.of[by] = keep
	}
	webShown.Unlock()
	for _, w := range back {
		_ = e.Browser.For(context.Background(), nil, nil).ShowBack(w.tabs, w.before)
	}
	return len(back) > 0
}
