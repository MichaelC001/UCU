//go:build darwin

package platform

/*
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"errors"
	"time"
)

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

// KeyboardIn reports whether keyboard input goes to the app, and where the system goes by
// windows to that window of it.
func KeyboardIn(pid int, wid uint32) bool { return HasKeyboard(pid) }

// KeyboardStaysIn is KeyboardIn for an app that had the keyboard a moment ago, asked between
// keys: quicker, but true a little before an app coming forward takes clicks.
func KeyboardStaysIn(pid int, wid uint32) bool { return C.ucu_keys_go_to(C.int(pid)) != 0 }

// KeysOnlyTo keeps our real keys from every app but this one until the returned function is
// called, also when the user switches between KeyboardStaysIn and the key. KeysKept is how
// many were kept back.
func KeysOnlyTo(pid int) (end func()) {
	C.ucu_keys_only_to(C.int(pid))
	return func() { C.ucu_keys_to_any() }
}

func KeysKept() int { return int(C.ucu_keys_kept()) }

// PointIn reports whether a real click at a point lands in the app, and where the system
// goes by windows not in another window of it.
func PointIn(pid int, wid uint32, x, y float64) bool { return SameApp(pid, WindowOwnerAt(x, y)) }

// KeyboardPID is the app receiving keyboard input right now (accessibility, never stale).
func KeyboardPID() int { return int(C.ucu_keyboard_pid()) }

// FrontPoll is how often to look whether an app came forward: asking takes 0.2 ms here.
const FrontPoll = 100 * time.Millisecond

// KeyboardWindow is 0: an app brought forward puts its own key window in front.
func KeyboardWindow() uint32 { return 0 }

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

// HIDClick clicks once with the real pointer at a global point. nth counts the clicks made
// there in a row: the second makes a double click.
func WindowOf(pid int, wid uint32) bool { return C.ucu_window_of(C.int(pid), C.uint32_t(wid)) != 0 }
func WindowFrame(pid int, wid uint32) (x, y, w, h float64, ok bool) {
	var cx, cy, cw, ch C.double
	if C.ucu_window_frame(C.int(pid), C.uint32_t(wid), &cx, &cy, &cw, &ch) == 0 {
		return 0, 0, 0, 0, false
	}
	return float64(cx), float64(cy), float64(cw), float64(ch), true
}
func SecureEntry() bool                 { return C.ucu_secure_entry() != 0 }
func InputInterrupted() bool            { return C.ucu_interrupted() != 0 }
func PlacePointer(x, y float64)         { C.ucu_place_pointer(C.double(x), C.double(y)) }
func HIDClick(x, y float64, button, nth int) {
	if nth <= 1 {
		PlacePointer(x, y)
	}
	ClickHere(x, y, button, nth)
}
func ClickHere(x, y float64, button, nth int) {
	C.ucu_hid_click(C.double(x), C.double(y), C.int(button), C.int(nth))
}

// HIDScroll scrolls with real wheel events at a global point.
func HIDScroll(x, y float64, dx, dy int, before func() error) error {
	g := newGuard(func(int) error { return before() })
	defer g.close()
	C.ucu_hid_scroll(C.double(x), C.double(y), C.int(dx), C.int(dy), g.id)
	return g.err
}

// HIDPress is Press with the real pointer, in whatever app is in front. Modifiers in flags
// are held with their keys for the press and let go after it.
func HIDPress(pts []PathPoint, up float64, button int, flags uint64, before func(int) error) error {
	if len(pts) == 0 {
		return nil
	}
	g := newGuard(before)
	defer g.close()
	xs, ys, ts := cPath(pts)
	C.ucu_hid_path(&xs[0], &ys[0], &ts[0], C.int(len(pts)), C.double(up), C.int(button), C.uint64_t(flags), g.id)
	return g.err
}

// HIDCombo types a key with modifiers into whatever app is in front, pressing and
// releasing each modifier like a keyboard does.
func HIDCombo(keycode int, flags uint64) {
	C.ucu_hid_combo(C.int(keycode), C.uint64_t(flags), C.uint16_t(typedBy(keycode, flags)))
}

// HIDKey is HIDCombo for a key meant as itself; whether a field has the focus matters on
// Windows only.
func HIDKey(keycode int, flags uint64, _ bool) { HIDCombo(keycode, flags) }

// HIDText is false: on macOS text goes as layout keys or a paste (see typeForeground).
func HIDText(string, func(int) error) (bool, error) { return false, nil }

// ModifiersHeld returns the modifier flags the system believes are held.
func ModifiersHeld() uint64 { return uint64(C.ucu_modifiers_held()) }

// ReleaseModifiers releases modifiers left held.
func ReleaseModifiers() { C.ucu_release_modifiers() }

// ClipboardPut saves the user's clipboard and puts text on it, marked transient. After it
// succeeds the clipboard is ucu's until ClipboardRestore: another put waits for that.
func ClipboardPut(text string) error {
	c, free := cstr(text)
	defer free()
	switch C.ucu_clipboard_put(c) {
	case 1:
		return nil
	case -1:
		return errors.New("paste failed and the original clipboard could not be restored")
	default:
		return errors.New("the clipboard could not be backed up completely, so nothing was pasted. Ask the user to copy other content or switch to an English keyboard before retrying")
	}
}

// ClipboardRestore puts the user's clipboard back unless they copied something since.
func ClipboardRestore() bool { return C.ucu_clipboard_restore() != 0 }
