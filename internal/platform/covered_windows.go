package platform

import (
	"sync"
	"time"
	"unsafe"
)

// Chromium stops showing the page of a window that others cover completely: a page opened
// since then gives no elements and no picture, and one shown before ignores clicks
// (2026-12-12). It counts all its windows as visible while Windows shows its task previews, which it knows by a window
// of the preview's class being shown (NativeWindowOcclusionTrackerWin, Chrome 158). UCU
// shows one of that class, empty and off the screen, while it works in a covered window.
// Nothing of the user's windows or settings changes.

const (
	previewClass = "TaskListThumbnailWnd"
	previewHold  = 5 * time.Second // after the last use, as pages cost the PC work while shown
)

var preview struct {
	sync.Mutex
	h     hwnd
	shown bool
	hide  *time.Timer
}

var procNotifyWinEvent = user32.NewProc("NotifyWinEvent")

// showPages has Chromium show the pages of a window others cover, and reports whether it
// was not doing so already: the page then needs a moment.
func showPages(h hwnd) bool {
	if h = h.root(); !h.chromium() || h.iconic() || !covered(h) {
		return false
	}
	preview.Lock()
	defer preview.Unlock()
	if preview.hide == nil {
		made := make(chan hwnd)
		overlayDo(func() { made <- previewWindow() })
		preview.h = <-made
		preview.hide = time.AfterFunc(previewHold, func() {
			preview.Lock()
			defer preview.Unlock()
			if preview.shown {
				preview.shown = false
				overlayDo(func() { procShowWindow.Call(uintptr(preview.h), swHide) })
			}
		})
	}
	preview.hide.Reset(previewHold)
	first := !preview.shown
	if first {
		preview.shown = true
		overlayDo(func() { procShowWindow.Call(uintptr(preview.h), swShowNoActivate) })
	}
	// Said each time: a preview of Windows' own that closed meanwhile ended the state.
	const objectShow = 0x8002
	procNotifyWinEvent.Call(objectShow, uintptr(preview.h), 0, 0)
	return first
}

// previewWindow makes the window, on the cursors' thread.
func previewWindow() hwnd {
	wc := wndClassEx{proc: procDefWindowProcW.Addr(), className: utf16Ptr(previewClass)}
	wc.size = uint32(unsafe.Sizeof(wc))
	wc.instance, _, _ = procGetModuleHandleW.Call(0)
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	off := int32(-32000)
	h, _, _ := procCreateWindowExW.Call(wsExLayered|wsExTransparent|wsExNoActivate|wsExToolWindow,
		uintptr(unsafe.Pointer(wc.className)), 0, 0x80000000, // WS_POPUP
		uintptr(off), uintptr(off), 1, 1, 0, 0, 0, 0)
	return hwnd(h)
}

// forInput comes before any input to a window: the page of a covered one is made to take it.
func forInput(h hwnd) {
	mayFlash(h)
	if showPages(h) {
		time.Sleep(200 * time.Millisecond)
	}
}

// covered reports whether other windows hide all of the window that is on a screen, looked
// at on a grid of points. What sticks out past the screens counts for nothing, as in
// Chromium: a click and a password went astray in a Chrome window that did, behind a
// maximized one (2026-12-12). A window with nothing on a screen is covered.
func covered(h hwnd) bool {
	const across, down = 16, 12
	root, r := h.root(), h.frame()
	for i := range across {
		for j := range down {
			p := point{r.Left + 2 + (r.Right-r.Left-5)*int32(i)/(across-1), r.Top + 2 + (r.Bottom-r.Top-5)*int32(j)/(down-1)}
			if p.onScreen() && windowAtPoint(p).root() == root {
				return false
			}
		}
	}
	return true
}

func (p point) onScreen() bool {
	const defaultToNull = 0
	mon, _, _ := procMonitorFromPoint.Call(uintptr(uint32(p.X))|uintptr(uint32(p.Y))<<32, defaultToNull)
	return mon != 0
}
