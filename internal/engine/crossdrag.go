package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"ucu/internal/control"
	"ucu/internal/platform"
)

// Cross-window and cross-app drag: always uses the real pointer (foreground), waits for
// the user to pause, raises the destination behind the source, verifies both endpoints are
// uncovered, dwells briefly at the destination before releasing so drop targets recognize
// the drop, restores the user's pointer and foreground window, and reports what changed on
// both sides without claiming a drop is confirmed when it cannot be seen.

const (
	// crossDropPause is how long the pointer rests at the destination before releasing.
	// Drop targets (Finder, Explorer, Electron, browsers) often need a brief hover at the
	// drop point to complete DragEnter/DragOver before Drop.
	crossDropPause = 0.25
)

// Variables for unit tests of cross-window drag without touching real focus or mouse.
var (
	crossActivate       = platform.Activate
	crossPointIn        = platform.PointIn
	crossPointOnDesktop = platform.PointOnDesktop
	crossHIDPress       = platform.HIDPress
	crossHIDCombo       = platform.HIDCombo
	crossMouseLoc       = platform.MouseLocation
	crossWarpMouse      = platform.WarpMouse
	crossReleaseMods    = platform.ReleaseModifiers
	crossScreens        = platform.Screens
	crossKeysOnlyTo     = platform.KeysOnlyTo
	crossAdminHolds     = platform.AdminHoldsInput
	crossFrontmostPID   = platform.FrontmostPID
	crossSameApp        = platform.SameApp
	crossKeyboardIn     = platform.KeyboardIn
	crossUserFront      = userFront
	crossRestore        = func(f front) { f.restore() }
	crossLockFront      = func(e *Engine) (func(), error) { return e.lockFront() }
	crossWindowOwnerAt  = platform.WindowOwnerAt
	crossDesktopOwner   = platform.DesktopElementOwner
	crossDesktopInfo    = func(id int) (*platform.Node, error) { return platform.AXInfo(0, 0, id) }
	crossDesktopHit     = platform.DesktopHit
	crossIsDesktopShell = platform.IsDesktopShell
	crossChromium       = platform.Chromium
	crossMoveCursor     = (*Engine).moveCursor
	crossSettleDelay    = 150 * time.Millisecond
	crossNow            = time.Now
)

func (a dragArgs) isCrossWindow() bool {
	return strings.TrimSpace(a.ToApp) != "" || strings.TrimSpace(a.ToWindow) != ""
}

// admitDragEndpoint runs the normal admission gate for one endpoint of a drag call.
func (e *Engine) admitDragEndpoint(session string, how admission, appSpec, winSpec string) (key, pinnedApp, pinnedWin string, err error) {
	raw, _ := json.Marshal(map[string]string{"app": appSpec, "window": winSpec})
	key, run, err := e.admit(session, e.clientOf(session), ToolSpec{Name: "drag", admitBy: how}, raw)
	if err != nil {
		return "", "", "", err
	}
	var out struct {
		App    string `json:"app"`
		Window string `json:"window"`
	}
	_ = json.Unmarshal(run, &out)
	if out.App == "" {
		out.App = appSpec
	}
	if out.Window == "" {
		out.Window = winSpec
	}
	return key, out.App, out.Window, nil
}

// lockApps locks one or two app turns in deterministic sorted order so concurrent opposite
// cross-app drags (A->B and B->A) can never deadlock.
func (e *Engine) lockApps(session string, keys ...string) (func(), error) {
	var unique []string
	for _, k := range keys {
		if k == "" {
			continue
		}
		dup := false
		for _, u := range unique {
			if u == k {
				dup = true
				break
			}
		}
		if !dup {
			unique = append(unique, k)
		}
	}
	sort.Strings(unique)
	var unlocks []func()
	release := func() {
		for i := len(unlocks) - 1; i >= 0; i-- {
			unlocks[i]()
		}
	}
	for _, k := range unique {
		u, err := e.lockApp(k, session)
		if err != nil {
			release()
			return nil, err
		}
		unlocks = append(unlocks, u)
	}
	return release, nil
}

func allDisplaysBounds(fallback bounds) bounds {
	screens, err := crossScreens()
	if err != nil || len(screens) == 0 {
		return fallback
	}
	b := bounds{screens[0].X, screens[0].Y, screens[0].X + screens[0].W, screens[0].Y + screens[0].H}
	for _, s := range screens[1:] {
		b.x0 = math.Min(b.x0, s.X)
		b.y0 = math.Min(b.y0, s.Y)
		b.x1 = math.Max(b.x1, s.X+s.W)
		b.y1 = math.Max(b.y1, s.Y+s.H)
	}
	return b
}

func unionBounds(a, b bounds) bounds {
	return bounds{
		x0: math.Min(a.x0, b.x0),
		y0: math.Min(a.y0, b.y0),
		x1: math.Max(a.x1, b.x1),
		y1: math.Max(a.y1, b.y1),
	}
}

func pointInRect(x, y, rx, ry, rw, rh float64) bool {
	return x >= rx && y >= ry && x < rx+rw && y < ry+rh
}

// visiblePointInWindow keeps (x, y) when it already lies inside w. When an element extends
// past its window (such as a wide File Explorer Details row whose center sits past the right
// edge while its filename on the left is visible), it picks the center of the visible
// intersection instead of rejecting the drag (Windows 11, 2026-12-18).
func visiblePointInWindow(n *platform.Node, w platform.Window, x, y float64) (float64, float64, bool) {
	if pointInRect(x, y, w.X, w.Y, w.W, w.H) {
		return x, y, true
	}
	if n == nil || n.W <= 0 || n.H <= 0 {
		return x, y, false
	}
	ix0 := math.Max(n.X, w.X+4)
	iy0 := math.Max(n.Y, w.Y+4)
	ix1 := math.Min(n.X+n.W, w.X+w.W-4)
	iy1 := math.Min(n.Y+n.H, w.Y+w.H-4)
	if ix1-ix0 < 4 || iy1-iy0 < 4 {
		return x, y, false
	}
	return (ix0 + ix1) / 2, (iy0 + iy1) / 2, true
}

