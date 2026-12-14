package platform

import (
	"iter"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Win32 functions UCU calls, loaded from the system directory.
var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	imm32    = windows.NewLazySystemDLL("imm32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	shcore   = windows.NewLazySystemDLL("shcore.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	shlwapi  = windows.NewLazySystemDLL("shlwapi.dll")
	advapi32 = windows.NewLazySystemDLL("advapi32.dll")
	version  = windows.NewLazySystemDLL("version.dll")
	powrprof = windows.NewLazySystemDLL("powrprof.dll")

	procEnumWindows                   = user32.NewProc("EnumWindows")
	procRealGetWindowClassW           = user32.NewProc("RealGetWindowClassW")
	procFindWindowExW                 = user32.NewProc("FindWindowExW")
	procEnumChildWindows              = user32.NewProc("EnumChildWindows")
	procGetWindowThreadProcessId      = user32.NewProc("GetWindowThreadProcessId")
	procIsWindow                      = user32.NewProc("IsWindow")
	procIsWindowVisible               = user32.NewProc("IsWindowVisible")
	procIsWindowEnabled               = user32.NewProc("IsWindowEnabled")
	procEnableWindow                  = user32.NewProc("EnableWindow")
	procIsIconic                      = user32.NewProc("IsIconic")
	procIsZoomed                      = user32.NewProc("IsZoomed")
	procGetWindowTextW                = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW          = user32.NewProc("GetWindowTextLengthW")
	procGetClassNameW                 = user32.NewProc("GetClassNameW")
	procGetWindowRect                 = user32.NewProc("GetWindowRect")
	procGetWindowLongPtrW             = user32.NewProc("GetWindowLongPtrW")
	procGetWindow                     = user32.NewProc("GetWindow")
	procGetDlgCtrlID                  = user32.NewProc("GetDlgCtrlID")
	procGetAncestor                   = user32.NewProc("GetAncestor")
	procIsChild                       = user32.NewProc("IsChild")
	procGetForegroundWindow           = user32.NewProc("GetForegroundWindow")
	procSetForegroundWindow           = user32.NewProc("SetForegroundWindow")
	procGetGUIThreadInfo              = user32.NewProc("GetGUIThreadInfo")
	procChildWindowFromPointEx        = user32.NewProc("ChildWindowFromPointEx")
	procWindowFromPoint               = user32.NewProc("WindowFromPoint")
	procScreenToClient                = user32.NewProc("ScreenToClient")
	procPostMessageW                  = user32.NewProc("PostMessageW")
	procImmGetDefaultIMEWnd           = imm32.NewProc("ImmGetDefaultIMEWnd")
	procSendMessageTimeoutW           = user32.NewProc("SendMessageTimeoutW")
	procGetMenu                       = user32.NewProc("GetMenu")
	procGetWindowPlacement            = user32.NewProc("GetWindowPlacement")
	procGetMenuItemCount              = user32.NewProc("GetMenuItemCount")
	procGetMenuItemInfoW              = user32.NewProc("GetMenuItemInfoW")
	procGetClassLongPtrW              = user32.NewProc("GetClassLongPtrW")
	procGetLastInputInfo              = user32.NewProc("GetLastInputInfo")
	procEnumDisplayMonitors           = user32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW               = user32.NewProc("GetMonitorInfoW")
	procMonitorFromWindow             = user32.NewProc("MonitorFromWindow")
	procGetDpiForWindow               = user32.NewProc("GetDpiForWindow")
	procAdjustWindowRectExForDpi      = user32.NewProc("AdjustWindowRectExForDpi")
	procGetWindowDpiAwarenessContext  = user32.NewProc("GetWindowDpiAwarenessContext")
	procGetAwarenessFromDpiAwareness  = user32.NewProc("GetAwarenessFromDpiAwarenessContext")
	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procGetDC                         = user32.NewProc("GetDC")
	procGetWindowDC                   = user32.NewProc("GetWindowDC")
	procReleaseDC                     = user32.NewProc("ReleaseDC")
	procPrintWindow                   = user32.NewProc("PrintWindow")
	procVkKeyScanExW                  = user32.NewProc("VkKeyScanExW")
	procMapVirtualKeyExW              = user32.NewProc("MapVirtualKeyExW")
	procGetKeyboardLayout             = user32.NewProc("GetKeyboardLayout")
	procGetKeyboardLayoutList         = user32.NewProc("GetKeyboardLayoutList")
	procGetCursorPos                  = user32.NewProc("GetCursorPos")
	procSetCursorPos                  = user32.NewProc("SetCursorPos")
	procSendInput                     = user32.NewProc("SendInput")
	procSetFocus                      = user32.NewProc("SetFocus")
	procGetAsyncKeyState              = user32.NewProc("GetAsyncKeyState")
	procAttachThreadInput             = user32.NewProc("AttachThreadInput")
	procGetKeyboardState              = user32.NewProc("GetKeyboardState")
	procSetKeyboardState              = user32.NewProc("SetKeyboardState")
	procShowWindow                    = user32.NewProc("ShowWindow")
	procSetWindowPos                  = user32.NewProc("SetWindowPos")
	procBringWindowToTop              = user32.NewProc("BringWindowToTop")
	procOpenInputDesktop              = user32.NewProc("OpenInputDesktop")
	procAllowSetForegroundWindow      = user32.NewProc("AllowSetForegroundWindow")
	procLockSetForegroundWindow       = user32.NewProc("LockSetForegroundWindow")
	procCloseDesktop                  = user32.NewProc("CloseDesktop")
	procGetUserObjectInformationW     = user32.NewProc("GetUserObjectInformationW")
	procOpenClipboard                 = user32.NewProc("OpenClipboard")
	procCloseClipboard                = user32.NewProc("CloseClipboard")
	procEmptyClipboard                = user32.NewProc("EmptyClipboard")
	procGetClipboardData              = user32.NewProc("GetClipboardData")
	procSetClipboardData              = user32.NewProc("SetClipboardData")
	procGetClipboardSequenceNumber    = user32.NewProc("GetClipboardSequenceNumber")
	procRegisterClipboardFormatW      = user32.NewProc("RegisterClipboardFormatW")
	procTranslateMessage              = user32.NewProc("TranslateMessage")
	procDispatchMessageW              = user32.NewProc("DispatchMessageW")
	procPostThreadMessageW            = user32.NewProc("PostThreadMessageW")

	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procCreateDIBSection       = gdi32.NewProc("CreateDIBSection")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procStretchBlt             = gdi32.NewProc("StretchBlt")
	procSetStretchBltMode      = gdi32.NewProc("SetStretchBltMode")
	procSetBrushOrgEx          = gdi32.NewProc("SetBrushOrgEx")
	procGdiFlush               = gdi32.NewProc("GdiFlush")

	procGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
	procGlobalLock       = kernel32.NewProc("GlobalLock")
	procGlobalUnlock     = kernel32.NewProc("GlobalUnlock")
	procGlobalSize       = kernel32.NewProc("GlobalSize")
	procGetTickCount     = kernel32.NewProc("GetTickCount")
	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")

	procDwmGetWindowAttribute = dwmapi.NewProc("DwmGetWindowAttribute")
	procGetDpiForMonitor      = shcore.NewProc("GetDpiForMonitor")
	procShellExecuteExW       = shell32.NewProc("ShellExecuteExW")
	procAssocQueryStringW     = shlwapi.NewProc("AssocQueryStringW")

	procPowerSettingRegisterNotification = powrprof.NewProc("PowerSettingRegisterNotification")
	procGetFileVersionInfoSizeW          = version.NewProc("GetFileVersionInfoSizeW")
	procGetFileVersionInfoW              = version.NewProc("GetFileVersionInfoW")
	procVerQueryValueW                   = version.NewProc("VerQueryValueW")

	procCredReadW   = advapi32.NewProc("CredReadW")
	procCredWriteW  = advapi32.NewProc("CredWriteW")
	procCredDeleteW = advapi32.NewProc("CredDeleteW")
	procCredFree    = advapi32.NewProc("CredFree")
)

type hwnd uintptr

type rect struct{ Left, Top, Right, Bottom int32 }

type point struct{ X, Y int32 }

// Window messages and flags.
const (
	wmNull        = 0x0000
	wmKeyDown     = 0x0100
	wmKeyUp       = 0x0101
	wmChar        = 0x0102
	wmSysKeyDown  = 0x0104
	wmSysKeyUp    = 0x0105
	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmLButtonDbl  = 0x0203
	wmRButtonDown = 0x0204
	wmRButtonUp   = 0x0205
	wmRButtonDbl  = 0x0206
	wmMouseWheel  = 0x020A
	wmMouseHWheel = 0x020E

	mkLButton = 0x0001
	mkRButton = 0x0002
	mkShift   = 0x0004
	mkControl = 0x0008

	smtoBlock          = 0x0001
	smtoAbortIfHung    = 0x0002
	cwpSkipInvisible   = 0x0001
	cwpSkipDisabled    = 0x0002
	cwpSkipTransparent = 0x0004

	gwOwner    = 4
	gwHwndPrev = 3
	gaRoot     = 2

	gwlStyle   = -16
	gwlExStyle = -20
	wsMinimize = 0x20000000
	gclStyle   = -26

	wsChild         = 0x40000000
	wsPopup         = 0x80000000
	wsCaption       = 0x00C00000
	wsDisabled      = 0x08000000
	wsExToolWindow  = 0x00000080
	wsExAppWindow   = 0x00040000
	wsExNoActivate  = 0x08000000
	wsExLayered     = 0x00080000
	wsExTopmost     = 0x00000008
	wsExTransparent = 0x00000020
	csDblClks       = 0x0008

	dwmwaExtendedFrameBounds = 9
	dwmwaCloaked             = 14

	monitorDefaultToNearest = 2
)

func (h hwnd) valid() bool {
	r, _, _ := procIsWindow.Call(uintptr(h))
	return r != 0
}

func (h hwnd) visible() bool {
	r, _, _ := procIsWindowVisible.Call(uintptr(h))
	return r != 0
}

func (h hwnd) iconic() bool {
	r, _, _ := procIsIconic.Call(uintptr(h))
	return r != 0
}

// chromium reports whether Chromium draws the window: Chrome, Edge and apps built on it.
func (h hwnd) chromium() bool { return strings.HasPrefix(h.class(), "Chrome_WidgetWin_") }

// qt reports whether Qt made the window: Qt51514QWindowIcon, QWindowToolSaveBits and so on.
func (h hwnd) qt() bool {
	c := h.class()
	return strings.HasPrefix(c, "Qt") && strings.Contains(c, "QWindow")
}

// parent is the window a child window is in, or 0.
func (h hwnd) parent() hwnd {
	const gaParent = 1
	r, _, _ := procGetAncestor.Call(uintptr(h), gaParent)
	return hwnd(r)
}

func (h hwnd) enabled() bool {
	r, _, _ := procIsWindowEnabled.Call(uintptr(h))
	return r != 0
}

// pidTID is the process and thread that own the window.
func (h hwnd) pidTID() (int, uint32) {
	var pid uint32
	tid, _, _ := procGetWindowThreadProcessId.Call(uintptr(h), uintptr(unsafe.Pointer(&pid)))
	return int(pid), uint32(tid)
}

func (h hwnd) pid() int {
	p, _ := h.pidTID()
	return p
}

func (h hwnd) title() string {
	n, _, _ := procGetWindowTextLengthW.Call(uintptr(h))
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), n+1)
	return windows.UTF16ToString(buf)
}

