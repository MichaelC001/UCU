package platform

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"

	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Input in the background: window messages posted to the window under the point, or to the
// window with keyboard focus in the target's thread. Nothing goes through the system's
// input queue, so the user's pointer, keyboard and foreground window stay as they are.

// SkyLightAvailable is the macOS check for routing events to one window; on Windows
// posting to a window always is.
func SkyLightAvailable() bool { return true }

var procClientToScreen = user32.NewProc("ClientToScreen")

// deepestChild is the innermost visible, enabled child window of root at a screen point.
func deepestChild(root hwnd, x, y int32) hwnd {
	cur := root
	for range 16 {
		p := point{x, y}
		procScreenToClient.Call(uintptr(cur), uintptr(unsafe.Pointer(&p)))
		c, _, _ := procChildWindowFromPointEx.Call(uintptr(cur), uintptr(uint32(p.X))|uintptr(uint32(p.Y))<<32,
			cwpSkipInvisible|cwpSkipDisabled|cwpSkipTransparent)
		if c == 0 || hwnd(c) == cur {
			break
		}
		cur = hwnd(c)
	}
	return cur
}

// clientLParam is a screen point as the window's mouse messages carry it. Both this and
// screenLParam are in physical pixels whatever the window's awareness of the scale: Windows
// converts the point of every posted mouse message, the wheel's too, to the units of the
// window it is for (measured for all kinds of awareness at 200%, Windows 11 22631, 2026-12-14).
func clientLParam(h hwnd, x, y float64) uintptr {
	var o point
	procClientToScreen.Call(uintptr(h), uintptr(unsafe.Pointer(&o)))
	return screenLParam(x-float64(o.X), y-float64(o.Y))
}

func screenLParam(x, y float64) uintptr {
	return uintptr(uint16(int16(math.Round(x)))) | uintptr(uint16(int16(math.Round(y))))<<16
}

func mouseMessages(button int) (down, up, dbl uint32, mk uintptr) {
	if button == 1 {
		return wmRButtonDown, wmRButtonUp, wmRButtonDbl, mkRButton
	}
	return wmLButtonDown, wmLButtonUp, wmLButtonDbl, mkLButton
}

// errRealPointer is for Sublime Text and Sublime Merge, which ask the system where the
// pointer is instead of reading it in the message: a click sent to the end of line 4 selected
// line 6, under the user's pointer, and the text typed next replaced it (2026-12-12).
var errRealPointer = errors.New("this app acts where the user's own pointer is, wherever a click is sent, so nothing was sent. " +
	"Pass foreground=true, which takes the real pointer there once the user pauses, or work by keyboard: press_key and type_text do reach it in the background")

// forPointer is the window pointer events are for, ready to take them.
func forPointer(t Target) (hwnd, error) {
	root := hwnd(t.Window)
	if !root.valid() {
		return 0, errors.New("the window is gone")
	}
	if err := Reachable(root.pid()); err != nil {
		return 0, err
	}
	if root.class() == "PX_WINDOW_CLASS" {
		return 0, errRealPointer
	}
	forInput(root)
	return root, nil
}

