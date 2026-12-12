package platform

/*
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"unsafe"
)

// TextBox is recognized text with its box in the screenshot's pixels.
type TextBox struct {
	Text string `json:"text"`
	X    int    `json:"x"`
	Y    int    `json:"y"`
	W    int    `json:"w"`
	H    int    `json:"h"`
}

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
