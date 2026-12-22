package engine

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ucu/internal/browser"
	"ucu/internal/platform"
)

// Browser tools: Chrome tabs through the UCU extension (integrations/chrome).
//
// The user approves sites, not the browser as a whole: a site is a scheme, host and
// port, approved like an app (website.go). Every command checks the site the tab is on
// right now, and the extension refuses when the tab has moved since: the page script
// itself compares its page's site before it reads or acts.
//
// A page embedded from another site is read along with the page around it, unless the user
// keeps agents out of its site; to click or type in it takes the approval of its own site
// (webFrame), so that an approved page cannot have an agent work a site the user never
// agreed to.
//
// What the page tools cannot do can still be done in the browser's window, with the tools
// for apps: browser_show shows a tab there. The checks here are of the page tools alone.

// web is how a call reaches the browser. Right before anything is done there, and while it
// is, the call has to go on still and the user to let agents use the sites it is for: reading
// the page, asking and moving the cursor take time before it.
func (e *Engine) web(session string) browser.Calls { return e.webWatching(session, nil) }

// webWatching is web, with the windows the browser had before an action (stalled).
func (e *Engine) webWatching(session string, before *browserWindows) browser.Calls {
	ready := func(at browser.At) error {
		if err := e.ended(); err != nil {
			return err
		}
		for _, raw := range append([]string{at.ExpectOrigin}, at.Sites...) {
			if s, ok := siteOf(raw); ok && !e.siteAllowed(session, s.origin) {
				return errors.New("the user no longer lets agents use this site")
			}
		}
		return nil
	}
	return e.Browser.For(e.ctx, ready, func(at browser.At, command string, waited time.Duration) error {
		if open := e.stalled(session, at, before); open != nil {
			return open
		}
		return e.unanswered(at, command, waited, before)
	})
}

// webReady applies pausing and the locked screen, which admit only checks for app calls.
func (e *Engine) webReady() error {
	if e.ctl == nil {
		return nil
	}
	return e.ctl.Ready()
}

// webTab readies a command in a tab: agents may act now, the call names a tab, and the
// site the tab is on is approved (tabAt).
func (e *Engine) webTab(session string, id flexInt) (browser.At, browser.TabNow, error) {
	return e.webTabFor(session, id, "", false)
}

func (e *Engine) noteTabRead(session string, id int) {
	if session == "" || id == 0 {
		return
	}
	e.webReadMu.Lock()
	if e.webReadTabs == nil {
		e.webReadTabs = map[string]map[int]bool{}
	}
	if e.webReadTabs[session] == nil {
		e.webReadTabs[session] = map[int]bool{}
	}
	e.webReadTabs[session][id] = true
	e.webReadMu.Unlock()
}

func (e *Engine) sessionReadTab(session string, id int) bool {
	if session == "" || id == 0 {
		return false
	}
	e.webReadMu.Lock()
	ok := e.webReadTabs[session][id]
	e.webReadMu.Unlock()
	return ok
}

func (e *Engine) forgetTabRead(id int) {
	if id == 0 {
		return
	}
	e.webReadMu.Lock()
	for _, tabs := range e.webReadTabs {
		delete(tabs, id)
	}
	e.webReadMu.Unlock()
}

// webTabFor resolves a tab either by numeric tab_id or by title/URL keyword (or "active"),
// checks readiness and site approval, and returns where the command may act.
// When mutating is true, ambiguous name matches refuse and list candidate tab IDs unless
// this session has read exactly one of them.
func (e *Engine) webTabFor(session string, id flexInt, tab flexTab, mutating bool) (browser.At, browser.TabNow, error) {
	if err := e.webReady(); err != nil {
		return browser.At{}, browser.TabNow{}, err
	}
	if id == 0 {
		resolved, err := e.resolveTabName(session, tab, mutating)
		if err != nil {
			return browser.At{}, browser.TabNow{}, err
		}
		id = flexInt(resolved)
	}
	return e.tabAt(session, int(id))
}