func (h hwnd) class() string {
	buf := make([]uint16, 256)
	n, _, _ := procGetClassNameW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), 256)
	return windows.UTF16ToString(buf[:n])
}

// baseClass is the class in lower case, of the system's control where the window's own class
// is made from one: "edit" for "WindowsForms10.EDIT.app.0.141b42a_r8_ad1". One the program draws itself is
// "window.8", for "WindowsForms10.Window.8.app.0.141b42a_r8_ad1".
func (h hwnd) baseClass() string {
	buf := make([]uint16, 256)
	n, _, _ := procRealGetWindowClassW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), 256)
	class := strings.ToLower(windows.UTF16ToString(buf[:min(n, 255)]))
	// With visual styles on, as nearly every .NET program has them, the system knows its
	// controls under the name .NET gave them only (2026-12-14).
	if rest, ok := strings.CutPrefix(class, "windowsforms10."); ok {
		class, _, _ = strings.Cut(rest, ".app.")
	}
	return class
}

func (h hwnd) style() uintptr {
	v, _, _ := procGetWindowLongPtrW.Call(uintptr(h), negIndex(gwlStyle))
	return v
}

func (h hwnd) exStyle() uintptr {
	v, _, _ := procGetWindowLongPtrW.Call(uintptr(h), negIndex(gwlExStyle))
	return v
}

