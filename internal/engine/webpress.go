package engine

import (
	"errors"
	"fmt"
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
	verb     string // what the result says was done, e.g. "Dragged element 4 to element 9"
}

// webUnchanged is the advice when a press left the page's text as it was. A card dragged by
// events sent to the window was not dropped, two times of two, and a long press there did
// nothing, with no word of either (Edge on Windows, 2026-12-12).
var webUnchanged = map[webMode]string{
	modePage: "If the page should have reacted (a canvas, a slider, a check that the input is real), " +
		"retry with mode=window (real events sent to the browser window from the background; the tab is shown for a moment) " +
		"or mode=foreground (the real pointer: waits for the user to pause and brings the browser forward for the moment).",
	modeWindow: "The page shows no change, so it has probably not taken this. Drag and drop (cards, rows to sort) does not work " +
		"this way: leave out mode for it. For a long press, hold longer. Otherwise retry with mode=foreground " +
		"(the real pointer: waits for the user to pause and brings the browser forward for the moment).",
	modeForeground: "The page shows no change. Look at it before trying again: what it did may show in no text.",
}

func (e *Engine) webPressIn(session string, tab flexInt, w webPress) Result {
	at, info, err := e.webTab(session, tab)
	if err != nil {
		return errorResult("%v", err)
	}
	if err := e.webConfirm(session, at, info.URL, w.from, true); err != nil {
		return errorResult("%v", err)
	}
	var method string
	var pressed browser.Pressed
	hidden := false
	if w.mode == modePage {
		pressed, hidden, err = e.webPressPage(session, at, w)
		method = "events made in the page"
	} else {
		method, err = e.webPressWindow(session, at, w)
	}
	if err != nil {
		e.cursorFail(session)
		return errorResult("%v", err)
	}
	note := fmt.Sprintf("%s via %s.", w.verb, method)
	switch {
	case pressed.DragAndDrop && pressed.Dropped:
		note += " The page took it as a drag and drop, and a drop target accepted it."
	case pressed.DragAndDrop:
		note += " The page took it as a drag and drop; no drop target accepted it where it ended."
	}
	if hidden && w.opts.hold > 0.1 {
		note += " The tab is not showing, and the browser runs a hidden page's timers at most once a second: a long press there may need a second more."
	}
	page, err := e.webPage(session, at, 0, true)
	if err != nil {
		return errorResult("%v", err)
	}
	if !pressed.Dropped && page.Mode == "changes" && page.Text == "" && page.Gone == 0 {
		note += "\n" + webUnchanged[w.mode]
	}
	return Result{Text: pageText(at.TabID, page, note+newTabsNote(session, pressed.Opened))}
}

// path lays the press out in the page's viewport.
func (w webPress) path(s browser.Spots) press {
	return makePress(s.From.X, s.From.Y, s.To.X, s.To.Y, w.opts, bounds{0, 0, s.Width, s.Height}, newRand())
}

// onScreen is a press in page points moved onto the screen.
func onScreen(p press, s browser.Spots, v browserView) press {
	pts := make([]platform.PathPoint, len(p.pts))
	for i, q := range p.pts {
		x, y := v.toScreen(s.Origin.X+q.X*s.Zoom, s.Origin.Y+q.Y*s.Zoom)
		pts[i] = platform.PathPoint{X: x, Y: y, At: q.At}
	}
	return press{pts: pts, up: p.up}
}

// webPressPage has the extension make the press in the page; hidden is whether the tab was
// not showing.
func (e *Engine) webPressPage(session string, at browser.At, w webPress) (pressed browser.Pressed, hidden bool, err error) {
	spots, err := e.Browser.Spots(at, w.from, w.to, w.dx, w.dy)
	if err != nil {
		return browser.Pressed{}, false, err
	}
	p := w.path(spots)
	// The cursor shows the press where the user can see the page.
	if v := browserWindow(e.Browser.PID(), spots.Window); spots.Visible && v.win.ID != 0 && e.cursor {
		shown := onScreen(p, spots, v)
		x, y := shown.start()
		e.moveCursor(session, x, y, v.win.ID)
		e.cursorPress(session, shown)
	}
	path := make([]browser.PagePoint, len(p.pts))
	for i, q := range p.pts {
		path[i] = browser.PagePoint{X: q.X, Y: q.Y, At: q.At}
	}
	pressed, err = e.Browser.Press(at, w.from, path, p.up, e.tabGroup(session))
	return pressed, !spots.Visible, err
}

// webPressWindow presses through the browser's window: the tab is shown for the press and
// the one its window showed is put back after.
func (e *Engine) webPressWindow(session string, at browser.At, w webPress) (string, error) {
	shownBefore, err := e.Browser.Show(at)
	if err != nil {
		return "", err
	}
	defer func() { _ = e.Browser.ShowBack(at.TabID, shownBefore) }()
	spots, err := e.Browser.Spots(at, w.from, w.to, w.dx, w.dy)
	if err != nil {
		return "", err
	}
	if !spots.Visible {
		return "", errors.New("the tab could not be shown in its window")
	}
	v := browserWindow(e.Browser.PID(), spots.Window)
	t, err := browserTarget(e.Browser.PID(), v)
	if err != nil {
		return "", err
	}
	if err := t.yield(nil); err != nil {
		return "", err
	}
	a := appArgs{Foreground: w.mode == modeForeground}
	beside, err := e.takeFront(t, &a, focusNeed{what: "A press through the window"})
	if err != nil {
		return "", err
	}
	method, err := e.sendPress(session, t, onScreen(w.path(spots), spots, v), 0, 0, a.Foreground)
	if beside != "" {
		method += ";" + strings.TrimSuffix(beside, ".")
	}
	if shownBefore != nil {
		method += "; the tab was shown for the press, then the tab the window showed before"
	}
	return method, err
}

// browserTarget is the browser's window the extension describes, as a target for input.
func browserTarget(pid int, v browserView) (target, error) {
	if v.win.ID == 0 {
		return target{}, errors.New("the browser window was not found on screen")
	}
	apps, err := platform.Apps()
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
	return e.webPressIn(session, a.TabID, webPress{from: int(a.Element), to: int(a.ToElement), dx: a.DX, dy: a.DY, opts: o, mode: mode, verb: verb})
}