func (e *Engine) ambiguousTabsError(session, name string, candidates []browser.ListedTab) error {
	var parts []string
	for _, t := range candidates {
		where := t.URL
		if !e.siteAllowed(session, t.Origin) {
			s, _ := siteOf(t.Origin)
			where = s.name()
		}
		if where != "" {
			parts = append(parts, fmt.Sprintf("tab %d %q (%s)", t.ID, clip(t.Title, 60), where))
		} else {
			parts = append(parts, fmt.Sprintf("tab %d %q", t.ID, clip(t.Title, 60)))
		}
	}
	if e.inProgram() {
		return fmt.Errorf("%d tabs match %q: %s. Pass tab(id) to choose one", len(candidates), name, strings.Join(parts, "; "))
	}
	return fmt.Errorf("%d tabs match %q: %s. Pass tab_id to choose one", len(candidates), name, strings.Join(parts, "; "))
}

// resolveTabName finds a tab id by exact tab id, title/URL substring, or "active"/"current",
// matching the same ordering and privacy boundaries as browser_tabs.
func (e *Engine) resolveTabName(session string, tab flexTab, mutating bool) (int, error) {
	name := strings.TrimSpace(string(tab))
	if name == "" {
		return 0, errors.New("pass tab_id or tab (title/URL keyword or \"active\")")
	}
	tabs, _, err := e.web(session).Tabs(session)
	if err != nil {
		return 0, err
	}
	if id, err := strconv.Atoi(name); err == nil && id > 0 {
		for _, t := range tabs {
			if t.ID == id {
				return id, nil
			}
		}
	}
	sortByUse(tabs)
	active := strings.EqualFold(name, "active") || strings.EqualFold(name, "current")
	if active {
		for _, t := range tabs {
			if t.Focused {
				if t.Origin == "" || e.siteRefused(session, t.Origin) {
					if e.inProgram() {
						return 0, errors.New("the active tab is not on an allowed web page; tabs() lists open tabs")
					}
					return 0, errors.New("the active tab is not on an allowed web page; browser_tabs lists open tabs")
				}
				if _, err := e.approveFound(session, t.Origin); err != nil {
					return 0, err
				}
				return t.ID, nil
			}
		}
		if e.inProgram() {
			return 0, errors.New("no active web tab found; tabs() lists open tabs")
		}
		return 0, errors.New("no active web tab found; browser_tabs lists open tabs")
	}
	locked := func(t browser.ListedTab) bool { return !e.siteAllowed(session, t.Origin) }
	kept := func(t browser.ListedTab) bool { return t.Origin == "" || e.siteRefused(session, t.Origin) }
	needle := plainWords(name)
	matchExact := func(t browser.ListedTab, includeURL bool) bool {
		if plainWords(t.Title) == needle {
			return true
		}
		return includeURL && strings.EqualFold(strings.TrimSpace(t.URL), name)
	}
	match := func(t browser.ListedTab, includeURL bool) bool {
		hay := t.Title + " " + t.Origin
		if includeURL {
			hay += " " + t.URL
		}
		return strings.Contains(plainWords(hay), needle)
	}
	pick := func(candidates []browser.ListedTab) (int, error) {
		if len(candidates) == 1 || !mutating {
			return candidates[0].ID, nil
		}
		var read []browser.ListedTab
		for _, t := range candidates {
			if e.sessionReadTab(session, t.ID) {
				read = append(read, t)
			}
		}
		if len(read) == 1 {
			return read[0].ID, nil
		}
		return 0, e.ambiguousTabsError(session, name, candidates)
	}
	var exact, sub []browser.ListedTab
	for _, t := range tabs {
		if kept(t) || locked(t) {
			continue
		}
		if matchExact(t, true) {
			exact = append(exact, t)
		} else if match(t, true) {
			sub = append(sub, t)
		}
	}
	if len(exact) > 0 {
		return pick(exact)
	}
	if len(sub) > 0 {
		return pick(sub)
	}
	if slices.ContainsFunc(tabs, func(t browser.ListedTab) bool { return locked(t) && !kept(t) }) {
		titles := e.mayReadTitles(session)
		if err := e.ended(); err != nil {
			return 0, err
		}
		if titles {
			var lockedExact, lockedSub []browser.ListedTab
			for _, t := range tabs {
				if kept(t) || !locked(t) {
					continue
				}
				if matchExact(t, false) {
					lockedExact = append(lockedExact, t)
				} else if match(t, false) {
					lockedSub = append(lockedSub, t)
				}
			}
			if len(lockedExact) > 0 {
				return pick(lockedExact)
			}
			if len(lockedSub) > 0 {
				return pick(lockedSub)
			}
		}
	}
	if e.inProgram() {
		return 0, fmt.Errorf("no open tab matches %q; tabs() lists open tabs and openTab(url) opens a URL", name)
	}
	return 0, fmt.Errorf("no open tab matches %q; browser_tabs lists open tabs and browser_open opens a URL", name)
}