// negIndex passes a negative index (GWL_STYLE) as the int the function takes.
func negIndex(i int) uintptr { return uintptr(i) }

func (h hwnd) owner() hwnd {
	r, _, _ := procGetWindow.Call(uintptr(h), gwOwner)
	return hwnd(r)
}

func (h hwnd) root() hwnd {
	r, _, _ := procGetAncestor.Call(uintptr(h), gaRoot)
	return hwnd(r)
}

// rootOwner is the window a window's parents and owners lead up to: for a dialog, the app
// window it belongs to. GetAncestor(GA_ROOTOWNER) leaves out the owner of a window that has
// no pop-up style: Godot's dialogs were on no list of windows (2026-12-12).
func (h hwnd) rootOwner() hwnd {
	top := h.root()
	for range 16 {
		owner := top.owner().root()
		if owner == 0 {
			break
		}
		top = owner
	}
	return top
}

// over reports whether a window is another top-level window's own: a dialog of it, a menu,
// or a dialog of its dialog.
func (h hwnd) over(win hwnd) bool {
	for w, i := h.root().owner().root(), 0; w != 0 && i < 16; w, i = w.owner().root(), i+1 {
		if w == win {
			return true
		}
	}
	return false
}

// captioned reports whether a window has a title bar: one the user takes for a window of
// its own, where a menu or the list of a drop-down is part of the one under it.
func (h hwnd) captioned() bool { return h.style()&wsCaption == wsCaption }

