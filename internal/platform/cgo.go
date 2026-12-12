// Package platform wraps the Objective-C layer: accessibility, window capture,
// per-process input, and the agent cursor overlay.
package platform

/*
#cgo CFLAGS: -x objective-c -fobjc-arc -fmodules -mmacosx-version-min=14.0 -Wno-deprecated-declarations
#cgo LDFLAGS: -mmacosx-version-min=14.0 -framework AppKit -framework ApplicationServices -framework ScreenCaptureKit -framework QuartzCore -framework CoreImage -framework Security -framework Carbon -framework UniformTypeIdentifiers -framework ImageIO -framework Vision -framework IOKit -framework CoreText
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
	"unsafe"
)

// takeString copies a malloc'd C string into Go and frees it.
func takeString(s *C.char) string {
	if s == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(s))
	return C.GoString(s)
}

// takeError turns an optional malloc'd error message into an error.
func takeError(s *C.char, fallback string) error {
	if s == nil {
		return errors.New(fallback)
	}
	return errors.New(takeString(s))
}

// decode parses a malloc'd JSON result into v and frees it.
func decode(s *C.char, v any) error {
	if s == nil {
		return errors.New("no result")
	}
	return json.Unmarshal([]byte(takeString(s)), v)
}

func cstr(s string) (*C.char, func()) {
	c := C.CString(s)
	return c, func() { C.free(unsafe.Pointer(c)) }
}
