package platform

import (
	"errors"
	"fmt"
	"math"
)

const (
	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010
	wmClose       = 0x0010
)

// UI Automation has no window attribute identifying a document file.
func AXWindowDocument(pid int, wid uint32) string { return "" }

// AXWindow minimizes, restores, moves, resizes, raises or closes a window without
// activating it. x,y and w,h are the frame the user sees.
func AXWindow(pid int, wid uint32, action string, x, y, w, h float64) error {
	win, err := windowFor(pid, wid)
	if err != nil {
		return err
	}
	if err := Reachable(win.pid()); err != nil {
		return err
	}
	r, f := win.rect(), win.frame()
	// GetWindowRect counts invisible resize borders around the frame.
	left, top := f.Left-r.Left, f.Top-r.Top
	extraW, extraH := (r.Right-r.Left)-(f.Right-f.Left), (r.Bottom-r.Top)-(f.Bottom-f.Top)
	pos := func(after uintptr, x, y, w, h int32, flags uintptr) error {
		if ok, _, e := procSetWindowPos.Call(uintptr(win), after, uintptr(x), uintptr(y), uintptr(w), uintptr(h), flags|swpNoActivate); ok == 0 {
			return fmt.Errorf("the window did not move: %v", e)
		}
		return nil
	}
	switch action {
	case "minimize":
		procShowWindow.Call(uintptr(win), swShowMinNoActive)
	case "unminimize":
		procShowWindow.Call(uintptr(win), swShowNoActivate)
		if win.qt() {
			// WeChat restored this way dropped every key until a click in its window, on which
			// Qt gives the window the focus again (QWindowsWindow::requestActivateWindow, 5.15;
			// 2026-12-12).
			flush(win, 2)
			if err := takeFocus(win); err != nil {
				debugf("restored without the focus: %v", err)
			}
		}
	case "move":
		return pos(0, int32(math.Round(x))-left, int32(math.Round(y))-top, 0, 0, swpNoSize|swpNoZOrder)
	case "resize":
		return pos(0, 0, 0, int32(math.Round(w))+extraW, int32(math.Round(h))+extraH, swpNoMove|swpNoZOrder)
	case "raise":
		// In front of the app's other windows, where its front window was: not over the
		// user's window.
		wins := appWindows(pid)
		if len(wins) == 0 || wins[0] == win {
			return nil
		}
		above, _, _ := procGetWindow.Call(uintptr(wins[0]), gwHwndPrev)
		return pos(above, 0, 0, 0, 0, swpNoMove|swpNoSize)
	case "close":
		postMessage(win, wmClose, 0, 0)
	default:
		return errors.New("action must be minimize, unminimize, move, resize, raise or close")
	}
	return nil
}

// AXWindowMinimized reports whether a window is minimized.
func AXWindowMinimized(pid int, wid uint32) bool { return hwnd(wid).iconic() }
