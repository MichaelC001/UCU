package engine

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"ucu/internal/browser"
	"ucu/internal/platform"
)

// Presses in web pages that last or move: browser_drag, and browser_click with hold or a
// mode. By default the extension makes the events in the page, with the tab anywhere; a
// page that wants real input (isTrusted) is given it through the browser's window instead.

// webMode is how a press reaches a page.
type webMode int

const (
	modePage       webMode = iota // events made in the page by the extension: the tab may be in the background
	modeWindow                    // events routed to the browser window from the background: trusted, the user's pointer untouched
	modeForeground                // the real pointer, the browser brought forward for the moment
)

func parseWebMode(s string) (webMode, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "page":
		return modePage, nil
	case "window":
		return modeWindow, nil
	case "foreground":
		return modeForeground, nil
	}
	return 0, errors.New("mode must be page, window or foreground")
}

type webPressArgs struct {
	Hold   *float64 `json:"hold"`
	Path   string   `json:"path"`
	Jitter bool     `json:"jitter"`
	Mode   string   `json:"mode"`
}

// webPress is one press in a tab: from element from to element to, or to from moved by
// dx, dy CSS pixels (a hold when it does not move).
type webPress struct {
	from, to int
	dx, dy   float64
	opts     pathOpts
	mode     webMode
	reach    bool   // only when nothing lies over it
	verb     string // what the result says was done, e.g. "Dragged element 4 to element 9"
}

// webUnchanged is the advice when a press left the page's text as it was. A card dragged by
// events sent to the window was not dropped, two times of two, and a long press there did
// nothing, with no word of either (Edge on Windows, 2026-12-12).
// What a press sent may show nowhere at once: a message sent on a site reached it, the page
// told nothing, and the agent pressed again two other ways (2026-12-19).
var webUnchanged = map[webMode]string{
	modePage: "What it sent may have gone all the same (a message, a form): check that before pressing again. " +
		"If the page should have reacted (a canvas, a slider, a check that the input is real), " +
		"retry with mode=window (real events sent to the browser window from the background; the tab is shown for a moment) " +
		"or mode=foreground (the real pointer: waits for the user to pause and brings the browser forward for the moment).",
	modeWindow: "The page shows no change, so it has probably not taken this, unless what it sent shows nowhere: check before pressing again. Drag and drop (cards, rows to sort) does not work " +
		"this way: leave out mode for it. For a long press, hold longer. Otherwise retry with mode=foreground " +
		"(the real pointer: waits for the user to pause and brings the browser forward for the moment).",
	modeForeground: "The page shows no change. Look at it before trying again: what it did may show in no text.",
}

func (e *Engine) webPressIn(session string, id flexInt, w webPress) Result {
	at, tab, err := e.webTab(session, id)
	if err != nil {
		return e.webFailed(err)
	}
	if at, err = e.webFrame(session, at, w.from); err != nil {
		return e.webFailed(err)
	}
	if w.to != 0 && w.to/browser.FrameSlot != w.from/browser.FrameSlot {
		return errorResult("elements %d and %d are in different embedded pages, which the page tools cannot drag between.%s", w.from, w.to, e.webInstead())
	}
	var agreed webAgreed
	var letBe func(pageDialog)
	var method string
	var pressed browser.Pressed
	hidden := false
	for try := 1; ; try++ {
		detail := fmt.Sprintf("press:%d:%g:%g:%g", w.to, w.dx, w.dy, w.opts.hold)
		if w.moves() {
			agreed, err = e.webConfirmDrag(session, &at, tab, w.from, w.to, detail)
		} else {
			agreed, err = e.webConfirm(session, &at, tab, w.from, actClick, detail)
		}
		if err != nil {
			return e.webFailed(err)
		}
		var before *browserWindows
		letBe, before = e.guardBrowser(tab)
		web := e.webWatching(session, before)
		started := false
		if w.mode == modePage {
			pressed, hidden, err = e.webPressPage(web, session, at, tab, w, &agreed)
			method = "events made in the page"
		} else {
			method, started, err = e.webPressWindow(web, session, at, tab, w, &agreed)
		}
		if started || !agreed.again(err, at.Expect, try) {
			break
		}
	}
	e.begun(err)
	if err != nil {
		if held := e.hold(session, err, at, tab, agreed); held != nil {
			letBe(held.dialog)
			return e.dialogResult(session, held, "It was begun, and the page")
		}
		e.cursorFail(session)
		return e.webFailed(err)
	}
	note := fmt.Sprintf("%s via %s.", w.verb, method)
	done := webDone{Acted: pressed.Acted, in: at}
	switch {
	case pressed.DragAndDrop && pressed.Dropped:
		note += " The page took it as a drag and drop, and a drop target accepted it."
	case pressed.DragAndDrop:
		note += " The page took it as a drag and drop; no drop target accepted it where it ended."
		done.failed = !pressed.Changed
	}
	if hidden && w.opts.hold > 0.1 {
		note += " The tab is not showing, and the browser runs a hidden page's timers at most once a second: a long press there may need a second more."
	}
	done.note = note
	r := e.webAfter(session, at, tab, done, letBe)
	if !pressed.Dropped && !r.IsError && strings.Contains(r.Text, pageUnchanged) {
		r.Text += webUnchanged[w.mode] + "\n"
	}
	return r
}

