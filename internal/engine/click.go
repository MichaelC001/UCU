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
	Button string   `json:"button"`
	Count  int      `json:"count"`
	Hold   *float64 `json:"hold"`
	Jitter bool     `json:"jitter"`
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
	if holding && a.Count > 1 {
		return errorResult("hold is for a single press; leave out count")
	}
	opening := !a.Foreground && (a.Button == "right" || (opensMenu(node) && a.Count <= 1))
	if opening {
		if err := focusGate(a.AllowFocusChange, "this click opens a menu, which"); err != nil {
			return errorResult("%v", err)
		}
	}
	if err := yieldToUser(t.app.PID, t.app.Name); err != nil {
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
	// A point inside a page's plain container (a code editor's text, measured in Cursor)
	// means that spot: a press on the container is answered at its centre, or not at all.
	if node != nil && a.X != nil && node.Web && (node.Role == "AXGroup" || node.Role == "AXWebArea") {
		plain := *node
		plain.Actions = nil
		node = &plain
	}
	if node != nil && !a.Foreground && a.X == nil && (holding || needsPointer(node, a.Button == "right", a.Count)) {
		gx, gy = uncoveredPoint(t, node, gx, gy)
	}
	opt := a.optsFor(session, true)
	opt.blind = node == nil
	e.begin(t, gx, gy, true, &opt)
	if holding {
		return e.holdAt(session, t, gx, gy, node, a, opt)
	}
	start := time.Now()
	e.moveCursor(session, gx, gy, t.win.ID)
	trace("cursor glide", start)
	start = time.Now()
	var method string
	if a.Foreground {
		button := 0
		if a.Button == "right" {
			button = 1
		}
		count := max(a.Count, 1)
		method, err = foregroundMethod, e.inForeground(t, [][2]float64{{gx, gy}}, func() { platform.HIDClick(gx, gy, button, count) })
	} else {
		method, err = deliverClick(t, gx, gy, node, a.Button == "right", a.Count)
	}
	trace("deliver click", start)
	if err != nil {
		e.cursorFail(session)
		return errorResult("click failed: %v", err)
	}
	e.cursorClick(session)
	if opening {
		e.menus.arm(t.app.PID)
		method += "; the menu closes by itself after 20 s unless an item is chosen"
	}
	if strings.HasPrefix(method, "accessibility") {
		settleDirect(&opt)
	} else {
		settle()
	}
	return e.state(t, fmt.Sprintf("Clicked %s via %s.", describe(node, t, gx, gy), method), opt)
}

// holdAt presses at a point for a.Hold seconds and lets go: a long press. It is always a
// pointer press, never an accessibility action.
func (e *Engine) holdAt(session string, t target, gx, gy float64, node *platform.Node, a clickArgs, opt stateOpts) Result {
	button := 0
	if a.Button == "right" {
		button = 1
	}
	p := makePress(gx, gy, gx, gy, pathOpts{hold: *a.Hold, jitter: a.Jitter}, windowBounds(t), newRand())
	method, err := e.sendPress(session, t, p, button, 0, a.Foreground)
	if err != nil {
		e.cursorFail(session)
		return errorResult("press failed: %v", err)
	}
	opt.blind = true
	opt.ignored = pressIgnored(a.Foreground)
	settle()
	return e.state(t, fmt.Sprintf("Held %s down for %.1f s via %s.", describe(node, t, gx, gy), p.up, method), opt)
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
func deliverClick(t target, gx, gy float64, n *platform.Node, right bool, count int) (string, error) {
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
			// inactive; a routed click focuses them like a real one (WebKit's drop that
			// focus again at once: see refocus).
		case !right && n.TextInput:
			if err := platform.AXFocus(pid, wid, n.ID); err == nil {
				return "accessibility focus", nil
			}
		case !right && n.HasAction("Press"):
			if err := platform.AXPerform(pid, wid, n.ID, "AXPress"); err == nil {
				return "accessibility Press", nil
			}
		}
	}
	button := 0
	if right {
		button = 1
	}
	primer := n != nil && n.Web
	if err := platform.Click(t.input(), gx, gy, button, count, primer, false); err != nil {
		return "", err
	}
	if n != nil && !right && count == 1 && n.TextInput && n.Web && !platform.Chromium(pid) && refocus(t, n) {
		return "a background pointer event, and accessibility focus to keep it (WebKit drops a field's focus while its app is not in front)", nil
	}
	return "a background pointer event", nil
}

// refocus gives a WebKit page's field the focus back when the page drops it right after a
// click, as it does while its app is not in front: a list that shows while the field has
// focus would close before anything could be chosen from it. Unlike Chromium, WebKit takes
// accessibility focus from the background. It reports whether the field needed it.
func refocus(t target, n *platform.Node) bool {
	for deadline := time.Now().Add(400 * time.Millisecond); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if info, err := platform.AXInfo(t.app.PID, t.win.ID, n.ID); err == nil && !info.Focused {
			return platform.AXFocus(t.app.PID, t.win.ID, n.ID) == nil
		}
	}
	return false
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