// Click posts a click at a global point to the window under it, inside the target window.
// Button 0 is left, 1 is right.
func Click(t Target, x, y float64, button, count int, primer, key bool) error {
	root, err := forPointer(t)
	if err != nil {
		return err
	}
	// A browser's own bar takes the focus on a click only while its window is the active one
	// of its thread (FocusManager::SetFocusedViewWithReason), which one sent back from the front
	// is not: an address was written into the address field, and the Return after it went to the
	// page (2026-12-12).
	if root.chromium() && pageAt(root, x, y) == 0 {
		focusPage(root)
	}
	h := deepestChild(root, int32(math.Round(x)), int32(math.Round(y)))
	lp := clientLParam(h, x, y)
	down, up, dbl, mk := mouseMessages(button)
	dblClicks := classStyle(h)&csDblClks != 0
	// Not under shielded: a control takes the focus on a click, and Windows refuses it to a
	// window whose top-level window is disabled; a list box then ignored the click, and
	// Notepad's editor never got the focus (2026-12-12).
	user := holdFront(root)
	posted := 0
	for i := range max(count, 1) {
		m := down
		if i%2 == 1 && dblClicks {
			m = dbl
		}
		if err := t.check(); err != nil {
			user.keep()
			return err
		}
		// Nothing comes between the move and the press: Windows tells the control at once that
		// the pointer, which is elsewhere, has left it, and a .NET link is no longer pressed
		// (LinkLabel, 2026-12-14: with the check between them, two presses of two).
		if i == 0 {
			postMessage(h, wmMouseMove, 0, lp)
			posted++
		}
		postMessage(h, m, mk, lp)
		postMessage(h, up, 0, lp)
		posted += 2
	}
	flush(h, posted)
	user.keep()
	return nil
}

// PointerPlacesCaret: a click posted to a classic or rich edit control puts its caret where
// it lands, and gives it its app's focus (Notepad, 2026-12-12).
func PointerPlacesCaret() bool { return true }

func classStyle(h hwnd) uintptr {
	v, _, _ := procGetClassLongPtrW.Call(uintptr(h), negIndex(gclStyle))
	return v
}

// Scroll scrolls at a global point; positive dy scrolls the content down the window (the
// wheel turned away from the user). The element there scrolls through its scroll pattern
// when it has one; otherwise wheel turns are posted, three lines each, about 60 pixels at
// 96 dpi.
func Scroll(t Target, x, y float64, dx, dy int) error {
	root, err := forPointer(t)
	if err != nil {
		return err
	}
	if took, err := scrollPattern(t, root, x, y, dx, dy); took {
		return err
	}
	h := deepestChild(root, int32(math.Round(x)), int32(math.Round(y)))
	perTurn := 60 * monitorScale(root)
	lp := screenLParam(x, y)
	send := func(msg uint32, px int) error {
		turns := int(math.Round(math.Abs(float64(px)) / perTurn))
		if px != 0 && turns == 0 {
			turns = 1
		}
		delta := int16(120)
		if px < 0 {
			delta = -120
		}
		for range min(turns, 60) {
			if err := t.check(); err != nil {
				return err
			}
			postMessage(h, msg, uintptr(uint16(delta))<<16, lp)
		}
		return nil
	}
	if err := send(wmMouseWheel, dy); err != nil {
		return err
	}
	if err := send(wmMouseHWheel, -dx); err != nil {
		return err
	}
	flush(h, 1)
	return nil
}

