package platform

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Keyboard input in the background: key and character messages posted to the window with
// keyboard focus in the target's thread. Nothing goes through the system's input queue, so
// the user's pointer, keyboard and foreground window stay as they are.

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
	root := h.root()
	above := root.shownAbove()
	focusPage(root)
	// A window given the focus becomes its thread's active one, which Windows raises over every
	// other: a browser window kept behind the user's for an agent came up over their Notepad at
	// each key (Windows 11, 2026-12-18). It goes back under the window it was under.
	if above != 0 && root.shownAbove() != above {
		procSetWindowPos.Call(uintptr(root), uintptr(above), 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	}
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
	noteExplorerKey(h, keycode, flags, down)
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

// explorerBar remembers File Explorer windows whose WinUI XAML island (address/search bar)
// was just opened by a shortcut or click, so explorerKeys does not yank focus back to the
// file list while typing into the address bar or pressing Return (Windows 11, 2026-12-18).
var explorerBar sync.Map // hwnd(CabinetWClass) -> time.Time

func isExplorerIsland(h hwnd) bool {
	return h.class() == "Microsoft.UI.Content.DesktopChildSiteBridge"
}

func noteExplorerClick(root, h hwnd) {
	if root.class() != "CabinetWClass" {
		return
	}
	if isExplorerIsland(h) {
		explorerBar.Store(root, time.Now())
	} else {
		explorerBar.Delete(root)
	}
}

func noteExplorerKey(h hwnd, keycode int, flags uint64, down bool) {
	root := h.root()
	if root.class() != "CabinetWClass" {
		return
	}
	const vkF4 = 0x73
	if down {
		if flags == FlagControl && keycode == 'L' || flags == FlagOption && keycode == 'D' || flags == 0 && keycode == vkF4 {
			explorerBar.Store(root, time.Now())
		}
		return
	}
	if keycode == KeyReturn || keycode == KeyEscape {
		explorerBar.Delete(root)
	}
}

func explorerBarActive(root, h hwnd) bool {
	if !isExplorerIsland(h) {
		return false
	}
	v, ok := explorerBar.Load(root)
	if !ok {
		return false
	}
	if time.Since(v.(time.Time)) > 30*time.Second {
		explorerBar.Delete(root)
		return false
	}
	return true
}

// explorerKeys is where a key for File Explorer goes: to its file list, unless a text field
// has the focus (a name being changed, the address or the search field). Commands on files
// (Ctrl+X, Ctrl+V, F2, Delete, Ctrl+Shift+N, Alt+Up) are the list's.
func explorerKeys(pid int, h hwnd) hwnd {
	root := h.root()
	if root.class() != "CabinetWClass" {
		return h
	}
	if explorerBarActive(root, h) {
		return h
	}
	return hwnd(resolveExplorerKeyTarget(uintptr(h), explorerKeyOps{
		rootClass: root.class(),
		baseClass: h.baseClass(),
		axTextFocused: func() bool {
			n := AXFocused(pid, uint32(root))
			return n != nil && n.TextInput
		},
		listOf:     func() uintptr { return uintptr(explorerList(h)) },
		holdsFocus: func(w uintptr) bool { return hwnd(w).holdsFocus() },
		takeListFocus: func(w uintptr) error {
			// A window that was never in front has not given its list the focus, and the list
			// then leaves Ctrl+X, F2, Return and Ctrl+A alone: in one window of six nothing
			// was cut or renamed, while Alt+Up, which is the window's, worked (2026-12-12).
			_, tid := h.pidTID()
			gi, _ := threadInfo(tid)
			err := takeFocus(hwnd(w))
			debugf("the keys of File Explorer were with %s, now with its list: %v", gi.hwndFocus.class(), err)
			return err
		},
		currentFocus: func() uintptr { return uintptr(focusIn(root)) },
		isIsland:     func(w uintptr) bool { return isExplorerIsland(hwnd(w)) },
		markBar:      func() { explorerBar.Store(root, time.Now()) },
	}))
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
func KeyReleasePID(pid int)         {}