// godot reports whether the Godot engine made the window: its editor, and games made with it.
func (h hwnd) godot() bool { return h.class() == "Engine" }

// rect is the window's rectangle on screen, physical pixels.
func (h hwnd) rect() rect {
	var r rect
	procGetWindowRect.Call(uintptr(h), uintptr(unsafe.Pointer(&r)))
	return r
}

// frame is what the user sees of the window: without the invisible resize borders Windows
// 10 and later keep around it, which GetWindowRect includes.
func (h hwnd) frame() rect {
	var r rect
	if hr, _, _ := procDwmGetWindowAttribute.Call(uintptr(h), dwmwaExtendedFrameBounds,
		uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r)); hr == 0 && r.Right > r.Left {
		return r
	}
	return h.rect()
}

// windowPlacement is WINDOWPLACEMENT.
type windowPlacement struct {
	length, flags, showCmd uint32
	minPos, maxPos         point
	normal                 rect
	device                 rect
}

// restored is where a minimized window comes back to. The placement is in workspace
// coordinates, which differ from the screen's by a taskbar at the top or left.
func (h hwnd) restored() rect {
	wp := windowPlacement{}
	wp.length = uint32(unsafe.Sizeof(wp))
	procGetWindowPlacement.Call(uintptr(h), uintptr(unsafe.Pointer(&wp)))
	return wp.normal
}