// scrollPattern scrolls the listed element under the point, or the nearest one above it
// that scrolls on that axis, a page at a time: apps that ignore posted wheel messages
// (WinUI, XAML) take this too. It reports whether an element took it: ChatGPT's settings
// (Electron) said yes and stayed where they were (2026-12-12), so the position is compared.
func scrollPattern(t Target, root hwnd, x, y float64, dx, dy int) (took bool, err error) {
	if _, err := automation(); err != nil {
		return false, nil
	}
	type link struct {
		el   *comObject
		span float64
	}
	vertical, d := dy != 0, dy
	if !vertical {
		d = dx
	}
	reg := windowRegistry(t.PID, t.Window)
	reg.mu.Lock()
	byID := map[int]Node{}
	for _, n := range reg.nodes {
		byID[n.ID] = n
	}
	var chain []link
	for id := reg.deepestAt(x, y); id != 0; id = reg.paren[id] {
		if el := reg.elems[id]; el != nil {
			el.addRef()
			span := byID[id].H
			if !vertical {
				span = byID[id].W
			}
			chain = append(chain, link{el, span})
		}
	}
	reg.mu.Unlock()
	defer func() {
		for _, l := range chain {
			l.el.release()
		}
	}()
	for _, l := range chain {
		p := pattern(l.el, patScroll)
		if p == nil {
			continue
		}
		var can int32
		if vertical {
			p.call(10, uintptr(unsafe.Pointer(&can))) // get_CurrentVerticallyScrollable
		} else {
			p.call(9, uintptr(unsafe.Pointer(&can)))
		}
		if can == 0 || l.span <= 0 {
			p.release()
			continue
		}
		pages := max(1, int(math.Round(math.Abs(float64(d))/(l.span*0.8))))
		amount := uintptr(0) // large decrement: towards the start
		if d < 0 {
			amount = 3 // large increment
		}
		at := func() (percent float64) {
			get := 6 // get_CurrentVerticalScrollPercent
			if !vertical {
				get = 5
			}
			p.call(get, uintptr(unsafe.Pointer(&percent)))
			return percent
		}
		before := at()
		h, v := uintptr(2), amount // 2: no scroll on the other axis
		if !vertical {
			h, v = amount, 2
		}
		var stopped error
		err := shielded(root, func() error {
			for range min(pages, 20) {
				if stopped = t.check(); stopped != nil {
					return stopped
				}
				if err := hrResult("scroll", p.call(3, h, v)); err != nil {
					return err
				}
			}
			return nil
		})
		moved := false
		for deadline := time.Now().Add(400 * time.Millisecond); err == nil && !moved && time.Now().Before(deadline); time.Sleep(30 * time.Millisecond) {
			moved = at() != before
		}
		p.release()
		if stopped != nil {
			return true, stopped
		}
		switch {
		case moved:
			return true, nil
		case err == nil && (d < 0 && before >= 99.9 || d > 0 && before >= 0 && before <= 0.1):
			return true, ErrAtEnd
		}
		return false, nil
	}
	return false, nil
}

func monitorScale(h hwnd) float64 {
	mon, _, _ := procMonitorFromWindow.Call(uintptr(h), monitorDefaultToNearest)
	var dx, dy uint32
	if r, _, _ := procGetDpiForMonitor.Call(mon, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); r != 0 || dx == 0 {
		return 1
	}
	return float64(dx) / 96
}

// Press presses a button at the path's first point, moves through the others at their times
// and lets go up seconds after the press, all posted to the window under the first point.
// Button 0 is left, 1 right; flags are modifier flags the messages carry.
func Press(t Target, pts []PathPoint, up float64, button int, flags uint64, key bool) error {
	if flags&^(FlagControl|FlagShift) != 0 {
		return errors.New("background pointer events only support Ctrl and Shift on Windows; use foreground=true for other modifiers")
	}
	if len(pts) == 0 {
		return errors.New("no points")
	}
	root, err := forPointer(t)
	if err != nil {
		return err
	}
	pageModifiers := button == 0 && flags&(FlagControl|FlagShift) != 0 && root.chromium() &&
		pageAt(root, pts[0].X, pts[0].Y) != 0
	h := deepestChild(root, int32(math.Round(pts[0].X)), int32(math.Round(pts[0].Y)))
	down, upMsg, _, mk := mouseMessages(button)
	var mods uintptr
	if flags&FlagShift != 0 {
		mods |= mkShift
	}
	if flags&FlagControl != 0 {
		mods |= mkControl
	}
	postMessage(h, wmMouseMove, mods, clientLParam(h, pts[0].X, pts[0].Y))
	// The user's pointer is elsewhere, so an app that asks to hear when the pointer leaves
	// hears it a millisecond later. After the press, that ended a drag in Chrome: a slider
	// stopped and a handle lost its pointer capture (2026-12-12). Pressed, Chrome asks no more.
	flush(h, 1)
	time.Sleep(40 * time.Millisecond)
	if pageModifiers && BesideUser(t.Window) {
		return errors.New("no click was sent: the user switched to another window of this browser")
	}
	user := holdFront(root)
	if err := t.check(); err != nil {
		user.keep()
		return err
	}
	start := time.Now()
	postMessage(h, down, mk|mods, clientLParam(h, pts[0].X, pts[0].Y))
	if !pageModifiers || up > 0 || len(pts) > 1 {
		flush(h, 1)
	}
	wait := func(at float64) {
		if d := time.Duration(at*float64(time.Second)) - time.Since(start); d > 0 {
			time.Sleep(d)
		}
	}
	last := pts[0]
	for _, p := range pts[1:] {
		wait(p.At)
		if err := t.check(); err != nil {
			postMessage(h, upMsg, mods, clientLParam(h, last.X, last.Y))
			user.keep()
			return err
		}
		postMessage(h, wmMouseMove, mk|mods, clientLParam(h, p.X, p.Y))
		last = p
	}
	wait(up)
	postMessage(h, upMsg, mods, clientLParam(h, last.X, last.Y))
	flush(h, 1)
	if pageModifiers {
		user.keepModifiedPagePress()
	} else {
		user.keep()
	}
	return nil
}

