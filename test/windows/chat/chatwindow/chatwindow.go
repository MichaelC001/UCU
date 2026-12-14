//go:build windows

// Package chatwindow is a window that takes input the way WeChat 4.2 does, which is built on
// Qt 5.15, for testing UCU without a WeChat account. What it draws itself, it tells no one
// of: it has no elements.
//
//   - A key is handled as Qt does (QWindowsKeyMapper::translateKeyEvent): it looks at its
//     queue first, which answers messages sent to it, and reads Ctrl and Shift after that.
//   - Half of an emoji is dropped unless it is in the queue while a key goes down.
//   - Every key has it ask to come forward, which lights its taskbar button.
//   - Return sends the message; Shift or Ctrl with it, and U+2028, break the line.
//   - A right click opens a menu in a window of its own.
//   - A click on its picture opens that in another window, which asks to come forward.
//   - Restored from minimized, it drops keys until it gets the focus or a click.
package chatwindow

import (
	"fmt"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")
	proc   = user32.NewProc

	defWindowProc = proc("DefWindowProcW")
	createWindow  = proc("CreateWindowExW")
	showWindow    = proc("ShowWindow")
	invalidate    = proc("InvalidateRect")
	peekMessage   = proc("PeekMessageW")
	getKeyState   = proc("GetKeyState")
	setTimer      = proc("SetTimer")
	fillRect      = proc("FillRect")
	textOut       = gdi32.NewProc("TextOutW")
	textExtent    = gdi32.NewProc("GetTextExtentPoint32W")
)

const (
	wmDestroy     = 0x0002
	wmSize        = 0x0005
	wmSetFocus    = 0x0007
	wmKillFocus   = 0x0008
	wmFocusQueued = 0x8001
	wmPaint       = 0x000F
	wmKeyDown     = 0x0100
	wmKeyUp       = 0x0101
	wmChar        = 0x0102
	wmTimer       = 0x0113
	wmLButtonDown = 0x0201
	wmRButtonUp   = 0x0205

	lineHeight = 26
	inputTop   = 330
	sendLeft   = 420
)

type (
	rect     struct{ L, T, R, B int32 }
	size     struct{ W, H int32 }
	wndClass struct {
		size, style                uint32
		proc                       uintptr
		clsExtra, wndExtra         int32
		instance, icon, cursor, bg uintptr
		menuName, className        *uint16
		iconSm                     uintptr
	}
	paint struct {
		dc       uintptr
		erase    int32
		rc       rect
		restore  int32
		update   int32
		reserved [32]byte
	}
)

// state is what a chat shows. Everything runs on the window's thread.
var state chat

type chat struct {
	focusWindow bool
	stayBehind  bool
	input       []rune
	selected    bool // all of the input
	messages    []string
	high        rune // the first half of an emoji, waiting
	small       bool // minimized
	deaf        bool // restored without the focus
	caretOn     bool
	menu        uintptr
}

// Viewer opens the picture's window; main replaces it to open one of another process.
var Viewer = func() { ShowPicture() }

var (
	window uintptr
	record func(event string, fields map[string]any)
	items  = []string{"复制", "转发", "删除"}
)

func redraw(h uintptr) { invalidate.Call(h, 0, 1) }

func changed(what string) {
	record(what, map[string]any{"input": string(state.input)})
	redraw(window)
}

// comeForward is QWindowsWindow::requestActivateWindow.
func comeForward() {
	if state.stayBehind {
		return
	}
	proc("SetForegroundWindow").Call(window)
	if front, _, _ := proc("GetForegroundWindow").Call(); front == window {
		proc("SetFocus").Call(window)
	}
}

func held(vk uintptr) bool {
	r, _, _ := getKeyState.Call(vk)
	return r&0x8000 != 0
}

func insert(s string) {
	if state.selected {
		state.input, state.selected = nil, false
	}
	state.input = append(state.input, []rune(s)...)
	changed("text")
}

