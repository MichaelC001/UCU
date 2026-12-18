//go:build darwin

package platform

/*
#include "bridge.h"
*/
import "C"

// KeepDrawn has a browser window that stays behind the user's go on drawing its page while
// other windows cover it, until the returned function is called. Called once the window is
// made, before anything covers it (drawn.m).
func KeepDrawn(wid uint32) (release func()) {
	if C.ucu_window_told_covered(C.uint32_t(wid), 0) == 0 {
		return func() {}
	}
	return func() { C.ucu_window_told_covered(C.uint32_t(wid), 1) }
}

// DrawPages is for a window KeepDrawn holds, before a picture of it: nothing more on a Mac.
func DrawPages(wid uint32) {}

// HoldOrder is for Windows, where a browser may raise its other windows as it makes one.
func HoldOrder(pid int) (restore func()) { return func() {} }