// keyWindows are the windows keys are meant for, by pid (KeysFor).
var keyWindows sync.Map

// KeysFor names the window of an app the next keys are for.
func KeysFor(pid int, wid uint32) {
	win := hwnd(wid).root()
	keyWindows.Store(pid, win)
	settledBoxes.Delete(win)
}

// InputReaches tells why input for a window does not get there: the window is gone, or a
// dialog of its app has to be answered first. The user's own keys and clicks go nowhere
// then, but posted ones arrive: while Sublime Text asked whether to save, Ctrl+W went to the
// window under the question, which asked once more (2026-12-12).
func InputReaches(wid uint32) error {
	win := hwnd(wid).root()
	if !win.valid() {
		return errors.New("the window is gone")
	}
	if d := heldBy(win); d != 0 {
		return fmt.Errorf("window %d takes no input until window %d %q over it is answered: work in that one first (window=%d)", wid, d, d.title(), d)
	}
	return nil
}

// heldBy is the dialog that has to be answered before a window takes input again, or 0. The
// system's message box may belong to no window, and holds those of its thread.
func heldBy(win hwnd) hwnd {
	if win.enabled() {
		return 0
	}
	_, tid := win.pidTID()
	for _, h := range enumWindows() {
		if h == win || !h.visible() || h.cloaked() || !h.enabled() || !h.captioned() {
			continue
		}
		if _, t := h.pidTID(); h.over(win) || t == tid && h.class() == dialogClass {
			return h
		}
	}
	return 0
}

const dialogClass = "#32770"

// keyTarget is what takes the app's keys: the keyboard focus in the window they are for or
// in a menu of it, else that window. Never the focus in another window of the app: a
// browser's windows share a thread, and so one focus; and a Return for the notice Sublime
// Text had opened broke a line in the text under it, where a click had left the focus
// (2026-12-12). Nothing takes them once the window is gone, or held by a dialog.
func keyTarget(pid int) hwnd {
	var win hwnd
	if w, ok := keyWindows.Load(pid); ok {
		if win = w.(hwnd); !win.valid() || ownerPID(win) != pid && !ownedDialog(win, pid) {
			return 0
		}
	} else if wins := appWindows(pid); len(wins) > 0 {
		win = wins[0]
	} else {
		return 0
	}
	if heldBy(win) != 0 {
		return 0
	}
	if h := focusIn(win); h != 0 {
		return h
	}
	// A dialog gives the focus to the control that had it last, or to its first.
	if win.class() == dialogClass && foregroundWindow().pid() != win.pid() && takeFocus(win) == nil {
		if h := focusIn(win); h != 0 {
			return h
		}
	}
	return win
}