// path lays the press out in the page's viewport.
func (w webPress) path(s browser.Spots) press {
	return makePress(s.From.X, s.From.Y, s.To.X, s.To.Y, w.opts, bounds{0, 0, s.Width, s.Height}, newRand())
}

// onScreen is a press in page points moved onto the screen.
func onScreen(p press, s browser.Spots, v browserView) press {
	pts := make([]platform.PathPoint, len(p.pts))
	for i, q := range p.pts {
		x, y := v.toScreen(s.Origin.X+q.X*s.Zoom*s.Scale.X, s.Origin.Y+q.Y*s.Zoom*s.Scale.Y)
		pts[i] = platform.PathPoint{X: x, Y: y, At: q.At}
	}
	return press{pts: pts, up: p.up}
}

// webPressPage has the extension make the press in the page; hidden is whether the tab was
// not showing.
func (e *Engine) webPressPage(web browser.Calls, session string, at browser.At, tab browser.TabNow, w webPress, agreed *webAgreed) (pressed browser.Pressed, hidden bool, err error) {
	spots, err := web.Spots(at, w.from, w.to, w.dx, w.dy, w.reach, false)
	if err != nil {
		return browser.Pressed{}, false, err
	}
	if w.moves() && needsDropConfirm(w, at.ExpectTo, spots.Drop) {
		dropAgreed, err := e.webConfirmDrop(session, at, tab, spots.Drop, fmt.Sprintf("drop:%d:%d:%g:%g", w.from, w.to, w.dx, w.dy))
		*agreed = mergeAgreed(*agreed, dropAgreed)
		if err != nil {
			return browser.Pressed{}, false, err
		}
	}
	e.invalidateTab(at.TabID)
	p := w.path(spots)
	// The cursor shows the press where the user can see the page.
	if v := tabWindow(at.TabID, e.Browser.PIDOf(at.TabID), spots.Window); spots.Visible && v.win.ID != 0 && e.cursor {
		shown := onScreen(p, spots, v)
		x, y := shown.start()
		e.moveCursor(session, x, y, v.win.ID)
		e.cursorPress(session, shown)
	}
	path := make([]browser.PagePoint, len(p.pts))
	for i, q := range p.pts {
		path[i] = browser.PagePoint{X: q.X, Y: q.Y, At: q.At}
	}
	var end *browser.DragEnd
	if w.to != 0 || (w.moves() && spots.Drop != nil) {
		end = &browser.DragEnd{Expect: at.ExpectTo, Drop: spots.Drop}
		if w.to != 0 {
			end.To = w.to
			if spots.ToMid != nil {
				end.X, end.Y = spots.ToMid.X, spots.ToMid.Y
			} else {
				end.X, end.Y = spots.To.X-w.dx, spots.To.Y-w.dy
			}
		}
	}
	pressed, err = web.Press(at, w.from, path, p.up, w.reach, end, e.tabGroup(session))
	return pressed, !spots.Visible, err
}

func needsDropConfirm(w webPress, expectTo, drop *browser.Subject) bool {
	if drop == nil {
		return false
	}
	if w.to == 0 || w.dx != 0 || w.dy != 0 || expectTo == nil {
		return true
	}
	if drop.Name != expectTo.Name || drop.URL != expectTo.URL || drop.To != expectTo.To {
		return true
	}
	return expectTo.About != nil && !sameOptString(drop.About, expectTo.About)
}

