package engine

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"ucu/internal/browser"
	"ucu/internal/platform"
)

// Browser tools: Chrome tabs through the UCU extension (integrations/chrome).
//
// The user approves sites, not the browser as a whole: a site is a scheme, host and
// port, approved like an app (website.go). Every command checks the site the tab is on
// right now, and the extension refuses when the tab has moved since: the page script
// itself compares its page's site before it reads or acts. Tabs of sites without an
// approval are not listed.

// webReady applies pausing and the locked screen, which admit only checks for app calls.
func (e *Engine) webReady() error {
	if e.ctl == nil {
		return nil
	}
	return e.ctl.Ready()
}

// webTab readies a command in a tab: agents may act now, the call names a tab, and the
// site the tab is on is approved (tabAt).
func (e *Engine) webTab(session string, id flexInt) (browser.At, browser.Tab, error) {
	if err := e.webReady(); err != nil {
		return browser.At{}, browser.Tab{}, err
	}
	if id == 0 {
		return browser.At{}, browser.Tab{}, errors.New("pass tab_id (from browser_tabs or browser_open)")
	}
	return e.tabAt(session, int(id))
}

// tabAt approves the site a tab is on now, asking the user if they have not decided
// yet, and returns where a command may act (in the tab while it stays on that site)
// with the tab as it is.
func (e *Engine) tabAt(session string, id int) (browser.At, browser.Tab, error) {
	tab, err := e.Browser.Tab(id)
	if err != nil {
		return browser.At{}, tab, err
	}
	origin, err := e.approveSite(session, tab.Origin)
	return browser.At{TabID: id, ExpectOrigin: origin}, tab, err
}

type webTabsArgs struct {
	Site   string `json:"site"`
	Active bool   `json:"active"`
}

// webTabs lists the tabs of sites this client may use. site or active asks the user for
// one more site first: the one named, or the one the user is looking at.
func (e *Engine) webTabs(session string, a webTabsArgs) Result {
	if err := e.webReady(); err != nil {
		return errorResult("%v", err)
	}
	tabs, err := e.Browser.Tabs(session, knownGroup(session))
	if err != nil {
		return errorResult("%v", err)
	}

	wanted := map[string]bool{}
	missing := ""
	if host := hostOfFilter(a.Site); host != "" {
		for _, tab := range tabs {
			if s, ok := siteOf(tab.Origin); ok && s.host == host {
				wanted[s.origin] = true
			}
		}
		if len(wanted) == 0 {
			missing = host
		}
	}
	if a.Active {
		for _, tab := range tabs {
			if tab.Focused && tab.Origin != "" {
				wanted[tab.Origin] = true
			}
		}
	}
	origins := make([]string, 0, len(wanted))
	for origin := range wanted {
		origins = append(origins, origin)
	}
	sort.Strings(origins)
	for _, origin := range origins {
		if _, err := e.approveSite(session, origin); err != nil {
			return errorResult("%v", err)
		}
	}

	var b strings.Builder
	shown := 0
	for _, tab := range tabs {
		if tab.Origin == "" || !e.siteAllowed(session, tab.Origin) {
			continue
		}
		shown++
		var marks []string
		if tab.OwnGroup {
			marks = append(marks, "opened by you, in your tab group")
		} else if tab.Group != "" {
			marks = append(marks, fmt.Sprintf("in the tab group %q", clip(tab.Group, 40)))
		}
		if tab.Focused {
			marks = append(marks, "the tab the user is looking at")
		}
		mark := ""
		if len(marks) > 0 {
			mark = " (" + strings.Join(marks, "; ") + ")"
		}
		fmt.Fprintf(&b, "tab %d: %q — %s%s\n", tab.ID, clip(tab.Title, 80), tab.URL, mark)
	}
	if shown == 0 {
		b.WriteString("No tabs on sites this client may use.\n")
	}
	if missing != "" {
		fmt.Fprintf(&b, "No tab is open on %s; browser_open opens one.\n", missing)
	}
	if hidden := len(tabs) - shown; hidden > 0 {
		fmt.Fprintf(&b, "%d more tab(s) are on sites not approved for this client. To use one, name its site (site=\"example.com\") "+
			"or pass active=true for the tab the user is looking at; the user is asked.\n", hidden)
	}
	return Result{Text: b.String()}
}

type webOpenArgs struct {
	URL string `json:"url"`
}

