//go:build darwin

package platform

/*
#include <stdlib.h>
#include <stdint.h>
#include "bridge.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
	"os"
	"runtime/cgo"
	"sync/atomic"
	"unicode/utf16"
	"unsafe"
)

// The native gesture is synchronous. Its handle lasts only for the call and
// allows a final check after a primer, a held modifier or a delayed focus.
type sendGuard struct {
	id     C.uintptr_t
	before func(int) error
	err    error
}

func newGuard(before func(int) error) *sendGuard {
	g := &sendGuard{before: before}
	g.id = C.uintptr_t(cgo.NewHandle(g))
	return g
}
func (g *sendGuard) close() { cgo.Handle(g.id).Delete() }

//export ucu_before_send
func ucu_before_send(id C.uintptr_t, step C.int) C.int {
	g := cgo.Handle(id).Value().(*sendGuard)
	if g.err == nil {
		g.err = g.before(int(step))
	}
	if g.err != nil {
		if IsRetreat(g.err) {
			return -1
		}
		return 0
	}
	return 1
}

// SkyLightAvailable reports whether private per-process event routing can be used.
func SkyLightAvailable() bool { return C.ucu_skylight_available() != 0 }

// Click posts a click at a global point to the target window only.
// Button 0 is left, 1 is right. Primer adds Chromium's off-window activation
// click; key is as for Press.
func Click(t Target, x, y float64, button, count int, primer, key bool) error {
	var cerr *C.char
	g := newGuard(func(int) error { return t.check() })
	defer g.close()
	ok := C.ucu_mouse_click(C.int(t.PID), C.uint32_t(t.Window), C.double(x), C.double(y),
		C.double(x-t.OriginX), C.double(y-t.OriginY), C.int(button), C.int(count), cbool(primer), cbool(key), g.id, &cerr)
	if g.err != nil {
		return g.err
	}
	if ok == 0 {
		return takeError(cerr, "click failed")
	}
	return nil
}

// PointerPlacesCaret reports whether a click sent to a native text field in the background
// puts its caret where it lands. On macOS a text view in a window that is not key takes
// the click as one that activates, so a field is focused through accessibility instead.
func PointerPlacesCaret() bool { return false }

// Scroll posts pixel wheel deltas at a global point; positive dy scrolls content up.
func Scroll(t Target, x, y float64, dx, dy int) error {
	var cerr *C.char
	g := newGuard(func(int) error { return t.check() })
	defer g.close()
	ok := C.ucu_scroll(C.int(t.PID), C.uint32_t(t.Window), C.double(x), C.double(y),
		C.double(x-t.OriginX), C.double(y-t.OriginY), C.int(dx), C.int(dy), g.id, &cerr)
	if g.err != nil {
		return g.err
	}
	if ok == 0 {
		return takeError(cerr, "scroll failed")
	}
	return nil
}

// cPath lays a path out as the C side takes it.
func cPath(pts []PathPoint) (xs, ys, ts []C.double) {
	for _, p := range pts {
		xs, ys, ts = append(xs, C.double(p.X)), append(ys, C.double(p.Y)), append(ts, C.double(p.At))
	}
	return
}

// Press presses a button at the path's first point, moves through the others at their times
// and lets go up seconds after the press, all routed to the target window. Button 0 is left,
// 1 right; flags are modifier flags the events carry. With key the window is made its app's
// key window first (see ucu_key_hold), the user's app and window staying as they are. The
// first drag in a Chromium window that just opened in the background did not reach its page,
// six times of eight (Chrome 154, 2026-12-13): as for a click, one press goes outside first.
func Press(t Target, pts []PathPoint, up float64, button int, flags uint64, key bool) error {
	if len(pts) == 0 {
		return errors.New("no points")
	}
	xs, ys, ts := cPath(pts)
	var cerr *C.char
	g := newGuard(func(step int) error {
		if step == len(pts) {
			return t.checkRelease()
		}
		return t.check()
	})
	defer g.close()
	ok := C.ucu_mouse_path(C.int(t.PID), C.uint32_t(t.Window), &xs[0], &ys[0], &ts[0], C.int(len(pts)), C.double(up),
		C.double(t.OriginX), C.double(t.OriginY), C.int(button), C.uint64_t(flags), cbool(Chromium(t.PID)), cbool(key), g.id, &cerr)
	if g.err != nil {
		return UnwrapRetreat(g.err)
	}
	if ok == 0 {
		return takeError(cerr, "press failed")
	}
	return nil
}

// PrepareKey finishes any wait for a panel to take the focus. The returned
// process receives both transitions of this key.
func PrepareKey(pid int, text bool) (int, error) { return int(C.ucu_prepare_key(C.int(pid))), nil }

// KeyEvent posts one key transition to pid with explicit modifier flags.
func KeyEvent(pid, keycode int, flags uint64, down bool) {
	C.ucu_key_event(C.int(pid), C.int(keycode), C.uint64_t(flags), cbool(down), C.uint16_t(typedBy(keycode, flags)))
}

var keyChars atomic.Pointer[map[KeyStroke]uint16]

// typedBy is the character a key types on the layout Keymap read last, or 0 for a key that
// types none or is part of a shortcut.
func typedBy(keycode int, flags uint64) uint16 {
	chars := keyChars.Load()
	if chars == nil || flags&(FlagCommand|FlagControl|FlagOption|FlagFn) != 0 {
		return 0
	}
	return (*chars)[KeyStroke{Code: keycode, Flags: flags & FlagShift}]
}

// UnicodeEvent posts text the keyboard layout cannot produce as one key press.
func UnicodeEvent(pid int, s string) {
	u := utf16.Encode([]rune(s))
	if len(u) == 0 {
		return
	}
	C.ucu_unicode_event(C.int(pid), (*C.uint16_t)(unsafe.Pointer(&u[0])), C.int(len(u)))
}

// Keymap returns the characters the current keyboard layout can type.
func Keymap() map[string]KeyStroke {
	var raw map[string][2]uint64
	if err := json.Unmarshal([]byte(takeString(C.ucu_keymap_json())), &raw); err != nil {
		return map[string]KeyStroke{}
	}
	out := make(map[string]KeyStroke, len(raw))
	chars := make(map[KeyStroke]uint16, len(raw))
	for ch, v := range raw {
		ks := KeyStroke{Code: int(v[0]), Flags: v[1]}
		out[ch] = ks
		if u := utf16.Encode([]rune(ch)); len(u) == 1 {
			chars[ks] = u[0]
		}
	}
	keyChars.Store(&chars)
	return out
}

// InputMethodEnabled reports whether an input method (Pinyin, Kana, …) is enabled,
// in which case letters sent as key events may be composed instead of typed. With
// UCU_NO_INPUT_METHOD, tests have text typed as on a Mac without one.
func InputMethodEnabled() bool {
	return os.Getenv("UCU_NO_INPUT_METHOD") == "" && C.ucu_input_method_enabled() != 0
}

// KeysFor is Windows', where keys are posted to a window; here they follow the app's focus.
func KeysFor(pid int, wid uint32) {}

// InputReaches is Windows' too: an app's dialog gets the keys here by itself.
func InputReaches(wid uint32) error { return nil }

// KeyTouch tells the input layer the agent is still working in a window, so that a web
// window it was made key for stays key.
func KeyTouch(wid uint32) { C.ucu_key_touch(C.uint32_t(wid)) }

// KeyWindow makes the window its app's key window, without bringing the app forward, until
// the agent has left it alone for 30 seconds: a background app carries out a command from
// its menu (Command-A, Command-C) only in its key window.
func KeyWindow(pid int, wid uint32) { C.ucu_key_window(C.int(pid), C.uint32_t(wid)) }

// KeyReleaseAll tells every window that was made key for an agent that it no longer is.
func KeyReleaseAll() { C.ucu_key_release_all() }

// KeyReleasePID ends any key hold on pid so the app sees itself as inactive again before
// opening an unfocused window off any shown desktop.
func KeyReleasePID(pid int) { C.ucu_key_release_pid(C.int(pid)) }

// KeepBackgroundFileKeys is specific to File Explorer on Windows.
func KeepBackgroundFileKeys(wid uint32) func() { return nil }
