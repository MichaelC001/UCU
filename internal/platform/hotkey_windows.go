package platform

// The pause shortcut (status.m's): Escape pressed two or three times within a second, or
// Ctrl+Alt+Win+P in place of ⌃⌥⌘P. A low-level keyboard hook sees the keys typed in every
// app and lets each one through; the keys UCU sends itself carry inputMark and are skipped.

import (
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

var (
	procSetWindowsHookExW = user32.NewProc("SetWindowsHookExW")
	procCallNextHookEx    = user32.NewProc("CallNextHookEx")
	procGetMessageW       = user32.NewProc("GetMessageW")

	hotkey struct {
		sync.Mutex
		spec    string
		started bool
		escapes []uint32 // the times of the last Escape presses, in milliseconds
		broken  []uint32 // escapes as they were before another key, and when that came
		breakAt uint32
		down    map[uint32]bool // keys held, to tell a press from its repeats
	}
)

// kbdLLHook is KBDLLHOOKSTRUCT.
type kbdLLHook struct {
	vk, scan, flags, time uint32
	extra                 uintptr
}

// SetPauseShortcut sets the pause shortcut ("esc3", "esc2", "ctrl+opt+cmd+p", "off").
// "off" disables triggering pause without removing an already-installed hook, which also
// tracks user key activity (noteUserKey).
func SetPauseShortcut(spec string) {
	hotkey.Lock()
	defer hotkey.Unlock()
	hotkey.spec = spec
	hotkey.escapes = nil
	if spec == "off" || hotkey.started {
		return
	}
	hotkey.started = true
	hotkey.down = map[uint32]bool{}
	go hookThread()
}

// hookThread installs the hook and runs the message loop its calls come through.
func hookThread() {
	runtime.LockOSThread()
	const whKeyboardLL = 13
	mod, _, _ := procGetModuleHandleW.Call(0)
	if h, _, _ := procSetWindowsHookExW.Call(whKeyboardLL, syscall.NewCallback(hookKey), mod, 0); h == 0 {
		hotkey.Lock()
		hotkey.started = false
		hotkey.Unlock()
		return
	}
	var msg [48]byte // MSG
	for {
		if r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0); int32(r) <= 0 {
			return
		}
	}
}

func hookKey(code int, wParam uintptr, k *kbdLLHook) uintptr {
	const (
		wmKeyDownMsg, wmKeyUpMsg, wmSysKeyDownMsg, wmSysKeyUpMsg = 0x100, 0x101, 0x104, 0x105
	)
	if code >= 0 {
		if k.extra != inputMark {
			switch wParam {
			case wmKeyDownMsg, wmSysKeyDownMsg:
				noteUserKey(k.vk)
				if hotkeyPressed(k.vk, k.time, k.flags&llkhfInjected != 0) {
					firePause()
				}
			case wmKeyUpMsg, wmSysKeyUpMsg:
				hotkey.Lock()
				delete(hotkey.down, k.vk)
				hotkey.Unlock()
			}
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, uintptr(code), wParam, uintptr(unsafe.Pointer(k)))
	return r
}

const llkhfInjected = 0x10

// hotkeyPressed counts a key going down, and says whether it completes the shortcut. A key
// the user made an Escape (PowerToys, AutoHotkey) comes twice: as itself, then at once as an
// Escape a program sent, so it does not end a row of Escapes.
func hotkeyPressed(vk, at uint32, injected bool) bool {
	const (
		remapped                         = 50 // ms
		vkEscape, vkP                    = 0x1B, 0x50
		vkLShift, vkRShift               = 0xA0, 0xA1
		vkLControl, vkRControl           = 0xA2, 0xA3
		vkLMenu, vkRMenu, vkLWin, vkRWin = 0xA4, 0xA5, 0x5B, 0x5C
	)
	hotkey.Lock()
	defer hotkey.Unlock()
	repeat := hotkey.down[vk]
	hotkey.down[vk] = true
	// Releases on the secure desktop never reach this hook.
	down := func(key uint32) bool {
		state, _, _ := procGetAsyncKeyState.Call(uintptr(key))
		return state&0x8000 != 0
	}
	held := func(a, b uint32) bool { return down(a) || down(b) }

	switch spec := hotkey.spec; spec {
	case "esc2", "esc3":
		switch vk {
		case vkLShift, vkRShift, vkLControl, vkRControl, vkLMenu, vkRMenu, vkLWin, vkRWin:
			return false // a modifier alone, as macOS reports no key for it
		}
		if vk != vkEscape || repeat || held(vkLShift, vkRShift) || held(vkLControl, vkRControl) || held(vkLMenu, vkRMenu) || held(vkLWin, vkRWin) {
			if !repeat {
				hotkey.broken, hotkey.breakAt = hotkey.escapes, at
			}
			hotkey.escapes = nil
			return false
		}
		if injected && at-hotkey.breakAt <= remapped {
			hotkey.escapes = hotkey.broken
		}
		need := int(spec[3] - '0')
		hotkey.escapes = append(hotkey.escapes, at)
		for len(hotkey.escapes) > 0 && at-hotkey.escapes[0] > 1000 {
			hotkey.escapes = hotkey.escapes[1:]
		}
		if len(hotkey.escapes) >= need {
			hotkey.escapes = nil
			return true
		}
	case "ctrl+opt+cmd+p":
		return vk == vkP && !repeat && held(vkLControl, vkRControl) && held(vkLMenu, vkRMenu) && held(vkLWin, vkRWin) && !held(vkLShift, vkRShift)
	}
	return false
}

func firePause() {
	handlersMu.Lock()
	f := hotkeyFired
	handlersMu.Unlock()
	if f != nil {
		uiEvents <- f
	}
}
