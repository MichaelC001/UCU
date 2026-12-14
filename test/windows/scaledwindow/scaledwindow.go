//go:build windows

// Package scaledwindow is a window of an app that may not know of the monitor's scale, which
// Windows then stretches: a standard list, a slider, and two windows the app draws itself, one
// in the other. It records every mouse message as it came, in its own coordinates.
package scaledwindow

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	proc   = user32.NewProc

	sendMessage   = proc("SendMessageW")
	defWindowProc = proc("DefWindowProcW")
	callWindow    = proc("CallWindowProcW")
	createWindow  = proc("CreateWindowExW")
)

// Awareness is what the app tells Windows of itself: a DPI_AWARENESS_CONTEXT.
type Awareness int

const (
	Unaware      Awareness = -1
	SystemAware  Awareness = -2
	PerMonitor   Awareness = -3
	PerMonitorV2 Awareness = -4
	GDIScaled    Awareness = -5 // unaware, its text drawn sharp by the system
)

const (
	wmDestroy = 0x0002
	wmCommand = 0x0111
	wmHScroll = 0x0114
)

var messages = map[uintptr]string{
	0x0200: "move", 0x0201: "left down", 0x0202: "left up", 0x0203: "left double",
	0x0204: "right down", 0x0205: "right up",
	0x020A: "wheel", 0x020E: "hwheel",
}

type rect struct{ L, T, R, B int32 }

type wndClass struct {
	size, style                uint32
	proc                       uintptr
	clsExtra, wndExtra         int32
	instance, icon, cursor, bg uintptr
	menuName, className        *uint16
	iconSm                     uintptr
}

// Part is a window inside the app's, with its size in its own units.
type Part struct {
	Name string
	HWND uintptr
	W, H int
	DPI  int
}

// Ready is the first event's "ready" field.
type Ready struct {
	HWND      uintptr
	DPI       int
	Parts     []Part
	RowHeight int
}

var keep []*uint16 // strings handed to the system stay alive

func text(s string) uintptr {
	p := windows.StringToUTF16Ptr(s)
	keep = append(keep, p)
	return uintptr(unsafe.Pointer(p))
}