func send() {
	if len(state.input) == 0 {
		return
	}
	state.messages = append(state.messages, string(state.input))
	record("sent", map[string]any{"message": string(state.input)})
	state.input, state.selected = nil, false
	redraw(window)
}

func key(vk uintptr) {
	var msg struct {
		h       uintptr
		message uint32
		wp, lp  uintptr
		_       [16]byte
	}
	const remove = 1
	peekMessage.Call(uintptr(unsafe.Pointer(&msg)), window, 0, 0, 0)
	time.Sleep(2 * time.Millisecond) // Qt looks up the key's text in between
	ctrl, shift := held(0x11), held(0x10)
	comeForward()
	if r, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&msg)), window, wmChar, wmChar, remove); r != 0 {
		switch u := rune(msg.wp); {
		case !utf16.IsSurrogate(u):
			char(u)
		case state.high == 0:
			state.high = u
		default:
			if state.focusWindow {
				insert(string(utf16.DecodeRune(state.high, u)))
			} else {
				record("emoji without focus", nil)
			}
			state.high = 0
		}
		return
	}
	if vk == 0xFC {
		return // no key a user has
	}
	record("key", map[string]any{"vk": vk, "ctrl": ctrl, "shift": shift})
	switch {
	case vk == 'A' && ctrl:
		state.selected = len(state.input) > 0
		changed("select all")
	case vk == 'A':
		insert("a")
	case vk == 0x0D && (ctrl || shift):
		insert("\n")
	case vk == 0x0D:
		send()
	case vk == 0x08 || vk == 0x2E: // Backspace, Delete
		if state.selected {
			state.input, state.selected = nil, false
		} else if n := len(state.input); n > 0 && vk == 0x08 {
			state.input = state.input[:n-1]
		}
		changed("deleted")
	case vk == 0x1B && state.menu != 0:
		closeMenu()
	}
}

func char(u rune) {
	comeForward()
	switch {
	case utf16.IsSurrogate(u):
		record("dropped", map[string]any{"unit": fmt.Sprintf("%04X", u)})
	case u == 0x2028 || u == 0x2029:
		insert("\n")
	case u >= ' ':
		insert(string(u))
	}
}

func openMenu(x, y int32) {
	closeMenu()
	var r rect
	proc("GetWindowRect").Call(window, uintptr(unsafe.Pointer(&r)))
	const popup, noActivate, toolWindow, topmost = 0x80000000, 4, 0x80, 8
	state.menu, _, _ = createWindow.Call(toolWindow|topmost, text("Qt51514QWindowPopupDropShadowSaveBits"), 0, popup,
		uintptr(r.L+x), uintptr(r.T+y), 140, uintptr(len(items)*lineHeight+12), 0, 0, 0, 0)
	showWindow.Call(state.menu, noActivate)
	record("menu opened", nil)
}

func closeMenu() {
	if state.menu != 0 {
		proc("DestroyWindow").Call(state.menu)
		state.menu = 0
	}
}

var keep []*uint16 // strings handed to the system stay alive

func text(s string) uintptr {
	p, _ := windows.UTF16PtrFromString(s)
	keep = append(keep, p)
	return uintptr(unsafe.Pointer(p))
}

func write(dc uintptr, x, y int32, s string) (width int32) {
	u := utf16.Encode([]rune(s))
	if len(u) == 0 {
		return 0
	}
	textOut.Call(dc, uintptr(x), uintptr(y), uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)))
	var sz size
	textExtent.Call(dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)), uintptr(unsafe.Pointer(&sz)))
	return sz.W
}

func fill(dc uintptr, r rect, color uintptr) {
	brush, _, _ := gdi32.NewProc("CreateSolidBrush").Call(color)
	fillRect.Call(dc, uintptr(unsafe.Pointer(&r)), brush)
	gdi32.NewProc("DeleteObject").Call(brush)
}

