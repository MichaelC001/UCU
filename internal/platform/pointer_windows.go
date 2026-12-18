package platform

import (
	"errors"
	"math"
	"time"
	"unsafe"
)

// Pointer input in the background: mouse and wheel messages posted to the child window
// under the point, leaving the user's pointer and foreground window untouched.

// SkyLightAvailable is the macOS check for routing events to one window; on Windows
// posting to a window always is.
func SkyLightAvailable() bool { return true }

var procClientToScreen = user32.NewProc("ClientToScreen")

// backgroundPointerModifiers converts modifier flags into Win32 MK_* wParam bits for
// posted mouse messages, rejecting modifiers that posted messages cannot carry.
func backgroundPointerModifiers(flags uint64) (uintptr, error) {
	if flags&^(FlagControl|FlagShift) != 0 {
		return 0, errors.New("background pointer events only support Ctrl and Shift on Windows; use foreground=true for other modifiers")
	}
	var mods uintptr
	if flags&FlagShift != 0 {
		mods |= mkShift
	}
	if flags&FlagControl != 0 {
		mods |= mkControl
	}
	return mods, nil
}

// deepestChild is the innermost visible, enabled child window of root at a screen point.
func deepestChild(root hwnd, x, y int32) hwnd {
	cur := root
	for range 16 {
		p := point{x, y}
		procScreenToClient.Call(uintptr(cur), uintptr(unsafe.Pointer(&p)))
		c, _, _ := procChildWindowFromPointEx.Call(uintptr(cur), uintptr(uint32(p.X))|uintptr(uint32(p.Y))<<32,
			cwpSkipInvisible|cwpSkipDisabled|cwpSkipTransparent)
		if c == 0 || hwnd(c) == cur {
			break
		}
		cur = hwnd(c)
	}
	return cur
}

// clientLParam is a screen point as the window's mouse messages carry it. Both this and
// screenLParam are in physical pixels whatever the window's awareness of the scale: Windows
// converts the point of every posted mouse message, the wheel's too, to the units of the
// window it is for (measured for all kinds of awareness at 200%, Windows 11 22631, 2026-12-14).
func clientLParam(h hwnd, x, y float64) uintptr {
	var o point
	procClientToScreen.Call(uintptr(h), uintptr(unsafe.Pointer(&o)))
	return screenLParam(x-float64(o.X), y-float64(o.Y))
}

func screenLParam(x, y float64) uintptr {
	return uintptr(uint16(int16(math.Round(x)))) | uintptr(uint16(int16(math.Round(y))))<<16
}

func mouseMessages(button int) (down, up, dbl uint32, mk uintptr) {
	if button == 1 {
		return wmRButtonDown, wmRButtonUp, wmRButtonDbl, mkRButton
	}
	return wmLButtonDown, wmLButtonUp, wmLButtonDbl, mkLButton
}

// errRealPointer is for Sublime Text and Sublime Merge, which ask the system where the
// pointer is instead of reading it in the message: a click sent to the end of line 4 selected
// line 6, under the user's pointer, and the text typed next replaced it (2026-12-12).
var errRealPointer = errors.New("this app acts where the user's own pointer is, wherever a click is sent, so nothing was sent. " +
	"Pass foreground=true, which takes the real pointer there once the user pauses, or work by keyboard: press_key and type_text do reach it in the background")

// forPointer is the window pointer events are for, ready to take them.
func forPointer(t Target) (hwnd, error) {
	root := hwnd(t.Window)
	if !root.valid() {
		return 0, errors.New("the window is gone")
	}
	if err := Reachable(root.pid()); err != nil {
		return 0, err
	}
	if root.class() == "PX_WINDOW_CLASS" {
		return 0, errRealPointer
	}
	forInput(root)
	return root, nil
}

// Click posts a click at a global point to the window under it, inside the target window.
// Button 0 is left, 1 is right.
func Click(t Target, x, y float64, button, count int, primer, key bool) error {
	root, err := forPointer(t)
	if err != nil {
		return err
	}
	// A browser's own bar takes the focus on a click only while its window is the active one
	// of its thread (FocusManager::SetFocusedViewWithReason), which one sent back from the front
	// is not: an address was written into the address field, and the Return after it went to the
	// page (2026-12-12).
	if root.chromium() && pageAt(root, x, y) == 0 {
		focusPage(root)
	}
	h := deepestChild(root, int32(math.Round(x)), int32(math.Round(y)))
	noteExplorerClick(root, h)
	lp := clientLParam(h, x, y)
	down, up, dbl, mk := mouseMessages(button)
	dblClicks := classStyle(h)&csDblClks != 0
	// Not under shielded: a control takes the focus on a click, and Windows refuses it to a
	// window whose top-level window is disabled; a list box then ignored the click, and
	// Notepad's editor never got the focus (2026-12-12).
	user := holdFront(root)
	posted := 0
	for i := range max(count, 1) {
		m := down
		if i%2 == 1 && dblClicks {
			m = dbl
		}
		if err := t.check(); err != nil {
			user.keep()
			return err
		}
		// Nothing comes between the move and the press: Windows tells the control at once that
		// the pointer, which is elsewhere, has left it, and a .NET link is no longer pressed
		// (LinkLabel, 2026-12-14: with the check between them, two presses of two).
		if i == 0 {
			postMessage(h, wmMouseMove, 0, lp)
			posted++
		}
		postMessage(h, m, mk, lp)
		postMessage(h, up, 0, lp)
		posted += 2
	}
	flush(h, posted)
	user.keep()
	return nil
}

