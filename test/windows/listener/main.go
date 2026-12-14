//go:build windows

// Listener is a window that draws everything itself and records what a program can hear of
// someone operating it: requests for its accessibility object, being disabled or asked to
// print itself, focus and activation, and where each mouse and key message says it came
// from. Copied to a name on the engine's QuietApps (weixin.exe) it shows that UCU asks such
// an app nothing; under its own name it shows that the requests would have been recorded.
//
//	listener.exe [log file]
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")

	defWindowProc = user32.NewProc("DefWindowProcW")
	invalidate    = user32.NewProc("InvalidateRect")
	getKeyState   = user32.NewProc("GetKeyState")
	extraInfo     = user32.NewProc("GetMessageExtraInfo")
	messageSource = user32.NewProc("GetCurrentInputMessageSource")
	getDpi        = user32.NewProc("GetDpiForWindow")
	listening     = windows.NewLazySystemDLL("UIAutomationCore.dll").NewProc("UiaClientsAreListening")
)

// What UCU must not send to an app on the list, and what comes with ordinary use.
var heard = map[uintptr]string{
	0x003D: "WM_GETOBJECT", 0x000A: "WM_ENABLE", 0x0317: "WM_PRINT", 0x0318: "WM_PRINTCLIENT",
	0x000D: "WM_GETTEXT", 0x000C: "WM_SETTEXT", 0x001C: "WM_ACTIVATEAPP", 0x0006: "WM_ACTIVATE",
	0x0007: "WM_SETFOCUS", 0x0008: "WM_KILLFOCUS", 0x0010: "WM_CLOSE", 0x0005: "WM_SIZE",
	0x0200: "WM_MOUSEMOVE", 0x0201: "WM_LBUTTONDOWN", 0x0202: "WM_LBUTTONUP", 0x0203: "WM_LBUTTONDBLCLK",
	0x0204: "WM_RBUTTONDOWN", 0x0205: "WM_RBUTTONUP", 0x020A: "WM_MOUSEWHEEL",
	0x0100: "WM_KEYDOWN", 0x0101: "WM_KEYUP", 0x0102: "WM_CHAR", 0x0104: "WM_SYSKEYDOWN",
}

type rect struct{ left, top, right, bottom int32 }

var (
	out     *os.File
	typed   string
	marked  bool // all the text is selected
	presses int
	scroll  int
	button  = rect{24, 150, 224, 200} // at 96 dpi
)

func record(fields map[string]any) {
	fields["at"] = time.Now().Format("15:04:05.000")
	b, _ := json.Marshal(fields)
	out.Write(append(b, '\n'))
}

func draw(dc uintptr, font uintptr, x, y int, s string) {
	gdi32.NewProc("SelectObject").Call(dc, font)
	u, _ := windows.UTF16FromString(s)
	gdi32.NewProc("TextOutW").Call(dc, uintptr(x), uintptr(y), uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1))
}