func sameOptString(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func sameDrop(a, b *browser.Subject) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Name == b.Name && a.Kind == b.Kind && a.URL == b.URL &&
		a.To == b.To && a.Submit == b.Submit && a.SubmitTo == b.SubmitTo &&
		a.DropID == b.DropID && sameOptString(a.About, b.About)
}

// webPressWindow presses through the browser's window: a session's own tab is staged in a
// window of its own for mode=window so the user's window is left alone (and works even when
// every screen shows a full-screen app); otherwise the tab is shown for the press and the
// one its window showed is put back after. What gets the press is whatever is under the
// point then, so it is looked at again right before: that the window still shows the tab,
// the element is what the user was asked about, where it was, and nothing lies over it.
var (
	findBrowserWindow = browserWindow
	findBrowserApps   = platform.Apps
)

func (e *Engine) webPressWindow(web browser.Calls, session string, at browser.At, tab browser.TabNow, w webPress, agreed *webAgreed) (string, bool, error) {
	var before int
	if w.mode == modeWindow && openedBy(session, at.TabID) {
		if _, _, err := e.stageTab(session, at); err != nil {
			return "", false, err
		}
	} else {
		var err error
		before, err = web.Show(at)
		if err != nil {
			return "", false, err
		}
	}
	skipShowBack := false
	defer func() {
		if before != 0 && !skipShowBack {
			_ = e.Browser.For(context.Background(), nil, nil).ShowBack([]int{at.TabID}, before)
		}
	}()
	pid := e.Browser.PIDOf(at.TabID)
	look := func() (browser.Spots, browserView, error) {
		spots, err := web.Spots(at, w.from, w.to, w.dx, w.dy, w.reach || w.moves(), true)
		if err != nil {
			return spots, browserView{}, err
		}
		if !spots.Visible {
			return spots, browserView{}, errors.New("the tab does not show in its window, so nothing was pressed")
		}
		if spots.Scale.X <= 0 || spots.Scale.Y <= 0 {
			return spots, browserView{}, errors.New("reload the UCU extension on the browser’s extensions page before using window coordinates")
		}
		return spots, tabWindow(at.TabID, pid, spots.Window), nil
	}
	_, v, err := look()
	if err != nil {
		return "", false, err
	}
	t, err := browserTarget(pid, v)
	if err != nil {
		return "", false, err
	}
	if err := t.yield(nil); err != nil {
		return "", false, err
	}
	a := appArgs{Foreground: w.mode == modeForeground}
	beside, err := e.takeFront(t, &a, focusNeed{what: "A press through the window"})
	if err != nil {
		return "", false, err
	}
	spots, v, err := look() // the user may have taken their time
	if err != nil {
		return "", false, err
	}
	if w.moves() && needsDropConfirm(w, at.ExpectTo, spots.Drop) {
		dropAgreed, err := e.webConfirmDrop(session, at, tab, spots.Drop, fmt.Sprintf("drop:%d:%d:%g:%g", w.from, w.to, w.dx, w.dy))
		*agreed = mergeAgreed(*agreed, dropAgreed)
		if err != nil {
			return "", false, err
		}
	}
	if v.win.ID != t.win.ID {
		return "", false, errors.New("the tab is in another window than before, so nothing was pressed")
	}
	if t, err = browserTarget(pid, v); err != nil {
		return "", false, err
	}
	e.invalidateTab(at.TabID)
	p := w.path(spots)
	finalPage := p.pts[len(p.pts)-1]
	toMid := spots.ToMid
	if w.to != 0 && toMid == nil {
		toMid = &browser.PagePoint{X: spots.To.X - w.dx, Y: spots.To.Y - w.dy}
	}
	looked := false
	started := false
	t.ended = func() error {
		if !looked {
			looked = true
			now, v, err := look()
			if err != nil {
				return err
			}
			off := func(a, b browser.PagePoint) bool { return math.Hypot(a.X-b.X, a.Y-b.Y) > 2 }
			if v.win.ID != t.win.ID || v.win.X != t.win.X || v.win.Y != t.win.Y || off(now.From, spots.From) || off(now.To, spots.To) || now.Origin != spots.Origin || now.Zoom != spots.Zoom || now.Scale != spots.Scale || !sameDrop(now.Drop, spots.Drop) {
				return errors.New("the page or its window moved, so nothing was pressed")
			}
		}
		return web.Ready(at) // last, as the rest takes time
	}
	if w.moves() {
		expectDropID := 0
		if spots.Drop != nil {
			expectDropID = spots.Drop.DropID
		}
		t.beforeRelease = func() error {
			started = true
			now, err := web.DropCheck(at, w.from, w.to, finalPage.X, finalPage.Y, toMid, expectDropID)
			if err != nil {
				// Wrap as a plain error so webPressIn never auto-retries a drag that already began.
				return fmt.Errorf("%s; the drag had already started and was cancelled before release — check the page before retrying", err.Error())
			}
			if !now.Visible {
				return errors.New("the tab is no longer showing; the drag had already started and was cancelled before release — check the page before retrying")
			}
			nowWin := tabWindow(at.TabID, pid, now.Window)
			if nowWin.win.ID != t.win.ID || nowWin.win.X != t.win.X || nowWin.win.Y != t.win.Y ||
				now.Origin != spots.Origin || now.Zoom != spots.Zoom || now.Scale != spots.Scale ||
				!sameDrop(now.Drop, spots.Drop) {
				return errors.New("what the drag would drop onto has changed; the drag had already started and was cancelled before release — check the page before retrying")
			}
			return web.Ready(at)
		}
	}
	inner := spots.Inner
	userActive := false
	t.userActive = &userActive
	method, err := e.sendPress(session, t, onScreen(p, spots, v), 0, 0, a.Foreground)
	if userActive || errors.Is(err, errDragTakeover) || errors.Is(err, errLeft) {
		skipShowBack = true
	}
	if beside != "" {
		method += ";" + strings.TrimSuffix(beside, ".")
	}
	if inner {
		method += "; a control inside the element covers all of it, so that got the press"
	}
	if before != 0 && !skipShowBack {
		method += "; the tab was shown for the press, then the tab the window showed before"
	}
	return method, started, err
}

