package platform

import (
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	clsidVirtualDesktopManager = windows.GUID{Data1: 0xAA509086, Data2: 0x5CA9, Data3: 0x4C25, Data4: [8]byte{0x8F, 0x95, 0x58, 0x9D, 0x3C, 0x07, 0xB4, 0x8A}}
	iidIVirtualDesktopManager  = windows.GUID{Data1: 0xA5CD92FF, Data2: 0x29BE, Data3: 0x454C, Data4: [8]byte{0x8D, 0x04, 0xD8, 0x28, 0x79, 0xFB, 0x3F, 0x1B}}
)

// desktopManager is the shell's IVirtualDesktopManager, nil where there is none.
var desktopManager = sync.OnceValue(func() *comObject {
	comInit()
	var m *comObject
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidVirtualDesktopManager)), 0, 1, // CLSCTX_INPROC_SERVER
		uintptr(unsafe.Pointer(&iidIVirtualDesktopManager)), uintptr(unsafe.Pointer(&m)))
	if failed(hr) {
		return nil
	}
	return m
})

// onOtherDesktop reports whether a window is open on another virtual desktop. The system
// cloaks those like the frames of suspended store apps, which are on no desktop.
func (h hwnd) onOtherDesktop() bool {
	const cloakedByShell = 2
	if h.cloak() != cloakedByShell {
		return false
	}
	m := desktopManager()
	if m == nil {
		return false
	}
	var here int32
	if failed(m.call(3, uintptr(h), uintptr(unsafe.Pointer(&here)))) || here != 0 { // IsWindowOnCurrentVirtualDesktop
		return false
	}
	var id windows.GUID
	return !failed(m.call(4, uintptr(h), uintptr(unsafe.Pointer(&id)))) && id != windows.GUID{} // GetWindowDesktopId
}
