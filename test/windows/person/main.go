//go:build windows

// Person stands in for the user at the PC while UCU works in the background, for testing
// what happens when both are at it. It shows windows of its own, and reports what came
// between: the keyboard taken from its window, its letters lost, letters that are not its
// own, the pointer moved.
//
//	person.exe work [-seconds 120] [-any] [-blind] [-other "chrome.exe --new-window ..."] [-log file]
//	    switches between two windows with the real pointer, types into them with real keys
//	    and, with -other, opens another window of a program by that command and closes it:
//	    right after a click, as from the taskbar, and right after Return, as from a
//	    launcher, in turn. With -blind it types on without looking at the screen, as many
//	    people do, and counts the letters its windows did not get; only test windows may
//	    be open then, as they go to whatever is in front.
//	person.exe cover -window ID [-part] [-any] [-seconds 60]
//	    lies over a window, or over its left half, with an opaque window in front.
//
// With -any the window in front keeps letting every program come forward, as Windows also
// does once the PC has had no input for 200 seconds. Work stops as soon as a real mouse or
// keyboard is used: someone is at the PC.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	proc   = user32.NewProc

	foregroundWindow = proc("GetForegroundWindow")
	allowForeground  = proc("AllowSetForegroundWindow")
	sendInput        = proc("SendInput")
	getWindowRect    = proc("GetWindowRect")
	windowFromPoint  = proc("WindowFromPoint")
	getAncestor      = proc("GetAncestor")
	getCursorPos     = proc("GetCursorPos")
	setCursorPos     = proc("SetCursorPos")
	postMessage      = proc("PostMessageW")
	sendMessage      = proc("SendMessageW")
	nextHook         = proc("CallNextHookEx")

	began           = time.Now()
	out   io.Writer = os.Stdout
)

type rect struct{ L, T, R, B int32 }
type point struct{ X, Y int32 }

func say(format string, a ...any) {
	fmt.Fprintf(out, "%s %s\n", time.Now().Format("15:04:05.000"), fmt.Sprintf(format, a...))
}

func front() uintptr { h, _, _ := foregroundWindow.Call(); return h }

func describe(h uintptr) string {
	if h == 0 {
		return "没有窗口"
	}
	var c [128]uint16
	proc("GetClassNameW").Call(h, uintptr(unsafe.Pointer(&c[0])), 128)
	pid := pidOf(h)
	name := "?"
	if p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid); err == nil {
		var b [1024]uint16
		n := uint32(len(b))
		if windows.QueryFullProcessImageName(p, 0, &b[0], &n) == nil {
			name = filepath.Base(windows.UTF16ToString(b[:]))
		}
		windows.CloseHandle(p)
	}
	return fmt.Sprintf("%s [%s] 窗口 %d 进程 %d", name, windows.UTF16ToString(c[:]), h, pid)
}

func pidOf(h uintptr) uint32 {
	var pid uint32
	proc("GetWindowThreadProcessId").Call(h, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func rectOf(h uintptr) rect {
	var r rect
	getWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	return r
}

func text(h uintptr) string {
	n, _, _ := sendMessage.Call(h, 0x000E, 0, 0) // WM_GETTEXTLENGTH
	b := make([]uint16, n+1)
	sendMessage.Call(h, 0x000D, uintptr(len(b)), uintptr(unsafe.Pointer(&b[0])))
	return windows.UTF16ToString(b)
}

func create(class, title string, style uintptr, r rect, parent uintptr) uintptr {
	h, _, _ := proc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(class))),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(title))), style,
		uintptr(r.L), uintptr(r.T), uintptr(r.R-r.L), uintptr(r.B-r.T), parent, 0, 0, 0)
	return h
}

// input is an INPUT: the union's fields start at data.
type input struct {
	typ  uint32
	_    uint32
	data [32]byte
}

func key(vk, scan uint16, flags uint32) input {
	in := input{typ: 1}
	*(*uint16)(unsafe.Pointer(&in.data[0])) = vk
	*(*uint16)(unsafe.Pointer(&in.data[2])) = scan
	*(*uint32)(unsafe.Pointer(&in.data[4])) = flags
	return in
}

func button(flags uint32) input {
	in := input{}
	*(*uint32)(unsafe.Pointer(&in.data[12])) = flags
	return in
}

