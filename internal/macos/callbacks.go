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

//export ucuHotkeyFired
func ucuHotkeyFired() {
	handlersMu.Lock()
	f := hotkeyFired
	handlersMu.Unlock()
	if f != nil {
		uiEvents <- f
	}
}
