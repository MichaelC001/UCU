package platform

import (
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// InputMonitoringGranted: Windows asks for no permission to watch for the pause shortcut.
func InputMonitoringGranted() bool { return true }

// RequestInputMonitoring has nothing to ask on Windows.
func RequestInputMonitoring() {}

// EssentialPermissions: Windows needs none granted.
func EssentialPermissions() bool { return true }

// ScreenLocked reports whether the user's desktop is not the one taking input: the lock
// screen, or the secure desktop of an administrator prompt.
func ScreenLocked() bool {
	const desktopReadObjects = 0x0001
	d, _, _ := procOpenInputDesktop.Call(0, 0, desktopReadObjects)
	if d == 0 {
		return true
	}
	defer procCloseDesktop.Call(d)
	buf := make([]uint16, 64)
	var n uint32
	const uoiName = 2
	if r, _, _ := procGetUserObjectInformationW.Call(d, uoiName, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2), uintptr(unsafe.Pointer(&n))); r == 0 {
		return false
	}
	return !strings.EqualFold(windows.UTF16ToString(buf), "Default")
}

// DisplayAsleep is macOS's, where nothing can be seen while the display is off. Windows
// goes on drawing windows; what stops is Chromium's pages (PagesOff).
func DisplayAsleep() bool { return false }

// display is whether the PC's display is on, as Windows last said.
var display struct {
	once   sync.Once
	off    atomic.Bool
	params struct{ callback, context uintptr } // Windows may go on reading it
}

// displayOff reports whether the display is off. Windows says so to who asked, at once and
// on each change.
func displayOff() bool {
	display.once.Do(func() {
		const deviceNotifyCallback = 2
		consoleDisplayState := windows.GUID{Data1: 0x6fe69556, Data2: 0x704a, Data3: 0x47a0, Data4: [8]byte{0x8f, 0x24, 0xc2, 0x8d, 0x93, 0x6f, 0xda, 0x47}}
		told := make(chan struct{}, 1)
		display.params.callback = syscall.NewCallback(func(_, _ uintptr, setting *struct {
			guid windows.GUID
			size uint32
			data uint32 // 0 off, 1 on, 2 dimmed
		}) uintptr {
			if setting != nil {
				display.off.Store(setting.data == 0)
			}
			select {
			case told <- struct{}{}:
			default:
			}
			return 0
		})
		var handle uintptr
		if r, _, _ := procPowerSettingRegisterNotification.Call(uintptr(unsafe.Pointer(&consoleDisplayState)), deviceNotifyCallback,
			uintptr(unsafe.Pointer(&display.params)), uintptr(unsafe.Pointer(&handle))); r != 0 {
			return
		}
		select {
		case <-told:
		case <-time.After(300 * time.Millisecond):
		}
	})
	return display.off.Load()
}

// PagesOff says why a window may show no web page, or "". While the display is off Chromium
// takes all its windows for covered: a page that was open reads as before, but one opened
// since gives no elements, only the browser's own (Chrome 158, 2026-12-12).
func PagesOff(wid uint32) string {
	h := hwnd(wid)
	if !h.chromium() && !slices.ContainsFunc(enumChildren(h), hwnd.chromium) {
		return ""
	}
	const around = "and the elements here are only what is around it. The browser_ tools still read and use pages where the UCU extension is installed; "
	switch {
	case displayOff():
		return "The PC's display is off: a page opened since then does not show in this window until it is on again, " +
			around + "otherwise ask the user to wake the PC."
	case covered(h):
		return "Other windows cover all of this one that is on a screen: a page opened since then may not show in it, " +
			around + "otherwise read again, or ask the user to leave a part of this window in sight."
	}
	return ""
}

// ClipboardPut puts text on the clipboard for a paste, keeping the user's.
func ClipboardPut(text string) error { return errUnsupported("clipboard paste") }

// ClipboardRestore puts the user's clipboard back.
func ClipboardRestore() bool { return false }