// tabAt approves the site a tab is on now, asking the user if they have not decided
// yet, and returns where a command may act (in the tab while it stays on that site)
// with the tab as it is.
func (e *Engine) tabAt(session string, id int) (browser.At, browser.TabNow, error) {
	tab, err := e.web(session).Tab(id)
	if err != nil {
		return browser.At{}, tab, err
	}
	origin, err := e.approveFound(session, tab.Origin)
	if err != nil {
		return browser.At{TabID: id}, tab, err
	}
	at := browser.At{TabID: id, ExpectOrigin: origin}
	for _, site := range tab.Frames {
		if e.siteRefused(session, site) {
			at.Kept = append(at.Kept, site)
		} else {
			at.Frames = append(at.Frames, site)
		}
	}
	if d := e.dialogStillOpen(session, tab); d != nil {
		return at, tab, &dialogError{tab: id, dialog: *d, session: session}
	}
	return at, tab, nil
}

// webFrame is where a command on an element acts: the document it is in. One embedded from
// another site needs that site's approval.
func (e *Engine) webFrame(session string, at browser.At, element int) (browser.At, error) {
	if element < browser.FrameSlot {
		return at, nil
	}
	f, err := e.web(session).Frame(at, element)
	if err != nil {
		return at, err
	}
	for _, site := range f.Chain {
		if site == at.ExpectOrigin {
			continue
		}
		if _, err := e.approveSite(session, site); err != nil {
			why := fmt.Errorf("element %d is in a page embedded in this one from another site: %w", element, err)
			if e.siteRefused(session, site) {
				why = fmt.Errorf("%w. The rest of the page can be used as before", why)
			}
			return at, why
		}
		if !slices.Contains(at.Frames, site) {
			at.Frames = append(at.Frames, site)
		}
	}
	at.DocumentID, at.Sites, at.FrameURLs = f.DocumentID, f.Chain, f.URLs
	return at, nil
}

type webReadArgs struct {
	TabID      flexInt `json:"tab_id"`
	Tab        flexTab `json:"tab"`
	MaxChars   int     `json:"max_chars"`
	Full       bool    `json:"full"`
	Screenshot bool    `json:"screenshot"`
}

func (e *Engine) webRead(session string, a webReadArgs) Result {
	if e.prog != nil {
		e.webSettled(session)
	}
	at, tab, err := e.webTabFor(session, a.TabID, a.Tab, false)
	if err != nil {
		return e.webFailed(err)
	}
	var shot []byte
	if a.Screenshot { // first: a tab moved into a window of its own is laid out anew there
		if shot, err = e.webShot(session, at, tab); err != nil {
			return e.webFailed(fmt.Errorf("no picture was taken: %w", err))
		}
	}
	page, err := e.webPage(session, at, a.MaxChars, false, a.Full)
	if err != nil {
		return e.webFailed(err)
	}
	e.noteTabRead(session, at.TabID)
	r := Result{Text: pageText(at.TabID, page, "")}
	if shot != nil {
		r.Images = [][]byte{e.encodeOutputImage(shot, "", 0)}
	}
	return r
}

type webFindArgs struct {
	TabID flexInt `json:"tab_id"`
	Tab   flexTab `json:"tab"`
	Text  string  `json:"text"`
	Role  string  `json:"role"`
	Limit int     `json:"limit"`
}

