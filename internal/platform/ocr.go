//go:build darwin

package platform

/*
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"unsafe"
)

// WarmOCR loads the text recognition models ahead of time; it may take a minute.
func WarmOCR() { C.ucu_ocr_warm() }

// OCR recognizes text (Chinese and English) in a PNG screenshot.
func OCR(png []byte) ([]TextBox, error) {
	if len(png) == 0 {
		return nil, nil
	}
	var cerr *C.char
	res := C.ucu_ocr_png((*C.uchar)(unsafe.Pointer(&png[0])), C.int(len(png)), &cerr)
	if res == nil {
		return nil, takeError(cerr, "text recognition failed")
	}
	var out []TextBox
	return out, decode(res, &out)
}
