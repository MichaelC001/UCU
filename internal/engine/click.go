package engine

import (
	"fmt"
	"strings"
	"time"

	"ucu/internal/platform"
)

type clickArgs struct {
	appArgs
	pointArgs
	Button    string   `json:"button"`
	Count     int      `json:"count"`
	Hold      *float64 `json:"hold"`
	Jitter    bool     `json:"jitter"`
	Modifiers string   `json:"modifiers"`
}

func (e *Engine) click(session string, a clickArgs) Result {
	if isDesktop(a.App) {
		return e.desktopPress(session, int(a.Element), "", a.AllowFocusChange)
	}
	t, err := resolveTarget(a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	gx, gy, node, err := resolvePoint(t, a.pointArgs, true)
	if err != nil {
		return errorResult("%v", err)
	}
	holding := a.Hold != nil && *a.Hold > 0
	flags, err := parseModifiers(a.Modifiers)
	if err != nil {
		return errorResult("%v", err)
	}
	if (holding || flags != 0) && a.Count > 1 {
		return errorResult("hold and modifiers are for a single press; leave out count")
	}
	opening := !a.Foreground && (a.Button == "right" || (opensMenu(node) && a.Count <= 1))
	if opening {
		if err := focusGate(a.AllowFocusChange, "this click opens a menu, which"); err != nil {
			if !a.AllowFocusChange && node != nil && node.Role == "AXPopUpButton" {
				return errorResult("%v. For a drop-down list, set_value with the option's name may do it in one step", err)
			}
			return errorResult("%v", err)
		}
	}
	named := node
	if a.X != nil { // a point on the window's picture, which shows no dialog over it
		named = nil
	}
	if err := t.yield(named); err != nil {
		return errorResult("%v", err)
	}
	if node != nil {
		if err := e.confirmRisky(session, t, "click", node.Label); err != nil {
			return errorResult("%v", err)
		}
	}
	if err := e.confirmPayment(session, t, node); err != nil {
		return errorResult("%v", err)
	}
	spot := node == nil
	if node != nil && takesPointer(t, node, a, gx, gy) {
		plain := *node
		plain.Actions = nil
		node, spot = &plain, true
	}
	beside := ""
	if holding || flags != 0 || a.Button == "right" || a.Count > 1 || spot || !node.Web && !node.HasAction("Press") {
		need := focusNeed{what: "This click"}
		if (node == nil || node.Web) && a.Button != "right" && a.Count <= 1 && flags == 0 {
			need.web = "browser_click"
		}
		if beside, err = e.takeFront(t, &a.appArgs, need); err != nil {
			return errorResult("%v", err)
		}
	}
	if node != nil && !a.Foreground && a.X == nil && (holding || flags != 0 || needsPointer(node, a.Button == "right", a.Count)) {
		gx, gy = uncoveredPoint(t, node, gx, gy)
	}
	opt := a.optsFor(session, true)
	opt.blind = node == nil
	if !a.Foreground && platform.PressNeedsPointer(t.win.ID) {
		opt.ignored = "A button of this app takes a press only while the real pointer is over its window, and the keyboard focus may still be where it was: " +
			"pass foreground=true, which waits for the user to pause and uses the real pointer."
	}
	e.begin(t, gx, gy, true, &opt)
	if holding || flags != 0 {
		return e.holdAt(session, t, gx, gy, node, a, flags, opt, beside)
	}
	start := time.Now()
	e.moveCursor(session, gx, gy, t.win.ID)
	trace("cursor glide", start)
	start = time.Now()
	var method string
	awaitMenu := func() {}
	if a.Button == "right" {
		awaitMenu = platform.AwaitPopup(t.win.ID)
	}
	if a.Foreground {
		button := 0
		if a.Button == "right" {
			button = 1
		}
		count := max(a.Count, 1)
		method, err = foregroundMethod, e.inForeground(t, [][2]float64{{gx, gy}}, func() error { platform.HIDClick(gx, gy, button, count); return nil })
	} else {
		method, err = deliverClick(t, gx, gy, node, a.Button == "right", a.Count, a.X != nil)
	}
	trace("deliver click", start)
	if err != nil {
		e.cursorFail(session)
		return errorResult("click failed: %v", err)
	}
	e.cursorClick(session)
	awaitMenu()
	if opening {
		e.menus.arm(t.app.PID, session)
		method += "; the menu closes by itself after 20 s unless an item is chosen"
	}
	if strings.HasPrefix(method, "accessibility") {
		settleDirect(&opt)
	} else {
		settle()
	}
	return e.state(t, fmt.Sprintf("Clicked %s via %s.%s", describe(node, t, gx, gy), method, beside), opt)
}

// holdAt presses at a point for a.Hold seconds and lets go, a long press, or presses there
// with modifier keys held. It is a pointer press, but for adding to what is selected in a
// list where the system has an action for that (platform.AXToggleSelected).
func (e *Engine) holdAt(session string, t target, gx, gy float64, node *platform.Node, a clickArgs, flags uint64, opt stateOpts, beside string) Result {
	button := 0
	if a.Button == "right" {
		button = 1
	}
	if node != nil && a.Hold == nil && button == 0 && flags == platform.ShortcutFlag && !a.Foreground {
		if err := platform.AXToggleSelected(t.app.PID, t.win.ID, node.ID); err == nil {
			e.moveCursor(session, gx, gy, t.win.ID)
			e.cursorClick(session)
			settleDirect(&opt)
			return e.state(t, fmt.Sprintf("Clicked %s with %s held, via accessibility selection.", describe(node, t, gx, gy), a.Modifiers), opt)
		}
	}
	hold := 0.06
	if a.Hold != nil {
		hold = *a.Hold
	}
	p := makePress(gx, gy, gx, gy, pathOpts{hold: hold, jitter: a.Jitter}, windowBounds(t), newRand())
	method, err := e.sendPress(session, t, p, button, flags, a.Foreground)
	if err != nil {
		e.cursorFail(session)
		return errorResult("press failed: %v", err)
	}
	opt.blind = true
	opt.ignored = pressIgnored(a.Foreground)
	settle()
	if flags != 0 {
		return e.state(t, fmt.Sprintf("Clicked %s with %s held, via %s.%s", describe(node, t, gx, gy), a.Modifiers, method, beside), opt)
	}
	return e.state(t, fmt.Sprintf("Held %s down for %.1f s via %s.%s", describe(node, t, gx, gy), p.up, method, beside), opt)
}

// takesPointer reports an element of a page that a click goes to as a pointer event, though
// it can be pressed. A point in a plain container means that spot: a press is answered at
// its middle, or not at all (a code editor's text, in Cursor and in VS Code, 2026-12-12). A
// row or a text gets what a user's click does: pressed, a file in the list of VS Code
// opened, but the list did not get the focus, and F2 went to the editor. A press does where
// the page does not show the row, and beside the user, where a click would bring the window
// forward. Nor does a press take the keyboard from the browser's own bar.
func takesPointer(t target, n *platform.Node, a clickArgs, x, y float64) bool {
	if !n.Web {
		return false
	}
	switch n.Role {
	case "AXGroup", "AXWebArea":
		return a.X != nil
	}
	pid, wid := t.app.PID, t.win.ID
	if !n.HasAction("Press") || a.Button == "right" || a.Count > 1 || a.Foreground || platform.BesideUser(wid) {
		return false
	}
	switch n.Role {
	case "AXRow", "AXCell", "AXStaticText":
	default:
		if !platform.BarHasKeys(pid, wid) {
			return false
		}
	}
	return a.X != nil || platform.PageShows(pid, wid, n, x, y)
}

// needsPointer reports whether a click on the element travels as a pointer event at a
// point, rather than as an accessibility action on the element itself.
func needsPointer(n *platform.Node, right bool, count int) bool {
	switch {
	case count > 1:
		return true
	case right:
		return !n.HasAction("ShowMenu")
	case n.TextInput:
		return n.Web
	}
	return !n.HasAction("Press")
}

// uncoveredPoint picks the point of an element to click: its center, unless a hit test
// there gives something else (a sticky header or a popover lying over part of it), in
// which case the first of a few other points where it gives the element. The center
// stands when none does, or when the app does not answer.
func uncoveredPoint(t target, n *platform.Node, cx, cy float64) (float64, float64) {
	if platform.AXHits(t.app.PID, t.win.ID, n.ID, cx, cy) != 0 {
		return cx, cy
	}
	for _, f := range [][2]float64{{0.8, 0.5}, {0.2, 0.5}, {0.5, 0.8}, {0.5, 0.2}} {
		if x, y := n.X+n.W*f[0], n.Y+n.H*f[1]; platform.AXHits(t.app.PID, t.win.ID, n.ID, x, y) == 1 {
			return x, y
		}
	}
	return cx, cy
}

// deliverClick prefers accessibility (exact, no events), then a pointer event routed
// to the target window. A text field gets focus instead of a press.
func deliverClick(t target, gx, gy float64, n *platform.Node, right bool, count int, atPoint bool) (string, error) {
	if count <= 0 {
		count = 1
	}
	pid, wid := t.app.PID, t.win.ID
	if n != nil && !right && platform.AXForeign(pid, wid, n.ID) {
		return foreignClick(pid, wid, n, count)
	}
	if n != nil && count == 1 {
		switch {
		case right && n.HasAction("ShowMenu"):
			if err := platform.AXPerform(pid, wid, n.ID, "AXShowMenu"); err == nil {
				return "accessibility ShowMenu", nil
			}
		case !right && n.TextInput && n.Web:
			// Chromium's web inputs ignore AX focus and presses while their app is
			// inactive; a routed click focuses them like a real one.
		case !right && n.TextInput && atPoint && platform.PointerPlacesCaret():
			// A point in a text means the caret goes there: focus alone left Notepad's
			// caret where it was, and the text typed next went in at the top (2026-12-12).
		case !right && n.TextInput:
			if err := platform.AXFocus(pid, wid, n.ID); err == nil {
				return "accessibility focus", nil
			}
		case !right && n.HasAction("Press"):
			if n.Web {
				platform.PageTakesKeys(wid)
			}
			if err := platform.AXPerform(pid, wid, n.ID, "AXPress"); err == nil {
				return "accessibility Press", nil
			}
		}
	}
	if platform.BesideUser(wid) { // only a plain click comes here then: click has settled the rest
		if n == nil || !n.Web {
			return "", errBeside
		}
		if err := platform.AXClick(wid, n, gx, gy); err != nil {
			return "", fmt.Errorf("%w; the user is in another window of this browser, so only this way to click was tried: pass foreground=true once they pause", err)
		}
		return "accessibility click (the user is in another window of this browser, which stayed in front)", nil
	}
	button := 0
	if right {
		button = 1
	}
	web := n != nil && n.Web
	key := !web && !right && !platform.Chromium(pid) && !platform.Quiet(pid)
	if err := platform.Click(t.input(), gx, gy, button, count, web, key); err != nil {
		return "", err
	}
	return "a background pointer event", nil
}

// foreignClick clicks in a panel another process draws in the window (System Settings'
// open panel), which no event from the background reaches: a button is pressed, a row
// is selected, and a double click opens what it is on.
func foreignClick(pid int, wid uint32, n *platform.Node, count int) (string, error) {
	switch {
	case count == 1 && n.HasAction("Press"):
		if err := platform.AXPerform(pid, wid, n.ID, "AXPress"); err != nil {
			return "", err
		}
		return "accessibility Press", nil
	case count == 1:
		if err := platform.AXSelectRow(pid, wid, n.ID); err != nil {
			return "", fmt.Errorf("this panel takes no events from the background, and the element is not in a row to select (%v); use its actions or foreground=true", err)
		}
		return "accessibility selection (this panel takes no events from the background)", nil
	}
	if err := platform.AXPerform(pid, wid, n.ID, "AXOpen"); err != nil {
		return "", fmt.Errorf("this panel takes no events from the background, and the element cannot be opened (%v); use foreground=true", err)
	}
	return "accessibility Open (this panel takes no events from the background)", nil
}
