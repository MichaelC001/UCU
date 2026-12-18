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

// HoldOrder notes where the app's windows lie among all, and the returned function puts back
// those that came up meanwhile, at once and again a moment later. Edge raised the user's own
// window over their Notepad as it made a window for the agent, in two of four tries, once for
// good (Windows 11, 2026-12-18).
func HoldOrder(pid int) (restore func()) {
	type place struct{ h, above hwnd }
	var was []place
	for _, h := range appWindows(pid) { // top to bottom: each goes back under one already in place
		above, _, _ := procGetWindow.Call(uintptr(h), gwHwndPrev)
		was = append(was, place{h, hwnd(above)})
	}
	put := func() {
		for _, p := range was {
			now, _, _ := procGetWindow.Call(uintptr(p.h), gwHwndPrev)
			if p.above != 0 && p.h.valid() && hwnd(now) != p.above {
				procSetWindowPos.Call(uintptr(p.h), uintptr(p.above), 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
			}
		}
	}
	return func() {
		put()
		time.AfterFunc(500*time.Millisecond, put)
	}
}