func draw(h uintptr) {
	var ps paint
	dc, _, _ := proc("BeginPaint").Call(h, uintptr(unsafe.Pointer(&ps)))
	defer proc("EndPaint").Call(h, uintptr(unsafe.Pointer(&ps)))
	font, _, _ := gdi32.NewProc("CreateFontW").Call(18, 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, text("Microsoft YaHei UI"))
	old, _, _ := gdi32.NewProc("SelectObject").Call(dc, font)
	defer func() {
		gdi32.NewProc("SelectObject").Call(dc, old)
		gdi32.NewProc("DeleteObject").Call(font)
	}()
	gdi32.NewProc("SetBkMode").Call(dc, 1)
	if h != window && h != state.menu {
		fill(dc, rect{0, 0, 600, 400}, 0xC08040)
		return
	}
	if h == state.menu {
		for i, it := range items {
			write(dc, 12, int32(6+i*lineHeight), it)
		}
		return
	}
	y := int32(12)
	for _, m := range state.messages[max(0, len(state.messages)-8):] {
		for _, l := range strings.Split(m, "\n") {
			write(dc, 24, y, l)
			y += lineHeight
		}
		y += 8
	}
	fill(dc, picture, 0xC08040)
	fill(dc, rect{0, inputTop, 520, inputTop + 1}, 0xC0C0C0)
	x, y := int32(12), int32(inputTop+12)
	for i, l := range strings.Split(string(state.input), "\n") {
		if i > 0 {
			y += lineHeight
		}
		if state.selected {
			fill(dc, rect{12, y, 400, y + 22}, 0xF0D0A0)
		}
		x = 12 + write(dc, 12, y, l)
	}
	if state.caretOn {
		fill(dc, rect{x, y, x + 2, y + 20}, 0)
	}
	color := uintptr(0xE8E8E8)
	if len(state.input) > 0 {
		color = 0x60C007
	}
	fill(dc, rect{sendLeft, inputTop + 90, sendLeft + 80, inputTop + 120}, color)
	write(dc, sendLeft+22, inputTop+95, "发送")
}

// picture is a message with a picture.
var picture = rect{24, inputTop - 60, 104, inputTop - 10}

// ShowPicture opens the picture's window as Qt shows and activates one.
func ShowPicture() {
	const overlapped, anywhere, normal = 0x00CF0000, 0x80000000, 1
	h, _, _ := createWindow.Call(0, text(windowClass), text("图片和视频"), overlapped, anywhere, anywhere, 600, 400, 0, 0, 0, 0)
	showWindow.Call(h, normal)
	proc("SetForegroundWindow").Call(h)
	proc("SetFocus").Call(h)
	record("picture opened", nil)
}

func handle(h, msg, wp, lp uintptr) uintptr {
	x, y := int32(int16(lp)), int32(int16(lp>>16))
	if h != window && h != state.menu && msg != wmPaint && msg != wmDestroy { // the picture's window, or one being made
		r, _, _ := defWindowProc.Call(h, msg, wp, lp)
		return r
	}
	switch msg {
	case wmPaint:
		draw(h)
		return 0
	case wmLButtonDown:
		if h == state.menu {
			if i := int(y-6) / lineHeight; i >= 0 && i < len(items) {
				record("menu item", map[string]any{"item": items[i]})
			}
			closeMenu()
			return 0
		}
		closeMenu()
		comeForward()
		state.deaf, state.selected = false, false
		record("click", map[string]any{"x": x, "y": y})
		switch {
		case x >= sendLeft && y >= inputTop+90:
			send()
		case x >= picture.L && x < picture.R && y >= picture.T && y < picture.B:
			Viewer()
		}
		redraw(h)
		return 0
	case wmRButtonUp:
		if h == window {
			openMenu(x, y)
		}
		return 0
	case wmKeyDown:
		if state.deaf {
			record("key lost", map[string]any{"vk": wp})
			return 0
		}
		key(wp)
		return 0
	case wmKeyUp:
		if !state.deaf {
			comeForward()
		}
		return 0
	case wmChar:
		if state.deaf {
			record("character lost", nil)
			return 0
		}
		char(rune(wp))
		return 0
	case wmSetFocus:
		state.deaf = false
		record("focus", nil)
		proc("PostMessageW").Call(h, wmFocusQueued, 1, 0)
	case wmKillFocus:
		proc("PostMessageW").Call(h, wmFocusQueued, 0, 0)
	case wmFocusQueued:
		state.focusWindow = wp != 0
		return 0
	case wmSize:
		const minimized = 1
		if h == window && wp == minimized {
			state.small = true
			record("minimized", nil)
		} else if h == window && state.small {
			state.small, state.deaf = false, true
			record("restored", nil)
		}
	case wmTimer:
		switch wp {
		case 1:
			state.caretOn = !state.caretOn
			redraw(h)
		case 2:
			News()
		}
	case wmDestroy:
		if h == window || window == 0 {
			proc("PostQuitMessage").Call(0)
			return 0
		}
	}
	r, _, _ := defWindowProc.Call(h, msg, wp, lp)
	return r
}