// Run shows the window behind the others and handles its messages until it is closed. child is
// the awareness of the windows the app draws itself, where it is another.
func Run(app, child Awareness, record func(event string, fields map[string]any)) {
	runtime.LockOSThread()
	setThread := proc("SetThreadDpiAwarenessContext")
	setThread.Call(uintptr(app))
	icc := [2]uint32{8, 0x4} // ICC_BAR_CLASSES
	windows.NewLazySystemDLL("comctl32.dll").NewProc("InitCommonControlsEx").Call(uintptr(unsafe.Pointer(&icc)))

	names := map[uintptr]string{}
	old := map[uintptr]uintptr{}
	var top, list, slider uintptr
	mouse := func(h, msg, wp, lp uintptr) bool {
		name, ok := messages[msg]
		if !ok {
			return false
		}
		at := [2]int32{int32(int16(lp)), int32(int16(lp >> 16))}
		if msg == 0x020A || msg == 0x020E { // the wheel's are of the screen, as the app sees it
			proc("ScreenToClient").Call(h, uintptr(unsafe.Pointer(&at)))
		}
		f := map[string]any{"in": names[h], "message": name, "x": int(at[0]), "y": int(at[1])}
		if h == list && msg < 0x020A && msg >= 0x0200 {
			r, _, _ := sendMessage.Call(list, 0x01A9 /* LB_ITEMFROMPOINT */, 0, lp)
			f["row"] = int(r&0xFFFF) + 1
		}
		record("mouse", f)
		return true
	}
	wndProc := syscall.NewCallback(func(h, msg, wp, lp uintptr) uintptr {
		took := mouse(h, msg, wp, lp)
		if was := old[h]; was != 0 {
			r, _, _ := callWindow.Call(was, h, msg, wp, lp)
			return r
		}
		switch {
		case took && names[h] != "":
			return 0
		case msg == wmCommand && lp == list:
			code := wp >> 16 & 0xFFFF
			row, _, _ := sendMessage.Call(list, 0x0188 /* LB_GETCURSEL */, 0, 0)
			if what := map[uintptr]string{1: "selected", 2: "opened"}[code]; what != "" {
				record(what, map[string]any{"row": int(int32(row)) + 1})
			}
		case msg == wmHScroll && lp == slider:
			at, _, _ := sendMessage.Call(slider, 0x0400 /* TBM_GETPOS */, 0, 0)
			record("slider", map[string]any{"at": int(at)})
		case msg == wmDestroy && h == top:
			proc("PostQuitMessage").Call(0)
			return 0
		}
		r, _, _ := defWindowProc.Call(h, msg, wp, lp)
		return r
	})
	class := func(name string, bg uintptr) {
		wc := wndClass{style: 8 /* CS_DBLCLKS */, proc: wndProc, bg: bg, className: windows.StringToUTF16Ptr(name)}
		wc.size = uint32(unsafe.Sizeof(wc))
		proc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&wc)))
	}
	class("UCUScaled", 16)
	class("UCUScaledCanvas", 6)
	class("UCUScaledInner", 14)

	const child0 = 0x50000000 // WS_CHILD | WS_VISIBLE
	dpi := func(h uintptr) int {
		d, _, _ := proc("GetDpiForWindow").Call(h)
		return int(d)
	}
	// Placed in the app's own units: an app that knows the scale multiplies by it.
	if child != app {
		proc("SetThreadDpiHostingBehavior").Call(1) // DPI_HOSTING_BEHAVIOR_MIXED
	}
	top, _, _ = createWindow.Call(0x08000000 /* WS_EX_NOACTIVATE */, text("UCUScaled"), text("UCU 缩放测试"), 0x00CF0000, 0, 0, 0, 0, 0, 0, 0, 0)
	d := dpi(top)
	s := func(v int) uintptr { return uintptr(v * d / 96) }
	part := func(class, title string, style uintptr, x, y, w, h int, in uintptr) uintptr {
		c, _, _ := createWindow.Call(0, text(class), text(title), child0|style, s(x), s(y), s(w), s(h), in, 0, 0, 0)
		return c
	}
	list = part("LISTBOX", "", 0x00210001 /* WS_VSCROLL | WS_TABSTOP | LBS_NOTIFY */, 10, 10, 200, 200, top)
	for i := 1; i <= 60; i++ {
		sendMessage.Call(list, 0x0180 /* LB_ADDSTRING */, 0, text(fmt.Sprintf("第%02d项", i)))
	}
	rows, _, _ := sendMessage.Call(list, 0x01A1 /* LB_GETITEMHEIGHT */, 0, 0)
	slider = part("msctls_trackbar32", "音量", 0, 10, 220, 380, 40, top)
	if child != app {
		setThread.Call(uintptr(child))
		d = 96
	}
	canvas := part("UCUScaledCanvas", "", 0, 220, 10, 170, 200, top)
	inner := part("UCUScaledInner", "", 0, 30, 60, 100, 100, canvas)
	names[list], names[slider], names[canvas], names[inner] = "list", "slider", "canvas", "inner"
	for _, h := range []uintptr{list, slider} {
		old[h], _, _ = proc("SetWindowLongPtrW").Call(h, ^uintptr(3) /* GWLP_WNDPROC */, wndProc)
	}
	if child != app {
		setThread.Call(uintptr(app))
		d = dpi(top)
	}
	proc("SetWindowPos").Call(top, 1 /* HWND_BOTTOM */, s(60), s(60), s(420), s(320), 0x0010 /* SWP_NOACTIVATE */)
	proc("ShowWindow").Call(top, 8 /* SW_SHOWNA */)
	proc("UpdateWindow").Call(top)
	ready := Ready{HWND: top, DPI: d, RowHeight: int(rows)}
	for _, h := range []uintptr{list, slider, canvas, inner} {
		var r rect
		own, _, _ := proc("GetWindowDpiAwarenessContext").Call(h) // in the units its messages come in
		was, _, _ := setThread.Call(own)
		proc("GetClientRect").Call(h, uintptr(unsafe.Pointer(&r)))
		setThread.Call(was)
		ready.Parts = append(ready.Parts, Part{names[h], h, int(r.R), int(r.B), dpi(h)})
	}
	record("ready", map[string]any{"ready": ready})
	var msg [48]byte
	for {
		r, _, _ := proc("GetMessageW").Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		proc("TranslateMessage").Call(uintptr(unsafe.Pointer(&msg)))
		proc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg)))
	}
}
