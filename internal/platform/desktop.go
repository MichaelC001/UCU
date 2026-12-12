//go:build darwin

package platform

/*
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import "unsafe"

// DesktopSnapshot lists the desktop's menu bar status items, Dock items and the
// front app's menu titles.
func DesktopSnapshot() ([]DesktopItem, error) {
	var cerr *C.char
	res := C.ucu_desktop_snapshot(&cerr)
	if res == nil {
		return nil, takeError(cerr, "desktop snapshot failed")
	}
	var out []DesktopItem
	return out, decode(res, &out)
}

// CaptureDisplay returns a PNG of one display (NSScreen order) without ucu's overlay.
func CaptureDisplay(index, width, height int) ([]byte, error) {
	var n C.int
	var cerr *C.char
	buf := C.ucu_capture_display(C.int(index), C.int(width), C.int(height), &n, &cerr)
	if buf == nil {
		return nil, takeError(cerr, "display capture failed")
	}
	defer C.free(unsafe.Pointer(buf))
	return C.GoBytes(unsafe.Pointer(buf), n), nil
}
