package platform

/*
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import "unsafe"

// DesktopItem is a status item, Dock item or front-app menu title, addressable by id
// with pid 0 and window 0.
type DesktopItem struct {
	ID    int     `json:"id"`
	Kind  string  `json:"kind"` // "status", "dock" or "menu"
	App   string  `json:"app"`
	Role  string  `json:"role"`
	Label string  `json:"label"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
}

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