// cloaked windows are not shown: on another virtual desktop, or a suspended store app.
func (h hwnd) cloaked() bool { return h.cloak() != 0 }

func (h hwnd) cloak() uint32 {
	var v uint32
	if hr, _, _ := procDwmGetWindowAttribute.Call(uintptr(h), dwmwaCloaked, uintptr(unsafe.Pointer(&v)), 4); hr != 0 {
		return 0
	}
	return v
}

func foregroundWindow() hwnd {
	r, _, _ := procGetForegroundWindow.Call()
	return hwnd(r)
}

func postMessage(h hwnd, msg uint32, w, l uintptr) bool {
	r, _, _ := procPostMessageW.Call(uintptr(h), uintptr(msg), w, l)
	return r != 0
}

// flush waits until the window's thread has handled the n messages last posted to it, up
// to a quarter second each: a message sent to it is handled when the thread next looks for
// one, after the posted one it handled before.
func flush(h hwnd, n int) {
	var res uintptr
	for range n + 1 {
		procSendMessageTimeoutW.Call(uintptr(h), wmNull, 0, 0, smtoAbortIfHung|smtoBlock, 250, uintptr(unsafe.Pointer(&res)))
	}
	mayFlash(h)
}

// guiThreadInfo is GUITHREADINFO.
type guiThreadInfo struct {
	cbSize        uint32
	flags         uint32
	hwndActive    hwnd
	hwndFocus     hwnd
	hwndCapture   hwnd
	hwndMenuOwner hwnd
	hwndMoveSize  hwnd
	hwndCaret     hwnd
	rcCaret       rect
}

func threadInfo(tid uint32) (guiThreadInfo, bool) {
	gi := guiThreadInfo{cbSize: uint32(unsafe.Sizeof(guiThreadInfo{}))}
	r, _, _ := procGetGUIThreadInfo.Call(uintptr(tid), uintptr(unsafe.Pointer(&gi)))
	return gi, r != 0
}

// holdsFocus reports whether a control's window, or one inside it, has its app's keyboard
// focus, whether or not the app is in front.
func (h hwnd) holdsFocus() bool {
	_, tid := h.pidTID()
	if tid == 0 {
		return false
	}
	gi, ok := threadInfo(tid)
	if !ok || gi.hwndFocus == 0 {
		return false
	}
	if gi.hwndFocus == h {
		return true
	}
	r, _, _ := procIsChild.Call(uintptr(h), uintptr(gi.hwndFocus))
	return r != 0
}

// Go keeps a fixed number of callbacks for the life of the process, so each enumeration has
// one, made once, that appends to a list its lock guards.
var (
	enumMu     sync.Mutex
	enumOut    []hwnd
	enumAppend = syscall.NewCallback(func(h, _ uintptr) uintptr {
		enumOut = append(enumOut, hwnd(h))
		return 1
	})
)

// enumWindows lists the top-level windows front to back.
func enumWindows() []hwnd {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumOut = nil
	procEnumWindows.Call(enumAppend, 0)
	return enumOut
}

// enumChildren lists a window's descendants.
func enumChildren(parent hwnd) []hwnd {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumOut = nil
	procEnumChildWindows.Call(uintptr(parent), enumAppend, 0)
	return enumOut
}

func utf16Ptr(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		p, _ = windows.UTF16PtrFromString("")
	}
	return p
}

// processes goes through all that run now.
func processes() iter.Seq[*windows.ProcessEntry32] {
	return func(yield func(*windows.ProcessEntry32) bool) {
		snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
		if err != nil {
			return
		}
		defer windows.CloseHandle(snap)
		e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
		for err := windows.Process32First(snap, &e); err == nil && yield(&e); err = windows.Process32Next(snap, &e) {
		}
	}
}

// processesOf are the processes that run a program, by its file name.
func processesOf(exe string) map[int]bool {
	pids := map[int]bool{}
	for e := range processes() {
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), exe) {
			pids[int(e.ProcessID)] = true
		}
	}
	return pids
}