func (e *Engine) webOpen(session string, a webOpenArgs) Result {
	if err := e.webReady(); err != nil {
		return errorResult("%v", err)
	}
	if _, ok := siteOf(a.URL); !ok {
		return errorResult("url must be a full http or https address")
	}
	if _, err := e.approveSite(session, a.URL); err != nil {
		return errorResult("%v", err)
	}
	opened, err := e.Browser.Open(a.URL, e.tabGroup(session))
	if err != nil {
		return errorResult("%v", err)
	}
	note := "Opened in a background tab" + keepTab(session, opened) + "."
	at, _, err := e.tabAt(session, opened.ID)
	if err != nil {
		return errorResult("%v", err)
	}
	page, err := e.webPage(session, at, 0, false)
	if err != nil {
		return errorResult("%v", err)
	}
	return Result{Text: pageText(at.TabID, page, note)}
}

type webReadArgs struct {
	TabID    flexInt `json:"tab_id"`
	MaxChars int     `json:"max_chars"`
}

func (e *Engine) webRead(session string, a webReadArgs) Result {
	at, _, err := e.webTab(session, a.TabID)
	if err != nil {
		return errorResult("%v", err)
	}
	page, err := e.webPage(session, at, a.MaxChars, false)
	if err != nil {
		return errorResult("%v", err)
	}
	return Result{Text: pageText(at.TabID, page, "")}
}

// webAction is what webAct does in a tab, as far as its confirmation and the cursor go.
type webAction int

const (
	actScroll webAction = iota // never confirmed
	actType                    // confirmed on a page that looks like checkout or payment
	actClick                   // there too, and on an element named for something hard to undo; the cursor clicks
)

// webAct does one action in a tab the client may use, at an element (0 for the page),
// then reports what changed and the tabs the action opened.
func (e *Engine) webAct(session string, tab, element flexInt, kind webAction, note string, act func(browser.At) ([]browser.Opened, error)) Result {
	at, info, err := e.webTab(session, tab)
	if err != nil {
		return errorResult("%v", err)
	}
	if kind != actScroll {
		if err := e.webConfirm(session, at, info.URL, int(element), kind == actClick); err != nil {
			return errorResult("%v", err)
		}
	}
	aimed := e.aim(session, at, int(element))
	opened, err := act(at)
	if err != nil {
		if aimed {
			e.cursorFail(session)
		}
		return errorResult("%v", err)
	}
	if aimed && kind == actClick {
		e.cursorClick(session)
	}
	page, err := e.webPage(session, at, 0, true)
	if err != nil {
		return errorResult("%v", err)
	}
	return Result{Text: pageText(at.TabID, page, note+newTabsNote(session, opened))}
}

// aim glides the session's cursor to where a command acts in a tab: the element, or the
// middle of the page for 0. It does so only while the tab shows in its window, and
// reports whether it did.
func (e *Engine) aim(session string, at browser.At, element int) bool {
	if !e.cursor {
		return false
	}
	spot, err := e.Browser.Point(at, element)
	if err != nil || !spot.Visible {
		return false
	}
	v := browserWindow(e.Browser.PID(), spot.Window)
	if v.win.ID == 0 {
		return false
	}
	x, y := v.toScreen(spot.X, spot.Y)
	e.moveCursor(session, x, y, v.win.ID)
	return true
}

// browserView is a window of the browser as the extension describes it (ext, in the
// browser's coordinates) and as the screen has it (win).
type browserView struct {
	win   platform.Window
	ext   browser.Rect
	scale float64
}

// toScreen maps a point of the browser's coordinates onto the screen. On Windows those
// coordinates are the monitor's pixels over its scale, and the extension's frame includes
// the window's invisible borders: the page is placed from the left and bottom edges of the
// visible frame, which it touches. On macOS both frames are the same, in points.
func (v browserView) toScreen(x, y float64) (float64, float64) {
	return v.win.X + (x-v.ext.X)*v.scale, v.win.Y + v.win.H - (v.ext.Y+v.ext.H-y)*v.scale
}

// browserWindow finds the window the extension describes by its frame among the
// browser's own windows: the one covering most of it. A full-screen window keeps its
// toolbar in a separate, smaller window. win.ID is 0 when none is found.
func browserWindow(pid int, b browser.Rect) browserView {
	if pid == 0 {
		return browserView{}
	}
	wins, err := platform.Windows(pid)
	if err != nil {
		return browserView{}
	}
	var best browserView
	bestArea := 0.0
	for _, w := range wins {
		s := platform.BrowserScale(w.ID)
		ow := min((b.X+b.W)*s, w.X+w.W) - max(b.X*s, w.X)
		oh := min((b.Y+b.H)*s, w.Y+w.H) - max(b.Y*s, w.Y)
		if ow > 0 && oh > 0 && ow*oh > bestArea {
			best, bestArea = browserView{win: w, ext: b, scale: s}, ow*oh
		}
	}
	return best
}