// webFind searches a tab's full page (including embedded pages) by text/regex and/or role,
// returning matched lines with element IDs and brief surrounding context.
func (e *Engine) webFind(session string, a webFindArgs) Result {
	if strings.TrimSpace(a.Text) == "" && strings.TrimSpace(a.Role) == "" {
		return errorResult("pass text (substring or /regex/) and/or role to search for")
	}
	if e.prog != nil {
		e.webSettled(session)
	}
	at, _, err := e.webTabFor(session, a.TabID, a.Tab, false)
	if err != nil {
		return e.webFailed(err)
	}
	var found browser.FoundPage
	for try := 1; ; try++ {
		found, err = e.web(session).Find(at, a.Text, a.Role, a.Limit)
		if err == nil {
			err = e.readShut(session, at)
		}
		if browser.Code(err) != browser.OriginChanged {
			break
		}
		if try == 3 {
			return errorResult("the page kept navigating; search again in a moment")
		}
		if at, _, err = e.tabAt(session, at.TabID); err != nil {
			return e.webFailed(err)
		}
	}
	if err != nil {
		return e.webFailed(err)
	}
	e.noteTabRead(session, at.TabID)
	var b strings.Builder
	fmt.Fprintf(&b, "Tab %d: %q — %s\n", at.TabID, clip(found.Title, 80), found.URL)
	if found.Matches == 0 {
		fmt.Fprintf(&b, "No matches in %d page lines.\n", found.TotalLines)
		return Result{Text: b.String()}
	}
	fmt.Fprintf(&b, "Matched %d of %d lines (showing %d; pass [number] as element):\n%s\n", found.Matches, found.TotalLines, found.Shown, found.Text)
	return Result{Text: b.String()}
}

// webAction is what webAct does in a tab, as far as its confirmation and the cursor go.
type webAction int

const (
	actScroll webAction = iota // never confirmed
	actType                    // confirmed on a page that looks like checkout or payment
	actSubmit                  // there too, and in a form whose button is named for something hard to undo
	actClick                   // there too, and on an element named for something hard to undo; the cursor clicks
)

// webStep is one action in a tab: at element, or at the page for 0.
type webStep struct {
	tab, element flexInt
	tabName      flexTab
	kind         webAction
	text         string // for webType, bound into actSubmit risky approval scope
	goes         string // for webNavigate, the address
	// act does it and says what was done. failed tells that the page did not take it, which
	// note then says; the page is read either way.
	act func(browser.Calls, browser.At) (done webDone, err error)
}

type webDone struct {
	browser.Acted
	note    string
	failed  bool
	took    bool       // a field holds what was written into it
	typed   bool       // it was written into a field
	settled bool       // the action already waited for DOM mutations to settle (e.g. scroll)
	in      browser.At // where it was done
}

// webAct does one action in a tab the client may use, then reports what changed, the tabs
// the action opened and the dialog it led to.
func (e *Engine) webAct(session string, s webStep) Result {
	var at browser.At
	var tab browser.TabNow
	var err error
	if e.prog != nil && s.tab != 0 && e.prog.web.reuseTab(e, session, int(s.tab), &at, &tab) {
		if err = e.webReady(); err == nil {
			if d := e.dialogStillOpen(session, tab); d != nil {
				err = &dialogError{tab: int(s.tab), dialog: *d, session: session}
			}
		}
	} else {
		at, tab, err = e.webTabFor(session, s.tab, s.tabName, true)
	}
	if err != nil {
		return e.webFailed(err)
	}
	if at, err = e.webFrame(session, at, int(s.element)); err != nil {
		return e.webFailed(err)
	}
	var agreed webAgreed
	var aimed bool
	var letBe func(pageDialog)
	var done webDone
	for try := 1; ; try++ {
		if s.kind != actScroll {
			detail := ""
			if s.kind == actSubmit {
				detail = textDigest(s.text)
			}
			if agreed, err = e.webConfirm(session, &at, tab, int(s.element), s.kind, detail); err != nil {
				return e.webFailed(err)
			}
		}
		if tab.Active {
			aimed = e.aim(session, at, int(s.element))
		}
		var before *browserWindows
		letBe, before = e.guardBrowser(tab)
		if s.kind != actScroll {
			e.invalidateTab(at.TabID)
		}
		done, err = s.act(e.webWatching(session, before), at)
		if !agreed.again(err, at.Expect, try) {
			break
		}
	}
	done.in = at
	e.begun(err)
	if err != nil {
		if held := e.hold(session, err, at, tab, agreed); held != nil {
			held.step = s
			letBe(held.dialog)
			return e.dialogResult(session, held, "It was begun, and the page")
		}
		if aimed {
			e.cursorFail(session)
		}
		return e.webFailed(err)
	}
	if aimed && s.kind == actClick {
		e.cursorClick(session)
	}
	return e.webAfter(session, at, tab, done, letBe)
}

