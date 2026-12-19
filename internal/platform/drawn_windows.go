package platform

import "time"

// KeepDrawn puts a browser window that was just made behind every other window, without
// activating anything: Chrome shows a window made without focus on top of the others. Its page
// is drawn while covered as long as DrawPages is called before each picture.
func KeepDrawn(wid uint32) (release func()) {
	const hwndBottom = 1
	procSetWindowPos.Call(uintptr(wid), hwndBottom, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	return func() {}
}

// DrawPages has Chromium draw the pages of a window others cover (showPages), and waits for
// the first picture when it was not drawing them.
func DrawPages(wid uint32) { forInput(hwnd(wid)) }

// HoldOrder notes where the app's windows lie among all and, for the next two seconds, puts
// back those that come up; the returned function does so once more, at once and a moment
// later. One the user brought to the front stays. Edge raised the user's own window over their
// Notepad as it made a window for the agent, in two of four tries, once for good (Windows 11,
// 2026-12-18).
func HoldOrder(pid int) (restore func()) {
	type place struct{ h, above hwnd }
	var was []place
	for _, h := range appWindows(pid) { // top to bottom: each goes back under one already in place
		was = append(was, place{h, h.shownAbove()})
	}
	put := func() {
		for _, p := range was {
			if p.above != 0 && p.h.valid() && p.h.shownAbove() != p.above && foregroundWindow().rootOwner() != p.h.rootOwner() {
				procSetWindowPos.Call(uintptr(p.h), uintptr(p.above), 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
			}
		}
	}
	// Watched from now: the extension answers only once the new window has drawn, 0.3 s on.
	go func() {
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			put()
		}
	}()
	return func() {
		put()
		time.AfterFunc(500*time.Millisecond, put)
	}
}

// shownAbove is the nearest window over h that shows: the one right above may be hidden or
// cloaked, and one put under it can still be over everything the user sees (Edge over Notepad,
// 2026-12-18).
func (h hwnd) shownAbove() hwnd {
	for w := h; ; {
		prev, _, _ := procGetWindow.Call(uintptr(w), gwHwndPrev)
		if w = hwnd(prev); w == 0 || w.visible() && !w.cloaked() {
			return w
		}
	}
}

// DesktopScreens is for the Mac, where a window made off the shown desktops is not drawn.
func DesktopScreens() []Screen { return nil }
