package engine

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"ucu/internal/platform"
)

type pointArgs struct {
	Element flexInt  `json:"element"`
	X       *float64 `json:"x"`
	Y       *float64 `json:"y"`
	Target  string   `json:"target"` // the element's text, instead of an id or a point
	Role    string   `json:"role"`
}

// resolvePoint turns an element id or screenshot pixels into a global point, plus the
// accessibility element there when one is known.
func resolvePoint(t target, p pointArgs, required bool) (float64, float64, *platform.Node, error) {
	switch {
	case p.Element == 0 && strings.TrimSpace(p.Target) != "":
		n, err := locateText(t, p.Target, p.Role)
		if err != nil {
			return 0, 0, nil, err
		}
		n = platform.IntoView(t.app.PID, t.win.ID, n)
		return n.X + n.W/2, n.Y + n.H/2, n, nil
	case p.Element != 0:
		n, err := platform.AXInfo(t.app.PID, t.win.ID, int(p.Element))
		if err != nil {
			return 0, 0, nil, err
		}
		if n.W <= 0 || n.H <= 0 {
			return 0, 0, nil, fmt.Errorf("element %d has no on-screen frame", p.Element)
		}
		n = platform.IntoView(t.app.PID, t.win.ID, n)
		return n.X + n.W/2, n.Y + n.H/2, n, nil
	case p.X != nil && p.Y != nil:
		if !t.view.Contains(*p.X, *p.Y) {
			w, h := t.view.PixelSize()
			return 0, 0, nil, fmt.Errorf("(%g,%g) is outside the %dx%d screenshot of this window", *p.X, *p.Y, w, h)
		}
		gx, gy := t.view.ToGlobal(*p.X, *p.Y)
		n, _ := platform.AXHit(t.app.PID, t.win.ID, gx, gy)
		return gx, gy, n, nil
	case required:
		return 0, 0, nil, errors.New("pass element (an id from get_app_state) or x and y")
	}
	return t.win.X + t.win.W/2, t.win.Y + t.win.H/2, nil, nil
}

func describe(n *platform.Node, t target, gx, gy float64) string {
	if n == nil {
		px, py := t.view.ToPixel(gx, gy)
		return fmt.Sprintf("(%d,%d)", px, py)
	}
	s := fmt.Sprintf("%d %s", n.ID, roleName(*n))
	what := shownName(*n)
	if what != "" {
		s += " " + strconv.Quote(clip(what, 60))
	}
	return s
}

type scrollArgs struct {
	appArgs
	pointArgs
	Direction string  `json:"direction"`
	Amount    float64 `json:"amount"`
}

