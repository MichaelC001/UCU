package platform

/*
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"encoding/json"
	"unsafe"
)

// Box is a rectangle with an element id, in screenshot pixels.
type Box struct {
	ID int `json:"id"`
	X  int `json:"x"`
	Y  int `json:"y"`
	W  int `json:"w"`
	H  int `json:"h"`
}

// Annotate draws each box and its id onto a PNG screenshot.
func Annotate(png []byte, boxes []Box) []byte {
	if len(png) == 0 || len(boxes) == 0 {
		return png
	}
	b, _ := json.Marshal(boxes)
	c, free := cstr(string(b))
	defer free()
	var n C.int
	out := C.ucu_annotate_png((*C.uchar)(unsafe.Pointer(&png[0])), C.int(len(png)), c, &n)
	if out == nil {
		return png
	}
	defer C.free(unsafe.Pointer(out))
	return C.GoBytes(unsafe.Pointer(out), n)
}