// webAfter reports an action that went through: what it did, then the page's changes.
func (e *Engine) webAfter(session string, at browser.At, tab browser.TabNow, done webDone, letBe func(pageDialog)) Result {
	dialogDeferred := ""
	if done.DialogPending {
		if !e.flushDialogClose(session, at) && !done.DialogHandledInline {
			showHow := "browser_show"
			if e.inProgram() {
				showHow = "t.window()"
			}
			dialogDeferred = " The dialog closed, but the browser holds back its close event while this tab is hidden, so changes may not be saved yet; do not repeat the action—show this tab (" + showHow + ") if it needs to save right away."
			if e.prog != nil {
				e.prog.tell("%s", strings.TrimSpace(dialogDeferred))
			}
		}
	}
	note := done.note + dialogDeferred + unseenNote(done.Dialogs, tab.Active) + e.newTabsNote(session, done.Opened)
	if p := e.prog; p != nil { // it reads what it wants itself
		p.web.did(done)
		return Result{Text: note, IsError: done.failed}
	}
	// The user may have shut agents out of a site of the page since.
	at, _, err := e.tabAt(session, at.TabID)
	var page browser.Page
	if err == nil {
		page, err = e.webPage(session, at, 0, true, false)
	}
	if err != nil {
		if held := e.hold(session, err, at, tab, webAgreed{}); held != nil {
			letBe(held.dialog)
			return e.dialogResult(session, held, note+"\nThen the page")
		}
		return errorResult("%s\nThe page could not be read after it: %v", note, err)
	}
	return Result{Text: pageText(at.TabID, page, note), IsError: done.failed}
}

// begun notes for a program whether a failed action may have done something.
func (e *Engine) begun(err error) {
	switch browser.Code(err) {
	case "covered", "hidden", "disabled", "not_editable", "no_option", "stale_element", "stopped", browser.Changed, browser.OriginChanged:
		return
	}
	if e.prog != nil {
		e.prog.acted = true
	}
}

// webInstead is said where the page tools come to their end.
const webInstead = " The window is another way: browser_show shows the tab in its window, where click, type_text and the other app tools work, in embedded pages too."

func (e *Engine) webInstead() string {
	if e.inProgram() {
		return " The window is another way: t.window() shows the tab in its window, where click, type and the other app methods work, in embedded pages too."
	}
	return webInstead
}

// webFailed is the result for a page command that failed, with what may help.
func (e *Engine) webFailed(err error) Result {
	var open *dialogError
	if errors.As(err, &open) {
		var held *browser.Held
		if errors.As(err, &held) {
			held.Forget() // it only looked: nothing is lost with its answer
		}
		rememberDialog(open)
		if e.prog != nil && !open.elsewhere {
			e.prog.web.dialog = &open.dialog
		}
		return errorResult("Nothing was done: %s", open.errorFor(e.inProgram()))
	}
	forceFlag := "force=true"
	if e.inProgram() {
		forceFlag = "{force: true}"
	}
	text := err.Error()
	switch browser.Code(err) {
	case "covered":
		text += ". It may be something to close or answer first. If it is not in the way after all, " + forceFlag + " clicks regardless."
	case "hidden", "disabled":
		text += ". Another step may have to come first; read the page again. " + forceFlag + " clicks regardless."
	case "not_editable", "failed", "no_result":
		text += "." + e.webInstead()
	case browser.Changed:
		text += ". Nothing was done; read the page again."
	case "turned":
		text += ". What the press did is not known: look at the page before going on."
	case "timeout":
		text = strings.TrimSuffix(text, ".") + ". Whether the step was done is not known: look at the page before doing it again."
	}
	return errorResult("%s", text)
}