// PointerPlacesCaret: a click posted to a classic or rich edit control puts its caret where
// it lands, and gives it its app's focus (Notepad, 2026-12-12).
func PointerPlacesCaret() bool { return true }

func classStyle(h hwnd) uintptr {
	v, _, _ := procGetClassLongPtrW.Call(uintptr(h), negIndex(gclStyle))
	return v
}

// Scroll scrolls at a global point; positive dy scrolls the content down the window (the
// wheel turned away from the user). The element there scrolls through its scroll pattern
// when it has one; otherwise wheel turns are posted, three lines each, about 60 pixels at
// 96 dpi.
func Scroll(t Target, x, y float64, dx, dy int) error {
	root, err := forPointer(t)
	if err != nil {
		return err
	}
	if took, err := scrollPattern(t, root, x, y, dx, dy); took {
		return err
	}
	h := deepestChild(root, int32(math.Round(x)), int32(math.Round(y)))
	perTurn := 60 * monitorScale(root)
	lp := screenLParam(x, y)
	send := func(msg uint32, px int) error {
		turns := int(math.Round(math.Abs(float64(px)) / perTurn))
		if px != 0 && turns == 0 {
			turns = 1
		}
		delta := int16(120)
		if px < 0 {
			delta = -120
		}
		for range min(turns, 60) {
			if err := t.check(); err != nil {
				return err
			}
			postMessage(h, msg, uintptr(uint16(delta))<<16, lp)
		}
		return nil
	}
	if err := send(wmMouseWheel, dy); err != nil {
		return err
	}
	if err := send(wmMouseHWheel, -dx); err != nil {
		return err
	}
	flush(h, 1)
	return nil
}

// scrollPattern scrolls the listed element under the point, or the nearest one above it
// that scrolls on that axis, a page at a time: apps that ignore posted wheel messages
// (WinUI, XAML) take this too. It reports whether an element took it: ChatGPT's settings
// (Electron) said yes and stayed where they were (2026-12-12), so the position is compared.
func scrollPattern(t Target, root hwnd, x, y float64, dx, dy int) (took bool, err error) {
	if _, err := automation(); err != nil {
		return false, nil
	}
	type link struct {
		el   *comObject
		span float64
	}
	vertical, d := dy != 0, dy
	if !vertical {
		d = dx
	}
	reg := windowRegistry(t.PID, t.Window)
	reg.mu.Lock()
	byID := map[int]Node{}
	for _, n := range reg.nodes {
		byID[n.ID] = n
	}
	var chain []link
	for id := reg.deepestAt(x, y); id != 0; id = reg.paren[id] {
		if el := reg.elems[id]; el != nil {
			el.addRef()
			span := byID[id].H
			if !vertical {
				span = byID[id].W
			}
			chain = append(chain, link{el, span})
		}
	}
	reg.mu.Unlock()
	defer func() {
		for _, l := range chain {
			l.el.release()
		}
	}()
	for _, l := range chain {
		p := pattern(l.el, patScroll)
		if p == nil {
			continue
		}
		var can int32
		if vertical {
			p.call(10, uintptr(unsafe.Pointer(&can))) // get_CurrentVerticallyScrollable
		} else {
			p.call(9, uintptr(unsafe.Pointer(&can)))
		}
		if can == 0 || l.span <= 0 {
			p.release()
			continue
		}
		pages := max(1, int(math.Round(math.Abs(float64(d))/(l.span*0.8))))
		amount := uintptr(0) // large decrement: towards the start
		if d < 0 {
			amount = 3 // large increment
		}
		at := func() (percent float64) {
			get := 6 // get_CurrentVerticalScrollPercent
			if !vertical {
				get = 5
			}
			p.call(get, uintptr(unsafe.Pointer(&percent)))
			return percent
		}
		before := at()
		h, v := uintptr(2), amount // 2: no scroll on the other axis
		if !vertical {
			h, v = amount, 2
		}
		var stopped error
		err := shielded(root, func() error {
			for range min(pages, 20) {
				if stopped = t.check(); stopped != nil {
					return stopped
				}
				if err := hrResult("scroll", p.call(3, h, v)); err != nil {
					return err
				}
			}
			return nil
		})
		moved := false
		for deadline := time.Now().Add(400 * time.Millisecond); err == nil && !moved && time.Now().Before(deadline); time.Sleep(30 * time.Millisecond) {
			moved = at() != before
		}
		p.release()
		if stopped != nil {
			return true, stopped
		}
		switch {
		case moved:
			return true, nil
		case err == nil && (d < 0 && before >= 99.9 || d > 0 && before >= 0 && before <= 0.1):
			return true, ErrAtEnd
		}
		return false, nil
	}
	return false, nil
}

