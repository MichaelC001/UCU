package platform

/*
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

// Activate brings an app and one of its windows to the front.
func Activate(pid int, wid uint32) error {
	var cerr *C.char
	if C.ucu_activate(C.int(pid), C.uint32_t(wid), &cerr) == 0 {
		return takeError(cerr, "activation failed")
	}
	return nil
}

// SameApp reports whether other is pid or a process inside pid's app bundle.
func SameApp(pid, other int) bool { return C.ucu_same_app(C.int(pid), C.int(other)) != 0 }

// HasKeyboard reports whether keyboard input goes to the app now: the place real input
// lands.
func HasKeyboard(pid int) bool { return C.ucu_has_keyboard(C.int(pid)) != 0 }

// KeyboardPID is the app receiving keyboard input right now (accessibility, never stale).
func KeyboardPID() int { return int(C.ucu_keyboard_pid()) }

// MouseLocation is the real pointer position in global points.
func MouseLocation() (float64, float64) {
	var x, y C.double
	C.ucu_mouse_location(&x, &y)
	return float64(x), float64(y)
}

// WarpMouse puts the real pointer back where it was.
func WarpMouse(x, y float64) { C.ucu_mouse_warp(C.double(x), C.double(y)) }

// HIDMove moves the real pointer to a global point and leaves it there.
func HIDMove(x, y float64) { C.ucu_hid_move(C.double(x), C.double(y)) }

// HIDClick clicks with the real pointer at a global point.
func HIDClick(x, y float64, button, count int) {
	C.ucu_hid_click(C.double(x), C.double(y), C.int(button), C.int(count))
}

// HIDScroll scrolls with real wheel events at a global point.
func HIDScroll(x, y float64, dx, dy int) {
	C.ucu_hid_scroll(C.double(x), C.double(y), C.int(dx), C.int(dy))
}

// HIDPress is Press with the real pointer, in whatever app is in front. Modifiers in flags
// are held with their keys for the press and let go after it.
func HIDPress(pts []PathPoint, up float64, button int, flags uint64) {
	if len(pts) == 0 {
		return
	}
	xs, ys, ts := cPath(pts)
	C.ucu_hid_path(&xs[0], &ys[0], &ts[0], C.int(len(pts)), C.double(up), C.int(button), C.uint64_t(flags))
}

// HIDCombo types a key with modifiers into whatever app is in front, pressing and
// releasing each modifier like a keyboard does.
func HIDCombo(keycode int, flags uint64) { C.ucu_hid_combo(C.int(keycode), C.uint64_t(flags)) }

// ModifiersHeld returns the modifier flags the system believes are held.
func ModifiersHeld() uint64 { return uint64(C.ucu_modifiers_held()) }

// ReleaseModifiers releases modifiers left held.
func ReleaseModifiers() { C.ucu_release_modifiers() }

// ClipboardPut saves the user's clipboard and puts text on it, marked transient. After it
// succeeds the clipboard is ucu's until ClipboardRestore: another put waits for that.
func ClipboardPut(text string) bool {
	c, free := cstr(text)
	defer free()
	return C.ucu_clipboard_put(c) != 0
}

// ClipboardRestore puts the user's clipboard back unless they copied something since.
func ClipboardRestore() bool { return C.ucu_clipboard_restore() != 0 }