func send(in ...input) {
	sendInput.Call(uintptr(len(in)), uintptr(unsafe.Pointer(&in[0])), unsafe.Sizeof(in[0]))
}

// typeChar types a character with real key events that carry it, past any input method.
func typeChar(r byte) {
	const unicode, up = 0x0004, 0x0002
	send(key(0, uint16(r), unicode), key(0, uint16(r), unicode|up))
}

// letAnyForward keeps the foreground open to every program while one of these windows is
// in front. Only the process in front may do that.
func letAnyForward(mine func(uintptr) bool) {
	const any = 0xFFFFFFFF
	for ; ; time.Sleep(50 * time.Millisecond) {
		if mine(front()) {
			allowForeground.Call(any)
		}
	}
}

// onMain runs f on the thread that has the windows.
var onMain = make(chan func(), 8)

func do(f func()) {
	done := make(chan struct{})
	onMain <- func() { f(); close(done) }
	<-done
}

func pump() {
	var msg [48]byte
	for {
		select {
		case f := <-onMain:
			f()
		default:
		}
		for {
			if r, _, _ := proc("PeekMessageW").Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1); r == 0 {
				break
			}
			proc("TranslateMessage").Call(uintptr(unsafe.Pointer(&msg)))
			proc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg)))
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func main() {
	runtime.LockOSThread()
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "person.exe work|cover ...")
		os.Exit(2)
	}
	fl := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	seconds := fl.Int("seconds", 120, "how long")
	anyone := fl.Bool("any", false, "let every program come forward")
	blind := fl.Bool("blind", false, "type on without looking at what is in front")
	other := fl.String("other", "", "command that opens another window of a program")
	window := fl.Uint64("window", 0, "the window to cover")
	part := fl.Bool("part", false, "cover the left half only")
	logTo := fl.String("log", "", "also write there")
	fl.Parse(os.Args[2:])
	if *logTo != "" {
		f, err := os.Create(*logTo)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		out = io.MultiWriter(os.Stdout, f)
	}
	proc("SetProcessDpiAwarenessContext").Call(^uintptr(3)) // per monitor, v2
	length := time.Duration(*seconds) * time.Second
	switch os.Args[1] {
	case "cover":
		go cover(uintptr(*window), *part, *anyone, length)
	case "work":
		watchRealInput()
		go work(*anyone, *blind, *other, length)
	}
	pump()
}

func cover(over uintptr, part, anyone bool, length time.Duration) {
	r := rectOf(over)
	if r.R <= r.L {
		say("没有这个窗口")
		os.Exit(1)
	}
	if part {
		r.R = r.L + (r.R-r.L)/2
	}
	var h uintptr
	do(func() {
		// WS_CAPTION, visible. Chromium goes on drawing behind a WS_POPUP window: it takes one
		// for a menu that is soon gone (gfx::IsWindowVisibleAndFullyOpaque).
		h = create("STATIC", "用来盖住别的窗口", 0x10C00000, r, 0)
		raise(h)
	})
	middle := point{r.L + (r.R-r.L)/2, r.T + (r.B-r.T)/2}
	onTop := func() bool { return rootAt(middle) == h }
	if onTop() && front() != h {
		var was point
		getCursorPos.Call(uintptr(unsafe.Pointer(&was)))
		click(middle)
		setCursorPos.Call(uintptr(was.X), uintptr(was.Y))
	}
	if anyone {
		go letAnyForward(func(f uintptr) bool { return f == h })
	}
	time.Sleep(300 * time.Millisecond)
	say("盖住了 %s；盖在最上面：%v，前台是自己：%v", describe(over), onTop(), front() == h)
	was := front()
	for end := time.Now().Add(length); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if f := front(); f != was {
			say("前台变成 %s", describe(f))
			was = f
		}
	}
	say("结束；还盖在最上面：%v，前台是自己：%v", onTop(), front() == h)
	os.Exit(0)
}

// raise puts a window above the others, which Windows lets any process do, unlike taking
// the keyboard.
func raise(h uintptr) {
	for _, after := range []uintptr{^uintptr(0), ^uintptr(1)} { // topmost, and no longer
		proc("SetWindowPos").Call(h, after, 0, 0, 0, 0, 0x53) // no size, no move, no activation, shown
	}
}