func monitorScale(h hwnd) float64 {
	mon, _, _ := procMonitorFromWindow.Call(uintptr(h), monitorDefaultToNearest)
	var dx, dy uint32
	if r, _, _ := procGetDpiForMonitor.Call(mon, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); r != 0 || dx == 0 {
		return 1
	}
	return float64(dx) / 96
}

// Press presses a button at the path's first point, moves through the others at their times
// and lets go up seconds after the press, all posted to the window under the first point.
// Button 0 is left, 1 right; flags are modifier flags the messages carry.
func Press(t Target, pts []PathPoint, up float64, button int, flags uint64, key bool) error {
	mods, err := backgroundPointerModifiers(flags)
	if err != nil {
		return err
	}
	if len(pts) == 0 {
		return errors.New("no points")
	}
	root, err := forPointer(t)
	if err != nil {
		return err
	}
	pageModifiers := button == 0 && mods != 0 && root.chromium() &&
		pageAt(root, pts[0].X, pts[0].Y) != 0
	h := deepestChild(root, int32(math.Round(pts[0].X)), int32(math.Round(pts[0].Y)))
	down, upMsg, _, mk := mouseMessages(button)
	postMessage(h, wmMouseMove, mods, clientLParam(h, pts[0].X, pts[0].Y))
	// The user's pointer is elsewhere, so an app that asks to hear when the pointer leaves
	// hears it a millisecond later. After the press, that ended a drag in Chrome: a slider
	// stopped and a handle lost its pointer capture (2026-12-12). Pressed, Chrome asks no more.
	flush(h, 1)
	time.Sleep(40 * time.Millisecond)
	if pageModifiers && BesideUser(t.Window) {
		return errors.New("no click was sent: the user switched to another window of this browser")
	}
	user := holdFront(root)
	if err := t.check(); err != nil {
		user.keep()
		return err
	}
	start := time.Now()
	postMessage(h, down, mk|mods, clientLParam(h, pts[0].X, pts[0].Y))
	if !pageModifiers || up > 0 || len(pts) > 1 {
		flush(h, 1)
	}
	wait := func(at float64) {
		if d := time.Duration(at*float64(time.Second)) - time.Since(start); d > 0 {
			time.Sleep(d)
		}
	}
	abortRelease := func() {
		if len(pts) > 1 {
			// Move back to the start point before releasing so a cancelled drag never drops on the target.
			postMessage(h, wmMouseMove, mk|mods, clientLParam(h, pts[0].X, pts[0].Y))
		}
		postMessage(h, upMsg, mods, clientLParam(h, pts[0].X, pts[0].Y))
		flush(h, 1)
		user.keep()
	}
	last := pts[0]
	for _, p := range pts[1:] {
		wait(p.At)
		if err := t.check(); err != nil {
			abortRelease()
			return UnwrapRetreat(err)
		}
		postMessage(h, wmMouseMove, mk|mods, clientLParam(h, p.X, p.Y))
		last = p
	}
	wait(up)
	if err := t.checkRelease(); err != nil {
		abortRelease()
		return UnwrapRetreat(err)
	}
	postMessage(h, upMsg, mods, clientLParam(h, last.X, last.Y))
	if pageModifiers && up == 0 && len(pts) == 1 {
		flush(h, 0)
		user.keepModifiedPagePress()
	} else {
		flush(h, 1)
		if pageModifiers {
			user.keepModifiedPagePress()
		} else {
			user.keep()
		}
	}
	return nil
}

// PressNeedsPointer reports a window whose buttons take no press now: Godot's want to be
// pointed at first, which it goes by the window under the real pointer for, wherever a
// message says the pointer is (4.8: BaseButton::on_action_event, and WM_MOUSEMOVE in
// DisplayServerWindows; 2026-12-12). Its fields and lists take a press all the same.
func PressNeedsPointer(wid uint32) bool {
	return hwnd(wid).root().godot() && !PointerOver(wid)
}

// PointerOver is whether the user's pointer is over the window itself. The standard list and
// slider look where it is while they are held: held on row 6, a list selected rows 6 to 8,
// where the pointer was, and a slider dragged to the middle stopped under it (2026-12-14).
func PointerOver(wid uint32) bool {
	var p point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return windowAtPoint(p).root() == hwnd(wid).root()
}