type webClickArgs struct {
	TabID   flexInt  `json:"tab_id"`
	Element flexInt  `json:"element"`
	Hold    *float64 `json:"hold"`
	Jitter  bool     `json:"jitter"`
	Mode    string   `json:"mode"`
}

// webClickPress is a click as long as a hand's quick one, for a click through the window.
const webClickPress = 0.03

func (e *Engine) webClick(session string, a webClickArgs) Result {
	if a.Element == 0 {
		return errorResult("pass element (the number in brackets from the page)")
	}
	holding := a.Hold != nil && *a.Hold > 0
	if holding || a.Mode != "" && a.Mode != "page" {
		hold := webClickPress
		verb := fmt.Sprintf("Clicked element %d", a.Element)
		if holding {
			hold = *a.Hold
			verb = fmt.Sprintf("Held element %d down for %g s", a.Element, hold)
		}
		o, mode, err := webPressArgs{Hold: &hold, Jitter: a.Jitter, Mode: a.Mode}.press()
		if err != nil {
			return errorResult("%v", err)
		}
		return e.webPressIn(session, a.TabID, webPress{from: int(a.Element), opts: o, mode: mode, verb: verb})
	}
	return e.webAct(session, a.TabID, a.Element, actClick, fmt.Sprintf("Clicked element %d.", a.Element),
		func(at browser.At) ([]browser.Opened, error) {
			return e.Browser.Click(at, int(a.Element), e.tabGroup(session))
		})
}

type webTypeArgs struct {
	TabID   flexInt `json:"tab_id"`
	Element flexInt `json:"element"`
	Text    string  `json:"text"`
	Submit  bool    `json:"submit"`
}

func (e *Engine) webType(session string, a webTypeArgs) Result {
	if a.Element == 0 {
		return errorResult("pass element (the number in brackets from the page)")
	}
	return e.webAct(session, a.TabID, a.Element, actType, fmt.Sprintf("Set element %d to %d character(s).", a.Element, len([]rune(a.Text))),
		func(at browser.At) ([]browser.Opened, error) {
			return e.Browser.Type(at, int(a.Element), a.Text, a.Submit, e.tabGroup(session))
		})
}

type webScrollArgs struct {
	TabID     flexInt `json:"tab_id"`
	Direction string  `json:"direction"`
	Pages     float64 `json:"pages"`
}

func (e *Engine) webScroll(session string, a webScrollArgs) Result {
	direction := "down"
	if strings.EqualFold(a.Direction, "up") {
		direction = "up"
	}
	pages := a.Pages
	if pages <= 0 {
		pages = 1
	}
	return e.webAct(session, a.TabID, 0, actScroll, fmt.Sprintf("Scrolled %s by %g screen(s).", direction, pages),
		func(at browser.At) ([]browser.Opened, error) { return nil, e.Browser.Scroll(at, direction, pages) })
}

type webNavigateArgs struct {
	TabID flexInt `json:"tab_id"`
	URL   string  `json:"url"`
}

// webNavigate sends a tab to another address. Both the site it is on and the one it goes
// to need approval. A blank or new tab shows nothing and needs none; the browser's own
// pages and local files are not navigated away from.
func (e *Engine) webNavigate(session string, a webNavigateArgs) Result {
	if _, ok := siteOf(a.URL); !ok {
		return errorResult("url must be a full http or https address")
	}
	at, tab, err := e.webTab(session, a.TabID)
	if errors.Is(err, errNoSite) {
		if tab.URL != "about:blank" && tab.URL != "chrome://newtab/" {
			return errorResult("tab %d is not on a web page; only web pages and new tabs can be navigated", at.TabID)
		}
		err = nil
	}
	if err != nil {
		return errorResult("%v", err)
	}
	target, err := e.approveSite(session, a.URL)
	if err != nil {
		return errorResult("%v", err)
	}
	if err := e.Browser.Navigate(at, a.URL); err != nil {
		return errorResult("%v", err)
	}
	page, err := e.webPage(session, browser.At{TabID: at.TabID, ExpectOrigin: target}, 0, false)
	if err != nil {
		return errorResult("%v", err)
	}
	return Result{Text: pageText(at.TabID, page, "Navigated.")}
}

type webCloseArgs struct {
	TabID flexInt `json:"tab_id"`
}

func (e *Engine) webClose(session string, a webCloseArgs) Result {
	at, _, err := e.webTab(session, a.TabID)
	if err != nil {
		return errorResult("%v", err)
	}
	if err := e.Browser.Close(at); err != nil {
		return errorResult("%v", err)
	}
	return Result{Text: fmt.Sprintf("Closed tab %d.", at.TabID)}
}