// News lights the window's taskbar button as Qt's alert does (QWindowsWindow::alertWindow):
// ten blinks, and then it stays lit.
func News() {
	flash := struct {
		size         uint32
		h            uintptr
		flags, count uint32
		timeout      uint32
	}{h: window, flags: 2 /* FLASHW_TRAY */, count: 10}
	flash.size = uint32(unsafe.Sizeof(flash))
	proc("FlashWindowEx").Call(uintptr(unsafe.Pointer(&flash)))
	record("news", nil)
}

// Run shows the window without bringing it forward and runs its messages until it is
// closed, on a thread the caller has locked. tell is called with what the window got, the
// first time with "ready". With news, its taskbar button lights each time that long has
// passed, as it does for a new message.
func Run(tell func(event string, fields map[string]any), news time.Duration) {
	run(tell, news, false)
}

// RunBehind keeps the fixture from taking foreground focus during the emoji regression.
func RunBehind(tell func(event string, fields map[string]any)) {
	run(tell, 0, true)
}

func run(tell func(event string, fields map[string]any), news time.Duration, stayBehind bool) {
	record, state = tell, chat{stayBehind: stayBehind}
	register()
	const overlapped, anywhere = 0x00CF0000, 0x80000000
	window, _, _ = createWindow.Call(0, text(windowClass), text("聊天测试"), overlapped, anywhere, anywhere, 540, 500, 0, 0, 0, 0)
	// Explorer's startup information can override the first ShowWindow call (Windows 11
	// 23H2, 2026-12-13). Show it without activating or moving it, even from Explorer.
	const noSize, noMove, noZOrder, noActivate, show = 1, 2, 4, 0x10, 0x40
	proc("SetWindowPos").Call(window, 0, 0, 0, 0, 0, noSize|noMove|noZOrder|noActivate|show)
	setTimer.Call(window, 1, 530, 0)
	if news > 0 {
		setTimer.Call(window, 2, uintptr(news.Milliseconds()), 0)
	}
	record("ready", map[string]any{"hwnd": window})
	loop()
}

// RunPicture is a process that shows the picture's window only.
func RunPicture() {
	record = func(string, map[string]any) {}
	register()
	ShowPicture()
	loop()
}

const windowClass = "Qt51514QWindowIcon"

func register() {
	proc("SetProcessDpiAwarenessContext").Call(^uintptr(3)) // per-monitor v2
	for _, name := range []string{windowClass, "Qt51514QWindowPopupDropShadowSaveBits"} {
		const arrow, white = 32512, 6
		cursor, _, _ := proc("LoadCursorW").Call(0, arrow)
		wc := wndClass{proc: syscall.NewCallback(handle), cursor: cursor, bg: white, className: windows.StringToUTF16Ptr(name)}
		wc.size = uint32(unsafe.Sizeof(wc))
		proc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&wc)))
	}
}

func loop() {
	var msg [48]byte
	for {
		if r, _, _ := proc("GetMessageW").Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0); int32(r) <= 0 {
			return
		}
		// Not TranslateMessage: posted characters come as they are, and posted keys type none.
		proc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg)))
	}
}