func rootAt(p point) uintptr {
	h, _, _ := windowFromPoint.Call(*(*uintptr)(unsafe.Pointer(&p)))
	root, _, _ := getAncestor.Call(h, 2)
	return root
}

func click(at point) {
	setCursorPos.Call(uintptr(at.X), uintptr(at.Y))
	time.Sleep(60 * time.Millisecond)
	send(button(0x0002))
	time.Sleep(60 * time.Millisecond)
	send(button(0x0004))
	time.Sleep(150 * time.Millisecond)
}

type pane struct {
	top, edit uintptr
	want      string // what it should hold
}

func work(anyone, blind bool, other string, length time.Duration) {
	var panes [2]*pane
	do(func() {
		for i, at := range []point{{60, 60}, {460, 260}} {
			p := &pane{}
			p.top = create("#32770", []string{"模拟的人：甲", "模拟的人：乙"}[i], 0x10CF0000, rect{at.X, at.Y, at.X + 640, at.Y + 420}, 0)
			var c rect
			proc("GetClientRect").Call(p.top, uintptr(unsafe.Pointer(&c)))
			p.edit = create("EDIT", "", 0x50200044, c, p.top) // child, visible, scrolls, many lines
			panes[i] = p
		}
	})
	mine := func(h uintptr) bool { return h == panes[0].top || h == panes[1].top }
	if anyone {
		go letAnyForward(mine)
	}

	// Who is in front, as often as Windows lets one look.
	var expect atomic.Uintptr // 0: any window may come forward now
	taken, takenFor := 0, time.Duration(0)
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		was, since := front(), time.Now()
		lost := false
		for {
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
			f, now := front(), time.Now()
			if f == was {
				continue
			}
			e := expect.Load()
			if lost {
				takenFor += now.Sub(since)
				say("  前台被占了 %d 毫秒", now.Sub(since).Milliseconds())
			}
			if lost = e != 0 && f != e && f != 0; lost {
				taken++
				say("前台被拿走：%s", describe(f))
			}
			was, since = f, now
		}
	}()

	typed, wrong, missing, moved, covered, opened, behind := 0, 0, 0, 0, 0, 0, 0
	end := time.Now().Add(length)
	for n := 0; time.Now().Before(end); n++ {
		p := panes[n%2]
		expect.Store(0)
		at := clickInto(p)
		if at == nil {
			covered++
			time.Sleep(500 * time.Millisecond)
			continue
		}
		expect.Store(p.top)
		words := fmt.Sprintf("w%04d the quick brown fox. ", n)
		for i := 0; i < len(words); i++ {
			for noticed := time.Now(); !blind && front() != p.top && time.Since(noticed) < 3*time.Second; {
				time.Sleep(20 * time.Millisecond) // a person stops to look, then clicks back
			}
			if !blind && front() != p.top {
				break
			}
			typeChar(words[i])
			p.want += words[i : i+1]
			typed++
			time.Sleep(time.Duration(50+(i*37+n*13)%80) * time.Millisecond)
		}
		time.Sleep(150 * time.Millisecond)
		if got := text(p.edit); got != p.want {
			wrong++
			missing += max(len([]rune(p.want))-len([]rune(got)), 0)
			say("窗口里的字不对：应为 …%q，实为 …%q（应有 %d 个字，实有 %d 个）", tail(p.want), tail(got), len(p.want), len([]rune(got)))
			p.want = got
		}
		if len(p.want) > 2000 {
			sendMessage.Call(p.edit, 0x000C, 0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("")))) // WM_SETTEXT
			p.want = ""
		}
		var now point
		getCursorPos.Call(uintptr(unsafe.Pointer(&now)))
		if now != *at {
			moved++
			say("鼠标被移动：%v 到 %v", *at, now)
		}
		if other != "" && n%4 == 3 {
			expect.Store(0)
			if n%8 == 3 {
				say("点一下鼠标，然后打开另一个窗口")
				click(*at)
			} else {
				say("按回车，然后打开另一个窗口")
				const enter, up = 0x0D, 0x0002
				send(key(enter, 0x1C, 0))
				time.Sleep(80 * time.Millisecond)
				send(key(enter, 0x1C, up))
				p.want += "\r\n"
			}
			opened++
			if !openAndClose(other) {
				behind++
			}
		}
	}
	close(stop)
	<-stopped
	say("结果：打了 %d 个字；字不对 %d 次，少了 %d 个字；前台被拿走 %d 次，共 %d 毫秒；鼠标被移动 %d 次；点不到自己的窗口 %d 次；打开另一个窗口 %d 次，其中 %d 次没有留在前面",
		typed, wrong, missing, taken, takenFor.Milliseconds(), moved, covered, opened, behind)
	os.Exit(0)
}

