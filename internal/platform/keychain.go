//go:build darwin

package platform

/*
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

// KeychainGet reads an item; found is false when there is none. It never shows a prompt:
// an item stored by another build of UCU is an error instead.
func KeychainGet(service string) (value string, found bool, err error) {
	c, free := cstr(service)
	defer free()
	var out *C.char
	switch C.ucu_keychain_get(c, &out) {
	case 1:
		defer C.free(unsafe.Pointer(out))
		return C.GoString(out), true, nil
	case 0:
		return "", false, nil
	}
	return "", false, errors.New("the keychain did not let this build read it")
}

// KeychainSet stores an item, replacing what was there.
func KeychainSet(service, value string) error {
	c, freeC := cstr(service)
	defer freeC()
	v, freeV := cstr(value)
	defer freeV()
	if C.ucu_keychain_set(c, v) == 0 {
		return errors.New("the keychain did not take it")
	}
	return nil
}

// KeychainDelete removes an item; having none is fine.
func KeychainDelete(service string) error {
	c, free := cstr(service)
	defer free()
	if C.ucu_keychain_delete(c) == 0 {
		return errors.New("the keychain did not delete it")
	}
	return nil
}
