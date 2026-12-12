//go:build darwin

package platform

/*
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import "unsafe"

// CaptureWindow returns a PNG of one window scaled to width x height pixels.
// Covered windows are captured with their own content.
func CaptureWindow(wid uint32, width, height int) ([]byte, error) {
	var n C.int
	var cerr *C.char
	buf := C.ucu_capture_window(C.uint32_t(wid), C.int(width), C.int(height), &n, &cerr)
	if buf == nil {
		return nil, takeError(cerr, "capture failed")
	}
	defer C.free(unsafe.Pointer(buf))
	return C.GoBytes(unsafe.Pointer(buf), n), nil
}
