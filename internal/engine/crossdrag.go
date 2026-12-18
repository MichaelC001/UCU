package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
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
			n, derr := platform.AXInfo(0, 0, int(a.ToElement))
			if derr != nil {
				return errorResult("drag end: %v; call get_desktop_state again", derr)
			}
			toNode = n
			x2, y2 = n.X+n.W/2, n.Y+n.H/2
			dstLabel = describe(toNode, target{view: deskView}, x2, y2) + " on Desktop"
		case a.ToX != nil && a.ToY != nil:
			if !deskView.Contains(*a.ToX, *a.ToY) {
				w, h := deskView.PixelSize()
				return errorResult("drag end: (%g,%g) is outside the %dx%d screenshot of display %d", *a.ToX, *a.ToY, w, h, deskDisplay)
			}
			x2, y2 = deskView.ToGlobal(*a.ToX, *a.ToY)
			dstLabel = fmt.Sprintf("(%d,%d) on Desktop", int(math.Round(*a.ToX)), int(math.Round(*a.ToY)))
		default:
			return errorResult("drag end: pass to_element or to_x and to_y for desktop")
		}
	} else {
		dst, err = resolveTarget(dstApp, dstWin)
		if err != nil {
			return errorResult("drag end: %v", err)
		}
		if !dst.win.Onscreen || platform.AXWindowMinimized(dst.app.PID, dst.win.ID) {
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

	// Risky action and payment page confirmations on BOTH source and destination.
	srcDetail := fmt.Sprintf("from:%s:%d:%.0f,%.0f", srcKey, src.win.ID, x1, y1)
	if fromNode != nil {
		srcDetail = fmt.Sprintf("from:%s:%d:%d:%s", srcKey, src.win.ID, fromNode.ID, shownName(*fromNode))
	}
	dstDetail := fmt.Sprintf("to:%s:%d:%.0f,%.0f", dstKey, dst.win.ID, x2, y2)
	if toNode != nil {
		dstDetail = fmt.Sprintf("to:%s:%d:%d:%s", dstKey, dst.win.ID, toNode.ID, shownName(*toNode))
	}
	if fromNode != nil {
		if err := e.confirmRisky(session, src, "drag", shownName(*fromNode), fromNode, dstDetail); err != nil {
			return errorResult("%v", err)
		}
		if err := e.confirmPayment(session, src, fromNode); err != nil {
			return errorResult("%v", err)
		}
	} else if platform.Chromium(src.app.PID) {
		if err := e.confirmPayment(session, src, pageOf(src)); err != nil {
			return errorResult("%v", err)
		}
	}
	if toDesktop {
		if toNode != nil {
			if err := e.confirmRisky(session, target{app: platform.App{BundleID: control.Desktop.ID, Name: "Desktop"}}, "drop", shownName(*toNode), toNode, srcDetail); err != nil {
				return errorResult("%v", err)
			}
		}
	} else if toNode != nil {
		if err := e.confirmRisky(session, dst, "drop", shownName(*toNode), toNode, srcDetail); err != nil {
			return errorResult("%v", err)
		}
		if err := e.confirmPayment(session, dst, toNode); err != nil {
			return errorResult("%v", err)
		}
	} else if platform.Chromium(dst.app.PID) {
		if err := e.confirmPayment(session, dst, pageOf(dst)); err != nil {
			return errorResult("%v", err)
		}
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
	if err := e.runCrossDrag(session, src, dst, toDesktop, toNode != nil, x1, y1, x2, y2, o, flags, crossEnded, &p); err != nil {
		e.cursorFail(session)
		return errorResult("drag failed: %v", err)
	}

	// 6. Read both source and destination back and report honestly.
	time.Sleep(200 * time.Millisecond)
	return e.crossDragReport(session, a, src, dst, toDesktop, deskDisplay, deskView, srcProbe, dstProbe, beforeDeskPNG, fromNode, toNode, dstLabel, x1, y1, x2, y2, p)
}

func (e *Engine) runCrossDrag(
	session string,
	src, dst target,
	toDesktop, deskItem bool,
	x1, y1, x2, y2 float64,
	o pathOpts,
	flags uint64,
	crossEnded func() error,
	outPress *press,
) error {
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
			restoreFront()
			return fmt.Errorf("could not bring destination %s forward: %w", dst.app.Name, err)
		}
		time.Sleep(120 * time.Millisecond)
	}
	if err := crossActivate(src.app.PID, src.win.ID); err != nil {
		restoreFront()
		return fmt.Errorf("could not bring source %s forward: %w", src.app.Name, err)
	}
	time.Sleep(120 * time.Millisecond)

	dstVisible := func() bool {
		if toDesktop {
			if deskItem {
				// A desktop control (e.g. Dock Trash) is above normal windows; accept bare
				// desktop or any non-app overlay, refuse if covered by an unrelated window.
				if crossPointOnDesktop(x2, y2) {
					return true
				}
				owner := platform.WindowOwnerAt(x2, y2)
				return owner == 0 || !crossSameApp(src.app.PID, owner)
			}
			return crossPointOnDesktop(x2, y2)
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
				return fmt.Sprintf("destination point (%.0f,%.0f) on the desktop is covered by a window; move or resize windows first with manage_window", x2, y2), false
			}
			return fmt.Sprintf("destination point (%.0f,%.0f) on %s is covered (possibly by %s or on another desktop); move or resize windows side by side with manage_window first", x2, y2, dst.app.Name, src.app.Name), false
		}
		return "", true
	}
	why, ok := ready()
	for deadline := time.Now().Add(2500 * time.Millisecond); !ok && time.Now().Before(deadline); why, ok = ready() {
		time.Sleep(100 * time.Millisecond)
	}
	if !ok {
		restoreFront()
		return fmt.Errorf("%s; nothing was sent", why)
	}
	if err := crossEnded(); err != nil {
		restoreFront()
		return fmt.Errorf("%w; nothing was sent", err)
	}

	b := allDisplaysBounds(unionBounds(windowBounds(src), bounds{x2 - 1, y2 - 1, x2 + 1, y2 + 1}))
	p := makePress(x1, y1, x2, y2, o, b, newRand())
	*outPress = p

	e.moveCursor(session, x1, y1, src.win.ID)
	endTap := crossKeysOnlyTo(src.app.PID)
	tapEnded := false
	stopTap := func() {
		if !tapEnded {
			tapEnded = true
			endTap()
		}
	}

	cancelActiveDrag := func() {
		stopTap()
		crossHIDCombo(platform.KeyEscape, 0)
		time.Sleep(20 * time.Millisecond)
	}

	frontAllowed := func() bool {
		fp := crossFrontmostPID()
		if fp == 0 || crossSameApp(src.app.PID, fp) {
			return true
		}
		if !toDesktop && crossSameApp(dst.app.PID, fp) {
			return true
		}
		return toDesktop
	}

	e.inFront.Store(true)
	e.cursorPress(session, p)
	placePointer(x1, y1)
	err = crossHIDPress(p.pts, p.up, 0, flags, func(i int) error {
		if err := crossEnded(); err != nil {
			if i > 0 {
				cancelActiveDrag()
			}
			return err
		}
		if interrupted() {
			if i > 0 {
				cancelActiveDrag()
			}
			return errLeft
		}
		if i == 0 {
			if !keyboardStays(src.app.PID, src.win.ID) {
				return errLeft
			}
			if !crossPointIn(src.app.PID, src.win.ID, x1, y1) || src.checkWindow(x1, y1) != nil {
				return errCovered
			}
			if !dstVisible() {
				return errCovered
			}
			return nil
		}
		if !frontAllowed() {
			cancelActiveDrag()
			return errLeft
		}
		// Right before the final dwell and release at the destination, confirm the drop target
		// is still uncovered so nothing is dropped onto a window that appeared meanwhile.
		if (i == len(p.pts)-1 || i == len(p.pts)) && !dstVisible() {
			cancelActiveDrag()
			return errCovered
		}
		return nil
	})
	e.inFront.Store(false)
	time.Sleep(150 * time.Millisecond)
	stopTap()
	crossReleaseMods()

	if errors.Is(err, errLeft) {
		x, y := crossMouseLoc()
		if n := len(p.pts); n > 0 && math.Hypot(x-p.pts[n-1].X, y-p.pts[n-1].Y) < 2 {
			crossWarpMouse(mx, my)
		}
		return err
	}
	restoreFront()
	crossWarpMouse(mx, my)
	return err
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
