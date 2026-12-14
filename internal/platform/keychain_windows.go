package platform

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The macOS keychain items are Windows Credential Manager entries of the user, generic
// credentials named by the service.

type credential struct {
	flags          uint32
	typ            uint32
	targetName     *uint16
	comment        *uint16
	lastWritten    windows.Filetime
	blobSize       uint32
	blob           *byte
	persist        uint32
	attributeCount uint32
	attributes     uintptr
	targetAlias    *uint16
	userName       *uint16
}

const (
	credTypeGeneric         = 1
	credPersistLocalMachine = 2
)

// KeychainGet reads an item; found is false when there is none.
func KeychainGet(service string) (value string, found bool, err error) {
	var c *credential
	if r, _, e := procCredReadW.Call(uintptr(unsafe.Pointer(utf16Ptr(service))), credTypeGeneric, 0, uintptr(unsafe.Pointer(&c))); r == 0 {
		if errors.Is(e, windows.ERROR_NOT_FOUND) {
			return "", false, nil
		}
		return "", false, e
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(c)))
	if c.blobSize == 0 {
		return "", true, nil
	}
	return string(unsafe.Slice(c.blob, c.blobSize)), true, nil
}

// KeychainSet stores an item, replacing what was there.
func KeychainSet(service, value string) error {
	blob := []byte(value)
	c := credential{typ: credTypeGeneric, targetName: utf16Ptr(service), persist: credPersistLocalMachine,
		blobSize: uint32(len(blob)), userName: utf16Ptr("UCU")}
	if len(blob) > 0 {
		c.blob = &blob[0]
	}
	if r, _, e := procCredWriteW.Call(uintptr(unsafe.Pointer(&c)), 0); r == 0 {
		return e
	}
	return nil
}

// KeychainDelete removes an item; there being none is not an error.
func KeychainDelete(service string) error {
	if r, _, e := procCredDeleteW.Call(uintptr(unsafe.Pointer(utf16Ptr(service))), credTypeGeneric, 0); r == 0 && !errors.Is(e, windows.ERROR_NOT_FOUND) {
		return e
	}
	return nil
}
