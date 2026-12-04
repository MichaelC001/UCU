package macos

// Callbacks from Objective-C. A file with //export may only declare C functions in its
// preamble, so these live apart from the wrappers.

import "C"

// uiEvents runs the handlers of menu bar choices and the pause shortcut off the main
// thread (they may show prompts or save files), one at a time in the order they came, so
// the last of two quick flips of a switch is the one that stays.
var uiEvents = make(chan func(), 64)

func init() {
	go func() {
		for f := range uiEvents {
			f()
		}
	}()
}

//export ucuStatusAction
func ucuStatusAction(action, arg *C.char) {
	handlersMu.Lock()
	f := statusAction
	handlersMu.Unlock()
	if f != nil {
		a, b := C.GoString(action), C.GoString(arg)
		uiEvents <- func() { f(a, b) }
	}
}

// ucuSiteInput answers the window at once, as three lines: the entry's id, "1" when it is
// already listed, and why it cannot be added. The caller frees the result.
//
//export ucuSiteInput
func ucuSiteInput(text *C.char) *C.char {
	handlersMu.Lock()
	f := siteInput
	handlersMu.Unlock()
	if f == nil {
		return C.CString("")
	}
	id, existing, problem := f(C.GoString(text))
	listed := "0"
	if existing {
		listed = "1"
	}
	return C.CString(id + "\n" + listed + "\n" + problem)
}

//export ucuHotkeyFired
func ucuHotkeyFired() {
	handlersMu.Lock()
	f := hotkeyFired
	handlersMu.Unlock()
	if f != nil {
		uiEvents <- f
	}
}