func (e *Engine) crossDrag(session string, a dragArgs) Result {
	o, flags, err := a.options()
	if err != nil {
		return errorResult("%v", err)
	}
	o.dropPause = crossDropPause

	// 1. Admit BOTH endpoints before locking either app.
	srcKey, srcApp, srcWin, err := e.admitDragEndpoint(session, byApp, a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	toDesktop := isDesktop(a.ToApp)
	dstKey, dstApp, dstWin := srcKey, srcApp, a.ToWindow
	if strings.TrimSpace(a.ToApp) != "" {
		dstKey, dstApp, dstWin, err = e.admitDragEndpoint(session, byAppOrDesktop, a.ToApp, a.ToWindow)
		if err != nil {
			return errorResult("%v", err)
		}
		if toDesktop {
			dstKey = control.Desktop.ID
		}
	}

	// 2. Resolve source and destination endpoints and confirm any risky or payment targets
	// before taking app locks or the foreground.
	src, err := resolveTarget(srcApp, srcWin)
	if err != nil {
		return errorResult("drag start: %v", err)
	}
	if !src.win.Onscreen || platform.AXWindowMinimized(src.app.PID, src.win.ID) {
		if e.inProgram() {
			return errorResult("drag start: window %d of %s is minimized or off-screen; restore it first with manage(\"unminimize\")", src.win.ID, src.app.Name)
		}
		return errorResult("drag start: window %d of %s is minimized or off-screen; restore it first with manage_window", src.win.ID, src.app.Name)
	}
	x1, y1, fromNode, err := resolvePoint(src, pointArgs{Element: a.FromElement, Target: a.FromTarget, X: a.FromX, Y: a.FromY}, false)
	if err == nil && a.FromElement == 0 && strings.TrimSpace(a.FromTarget) == "" && (a.FromX == nil || a.FromY == nil) {
		err = errors.New("pass from_element, from_target, or from_x and from_y")
	}
	if err != nil {
		return errorResult("drag start: %v", err)
	}
	var ok bool
	if x1, y1, ok = visiblePointInWindow(fromNode, src.win, x1, y1); !ok {
		return errorResult("drag start point (%.0f,%.0f) is outside the window of %s (scroll the element into view first); nothing was sent", x1, y1, src.app.Name)
	}

	var dst target
	var x2, y2 float64
	var toNode *platform.Node
	var deskView View
	var deskDisplay int
	var dstLabel string
	var deskItem bool
	var deskOwnerPID int
	if toDesktop {
		screens, serr := crossScreens()
		if serr != nil || a.ToDisplay < 0 || a.ToDisplay >= len(screens) {
			return errorResult("drag end: to_display must be 0..%d", max(0, len(screens)-1))
		}
		deskDisplay = a.ToDisplay
		d := screens[deskDisplay]
		deskView = NewView(d.X, d.Y, d.W, d.H)
		switch {
		case a.ToElement != 0:
			n, derr := crossDesktopInfo(int(a.ToElement))
			if derr != nil {
				return errorResult("drag end: %v; call get_desktop_state again", derr)
			}
			toNode = n
			deskItem = true
			deskOwnerPID = crossDesktopOwner(n.ID)
			x2, y2 = n.X+n.W/2, n.Y+n.H/2
			dstLabel = describe(toNode, target{view: deskView}, x2, y2) + " on Desktop"
		case a.ToX != nil && a.ToY != nil:
			if !deskView.Contains(*a.ToX, *a.ToY) {
				w, h := deskView.PixelSize()
				return errorResult("drag end: (%g,%g) is outside the %dx%d screenshot of display %d", *a.ToX, *a.ToY, w, h, deskDisplay)
			}
			x2, y2 = deskView.ToGlobal(*a.ToX, *a.ToY)
			dstLabel = fmt.Sprintf("(%d,%d) on Desktop", int(math.Round(*a.ToX)), int(math.Round(*a.ToY)))
			if hit := crossDesktopHit(x2, y2); hit != nil {
				toNode = hit
				dstLabel = describe(hit, target{view: deskView}, x2, y2) + " on Desktop"
				if !crossPointOnDesktop(x2, y2) {
					if owner := crossWindowOwnerAt(x2, y2); owner > 0 && crossIsDesktopShell(owner) {
						deskOwnerPID = owner
					}
				}
			}
		default:
			return errorResult("drag end: pass to_element or to_x and to_y for desktop")
		}
	} else {
		dst, err = resolveTarget(dstApp, dstWin)
		if err != nil {
			return errorResult("drag end: %v", err)
		}
		if !dst.win.Onscreen || platform.AXWindowMinimized(dst.app.PID, dst.win.ID) {
			if e.inProgram() {
				return errorResult("drag end: window %d of %s is minimized or off-screen; restore it first with manage(\"unminimize\")", dst.win.ID, dst.app.Name)
			}
			return errorResult("drag end: window %d of %s is minimized or off-screen; restore it first with manage_window", dst.win.ID, dst.app.Name)
		}
		x2, y2, toNode, err = resolvePoint(dst, pointArgs{Element: a.ToElement, Target: a.ToTarget, X: a.ToX, Y: a.ToY}, false)
		if err == nil && a.ToElement == 0 && strings.TrimSpace(a.ToTarget) == "" && (a.ToX == nil || a.ToY == nil) {
			err = errors.New("pass to_element, to_target, or to_x and to_y")
		}
		if err != nil {
			return errorResult("drag end: %v", err)
		}
		var dstOK bool
		if x2, y2, dstOK = visiblePointInWindow(toNode, dst.win, x2, y2); !dstOK {
			return errorResult("drag end point (%.0f,%.0f) is outside the window of %s (scroll the element into view first); nothing was sent", x2, y2, dst.app.Name)
		}
		dstLabel = fmt.Sprintf("%s in %s", describe(toNode, dst, x2, y2), dst.app.Name)
	}

	if err := platform.Reachable(src.app.PID); err != nil {
		return errorResult("drag start: %v", err)
	}
	if !toDesktop {
		if err := platform.Reachable(dst.app.PID); err != nil {
			return errorResult("drag end: %v", err)
		}
	}

	// Capture source and destination element identities (and row words) before confirmations
	// so any mutation while waiting on a confirmation card is caught before pressing or dropping,
	// and so confirmations bind to the exact row text and control role rather than a recycled id.
	srcSpot := spotOf(src, fromNode, pointArgs{X: a.FromX}, x1, y1)
	var srcWords []string
	if srcSpot != nil {
		srcWords = srcSpot.words
	} else if fromNode != nil && fromNode.ID != 0 {
		srcWords = rowWords(src.app.PID, src.win.ID, fromNode.ID)
	}
	var dstSpot *spot
	var dstWords []string
	if !toDesktop {
		dstSpot = spotOf(dst, toNode, pointArgs{X: a.ToX}, x2, y2)
		if dstSpot != nil {
			dstWords = dstSpot.words
		} else if toNode != nil && toNode.ID != 0 {
			dstWords = rowWords(dst.app.PID, dst.win.ID, toNode.ID)
		}
	}
	checkSrc := func() error { return recheckDragNode(src, srcSpot, fromNode, srcWords, x1, y1) }
	var checkDst func() error
	if !toDesktop {
		checkDst = func() error { return recheckDragNode(dst, dstSpot, toNode, dstWords, x2, y2) }
	}

	// Risky action and full-chain payment page confirmations bound to BOTH endpoints.
	if err := e.confirmCrossDragEndpoints(session, src, dst, srcKey, dstKey, toDesktop, fromNode, toNode, srcWords, dstWords, x1, y1, x2, y2); err != nil {
		return errorResult("%v", err)
	}

	// 3. Lock both apps in deterministic order to avoid deadlocks.
	unlock, err := e.lockApps(session, srcKey, dstKey)
	if err != nil {
		return errorResult("%v", err)
	}
	defer unlock()

	if err := e.shownKept(session, srcKey); err != nil {
		return errorResult("%v", err)
	}
	if dstKey != "" && dstKey != srcKey {
		if err := e.shownKept(session, dstKey); err != nil {
			return errorResult("%v", err)
		}
	}
	if err := checkSrc(); err != nil {
		return errorResult("drag start: %v", err)
	}
	if checkDst != nil {
		if err := checkDst(); err != nil {
			return errorResult("drag end: %v", err)
		}
	}

	srcName, dstName := src.app.Name, "Desktop"
	if !toDesktop {
		dstName = dst.app.Name
	}
	crossEnded := func() error {
		if err := e.ended(); err != nil {
			return err
		}
		if srcKey != "" {
			if err := e.stillAllowed(session, srcKey, srcName); err != nil {
				return err
			}
		}
		if dstKey != "" && dstKey != srcKey {
			if err := e.stillAllowed(session, dstKey, dstName); err != nil {
				return err
			}
		}
		return nil
	}
	src.ended = crossEnded
	if !toDesktop {
		dst.ended = crossEnded
	}

	// 4. Take before-probes of both source and destination before moving anything.
	e.acting()
	if e.ctl != nil {
		e.ctl.InvalidateRisky(windowPlace(src), appPlace(src.app), desktopOf(src.app))
		if toDesktop {
			e.ctl.InvalidateRisky("app:" + control.Desktop.ID)
		} else {
			e.ctl.InvalidateRisky(windowPlace(dst), appPlace(dst.app), desktopOf(dst.app))
		}
	}
	e.menus.touch(src.app.PID)
	srcProbe := e.takeProbe(src, x1, y1, true, true, nil)
	var dstProbe *probe
	var beforeDeskPNG []byte
	if toDesktop {
		dpw, dph := deskView.PixelSize()
		beforeDeskPNG, _ = platform.CaptureDisplay(deskDisplay, dpw, dph)
	} else {
		e.menus.touch(dst.app.PID)
		dstProbe = e.takeProbe(dst, x2, y2, true, true, nil)
	}
	forgetWindows()

	// 5. Execute the cross-window drag with the real pointer.
	var p press
	guards := crossDragGuards{
		toDesktop:    toDesktop,
		deskItem:     deskItem,
		deskOwnerPID: deskOwnerPID,
		toNode:       toNode,
		checkSrc:     checkSrc,
		checkDst:     checkDst,
	}
	if err := e.runCrossDrag(session, src, dst, guards, x1, y1, x2, y2, o, flags, crossEnded, &p); err != nil {
		e.cursorFail(session)
		return errorResult("drag failed: %v", err)
	}

	// 6. Read both source and destination back and report honestly.
	time.Sleep(200 * time.Millisecond)
	return e.crossDragReport(session, a, src, dst, toDesktop, deskDisplay, deskView, srcProbe, dstProbe, beforeDeskPNG, fromNode, toNode, dstLabel, x1, y1, x2, y2, p)
}

// sameNodeIdentity requires exact role, subrole (when known), and full label including digits
// so items like "Client 1" and "Client 2" are never treated as the same drag endpoint.
func sameNodeIdentity(was, now *platform.Node) bool {
	if was == nil || now == nil {
		return was == now
	}
	if now.Role != was.Role || now.Label != was.Label {
		return false
	}
	if was.Sub != "" && now.Sub != was.Sub {
		return false
	}
	return true
}

func sameDragRowWords(was, now []string) bool {
	return len(was) == len(now) && slices.Equal(was, now)
}

// recheckDragNode verifies that the source or destination element inspected before
// confirmation has not moved away, been renamed (including digit-only changes), or been
// covered by an intra-window overlay at (x, y) before pressing or dropping.
func recheckDragNode(t target, s *spot, orig *platform.Node, origWords []string, x, y float64) error {
	if s != nil {
		// Require the original element-id control itself to remain readable at (x, y); if it
		// disappeared, do not accept another same-name control that took its place.
		now, err := seeNode(t, s.n.ID)
		if err != nil || now == nil || !holdsPoint(now, x, y) || !sameNodeIdentity(s.n, now) {
			return errMoved
		}
		if len(s.words) > 0 && !sameDragRowWords(s.words, rowWords(t.app.PID, t.win.ID, now.ID)) {
			return errMoved
		}
		// Even when the original node still reports bounds containing (x, y), confirm the
		// topmost element at (x, y) inside the same window is still that exact node or one of
		// its descendants — never a separate same-role/same-name overlay, and stop when hit
		// testing cannot identify what is at (x, y).
		at, hitErr := elementAt(t.app.PID, t.win.ID, x, y)
		if hitErr != nil || at == nil || at.ID == 0 {
			return errMoved
		}
		if at.ID != now.ID && !isWithin(t.app.PID, t.win.ID, at.ID, now.ID) {
			return errMoved
		}
		return nil
	}
	if orig != nil {
		at, err := elementAt(t.app.PID, t.win.ID, x, y)
		if err != nil || at == nil || !sameNodeIdentity(orig, at) {
			return errMoved
		}
		if len(origWords) > 0 && (at.ID == 0 || !sameDragRowWords(origWords, rowWords(t.app.PID, t.win.ID, at.ID))) {
			return errMoved
		}
	}
	return nil
}

func dragEndpointDetail(prefix string, t target, key string, node *platform.Node, words []string, x, y float64) string {
	if node == nil {
		return fmt.Sprintf("%s:%s:%d:%.0f,%.0f", prefix, key, t.win.ID, x, y)
	}
	page := ""
	if node.Web {
		page = strings.Join(webURLsFor(t.app.PID, t.win.ID, node.ID), "|")
	}
	return fmt.Sprintf("%s:%s:%d:%d:%s:%s:%s:%s:%s", prefix, key, t.win.ID, node.ID, node.Role, node.Sub, shownName(*node), strings.Join(words, "\x1f"), page)
}

// confirmCrossDragEndpoints runs risky and nested payment page confirmations for both source
// and destination, binding each confirmation to BOTH endpoints' subjects, mutation places,
// control roles, and row text.
func (e *Engine) confirmCrossDragEndpoints(
	session string,
	src, dst target,
	srcKey, dstKey string,
	toDesktop bool,
	fromNode, toNode *platform.Node,
	srcWords, dstWords []string,
	x1, y1, x2, y2 float64,
) error {
	srcSubjects := nonEmpty(appKey(src.app), srcKey)
	srcPlaces := nonEmpty(windowPlace(src), webOf(src.app))
	var dstSubjects, dstPlaces []string
	if toDesktop {
		dstSubjects = []string{control.Desktop.ID}
		dstPlaces = []string{"app:" + control.Desktop.ID}
	} else {
		dstSubjects = nonEmpty(appKey(dst.app), dstKey)
		dstPlaces = nonEmpty(windowPlace(dst), webOf(dst.app))
	}
	bothPlaces := nonEmpty(append(slices.Clone(srcPlaces), dstPlaces...)...)

	srcDetail := dragEndpointDetail("from", src, srcKey, fromNode, srcWords, x1, y1)
	dstDetail := dragEndpointDetail("to", dst, dstKey, toNode, dstWords, x2, y2)
	dragKey := srcDetail + "\x00" + dstDetail

	if fromNode != nil {
		if err := e.confirmRiskyWith(session, src, "drag", shownName(*fromNode), fromNode, dstDetail, dstSubjects, dstPlaces); err != nil {
			return err
		}
	}
	if err := e.confirmPaymentWith(session, src, fromNode, dstSubjects, bothPlaces, dragKey, crossChromium(src.app.PID)); err != nil {
		return err
	}
	if toDesktop {
		if toNode != nil {
			deskTarget := target{app: platform.App{BundleID: control.Desktop.ID, Name: "Desktop"}}
			if err := e.confirmRiskyWith(session, deskTarget, "drop", shownName(*toNode), toNode, srcDetail, srcSubjects, srcPlaces); err != nil {
				return err
			}
		}
		return nil
	}
	if toNode != nil {
		if err := e.confirmRiskyWith(session, dst, "drop", shownName(*toNode), toNode, srcDetail, srcSubjects, srcPlaces); err != nil {
			return err
		}
	}
	return e.confirmPaymentWith(session, dst, toNode, srcSubjects, bothPlaces, dragKey, crossChromium(dst.app.PID))
}

type crossDragGuards struct {
	toDesktop    bool
	deskItem     bool
	deskOwnerPID int
	toNode       *platform.Node
	checkSrc     func() error
	checkDst     func() error
}

func (e *Engine) runCrossDrag(
	session string,
	src, dst target,
	guards crossDragGuards,
	x1, y1, x2, y2 float64,
	o pathOpts,
	flags uint64,
	crossEnded func() error,
	outPress *press,
) error {
	toDesktop := guards.toDesktop
	if err := crossAdminHolds(); err != nil {
		return err
	}
	letGo, err := crossLockFront(e)
	if err != nil {
		return err
	}
	defer letGo()
	if err := crossAdminHolds(); err != nil {
		return err
	}
	if err := crossEnded(); err != nil {
		return fmt.Errorf("%w; nothing was sent", err)
	}

	standDown(src.app.PID)
	if !toDesktop {
		standDown(dst.app.PID)
	}
	prev := crossUserFront(src.app.PID)
	mx, my := crossMouseLoc()

	// Start this drag's own input listener immediately so any stale interrupt flag left by a
	// previous macOS foreground call is cleared before we ever read interrupted(), and so user
	// input during activation, ready waits, or the demo cursor glide is caught immediately.
	endTap := crossKeysOnlyTo(src.app.PID)
	tapEnded := false
	stopTap := func() {
		if !tapEnded {
			tapEnded = true
			endTap()
		}
	}
	defer stopTap()

	frontAllowed := func() bool {
		fp := crossFrontmostPID()
		if fp == 0 || crossSameApp(src.app.PID, fp) {
			return true
		}
		if !toDesktop {
			return crossSameApp(dst.app.PID, fp)
		}
		if guards.deskOwnerPID > 0 && crossSameApp(guards.deskOwnerPID, fp) {
			return true
		}
		return crossIsDesktopShell(fp)
	}

	mouseMoved := func() bool {
		cx, cy := crossMouseLoc()
		return math.Hypot(cx-mx, cy-my) >= 8
	}

	sawSrc := false
	waitTakeover := func() bool {
		if interrupted() || mouseMoved() {
			return true
		}
		fp := crossFrontmostPID()
		if fp != 0 && crossSameApp(src.app.PID, fp) {
			sawSrc = true
		}
		if fp == 0 || frontAllowed() {
			return false
		}
		// While activation is still sliding in before src ever becomes frontmost, prev.pid may
		// still be in front; once src arrived, or if a third app takes focus, the user switched.
		if !sawSrc && prev.pid > 0 && crossSameApp(prev.pid, fp) {
			return false
		}
		return true
	}

	restoreFront := func() {
		if prev.pid == 0 {
			return
		}
		if prev.pid != src.app.PID || prev.window != 0 && prev.window != src.win.ID ||
			!toDesktop && (prev.pid != dst.app.PID || prev.window != 0 && prev.window != dst.win.ID) {
			crossRestore(prev)
		}
	}

	// Raise destination first so it sits directly behind source, uncovered at (x2, y2),
	// then bring source forward so it has the keyboard and sits on top at (x1, y1).
	if !toDesktop {
		if err := crossActivate(dst.app.PID, dst.win.ID); err != nil {
			if waitTakeover() {
				return errDragTakeover
			}
			restoreFront()
			return fmt.Errorf("could not bring destination %s forward: %w", dst.app.Name, err)
		}
		time.Sleep(120 * time.Millisecond)
		if waitTakeover() {
			return errDragTakeover
		}
	}
	if err := crossActivate(src.app.PID, src.win.ID); err != nil {
		if waitTakeover() {
			return errDragTakeover
		}
		restoreFront()
		return fmt.Errorf("could not bring source %s forward: %w", src.app.Name, err)
	}
	time.Sleep(120 * time.Millisecond)
	if waitTakeover() {
		return errDragTakeover
	}

	dstVisible := func() bool {
		if toDesktop {
			if guards.deskItem {
				// Desktop control selected by element id (e.g. Dock Trash, taskbar button):
				// require the exact control to still be at (x2, y2) and the topmost window
				// at that point to belong to that control's own process.
				if guards.toNode == nil || guards.deskOwnerPID <= 0 {
					return false
				}
				cur, err := crossDesktopInfo(guards.toNode.ID)
				if err != nil || cur == nil || !sameNodeIdentity(guards.toNode, cur) || !holdsPoint(cur, x2, y2) {
					return false
				}
				owner := crossWindowOwnerAt(x2, y2)
				return owner > 0 && crossSameApp(guards.deskOwnerPID, owner)
			}
			if guards.deskOwnerPID > 0 {
				owner := crossWindowOwnerAt(x2, y2)
				if owner <= 0 || !crossSameApp(guards.deskOwnerPID, owner) {
					return false
				}
			} else if !crossPointOnDesktop(x2, y2) {
				return false
			}
			nowHit := crossDesktopHit(x2, y2)
			if guards.toNode == nil {
				return nowHit == nil
			}
			return nowHit != nil && sameNodeIdentity(guards.toNode, nowHit)
		}
		return crossPointIn(dst.app.PID, dst.win.ID, x2, y2) && dst.checkWindow(x2, y2) == nil
	}

	// Wait until source has keyboard focus and BOTH endpoints are uncovered.
	ready := func() (why string, ok bool) {
		if !crossKeyboardIn(src.app.PID, src.win.ID) {
			return fmt.Sprintf("window %d of %s did not take the keyboard", src.win.ID, src.app.Name), false
		}
		if !crossPointIn(src.app.PID, src.win.ID, x1, y1) || src.checkWindow(x1, y1) != nil {
			return fmt.Sprintf("start point (%.0f,%.0f) is not uncovered on %s (covered or on another desktop)", x1, y1, src.app.Name), false
		}
		if !dstVisible() {
			if toDesktop {
				return fmt.Sprintf("destination point (%.0f,%.0f) on the desktop is covered or changed; move or resize windows first with manage_window", x2, y2), false
			}
			return fmt.Sprintf("destination point (%.0f,%.0f) on %s is covered (possibly by %s or on another desktop); move or resize windows side by side with manage_window first", x2, y2, dst.app.Name, src.app.Name), false
		}
		return "", true
	}
	why, ok := ready()
	for deadline := time.Now().Add(2500 * time.Millisecond); !ok && time.Now().Before(deadline); why, ok = ready() {
		if waitTakeover() {
			return errDragTakeover
		}
		if err := crossEnded(); err != nil {
			restoreFront()
			return fmt.Errorf("%w; nothing was sent", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ok {
		if waitTakeover() {
			return errDragTakeover
		}
		restoreFront()
		return fmt.Errorf("%s; nothing was sent", why)
	}
	if waitTakeover() {
		return errDragTakeover
	}
	if err := crossEnded(); err != nil {
		restoreFront()
		return fmt.Errorf("%w; nothing was sent", err)
	}

	b := allDisplaysBounds(unionBounds(windowBounds(src), bounds{x2 - 1, y2 - 1, x2 + 1, y2 + 1}))
	p := makePress(x1, y1, x2, y2, o, b, newRand())
	*outPress = p

	if interrupted() || !frontAllowed() || mouseMoved() {
		return errDragTakeover
	}

	crossMoveCursor(e, session, x1, y1, src.win.ID)
	// Re-check after the demo cursor glide (up to 900 ms): if the user moved the mouse,
	// typed, or switched away while the overlay cursor moved, stop before touching the pointer.
	if interrupted() || !frontAllowed() || !keyboardStays(src.app.PID, src.win.ID) || mouseMoved() {
		return errDragTakeover
	}

	track := newDragPathTracker(p.pts, x1, y1)
	userTookOver := func(i int, checkKB bool) bool {
		if interrupted() || !frontAllowed() {
			return true
		}
		if checkKB && !keyboardStays(src.app.PID, src.win.ID) {
			return true
		}
		px, py := crossMouseLoc()
		return track.offPath(px, py, i)
	}

	cancelProgrammatic := func(cause error, i int) error {
		if userTookOver(i, i == 0) {
			return errDragTakeover
		}
		if i > 0 {
			stopTap()
			if userTookOver(i, false) {
				return errDragTakeover
			}
			crossHIDCombo(platform.KeyEscape, 0)
			time.Sleep(20 * time.Millisecond)
			return platform.Retreat(cause)
		}
		return cause
	}

	e.inFront.Store(true)
	e.cursorPress(session, p)
	placePointer(x1, y1)
	err = crossHIDPress(p.pts, p.up, 0, flags, func(i int) (retErr error) {
		defer func() {
			if retErr == nil && i < len(p.pts) {
				track.markSent(i)
			}
		}()
		if userTookOver(i, i == 0) {
			return errDragTakeover
		}
		if err := crossEnded(); err != nil {
			return cancelProgrammatic(err, i)
		}
		if i == 0 {
			if !crossPointIn(src.app.PID, src.win.ID, x1, y1) || src.checkWindow(x1, y1) != nil {
				return cancelProgrammatic(errCovered, i)
			}
			if !dstVisible() {
				return cancelProgrammatic(errCovered, i)
			}
			if guards.checkSrc != nil {
				if err := guards.checkSrc(); err != nil {
					return cancelProgrammatic(err, i)
				}
			}
			if guards.checkDst != nil {
				if err := guards.checkDst(); err != nil {
					return cancelProgrammatic(err, i)
				}
			}
			if userTookOver(i, true) {
				return errDragTakeover
			}
			return nil
		}
		// Right before the final dwell and right before release at the destination, confirm the
		// drop target is still uncovered and unchanged so nothing drops onto a wrong window or item.
		if i == len(p.pts)-1 || i == len(p.pts) {
			if !dstVisible() {
				return cancelProgrammatic(errCovered, i)
			}
			if guards.checkDst != nil {
				if err := guards.checkDst(); err != nil {
					return cancelProgrammatic(err, i)
				}
			}
			if userTookOver(i, false) {
				return errDragTakeover
			}
		}
		return nil
	})
	e.inFront.Store(false)
	if errors.Is(err, errDragTakeover) {
		stopTap()
		crossReleaseMods()
		return err
	}
	afterX, afterY := crossMouseLoc()
	time.Sleep(crossSettleDelay)
	stopTap()
	crossReleaseMods()
	nowX, nowY := crossMouseLoc()
	if interrupted() || !frontAllowed() || math.Hypot(nowX-afterX, nowY-afterY) >= 8 {
		return err
	}
	restoreFront()
	crossWarpMouse(mx, my)
	return err
}

// dragReadoutLag bounds how far back in time WindowServer's reported pointer location may
// lag behind posted synthetic drag events during active motion. Measured on macOS 27.2
// (2026-12-18) when Finder starts a file drag preview: readout lagged 20 ms (2 steps at
// 10 ms/step = ~49 pt on a 600 pt straight drag) while staying exactly on the posted path.
// 60 ms covers realistic compositor lag while still stopping promptly if the user holds
// the mouse still, and monotonic arc-length tracking still catches any backward pull
// inside the lag window on the very step it happens.
const dragReadoutLag = 0.06

type dragPathTracker struct {
	pts     []platform.PathPoint
	cumLen  []float64
	sentAt  []time.Time
	x1, y1  float64
	maxProg float64
}

func newDragPathTracker(pts []platform.PathPoint, x1, y1 float64) *dragPathTracker {
	cum := make([]float64, len(pts))
	for k := 1; k < len(pts); k++ {
		cum[k] = cum[k-1] + math.Hypot(pts[k].X-pts[k-1].X, pts[k].Y-pts[k-1].Y)
	}
	return &dragPathTracker{
		pts:    pts,
		cumLen: cum,
		sentAt: make([]time.Time, len(pts)),
		x1:     x1,
		y1:     y1,
	}
}

func (t *dragPathTracker) markSent(i int) {
	if i >= 0 && i < len(t.sentAt) {
		t.sentAt[i] = crossNow()
	}
}

// elapsedSince returns how long has passed since step k was posted, using the larger of
// actual wall time since markSent(k) and the scheduled path delta so a real system stall
// expires older segments even when scheduled timestamps are only 10 ms apart.
func (t *dragPathTracker) elapsedSince(k int, curAt float64, now time.Time) float64 {
	elapsed := curAt - t.pts[k].At
	if k >= 0 && k < len(t.sentAt) && !t.sentAt[k].IsZero() {
		if real := now.Sub(t.sentAt[k]).Seconds(); real > elapsed {
			elapsed = real
		}
	}
	return elapsed
}

// projectOnSegment returns the Euclidean distance from (px, py) to segment (ax, ay)-(bx, by)
// and the distance along the segment from (ax, ay) to the closest point.
func projectOnSegment(px, py, ax, ay, bx, by float64) (dist, along float64) {
	dx, dy := bx-ax, by-ay
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return math.Hypot(px-ax, py-ay), 0
	}
	t := ((px-ax)*dx + (py-ay)*dy) / l2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return math.Hypot(px-(ax+t*dx), py-(ay+t*dy)), t * math.Sqrt(l2)
}

// offPath reports whether the real pointer (px, py) has left UCU's recent drag trajectory
// by 8 pt or more, or reversed along the path by 8 pt or more. Stationary checkpoints —
// before press (i == 0), right after mouse-down (i == 1), during destination dwell
// (repeated endpoint after resting >= 50 ms), and right before release (i >= len(pts)) —
// compare directly to the stationary point so any movement during dwell stops immediately.
// During active motion (2 <= i < len(pts)), it searches posted segments whose elapsed time
// (max of actual send-to-now duration and scheduled delta) is within dragReadoutLag and
// requires monotonic forward progress along the path (reversing by >= 8 pt stops at once).
func (t *dragPathTracker) offPath(px, py float64, i int) bool {
	switch {
	case i == 0 || len(t.pts) == 0:
		return math.Hypot(px-t.x1, py-t.y1) >= 8
	case i == 1:
		return math.Hypot(px-t.pts[0].X, py-t.pts[0].Y) >= 8
	case i >= len(t.pts):
		last := t.pts[len(t.pts)-1]
		return math.Hypot(px-last.X, py-last.Y) >= 8
	}
	prev, cur := t.pts[i-1], t.pts[i]
	if math.Hypot(cur.X-prev.X, cur.Y-prev.Y) < 0.5 && cur.At-prev.At >= 0.05 {
		return math.Hypot(px-prev.X, py-prev.Y) >= 8
	}
	now := crossNow()
	if t.elapsedSince(i-1, cur.At, now) > dragReadoutLag+1e-9 {
		if math.Hypot(px-prev.X, py-prev.Y) >= 8 {
			return true
		}
		_, along := projectOnSegment(px, py, t.pts[i-2].X, t.pts[i-2].Y, prev.X, prev.Y)
		prog := t.cumLen[i-2] + along
		if t.maxProg-prog >= 8-1e-9 {
			return true
		}
		if prog > t.maxProg {
			t.maxProg = prog
		}
		return false
	}
	minDist := math.Inf(1)
	bestProg := 0.0
	for k := i - 1; k >= 1; k-- {
		if t.elapsedSince(k, cur.At, now) > dragReadoutLag+1e-9 {
			break
		}
		d, along := projectOnSegment(px, py, t.pts[k-1].X, t.pts[k-1].Y, t.pts[k].X, t.pts[k].Y)
		if d < minDist {
			minDist = d
			bestProg = t.cumLen[k-1] + along
		}
	}
	if minDist >= 8 || t.maxProg-bestProg >= 8-1e-9 {
		return true
	}
	if bestProg > t.maxProg {
		t.maxProg = bestProg
	}
	return false
}

func (e *Engine) crossDragReport(
	session string,
	a dragArgs,
	src, dst target,
	toDesktop bool,
	deskDisplay int,
	deskView View,
	srcProbe, dstProbe *probe,
	beforeDeskPNG []byte,
	fromNode, toNode *platform.Node,
	dstLabel string,
	x1, y1, x2, y2 float64,
	p press,
) Result {
	// Observe destination first (with a brief retry for async drop processing).
	var dstSnap *platform.Snapshot
	var dstPNG []byte
	var dstChanged, dstPicChanged bool
	var dstLine string
	var dstDiffText string

	if toDesktop {
		dpw, dph := deskView.PixelSize()
		dstPNG, _ = platform.CaptureDisplay(deskDisplay, dpw, dph)
		px, py := deskView.ToPixel(x2, y2)
		if c := comparePictures(beforeDeskPNG, dstPNG, px, py); c.near || c.far {
			dstPicChanged = true
			dstLine = fmt.Sprintf("Destination (Desktop): display picture changed near (%d,%d); check the screenshot to confirm whether the item landed.", px, py)
		} else {
			dstLine = "Destination (Desktop): no visible change on the desktop."
		}
	} else {
		quietDst := platform.Quiet(dst.app.PID)
		if !quietDst {
			for deadline := time.Now().Add(600 * time.Millisecond); ; time.Sleep(80 * time.Millisecond) {
				dstSnap, _ = treeOf(dst.app.PID, dst.win.ID, maxNodes, 0, 0)
				if dstSnap != nil && dstProbe != nil && (dstProbe.changedElements(dstSnap) > 0 && !dstProbe.onlyFocus(dstSnap, true) || !sameWindows(dstProbe.windows, dstProbe.windowsNow())) {
					break
				}
				if time.Now().After(deadline) {
					break
				}
			}
		}
		pw, ph := dst.view.PixelSize()
		dstPNG, _ = platform.CaptureWindow(dst.win.ID, pw, ph)
		if quietDst && dstProbe != nil && dstProbe.png != nil {
			for looks := 1; looks <= 4 && dstPNG != nil && !dstProbe.shows(dstPNG, looks); looks++ {
				time.Sleep(200 * time.Millisecond)
				dstPNG, _ = platform.CaptureWindow(dst.win.ID, pw, ph)
			}
		}

		dstNowWins := map[uint32]platform.Window(nil)
		if dstProbe != nil {
			dstNowWins = dstProbe.windowsNow()
		}
		openedDst := openedWindowsText(dstProbe, dstNowWins)
		changedElems := 0
		onlyFocusDst := false
		if dstProbe != nil && dstSnap != nil {
			changedElems = dstProbe.changedElements(dstSnap)
			onlyFocusDst = changedElems > 0 && dstProbe.onlyFocus(dstSnap, true)
		}
		if changedElems > 0 && !onlyFocusDst {
			dstChanged = true
			dstLine = fmt.Sprintf("Destination (%s): %d element(s) changed.%s", dst.app.Name, changedElems, openedDst)
		} else if openedDst != "" {
			dstChanged = true
			dstLine = fmt.Sprintf("Destination (%s): window list changed.%s", dst.app.Name, openedDst)
		} else if dstProbe != nil {
			c := comparePictures(dstProbe.png, dstPNG, dstProbe.px, dstProbe.py)
			switch {
			case c.near || c.far:
				dstPicChanged = true
				if quietDst {
					dstLine = fmt.Sprintf("Destination (%s): window picture changed (this app exposes no elements; check the screenshot to confirm whether it landed).", dst.app.Name)
				} else if onlyFocusDst {
					dstLine = fmt.Sprintf("Destination (%s): focus and window picture changed, but no new content appeared in the element tree; check the screenshot.", dst.app.Name)
				} else {
					dstLine = fmt.Sprintf("Destination (%s): window picture changed, with no element tree change; check the screenshot.", dst.app.Name)
				}
			case onlyFocusDst:
				dstLine = fmt.Sprintf("Destination (%s): only focus or selection changed; no dropped content was detected.", dst.app.Name)
			default:
				dstLine = fmt.Sprintf("Destination (%s): no visible change.", dst.app.Name)
			}
		} else {
			dstLine = fmt.Sprintf("Destination (%s): could not compare before and after.", dst.app.Name)
		}

		if dstSnap != nil && session != "" {
			d, known := e.diffSince(session, dst.key(), dstSnap)
			if known && !d.empty() {
				dstDiffText = stateText(dst, dstSnap, shotOmitted, stateExtra{only: d.touched, gone: d.gone, brief: true, second: true})
			} else if dstChanged {
				dstDiffText = stateText(dst, dstSnap, shotOmitted, stateExtra{brief: true, second: true})
			}
		}
	}

	// Observe source window as well.
	var srcSnap *platform.Snapshot
	var srcPNG []byte
	var srcLine string
	var srcDiffText string
	quietSrc := platform.Quiet(src.app.PID)
	if !quietSrc {
		srcSnap, _ = treeOf(src.app.PID, src.win.ID, maxNodes, 0, 0)
	}
	spw, sph := src.view.PixelSize()
	srcPNG, _ = platform.CaptureWindow(src.win.ID, spw, sph)
	srcNowWins := map[uint32]platform.Window(nil)
	if srcProbe != nil {
		srcNowWins = srcProbe.windowsNow()
	}
	openedSrc := openedWindowsText(srcProbe, srcNowWins)
	srcChangedElems := 0
	srcOnlyFocus := false
	if srcProbe != nil && srcSnap != nil {
		srcChangedElems = srcProbe.changedElements(srcSnap)
		srcOnlyFocus = srcChangedElems > 0 && srcProbe.onlyFocus(srcSnap, true)
	}
	switch {
	case srcChangedElems > 0 && !srcOnlyFocus:
		srcLine = fmt.Sprintf("Source (%s): %d element(s) changed.%s", src.app.Name, srcChangedElems, openedSrc)
	case openedSrc != "":
		srcLine = fmt.Sprintf("Source (%s): window list changed.%s", src.app.Name, openedSrc)
	case srcOnlyFocus:
		srcLine = fmt.Sprintf("Source (%s): only selection or focus changed (normal for a copy, or if nothing moved).", src.app.Name)
	case srcProbe != nil && func() bool { c := comparePictures(srcProbe.png, srcPNG, srcProbe.px, srcProbe.py); return c.near || c.far }():
		srcLine = fmt.Sprintf("Source (%s): window picture changed.", src.app.Name)
	default:
		srcLine = fmt.Sprintf("Source (%s): no visible change.", src.app.Name)
	}
	if srcSnap != nil && session != "" {
		d, known := e.diffSince(session, src.key(), srcSnap)
		if known && !d.empty() {
			srcDiffText = stateText(src, srcSnap, shotOmitted, stateExtra{only: d.touched, gone: d.gone, brief: true})
		}
	}

	// Honest overall verdict: only claim confirmed when the destination itself showed a
	// concrete non-focus element change or opened a window.
	var verdict string
	var did *bool
	switch {
	case dstChanged:
		verdict = "Result: confirmed, destination changed."
		did = told(true)
	case dstPicChanged:
		verdict = "Result: not certain: the destination's picture changed, but it cannot be confirmed from elements alone whether the drop landed; check the screenshot."
		did = nil
	default:
		verdict = "Result: not confirmed: no visible change was seen at the destination, so whether the drop landed is not known; check the screenshot."
		did = told(false)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Dragged %s in %s to %s in %.1f s via %s.\n", describe(fromNode, src, x1, y1), src.app.Name, dstLabel, p.up, foregroundMethod)
	b.WriteString(verdict + "\n")
	b.WriteString(srcLine + "\n")
	b.WriteString(dstLine + "\n")
	if srcDiffText != "" {
		b.WriteString(srcDiffText)
	}
	if dstDiffText != "" {
		b.WriteString(dstDiffText)
	}

	r := Result{Text: b.String(), changed: did}
	wantShot := a.Screenshot == nil && !dstChanged || a.Screenshot != nil && *a.Screenshot
	if wantShot && dstPNG != nil {
		r.Images = [][]byte{dstPNG}
	}
	return r
}

func openedWindowsText(p *probe, now map[uint32]platform.Window) string {
	if p == nil || p.windows == nil || now == nil {
		return ""
	}
	var b strings.Builder
	for id, w := range now {
		if _, ok := p.windows[id]; !ok {
			fmt.Fprintf(&b, " Opened window %d %q (pass window=%d to work in it).", id, w.Title, id)
		}
	}
	for id, w := range p.windows {
		if _, ok := now[id]; !ok {
			fmt.Fprintf(&b, " Closed window %d %q.", id, w.Title)
		}
	}
	return b.String()
}