func (w webPress) moves() bool { return w.to != 0 || w.dx != 0 || w.dy != 0 }

// browserTarget is the browser's window the extension describes, as a target for input.
func browserTarget(pid int, v browserView) (target, error) {
	if v.win.ID == 0 {
		return target{}, errors.New("the browser window was not found on screen")
	}
	apps, err := findBrowserApps()
	if err != nil {
		return target{}, err
	}
	for _, a := range apps {
		if a.PID == pid {
			w := v.win
			return target{app: a, win: w, view: NewView(w.X, w.Y, w.W, w.H)}, nil
		}
	}
	return target{}, errors.New("the browser window was not found on screen")
}

type webDragArgs struct {
	webPressArgs
	TabID     flexInt `json:"tab_id"`
	Tab       flexTab `json:"tab"`
	Element   flexInt `json:"element"`
	ToElement flexInt `json:"to_element"`
	DX        float64 `json:"dx"`
	DY        float64 `json:"dy"`
}

func (a webPressArgs) press() (pathOpts, webMode, error) {
	mode, err := parseWebMode(a.Mode)
	if err != nil {
		return pathOpts{}, 0, err
	}
	o, _, err := pressArgs{Hold: a.Hold, Path: a.Path, Jitter: a.Jitter}.options()
	return o, mode, err
}

func (e *Engine) webDrag(session string, a webDragArgs) Result {
	if a.Element == 0 {
		return errorResult("pass element (the number in brackets of what to drag)")
	}
	if a.ToElement == 0 && a.DX == 0 && a.DY == 0 {
		return errorResult("pass to_element, or dx and dy (CSS pixels from where the drag starts)")
	}
	tabID := a.TabID
	if tabID == 0 {
		id, err := e.resolveTabName(session, a.Tab, true)
		if err != nil {
			return e.webFailed(err)
		}
		tabID = flexInt(id)
	}
	o, mode, err := a.press()
	if err != nil {
		return errorResult("%v", err)
	}
	verb := fmt.Sprintf("Dragged element %d to element %d", a.Element, a.ToElement)
	if a.ToElement == 0 {
		verb = fmt.Sprintf("Dragged element %d by %g,%g px", a.Element, a.DX, a.DY)
	} else if a.DX != 0 || a.DY != 0 {
		verb += fmt.Sprintf(" moved by %g,%g px", a.DX, a.DY)
	}
	return e.webPressIn(session, tabID, webPress{from: int(a.Element), to: int(a.ToElement), dx: a.DX, dy: a.DY, opts: o, mode: mode, verb: verb})
}