// focusIn is what has the keyboard focus in a window, or in a menu or a list it opened,
// whether or not its app is in front; 0 when nothing there has it.
func focusIn(win hwnd) hwnd {
	// The focus may be in another thread of the window (a browser's content, a XAML island).
	for _, c := range append([]hwnd{win}, enumChildren(win)...) {
		_, tid := c.pidTID()
		if tid == 0 {
			continue
		}
		if gi, ok := threadInfo(tid); ok && gi.hwndFocus != 0 {
			if top := gi.hwndFocus.root(); top == win || top.over(win) && !top.captioned() {
				return gi.hwndFocus
			}
		}
	}
	return 0
}

// PrepareKey resolves the receiving window and finishes any focus changes before
// the caller checks it. The matching release uses the very same window.
func PrepareKey(pid int, text bool) (int, error) {
	h := keyTarget(pid)
	if h == 0 {
		return 0, errors.New("the window no longer takes keys")
	}
	forInput(h)
	focusPage(h.root())
	if text {
		readyForChars(h)
	} else {
		h = explorerKeys(pid, h)
		Keymap()
	}
	return int(h), nil
}

// KeyEvent posts one transition to the control returned by PrepareKey.
func KeyEvent(to, keycode int, flags uint64, down bool) {
	h := hwnd(to)
	if flags&(FlagControl|FlagOption|FlagCommand) == 0 {
		if r, ok := keyChars[KeyStroke{Code: keycode, Flags: flags & FlagShift}]; ok && r != ' ' || keycode == KeySpace {
			if keycode == KeySpace {
				r = ' '
			}
			if h.chromium() {
				pageKey(h, keycode, flags, r, down)
				return
			}
			if h.godot() {
				if down {
					paired(h, uint16(r))
					flush(h, 1)
				}
				return
			}
			if down {
				postMessage(h, wmChar, uintptr(r), 1)
				flush(h, 1)
			}
			return
		}
	}
	lp := 1 | scanBits(keycode)
	if extendedKeys[keycode] {
		lp |= 1 << 24
	}
	alt := flags&FlagOption != 0
	if alt {
		lp |= 1 << 29
	}
	msg := uint32(wmKeyDown)
	switch {
	case down && alt:
		msg = wmSysKeyDown
	case !down && alt:
		msg, lp = wmSysKeyUp, lp|3<<30
	case !down:
		msg, lp = wmKeyUp, lp|3<<30
	}
	withModifiers(h, flags, func() {
		postMessage(h, msg, uintptr(keycode), lp)
		flush(h, 1)
	})
}

// pageKey gives a page a key that types a character. A character alone reaches the page as a
// key without a name, and its shortcuts (j, k) did nothing. The key is sent to the window, and
// the character posted after it: the page gets the key by its name, then the character, or
// only the key when it keeps it for itself. A posted key passes the input method as the app
// takes it from its queue, and Pinyin began a word with it (Chrome 154, 2026-12-13).
func pageKey(h hwnd, keycode int, flags uint64, r rune, down bool) {
	lp := 1 | scanBits(keycode)
	if !down {
		sendWait(h, wmKeyUp, uintptr(keycode), lp|3<<30)
		return
	}
	withModifiers(h, flags&FlagShift, func() {
		if _, ok := sendWait(h, wmKeyDown, uintptr(keycode), lp); ok {
			postMessage(h, wmChar, uintptr(r), lp)
			flush(h, 1)
		}
	})
}

// scanBits is the part of a key message that names the physical key.
func scanBits(keycode int) uintptr {
	layout, _, _ := procGetKeyboardLayout.Call(0)
	scan, _, _ := procMapVirtualKeyExW.Call(uintptr(keycode), 0, layout) // MAPVK_VK_TO_VSC
	return scan << 16
}