func paint(h uintptr) {
	var ps [72]byte
	dc, _, _ := user32.NewProc("BeginPaint").Call(h, uintptr(unsafe.Pointer(&ps[0])))
	d, _, _ := getDpi.Call(h)
	s := func(v int) int { return v * int(d) / 96 }
	face, _ := windows.UTF16PtrFromString("Microsoft YaHei UI")
	font, _, _ := gdi32.NewProc("CreateFontW").Call(uintptr(s(22)), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
	draw(dc, font, s(24), s(16), "名单测试窗口")
	line := "输入：" + typed
	if marked {
		line += "（已全选）"
	}
	draw(dc, font, s(24), s(60), line)
	draw(dc, font, s(24), s(104), fmt.Sprintf("滚动 %d", scroll))
	gdi32.NewProc("Rectangle").Call(dc, uintptr(s(int(button.left))), uintptr(s(int(button.top))), uintptr(s(int(button.right))), uintptr(s(int(button.bottom))))
	draw(dc, font, s(40), s(162), fmt.Sprintf("按钮（%d 次）", presses))
	gdi32.NewProc("DeleteObject").Call(font)
	user32.NewProc("EndPaint").Call(h, uintptr(unsafe.Pointer(&ps[0])))
}

func proc(h, msg, wp, lp uintptr) uintptr {
	if name, ok := heard[msg]; ok {
		f := map[string]any{"message": name, "w": wp, "l": lp}
		if msg >= 0x0100 && msg <= 0x020E { // input: where Windows says it came from
			var src struct{ device, origin uint32 }
			messageSource.Call(uintptr(unsafe.Pointer(&src)))
			extra, _, _ := extraInfo.Call()
			f["device"], f["origin"], f["extra"] = src.device, src.origin, extra // origin 1 hardware, 2 injected, 0 unavailable
		}
		record(f)
	}
	d, _, _ := getDpi.Call(h)
	switch msg {
	case 0x000F: // WM_PAINT
		paint(h)
		return 0
	case 0x0201:
		x, y := int32(int16(lp))*96/int32(max(d, 1)), int32(int16(lp>>16))*96/int32(max(d, 1))
		if x >= button.left && x < button.right && y >= button.top && y < button.bottom {
			presses++
		}
	case 0x020A:
		scroll += int(int16(wp>>16)) / 120
	case 0x0100:
		ctrl, _, _ := getKeyState.Call(0x11)
		switch {
		case wp == 'A' && int16(ctrl) < 0:
			marked = true
		case wp == 0x08 || wp == 0x2E: // Backspace, Delete
			if marked {
				typed, marked = "", false
			} else if r := []rune(typed); len(r) > 0 {
				typed = string(r[:len(r)-1])
			}
		}
	case 0x0102:
		if wp >= ' ' {
			if marked {
				typed, marked = "", false
			}
			typed += string(rune(wp))
		}
	case 0x0113: // WM_TIMER
		if v, _, _ := listening.Call(); int32(v) != wasListening {
			wasListening = int32(v)
			record(map[string]any{"message": "UiaClientsAreListening", "now": v != 0})
		}
		return 0
	case 0x0002:
		record(map[string]any{"message": "closed"})
		user32.NewProc("PostQuitMessage").Call(0)
		return 0
	}
	if msg == 0x0201 || msg == 0x020A || msg == 0x0100 || msg == 0x0102 {
		invalidate.Call(h, 0, 1)
	}
	r, _, _ := defWindowProc.Call(h, msg, wp, lp)
	return r
}

var wasListening int32 = -1

func main() {
	runtime.LockOSThread()
	exe, _ := os.Executable()
	path := filepath.Join(os.TempDir(), "ucu-listener-"+strings.TrimSuffix(filepath.Base(exe), ".exe")+".jsonl")
	if len(os.Args) > 1 {
		path = os.Args[1]
	}
	var err error
	if out, err = os.Create(path); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	user32.NewProc("SetProcessDpiAwarenessContext").Call(^uintptr(3)) // per-monitor v2
	class, _ := windows.UTF16PtrFromString("UCUListener")
	title, _ := windows.UTF16PtrFromString("名单测试窗口")
	arrow, _, _ := user32.NewProc("LoadCursorW").Call(0, 32512)
	wc := struct {
		size, style                uint32
		proc                       uintptr
		clsExtra, wndExtra         int32
		instance, icon, cursor, bg uintptr
		menuName, className        *uint16
		iconSm                     uintptr
	}{proc: syscall.NewCallback(proc), cursor: arrow, bg: 6, className: class}
	wc.size = uint32(unsafe.Sizeof(wc))
	user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&wc)))
	const useDefault = 0x80000000
	h, _, _ := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
		0x00CF0000, useDefault, useDefault, 900, 560, 0, 0, 0, 0)
	user32.NewProc("SetTimer").Call(h, 1, 500, 0)
	record(map[string]any{"message": "ready", "pid": os.Getpid(), "window": h})
	user32.NewProc("ShowWindow").Call(h, 4) // SW_SHOWNOACTIVATE
	var msg [48]byte
	for {
		r, _, _ := user32.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		user32.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&msg)))
		user32.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg)))
	}
}