// aim glides the session's cursor to where a command acts in a tab: the element, or the
// middle of the page for 0. It does so only while the tab shows in its window, and
// reports whether it did.
func (e *Engine) aim(session string, at browser.At, element int) bool {
	if !e.cursor {
		return false
	}
	at.Expect = nil
	spot, err := e.web(session).Point(at, element)
	if err != nil || !spot.Visible {
		return false
	}
	v := tabWindow(at.TabID, e.Browser.PIDOf(at.TabID), spot.Window)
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
// browser's own windows: the one covering most of it, and of several that do, as two
// maximized ones, the one titled like the tab it shows. A full-screen window keeps its
// toolbar in a separate, smaller window. win.ID is 0 when none is found, or it cannot be told
// which it is.
func browserWindow(pid int, b browser.Rect) browserView {
	if pid == 0 {
		return browserView{}
	}
	wins, err := platform.Windows(pid)
	if err != nil {
		return browserView{}
	}
	return matchWindow(wins, b)
}

func matchWindow(wins []platform.Window, b browser.Rect) browserView {
	type fit struct {
		browserView
		area float64
	}
	var fits []fit
	best := 0.0
	for _, w := range wins {
		s := platform.BrowserScale(w.ID)
		ow := min((b.X+b.W)*s, w.X+w.W) - max(b.X*s, w.X)
		oh := min((b.Y+b.H)*s, w.Y+w.H) - max(b.Y*s, w.Y)
		if ow > 0 && oh > 0 {
			fits = append(fits, fit{browserView{win: w, ext: b, scale: s}, ow * oh})
			best = max(best, ow*oh)
		}
	}
	fits = slices.DeleteFunc(fits, func(f fit) bool { return f.area < 0.9*best })
	if len(fits) > 1 {
		title := plainWords(b.Title)
		fits = slices.DeleteFunc(fits, func(f fit) bool { return title == "" || !strings.HasPrefix(plainWords(f.win.Title), title) })
	}
	if len(fits) != 1 {
		return browserView{}
	}
	return fits[0].browserView
}

type webClickArgs struct {
	TabID   flexInt  `json:"tab_id"`
	Tab     flexTab  `json:"tab"`
	Element flexInt  `json:"element"`
	Hold    *float64 `json:"hold"`
	Jitter  bool     `json:"jitter"`
	Mode    string   `json:"mode"`
	Force   bool     `json:"force"`
}

// webClickPress is a click as long as a hand's quick one, for a click through the window.
const webClickPress = 0.03

// webSettle returns how long to watch for a navigation to begin after an action, in ms.
func (e *Engine) webSettle(single, program int) int {
	if e.prog != nil {
		return program
	}
	return single
}

func (e *Engine) webClick(session string, a webClickArgs) Result {
	if a.Element == 0 {
		return errorResult("pass element (the number in brackets from the page)")
	}
	holding := a.Hold != nil && *a.Hold > 0
	if holding || a.Mode != "" && a.Mode != "page" {
		tabID := a.TabID
		if tabID == 0 {
			id, err := e.resolveTabName(session, a.Tab, true)
			if err != nil {
				return e.webFailed(err)
			}
			tabID = flexInt(id)
		}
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
		return e.webPressIn(session, tabID, webPress{from: int(a.Element), opts: o, mode: mode, verb: verb, reach: !a.Force})
	}
	return e.webAct(session, webStep{tab: a.TabID, tabName: a.Tab, element: a.Element, kind: actClick, act: func(web browser.Calls, at browser.At) (webDone, error) {
		done, err := web.Click(at, int(a.Element), a.Force, e.webSettle(60, 40), e.tabGroup(session))
		return webDone{Acted: done, note: fmt.Sprintf("Clicked element %d.", a.Element)}, err
	}})
}

type webTypeArgs struct {
	TabID   flexInt `json:"tab_id"`
	Tab     flexTab `json:"tab"`
	Element flexInt `json:"element"`
	Text    string  `json:"text"`
	Submit  bool    `json:"submit"`
}

func (e *Engine) webType(session string, a webTypeArgs) Result {
	if a.Element == 0 {
		return errorResult("pass element (the number in brackets from the page)")
	}
	kind := actType
	if a.Submit {
		kind = actSubmit
	}
	return e.webAct(session, webStep{tab: a.TabID, tabName: a.Tab, element: a.Element, kind: kind, text: a.Text, act: func(web browser.Calls, at browser.At) (webDone, error) {
		settle := e.webSettle(15, 15)
		if a.Submit {
			settle = e.webSettle(120, 80)
		}
		r, err := web.Type(at, int(a.Element), a.Text, a.Submit, settle, e.tabGroup(session))
		return e.typed(int(a.Element), r, a.Submit), err
	}})
}

// typed is what writing into a field came to: it took when the field holds the text and, if
// Return was to be pressed after, that was.
func (e *Engine) typed(element int, r browser.Typed, submit bool) webDone {
	note, failed := e.typedNote(element, r, submit)
	return webDone{Acted: r.Acted, note: note, failed: failed, took: r.Same && !r.Replaced && (r.Submitted || !submit), typed: true}
}

// typedNote says what a field read back as. It failed when the page left it as it was, or did
// not get the Return it was to get.
func (e *Engine) typedNote(element int, r browser.Typed, submit bool) (note string, failed bool) {
	switch {
	case r.Replaced:
		note, failed = fmt.Sprintf("The page put another field in place of element %d once it was written to: what that holds is not known. Read the page.", element), true
	case r.Kind == "password" && r.Same:
		note = fmt.Sprintf("Filled the password field %d; what it holds is never returned.", element)
	case r.Kind == "password":
		note = fmt.Sprintf("The password field %d does not hold what was typed: the page changed it.", element)
	case r.Same:
		note = fmt.Sprintf("Set element %d; it holds %q.", element, clip(r.Holds, 80))
	case r.Holds == r.Was || r.Holds == "":
		note, failed = fmt.Sprintf("The page did not take it: element %d holds %q.", element, clip(r.Holds, 80)), true
		if form := valueForms[r.Kind]; form != "" {
			note += " Such a field takes " + form + "."
		} else {
			note += e.webInstead()
		}
	default:
		note = fmt.Sprintf("Element %d now reads %q, not exactly what was written; the page may write it its own way.", element, clip(r.Holds, 80))
	}
	switch {
	case submit && r.Unsent != "":
		note, failed = note+" The form was not sent: "+clip(r.Unsent, 300)+".", true
	case submit && !r.Submitted:
		note, failed = note+" Return was not pressed.", true
	}
	return note, failed
}

// valueForms are how the fields that take only one form want their values.
var valueForms = map[string]string{"date": "a date as 2026-12-31", "time": "a time as 18:30", "datetime-local": "2026-12-31T18:30",
	"month": "a month as 2026-12", "week": "a week as 2026-W52", "color": "a color as #3366ff", "number": "a number, with a point for decimals"}

type webScrollArgs struct {
	TabID     flexInt `json:"tab_id"`
	Tab       flexTab `json:"tab"`
	Element   flexInt `json:"element"`
	Direction string  `json:"direction"`
	Pages     float64 `json:"pages"`
}

func (e *Engine) webScroll(session string, a webScrollArgs) Result {
	direction := strings.ToLower(strings.TrimSpace(a.Direction))
	switch direction {
	case "":
		direction = "down"
	case "up", "down", "left", "right":
	default:
		return errorResult("direction must be up, down, left or right")
	}
	pages := a.Pages
	if pages <= 0 {
		pages = 1
	}
	return e.webAct(session, webStep{tab: a.TabID, tabName: a.Tab, element: a.Element, kind: actScroll, act: func(web browser.Calls, at browser.At) (webDone, error) {
		r, err := web.Scroll(at, int(a.Element), direction, pages, e.webSettle(120, 60))
		if err == nil && e.prog != nil {
			e.prog.web.scrolled = &r
		}
		return webDone{note: scrolledNote(r, direction, pages), settled: !r.Incomplete}, err
	}})
}

func scrolledNote(r browser.Scrolled, direction string, pages float64) string {
	what := "the page"
	if r.Region {
		what = "the region, which scrolls by itself,"
	}
	var more []string
	for _, way := range []struct {
		is   bool
		name string
	}{{r.Up, "above"}, {r.Down, "below"}, {r.Left, "to the left"}, {r.Right, "to the right"}} {
		if way.is {
			more = append(more, way.name)
		}
	}
	left := " There is nothing more to scroll to."
	if len(more) > 0 {
		left = " There is more " + strings.Join(more, " and ") + "."
	}
	if r.Incomplete {
		left += " The list still appears to be loading at the end; results may be incomplete."
	}
	if r.Hidden && !r.Down && (direction == "down") {
		left += " If the page loads more as one scrolls, it may do so only while the tab shows: browser_show."
	}
	if !r.Moved {
		return fmt.Sprintf("Nothing moved: %s is at its end (%s).", strings.TrimSuffix(what, ","), direction) + left
	}
	return fmt.Sprintf("Scrolled %s %s by %g screen(s).", what, direction, pages) + left
}

type webNavigateArgs struct {
	TabID flexInt `json:"tab_id"`
	Tab   flexTab `json:"tab"`
	URL   string  `json:"url"`
}

// webNavigate sends a tab to another address. Both the site it is on and the one it goes
// to need approval. A blank or new tab shows nothing and needs none; the browser's own
// pages and local files are not navigated away from.
func (e *Engine) webNavigate(session string, a webNavigateArgs) Result {
	if _, ok := siteOf(a.URL); !ok {
		return errorResult("url must be a full http or https address")
	}
	at, tab, err := e.webTabFor(session, a.TabID, a.Tab, true)
	if errors.Is(err, errNoSite) {
		if !emptyTab(tab.URL) {
			return errorResult("tab %d is not on a web page; only web pages and new tabs can be navigated", at.TabID)
		}
		err = nil
	}
	if err != nil {
		return e.webFailed(err)
	}
	target, err := e.approveSite(session, a.URL)
	if err != nil {
		return errorResult("%v", err)
	}
	at.Sites = []string{target}
	e.invalidateTab(at.TabID)
	letBe, before := e.guardBrowser(tab)
	went, err := e.webWatching(session, before).Navigate(at, a.URL)
	var page browser.Page
	note := "Navigated."
	if err == nil && went.Went && went.Loading {
		// The address answered and its page shows; what keeps it loading is the rest of it.
		note = "Navigated. The page is there, though it still loads images or scripts after 10 s: what it shows can be read and used now."
	}
	if err == nil {
		if why := notThere(went, tab.URL, a.URL); why != "" {
			if e.prog != nil {
				e.prog.acted = true
				e.prog.web.did(webDone{})
			}
			return errorResult("%s", why)
		}
		if e.prog != nil {
			e.prog.web.did(webDone{})
			if went.Went && went.Loading {
				e.prog.tell("%s", note)
			}
			return Result{Text: note}
		}
		if at, _, err = e.tabAt(session, at.TabID); err == nil { // it may have led elsewhere, and embeds other pages
			page, err = e.webPage(session, at, 0, false, false)
		}
	}
	if err != nil {
		if held := e.hold(session, err, at, tab, webAgreed{}); held != nil {
			held.step.goes = a.URL
			letBe(held.dialog)
			return e.dialogResult(session, held, "The page")
		}
		return e.webFailed(err)
	}
	return Result{Text: pageText(at.TabID, page, note)}
}

// notThere is why a tab that was sent from one address to another does not show that, "" when
// it does.
func notThere(went browser.Went, from, to string) string {
	const still = "The tab still shows the page it showed before"
	switch {
	case went.Failed != "" && went.Failed != "net::ERR_ABORTED":
		return "The address could not be opened: " + went.Failed + "."
	case went.Went || went.URL == "" || went.URL != from || sameURL(from, to):
		return ""
	case went.Loading:
		return still + ", as the address is slow to answer. Read the tab again in a moment."
	case went.Failed != "":
		return still + ": the address is a download, which the browser has taken, or has no page to show."
	}
	return still + ": the address did not open."
}

type webCloseArgs struct {
	TabID flexInt `json:"tab_id"`
	Tab   flexTab `json:"tab"`
}

func (e *Engine) webClose(session string, a webCloseArgs) Result {
	at, tab, err := e.webTabFor(session, a.TabID, a.Tab, true)
	if err != nil {
		return e.webFailed(err)
	}
	e.unshow(shownBy(session, false), at.TabID)
	e.unshow(shownBy(session, true), at.TabID)
	e.invalidateTab(at.TabID)
	letBe, before := e.guardBrowser(tab)
	if err := e.webWatching(session, before).Close(at); err != nil {
		if held := e.hold(session, err, at, tab, webAgreed{}); held != nil {
			letBe(held.dialog)
			return e.dialogResult(session, held, "The page")
		}
		return e.webFailed(err)
	}
	e.forgetTabRead(at.TabID)
	return Result{Text: fmt.Sprintf("Closed tab %d.", at.TabID)}
}