// withModifiers runs post while the app's thread reads Ctrl, Shift and Alt as down, as
// flags say. A posted key is read with the keyboard's real state, where they are up:
// Notepad typed the s of ctrl+s (2026-12-12). The state is the app thread's own, shared
// for the moment through AttachThreadInput, and is put back after.
func withModifiers(h hwnd, flags uint64, post func()) {
	if flags&(FlagControl|FlagShift|FlagOption) == 0 {
		post()
		return
	}
	runtime.LockOSThread() // attached input is the thread's
	defer runtime.UnlockOSThread()
	_, tid := h.pidTID()
	self := windows.GetCurrentThreadId()
	if tid == 0 || tid == self {
		post()
		return
	}
	if r, _, _ := procAttachThreadInput.Call(uintptr(self), uintptr(tid), 1); r == 0 {
		post()
		return
	}
	defer procAttachThreadInput.Call(uintptr(self), uintptr(tid), 0)
	var before [256]byte
	procGetKeyboardState.Call(uintptr(unsafe.Pointer(&before[0])))
	now := before
	for flag, vks := range map[uint64][2]int{FlagControl: {0x11, 0xA2}, FlagShift: {0x10, 0xA0}, FlagOption: {0x12, 0xA4}} {
		if flags&flag != 0 {
			now[vks[0]] |= 0x80 // VK_CONTROL and VK_LCONTROL, and so on
			now[vks[1]] |= 0x80
		}
	}
	procSetKeyboardState.Call(uintptr(unsafe.Pointer(&now[0])))
	post()
	// Not back at once: an app may look at its queue while it handles the key, and answers
	// the messages post waited for there, before it reads the state. Qt does so just ahead
	// of reading it (QWindowsKeyMapper::translateKeyEvent, 5.15): 12 of 38 ctrl+a in WeChat
	// came without Ctrl, selected nothing, and the next text went in beside the old
	// (2026-12-12).
	flush(h, 4)
	time.Sleep(20 * time.Millisecond)
	procSetKeyboardState.Call(uintptr(unsafe.Pointer(&before[0])))
}

// readyForChars has a Chromium window pass the characters posted next to its page. Once the
// browser has used a key itself (Escape closing the list of saved logins, a shortcut), it
// drops characters until another key goes down, and posted characters come without one: a
// password typed after Escape never arrived (RenderWidgetHostImpl, 2026-12-12). The key
// types nothing. It is handled before any character is posted: Chromium takes characters
// already waiting behind a key for that key's own, and a page got a "2" from a key without
// a name (2026-12-12).
func readyForChars(h hwnd) {
	if h.chromium() {
		postMessage(h, wmKeyDown, vkNoName, 1)
		postMessage(h, wmKeyUp, vkNoName, 1|3<<30)
		flush(h, 2)
	}
}

const vkNoName = 0xFC // a key no keyboard has

// explorerKeys is where a key for File Explorer goes: to its file list, unless a text field
// has the focus (a name being changed, the address or the search field). Commands on files
// (Ctrl+X, Ctrl+V, F2, Delete, Ctrl+Shift+N, Alt+Up) are the list's.
func explorerKeys(pid int, h hwnd) hwnd {
	if h.root().class() != "CabinetWClass" {
		return h
	}
	if !strings.HasPrefix(h.baseClass(), "edit") {
		if n := AXFocused(pid, uint32(h.root())); n == nil || !n.TextInput {
			if list := explorerList(h); list != 0 {
				// A window that was never in front has not given its list the focus, and the list
				// then leaves Ctrl+X, F2, Return and Ctrl+A alone: in one window of six nothing
				// was cut or renamed, while Alt+Up, which is the window's, worked (2026-12-12).
				if !list.holdsFocus() {
					_, tid := h.pidTID()
					gi, _ := threadInfo(tid)
					err := takeFocus(list)
					debugf("the keys of File Explorer were with %s, now with its list: %v", gi.hwndFocus.class(), err)
				}
				h = list
			}
		}
	}
	return h
}

