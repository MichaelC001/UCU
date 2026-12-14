//go:build windows

// Fixture is a classic Win32 window for testing UCU on Windows with made-up content: a
// menu bar, a one-line and a many-line text box, a button and a long list. Everything it
// receives is written as JSON lines to the file named by its first argument (by default
// ucu-fixture.jsonl in the temporary folder, after the program's name: a copy under another
// name keeps a log of its own), so a test reads what the app really got
// rather than what UCU reported.
//
//	fixture.exe [log file]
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
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	registerClass  = user32.NewProc("RegisterClassExW")
	createWindow   = user32.NewProc("CreateWindowExW")
	defWindowProc  = user32.NewProc("DefWindowProcW")
	getMessage     = user32.NewProc("GetMessageW")
	translateMsg   = user32.NewProc("TranslateMessage")
	dispatchMsg    = user32.NewProc("DispatchMessageW")
	postQuit       = user32.NewProc("PostQuitMessage")
	createMenu     = user32.NewProc("CreateMenu")
	appendMenu     = user32.NewProc("AppendMenuW")
	setMenu        = user32.NewProc("SetMenu")
	sendMessage    = user32.NewProc("SendMessageW")
	getWindowText  = user32.NewProc("GetWindowTextW")
	setWindowText  = user32.NewProc("SetWindowTextW")
	showWindow     = user32.NewProc("ShowWindow")
	setProcessDPI  = user32.NewProc("SetProcessDpiAwarenessContext")
	getModule      = kernel32.NewProc("GetModuleHandleW")
	getDpiForWnd   = user32.NewProc("GetDpiForWindow")
	getStockObject = windows.NewLazySystemDLL("gdi32.dll").NewProc("GetStockObject")
	setTimer       = user32.NewProc("SetTimer")
)

const (
	wmCreate  = 0x0001
	wmDestroy = 0x0002
	wmCommand = 0x0111
	wmTimer   = 0x0113
	wmSetFont = 0x0030

	wsOverlapped = 0x00CF0000
	wsVisible    = 0x10000000
	wsChild      = 0x40000000
	wsBorder     = 0x00800000
	wsVScroll    = 0x00200000
	wsTabStop    = 0x00010000

	esMultiline   = 0x0004
	esAutoVScroll = 0x0040
	esAutoHScroll = 0x0080
	esWantReturn  = 0x1000
	lbsNotify     = 0x0001
	enChange      = 0x0300
	lbnSelChange  = 1

	mfString   = 0x0000
	mfPopup    = 0x0010
	mfGrayed   = 0x0001
	mfSeparatr = 0x0800

	idHello     = 101
	idDisabled  = 102
	idClear     = 201
	idLine      = 1001
	idText      = 1002
	idButton    = 1003
	idList      = 1004
	lbAddStr    = 0x0180
	lbGetTop    = 0x018E
	lbGetCurSel = 0x0188
)

type wndClass struct {
	size, style                uint32
	proc                       uintptr
	clsExtra, wndExtra         int32
	instance, icon, cursor, bg uintptr
	menuName, className        *uint16
	iconSm                     uintptr
}

var (
	out              *os.File
	line, text, list uintptr
	listTop          int // the list's first shown item, as last recorded
)

func record(event string, fields map[string]any) {
	if fields == nil {
		fields = map[string]any{}
	}
	fields["event"], fields["at"] = event, time.Now().Format(time.RFC3339Nano)
	b, _ := json.Marshal(fields)
	out.Write(append(b, '\n'))
}

var keep []*uint16 // strings handed to the system stay alive

func u16(s string) uintptr {
	p, _ := windows.UTF16PtrFromString(s)
	keep = append(keep, p)
	return uintptr(unsafe.Pointer(p))
}