func (e *Engine) scroll(session string, a scrollArgs) Result {
	t, err := e.inputTarget(a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	gx, gy, node, err := resolvePoint(t, a.pointArgs, false)
	if err != nil {
		return errorResult("%v", err)
	}
	pages := a.Amount
	if pages <= 0 {
		pages = 1
	}
	pages = math.Min(pages, 10)
	// A page is the scroll area's at the point, else the window's: what a point hits is
	// mostly a row or a button, and a page of that is a few points.
	scroller := node != nil && (node.Role == "AXScrollArea" || node.Role == "AXWebArea")
	span := t.win.H
	if scroller && node.H > 0 {
		span = math.Min(node.H, t.win.H)
	}
	if a.Direction == "left" || a.Direction == "right" {
		span = t.win.W
		if scroller && node.W > 0 {
			span = math.Min(node.W, t.win.W)
		}
	}
	dist := int(pages * span * 0.8)
	dx, dy := 0, 0
	switch a.Direction {
	case "", "down":
		dy = -dist
	case "up":
		dy = dist
	case "left":
		dx = dist
	case "right":
		dx = -dist
	default:
		return errorResult("direction must be up, down, left or right")
	}
	if err := t.yield(nil); err != nil {
		return errorResult("%v", err)
	}
	opt := a.optsFor(session, true)
	opt.blind = true              // what a scroll does shows in the picture; the elements often stay the same
	e.begin(t, 0, 0, false, &opt) // anywhere in it: around the point there may be nothing to move
	e.moveCursor(session, gx, gy, t.win.ID)
	scroll := func() error { return platform.Scroll(t.input(), gx, gy, dx, dy) }
	if a.Foreground {
		scroll = func() error {
			return e.inForeground(t, [][2]float64{{gx, gy}}, func() error {
				placePointer(gx, gy)
				return platform.HIDScroll(gx, gy, dx, dy, func() error { return t.beforePoint(gx, gy) })
			})
		}
	}
	if err := scroll(); err == platform.ErrAtEnd {
		opt.verdict = "Result: nothing moved: what is there is scrolled to that end already."
		opt.did = told(false)
	} else if err != nil {
		e.cursorFail(session)
		return errorResult("scroll failed: %v", err)
	}
	settle()
	return e.state(t, fmt.Sprintf("Scrolled %s by %g page(s) at %s.", a.Direction, pages, describe(node, t, gx, gy)), opt)
}

type hoverArgs struct {
	appArgs
	pointArgs
	Seconds float64 `json:"seconds"`
}

// recordSessionHover remembers the window holding an AXShowAlternateUI expansion for
// session, collapsing any earlier expansion in another window first.
func (e *Engine) recordSessionHover(session string, pid int, wid uint32) {
	e.hoverMu.Lock()
	var prev hoverRef
	if e.hovered == nil {
		e.hovered = map[string]hoverRef{}
	} else if old, ok := e.hovered[session]; ok && (old.pid != pid || old.wid != wid) {
		prev = old
	}
	e.hovered[session] = hoverRef{pid: pid, wid: wid}
	e.hoverMu.Unlock()
	if prev.pid != 0 {
		platform.AXUnhover(prev.pid, prev.wid)
	}
}

// clearSessionHover collapses any AXShowAlternateUI expansion left open by session.
func (e *Engine) clearSessionHover(session string) {
	e.hoverMu.Lock()
	prev, ok := e.hovered[session]
	delete(e.hovered, session)
	e.hoverMu.Unlock()
	if ok && prev.pid != 0 {
		platform.AXUnhover(prev.pid, prev.wid)
	}
}

// tryBackgroundHover attempts to reveal hover-triggered controls via accessibility
// (AXShowAlternateUI on macOS) without moving the real pointer or taking focus.
// It succeeds only when the accessibility tree visibly changes within 400 ms;
// otherwise it restores the default UI and lets hover fall back to the real pointer.
func (e *Engine) tryBackgroundHover(session string, t target, node *platform.Node, gx, gy float64, a hoverArgs) (Result, bool) {
	if a.Foreground || node == nil || node.Web {
		return Result{}, false
	}
	beforeSnap, err := treeOf(t.app.PID, t.win.ID, maxNodes, 0, 0)
	if err != nil || beforeSnap == nil {
		return Result{}, false
	}
	before := listingFrom(beforeSnap)
	if _, supported, err := platform.AXHover(t.app.PID, t.win.ID, node.ID); !supported || err != nil {
		return Result{}, false
	}
	changed := false
	for deadline := time.Now().Add(400 * time.Millisecond); ; time.Sleep(50 * time.Millisecond) {
		afterSnap, snapErr := treeOf(t.app.PID, t.win.ID, maxNodes, 0, 0)
		if snapErr == nil && afterSnap != nil && !before.diff(listingFrom(afterSnap)).empty() {
			changed = true
			break
		}
		if time.Now().After(deadline) {
			break
		}
	}
	if !changed {
		platform.AXUnhover(t.app.PID, t.win.ID)
		return Result{}, false
	}
	e.recordSessionHover(session, t.app.PID, t.win.ID)
	opt := a.optsFor(session, true)
	opt.takesFocus = false
	if a.Screenshot == nil {
		opt.shot = shotAlways
	}
	e.moveCursor(session, gx, gy, t.win.ID)
	return e.state(t, fmt.Sprintf("Hovered over %s in the background via accessibility (no focus taken).", describe(node, t, gx, gy)), opt), true
}

// hover reveals hover-triggered controls or tooltips. On macOS native controls that expose
// AXShowAlternateUI it tries the background accessibility path first and falls back to the
// real pointer (waiting for the user to pause, bringing the app forward, and restoring the
// user's app and pointer afterwards) when unsupported or when no UI change is observed.
func (e *Engine) hover(session string, a hoverArgs) Result {
	t, err := e.inputTarget(a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	gx, gy, node, err := resolvePoint(t, a.pointArgs, true)
	if err != nil {
		return errorResult("%v", err)
	}
	if err := t.reached(nil); err != nil {
		return errorResult("%v", err)
	}
	if res, ok := e.tryBackgroundHover(session, t, node, gx, gy, a); ok {
		return res
	}
	dwell := a.Seconds
	if dwell <= 0 {
		dwell = 0.6
	}
	dwell = math.Min(dwell, 5)
	opt := a.optsFor(session, true)
	opt.takesFocus = true
	if a.Screenshot == nil {
		opt.shot = shotAlways // what hovering shows is mostly visual
	}
	var r Result
	err = e.inForeground(t, [][2]float64{{gx, gy}}, func() error {
		if err := t.beforeAction(node); err != nil {
			return err
		}
		if err := t.checkWindow(gx, gy); err != nil {
			return err
		}
		platform.HIDMove(gx, gy)
		time.Sleep(time.Duration(dwell * float64(time.Second)))
		r = e.state(t, fmt.Sprintf("Hovering over %s with the real pointer; this is the window while it rests there. "+
			"The user's app and pointer were put back afterwards.", describe(node, t, gx, gy)), opt)
		return nil
	})
	if err != nil {
		return errorResult("hover failed: %v", err)
	}
	return r
}

// pressArgs are how a press goes: drag's, and click's when it holds.
type pressArgs struct {
	Hold      *float64 `json:"hold"`
	Path      string   `json:"path"`
	Jitter    bool     `json:"jitter"`
	Modifiers string   `json:"modifiers"`
}

func (a pressArgs) options() (pathOpts, uint64, error) {
	o := pathOpts{hold: -1, jitter: a.Jitter}
	if a.Hold != nil {
		if *a.Hold < 0 {
			return o, 0, errors.New("hold must be 0 or more seconds")
		}
		o.hold = *a.Hold
	}
	human, err := parsePath(a.Path)
	if err != nil {
		return o, 0, err
	}
	o.human = human
	flags, err := parseModifiers(a.Modifiers)
	return o, flags, err
}

// pressIgnored is the verdict's advice when a press changed nothing in the window.
func pressIgnored(foreground bool) string {
	if foreground {
		return "Check the screenshot: the change may be out of sight (a file moved into a folder that is not open), " +
			"or the app may want a longer hold or another path."
	}
	return "The app may take this only from the real pointer: a system drag and drop (moving files in " + platform.FileManager + ", which cutting and pasting them does too, or dragging selected text), " +
		"a canvas or a slider that checks for real input. " +
		"Check the screenshot; to retry with the real pointer pass foreground=true, which waits for the user to pause and holds the screen for the time of the press."
}

func (t target) checkWindow(x, y float64) error {
	if other := windowThere(x, y); other != t.win.ID && windowApart(t, other) {
		return errCovered
	}
	return nil
}

var (
	pressWindow     = platform.Press
	pressForeground = platform.HIDPress
	runInForeground = (*Engine).inForeground
)

// sendPress makes a press in the window: background events routed to it, or with
// foreground the real pointer. The cursor goes to the start and then follows the press.
// From the background the window is made its app's key window first, except in an app that
// watches for automation, which is sent nothing out of the ordinary.
func (e *Engine) sendPress(session string, t target, p press, button int, flags uint64, foreground bool) (string, error) {
	t.atPoint()
	x1, y1 := p.start()
	e.moveCursor(session, x1, y1, t.win.ID)
	if foreground {
		x2, y2 := p.end()
		err := runInForeground(e, t, [][2]float64{{x1, y1}, {x2, y2}}, func() error {
			e.cursorPress(session, p)
			placePointer(x1, y1)
			userTookOver := func(ex, ey float64) bool {
				if interrupted() || !keyboardStays(t.app.PID, t.win.ID) || !frontTakes(t, ex, ey) || t.checkWindow(ex, ey) != nil {
					return true
				}
				mx, my := pointerNow()
				return math.Hypot(mx-ex, my-ey) >= 8
			}
			return pressForeground(p.pts, p.up, button, flags, func(i int) error {
				if i == 0 {
					err := t.beforePoint(x1, y1)
					// Re-check takeover after t.beforePoint (which may wait on browser spots):
					// if the user moved the pointer or took focus while waiting, never press or warp back.
					if userTookOver(x1, y1) {
						return errDragTakeover
					}
					if err != nil {
						if errors.Is(err, errLeft) {
							return errDragTakeover
						}
						return err
					}
					if err := t.checkWindow(x2, y2); err != nil {
						return err
					}
					if err := t.checkWindow(x1, y1); err != nil {
						return err
					}
					if userTookOver(x1, y1) {
						return errDragTakeover
					}
					return nil
				}
				if i == len(p.pts) {
					if userTookOver(x2, y2) {
						return errDragTakeover
					}
					if err := t.beforeAction(nil); err != nil {
						if userTookOver(x2, y2) {
							return errDragTakeover
						}
						return platform.Retreat(err)
					}
					if t.beforeRelease != nil {
						err := t.beforeRelease()
						// Re-check focus, covering windows and real pointer after waiting on the browser:
						// if the user took over meanwhile, release in place and leave focus/pointer alone.
						if userTookOver(x2, y2) {
							return errDragTakeover
						}
						if err != nil {
							return platform.Retreat(err)
						}
					}
					return nil
				}
				prev, pt := p.pts[i-1], p.pts[i]
				midTakeover := func() bool {
					if interrupted() || !keyboardStays(t.app.PID, t.win.ID) || !frontTakes(t, pt.X, pt.Y) || t.checkWindow(pt.X, pt.Y) != nil {
						return true
					}
					mx, my := pointerNow()
					return math.Hypot(mx-prev.X, my-prev.Y) >= 8
				}
				if midTakeover() {
					return errDragTakeover
				}
				if err := t.beforeAction(nil); err != nil {
					if midTakeover() {
						return errDragTakeover
					}
					return platform.Retreat(err)
				}
				return nil
			})
		})
		return foregroundMethod, err
	}
	e.cursorPress(session, p)
	return "background pointer events", pressWindow(t.input(), p.pts, p.up, button, flags, !platform.Quiet(t.app.PID))
}

// windowBounds is the frame a native press stays in.
func windowBounds(t target) bounds {
	return bounds{t.win.X, t.win.Y, t.win.X + t.win.W, t.win.Y + t.win.H}
}

type dragArgs struct {
	appArgs
	pressArgs
	FromElement flexInt  `json:"from_element"`
	FromTarget  string   `json:"from_target"`
	FromX       *float64 `json:"from_x"`
	FromY       *float64 `json:"from_y"`
	ToApp       string   `json:"to_app"`
	ToWindow    string   `json:"to_window"`
	ToDisplay   int      `json:"to_display"`
	ToElement   flexInt  `json:"to_element"`
	ToTarget    string   `json:"to_target"`
	ToX         *float64 `json:"to_x"`
	ToY         *float64 `json:"to_y"`
}

func (e *Engine) drag(session string, a dragArgs) Result {
	if a.isCrossWindow() {
		return e.crossDrag(session, a)
	}
	key, pinnedApp, pinnedWin, err := e.admitDragEndpoint(session, byApp, a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	a.App, a.Window = pinnedApp, pinnedWin
	if key != "" {
		unlock, err := e.lockApp(key, session)
		if err != nil {
			return errorResult("%v", err)
		}
		defer unlock()
	}
	if err := e.shownKept(session, key); err != nil {
		return errorResult("%v", err)
	}
	t, err := e.inputTarget(a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	x1, y1, from, err := resolvePoint(t, pointArgs{Element: a.FromElement, Target: a.FromTarget, X: a.FromX, Y: a.FromY}, false)
	if err == nil && a.FromElement == 0 && strings.TrimSpace(a.FromTarget) == "" && (a.FromX == nil || a.FromY == nil) {
		err = errors.New("pass from_element, from_target, or from_x and from_y")
	}
	if err != nil {
		return errorResult("drag start: %v", err)
	}
	x2, y2, to, err := resolvePoint(t, pointArgs{Element: a.ToElement, Target: a.ToTarget, X: a.ToX, Y: a.ToY}, false)
	if err == nil && a.ToElement == 0 && strings.TrimSpace(a.ToTarget) == "" && (a.ToX == nil || a.ToY == nil) {
		err = errors.New("pass to_element, to_target, or to_x and to_y")
	}
	if err != nil {
		return errorResult("drag end: %v", err)
	}
	o, flags, err := a.options()
	if err != nil {
		return errorResult("%v", err)
	}
	if err := t.yield(nil); err != nil {
		return errorResult("%v", err)
	}
	if from != nil {
		detail := fmt.Sprintf("to:%.0f,%.0f", x2, y2)
		if to != nil {
			detail = fmt.Sprintf("to:%d:%s", to.ID, shownName(*to))
		}
		if err := e.confirmRisky(session, t, "drag", shownName(*from), from, detail); err != nil {
			return errorResult("%v", err)
		}
	}
	if to != nil {
		detail := fmt.Sprintf("from:%.0f,%.0f", x1, y1)
		if from != nil {
			detail = fmt.Sprintf("from:%d:%s", from.ID, shownName(*from))
		}
		if err := e.confirmRisky(session, t, "drag to", shownName(*to), to, detail); err != nil {
			return errorResult("%v", err)
		}
	}
	if err := e.confirmPayment(session, t, from); err != nil {
		return errorResult("%v", err)
	}
	if err := e.confirmPayment(session, t, to); err != nil {
		return errorResult("%v", err)
	}
	beside, err := e.takeFront(t, &a.appArgs, focusNeed{what: "A drag here", web: "browser_drag"})
	if err != nil {
		return errorResult("%v", err)
	}
	opt := a.optsFor(session, true)
	opt.blind = true
	opt.ignored = pressIgnored(a.Foreground)
	e.begin(t, 0, 0, false, &opt)
	// A card dragged from the background was not dropped, and once of two times this was
	// reported as confirmed (Chrome on Windows 11, 2026-12-12). A slider tells by its value.
	opt.probe.drag = true
	if from != nil && !from.Web && !a.Foreground && (from.Role == "AXImage" || rowWords(t.app.PID, t.win.ID, from.ID) != nil) {
		opt.probe.dragged = from.ID
	}
	opt.probe.pointer = !a.Foreground && (from == nil || !from.Web) && platform.PointerOver(t.win.ID)
	opt.probe.drop = !a.Foreground && from != nil && from.Web && from.Role != "AXSlider"
	start := spotOf(t, from, pointArgs{X: a.FromX}, x1, y1)
	end := spotOf(t, to, pointArgs{X: a.ToX}, x2, y2)
	var p press
	var method string
	err = e.atSpots(&t, []*spot{start, end}, func() (err error) {
		if start != nil {
			x1, y1, start.once = start.x, start.y, true
		}
		if end != nil {
			x2, y2, end.once = end.x, end.y, true
		}
		p = makePress(x1, y1, x2, y2, o, windowBounds(t), newRand())
		if opt.probe.pointer && from != nil {
			slid, err := t.inputFor(from).AXSlide(from.ID, x2, y2)
			if err != nil {
				return err
			}
			if slid {
				e.moveCursor(session, x2, y2, t.win.ID)
				method, opt.probe.pointer = "the slider's value, as the user's pointer is over this window and would take the thumb along", false
				return nil
			}
		}
		method, err = e.sendPress(session, t, p, 0, flags, a.Foreground)
		return err
	})
	if err != nil {
		e.cursorFail(session)
		return errorResult("drag failed: %v", err)
	}
	settle()
	return e.state(t, fmt.Sprintf("Dragged from %s to %s in %.1f s via %s.%s", describe(from, t, x1, y1), describe(to, t, x2, y2), p.up, method, beside), opt)
}