// explorerList is the file list of a File Explorer window, or 0. In the background the
// keyboard focus is in the window's own bar though a file is selected, and F2 there, or at
// any other part of the window, renames nothing (2026-12-12).
func explorerList(h hwnd) hwnd {
	if root := h.root(); root.class() == "CabinetWClass" {
		for _, c := range enumChildren(root) {
			if c.class() == "DirectUIHWND" && c.visible() && c.parent().class() == "SHELLDLL_DefView" {
				return c
			}
		}
	}
	return 0
}

// UnicodeEvent posts text as characters, each UTF-16 unit a WM_CHAR, waiting for the
// window to take each batch before the next.
func UnicodeEvent(to int, s string) {
	h := hwnd(to)
	posted := 0
	qtFocusChecked := false
	for _, r := range s {
		units := utf16.Encode([]rune{r})
		if h.godot() {
			paired(h, units...)
			if posted += len(units); posted >= 16 {
				flush(h, 1)
				time.Sleep(20 * time.Millisecond) // it keeps up to 512 messages, and takes them once a frame
				posted = 0
			}
			continue
		}
		if len(units) == 2 && h.qt() {
			flush(h, 1)
			if !qtFocusChecked {
				qtFocusChecked = true
				if restore := queueQtEmojiFocus(h); restore != nil {
					defer restore()
				}
			}
			postPair(h, units)
			posted = 0
			continue
		}
		for _, u := range units {
			postMessage(h, wmChar, uintptr(u), 1)
		}
		if posted += len(units); posted >= 16 {
			flush(h, 1)
			posted = 0
		}
	}
	flush(h, 1)
}

// PressNeedsPointer reports a window whose buttons take no press now: Godot's want to be
// pointed at first, which it goes by the window under the real pointer for, wherever a
// message says the pointer is (4.8: BaseButton::on_action_event, and WM_MOUSEMOVE in
// DisplayServerWindows; 2026-12-12). Its fields and lists take a press all the same.
func PressNeedsPointer(wid uint32) bool {
	return hwnd(wid).root().godot() && !PointerOver(wid)
}

// PointerOver is whether the user's pointer is over the window itself. The standard list and
// slider look where it is while they are held: held on row 6, a list selected rows 6 to 8,
// where the pointer was, and a slider dragged to the middle stopped under it (2026-12-14).
func PointerOver(wid uint32) bool {
	var p point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return windowAtPoint(p).root() == hwnd(wid).root()
}

// postPair posts an emoji's two halves to a Qt window. Qt puts them together only when it
// finds each in its queue while it handles a key going down, as the system sends them, and
// drops one that comes alone (QWindowsKeyMapper, 5.15): WeChat took none of four emoji
// (2026-12-12). The keys type nothing; the first two keep Qt busy until all is posted.
func postPair(h hwnd, halves []uint16) {
	for range 2 {
		postMessage(h, wmKeyDown, vkNoName, 1)
		postMessage(h, wmKeyUp, vkNoName, 1|3<<30)
	}
	paired(h, halves...)
	flush(h, 4)
}

// paired posts each character behind a key of its own, which types nothing. Godot takes the
// code of a character without one for a key's: ! " # $ % & ' ( - . are the codes of Page Up,
// Delete and the like, and were dropped, so that "ucu-test" became "ucutest" (4.8,
// KeyMappingWindows::is_extended_key, 2026-12-12). It also drops a character that comes right
// behind a released key.
func paired(h hwnd, units ...uint16) {
	for _, u := range units {
		postMessage(h, wmKeyDown, vkNoName, 1)
		postMessage(h, wmChar, uintptr(u), 1)
		postMessage(h, wmKeyUp, vkNoName, 1|3<<30)
	}
}

// KeyTouch and KeyWindow are the macOS key-window bookkeeping; on Windows KeyReleaseAll
// puts out any taskbar buttons UCU's input left lit before the daemon stops.
func KeyTouch(wid uint32)           {}
func KeyWindow(pid int, wid uint32) {}
func KeyReleaseAll()                { flushTaskButtons() }