func textOf(h uintptr) string {
	buf := make([]uint16, 32768)
	n, _, _ := getWindowText.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func child(parent uintptr, class string, title string, style uintptr, id, x, y, w, h int) uintptr {
	dpi, _, _ := getDpiForWnd.Call(parent)
	s := func(v int) uintptr { return uintptr(v * int(dpi) / 96) }
	c, _, _ := createWindow.Call(0x200 /*WS_EX_CLIENTEDGE*/, u16(class), u16(title), wsChild|wsVisible|wsTabStop|style,
		s(x), s(y), s(w), s(h), parent, uintptr(id), 0, 0)
	font, _, _ := getStockObject.Call(17) // DEFAULT_GUI_FONT
	sendMessage.Call(c, wmSetFont, font, 1)
	return c
}

func proc(h, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmCreate:
		line = child(h, "EDIT", "", esAutoHScroll, idLine, 12, 12, 300, 26)
		child(h, "BUTTON", "记录 Record", 0, idButton, 324, 12, 120, 26)
		text = child(h, "EDIT", "", esMultiline|esAutoVScroll|esWantReturn|wsVScroll, idText, 12, 50, 432, 160)
		list = child(h, "LISTBOX", "", lbsNotify|wsVScroll, idList, 12, 222, 432, 160)
		for i := 1; i <= 100; i++ {
			sendMessage.Call(list, lbAddStr, 0, u16(fmt.Sprintf("示例条目 Item %d", i)))
		}
		setTimer.Call(h, 1, 100, 0)
		record("ready", map[string]any{"hwnd": h})
	case wmCommand:
		id, code := int(wp&0xFFFF), int(wp>>16&0xFFFF)
		switch {
		case id == idHello && lp == 0:
			record("menu", map[string]any{"item": "hello"})
		case id == idDisabled && lp == 0:
			record("menu", map[string]any{"item": "disabled"})
		case id == idClear && lp == 0:
			setWindowText.Call(line, u16(""))
			setWindowText.Call(text, u16(""))
			record("menu", map[string]any{"item": "clear"})
		case id == idButton:
			record("button", map[string]any{"line": textOf(line)})
		case (id == idLine || id == idText) && code == enChange:
			record("text", map[string]any{"box": map[int]string{idLine: "line", idText: "text"}[id], "value": textOf(lp)})
		case id == idList && code == lbnSelChange:
			sel, _, _ := sendMessage.Call(list, lbGetCurSel, 0, 0)
			record("select", map[string]any{"index": int(int32(sel))})
		}
	case wmTimer: // the list's own scroll bar tells only the list, and UI Automation tells nobody
		if top, _, _ := sendMessage.Call(list, lbGetTop, 0, 0); int(top) != listTop {
			listTop = int(top)
			record("scroll", map[string]any{"top": listTop})
		}
	case wmDestroy:
		record("closed", nil)
		postQuit.Call(0)
		return 0
	}
	r, _, _ := defWindowProc.Call(h, msg, wp, lp)
	return r
}

func main() {
	runtime.LockOSThread()
	exe, _ := os.Executable()
	path := filepath.Join(os.TempDir(), "ucu-"+strings.TrimSuffix(filepath.Base(exe), ".exe")+".jsonl")
	if len(os.Args) > 1 {
		path = os.Args[1]
	}
	var err error
	if out, err = os.Create(path); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	setProcessDPI.Call(^uintptr(3)) // per-monitor v2
	inst, _, _ := getModule.Call(0)
	wc := wndClass{proc: syscall.NewCallback(proc), instance: inst, bg: 16 /* COLOR_BTNFACE+1 */, className: windows.StringToUTF16Ptr("UCUFixture")}
	wc.size = uint32(unsafe.Sizeof(wc))
	registerClass.Call(uintptr(unsafe.Pointer(&wc)))

	bar, _, _ := createMenu.Call()
	file, _, _ := createMenu.Call()
	appendMenu.Call(file, mfString, idHello, u16("打招呼(&H)\tCtrl+H"))
	appendMenu.Call(file, mfSeparatr, 0, 0)
	appendMenu.Call(file, mfString|mfGrayed, idDisabled, u16("不可用的项(&D)"))
	edit, _, _ := createMenu.Call()
	appendMenu.Call(edit, mfString, idClear, u16("清空(&C)"))
	appendMenu.Call(bar, mfPopup, file, u16("文件(&F)"))
	appendMenu.Call(bar, mfPopup, edit, u16("编辑(&E)"))

	h, _, _ := createWindow.Call(0, u16("UCUFixture"), u16("UCU 测试窗口"), wsOverlapped, 0x80000000, 0x80000000, 0, 0, 0, 0, inst, 0)
	// Sized after creation, when the window's scale is known.
	dpi, _, _ := getDpiForWnd.Call(h)
	user32.NewProc("SetWindowPos").Call(h, 0, 0, 0, uintptr(480*int(dpi)/96), uintptr(460*int(dpi)/96), 0x0002|0x0004|0x0010)
	setMenu.Call(h, bar)
	showWindow.Call(h, 4) // SW_SHOWNOACTIVATE
	var msg [48]byte
	for {
		r, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		translateMsg.Call(uintptr(unsafe.Pointer(&msg)))
		dispatchMsg.Call(uintptr(unsafe.Pointer(&msg)))
	}
}