func tail(s string) string {
	if r := []rune(s); len(r) > 40 {
		return string(r[len(r)-40:])
	}
	return s
}

// clickInto clicks into a pane with the real pointer and puts the caret at the end of its
// text, or returns nil when another window lies there.
func clickInto(p *pane) *point {
	if front() != p.top { // a person would pick it from the taskbar when it is covered
		do(func() { raise(p.top) })
		time.Sleep(100 * time.Millisecond)
	}
	r := rectOf(p.edit)
	at := point{r.L + (r.R-r.L)/2, r.B - 30}
	if root := rootAt(at); root != p.top {
		say("自己的窗口被 %s 挡住", describe(root))
		return nil
	}
	click(at)
	if front() != p.top {
		say("点了自己的窗口，前台却是 %s", describe(front()))
	}
	const setSel = 0x00B1
	sendMessage.Call(p.edit, setSel, 1<<30, 1<<30)
	getCursorPos.Call(uintptr(unsafe.Pointer(&at)))
	return &at
}

func topWindows() map[uintptr]bool {
	all := map[uintptr]bool{}
	for h := uintptr(0); ; {
		if h, _, _ = proc("FindWindowExW").Call(0, h, 0, 0); h == 0 {
			return all
		}
		if v, _, _ := proc("IsWindowVisible").Call(h); v != 0 {
			all[h] = true
		}
	}
}

// openAndClose opens another window of a program the way a person does, looks at it for
// two seconds, and closes it. It reports whether the window stayed in front meanwhile.
func openAndClose(command string) (stayed bool) {
	before := topWindows()
	cmd := exec.Command(strings.Fields(command)[0])
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: command}
	if err := cmd.Start(); err != nil {
		say("  没有打开：%v", err)
		return false
	}
	go cmd.Wait()
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		h := front()
		if h == 0 || before[h] {
			continue
		}
		say("  到前台的是 %s", describe(h))
		stayed = true
		for look := time.Now().Add(2 * time.Second); time.Now().Before(look); time.Sleep(20 * time.Millisecond) {
			if f := front(); f != h {
				say("  看它的时候前台变成 %s", describe(f))
				stayed = false
				break
			}
		}
		postMessage.Call(h, 0x0010, 0, 0) // WM_CLOSE
		time.Sleep(700 * time.Millisecond)
		say("  关掉以后前台是 %s", describe(front()))
		return stayed
	}
	say("  8 秒里没有新窗口到前台；前台是 %s", describe(front()))
	return false
}

// watchRealInput ends the program when a real mouse or keyboard is used. Of a key it looks
// only at whether a program sent it.
func watchRealInput() {
	stop := func(what string) {
		say("真实的%s有动作，有人在用电脑：停下", what)
		os.Exit(3)
	}
	install := func(id int, f any) {
		mod, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
		proc("SetWindowsHookExW").Call(uintptr(id), windows.NewCallback(f), mod, 0)
	}
	install(14, func(code, msg uintptr, e *struct {
		at          point
		data, flags uint32
	}) uintptr {
		if int32(code) >= 0 && e.flags&1 == 0 && time.Since(began) > time.Second {
			stop("鼠标")
		}
		r, _, _ := nextHook.Call(0, code, msg, uintptr(unsafe.Pointer(e)))
		return r
	})
	install(13, func(code, msg uintptr, e *struct{ _, _, flags uint32 }) uintptr {
		if int32(code) >= 0 && e.flags&0x10 == 0 && time.Since(began) > time.Second {
			stop("键盘")
		}
		r, _, _ := nextHook.Call(0, code, msg, uintptr(unsafe.Pointer(e)))
		return r
	})
}
