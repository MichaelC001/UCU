package platform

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
