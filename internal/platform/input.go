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
	"unicode/utf16"
	"unsafe"
)

// Target identifies the window an input gesture is routed to.
// OriginX/OriginY are the window's top-left in global points.
type Target struct {
	PID     int
	Window  uint32
	OriginX float64
	OriginY float64
}

// SkyLightAvailable reports whether private per-process event routing can be used.
func SkyLightAvailable() bool { return C.ucu_skylight_available() != 0 }

// Click posts a click at a global point to the target window only.
// Button 0 is left, 1 is right. Primer adds Chromium's off-window activation click.
func Click(t Target, x, y float64, button, count int, primer bool) error {
	var cerr *C.char
	ok := C.ucu_mouse_click(C.int(t.PID), C.uint32_t(t.Window), C.double(x), C.double(y),
		C.double(x-t.OriginX), C.double(y-t.OriginY), C.int(button), C.int(count), cbool(primer), &cerr)
	if ok == 0 {
		return takeError(cerr, "click failed")
	}
	return nil
}

// Scroll posts pixel wheel deltas at a global point; positive dy scrolls content up.
func Scroll(t Target, x, y float64, dx, dy int) error {
	var cerr *C.char
	ok := C.ucu_scroll(C.int(t.PID), C.uint32_t(t.Window), C.double(x), C.double(y),
		C.double(x-t.OriginX), C.double(y-t.OriginY), C.int(dx), C.int(dy), &cerr)
	if ok == 0 {
		return takeError(cerr, "scroll failed")
	}
	return nil
}

// PathPoint is a point of a press, in global points, At seconds after the button went down.
type PathPoint struct{ X, Y, At float64 }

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
// key window first (see ucu_key_hold), the user's app and window staying as they are.
func Press(t Target, pts []PathPoint, up float64, button int, flags uint64, key bool) error {
	if len(pts) == 0 {
		return errors.New("no points")
	}
	xs, ys, ts := cPath(pts)
	var cerr *C.char
	ok := C.ucu_mouse_path(C.int(t.PID), C.uint32_t(t.Window), &xs[0], &ys[0], &ts[0], C.int(len(pts)), C.double(up),
		C.double(t.OriginX), C.double(t.OriginY), C.int(button), C.uint64_t(flags), cbool(key), &cerr)
	if ok == 0 {
		return takeError(cerr, "press failed")
	}
	return nil
}

// KeyEvent posts one key transition to pid with explicit modifier flags.
func KeyEvent(pid, keycode int, flags uint64, down bool) {
	C.ucu_key_event(C.int(pid), C.int(keycode), C.uint64_t(flags), cbool(down))
}

// UnicodeEvent posts text the keyboard layout cannot produce as one key press.
func UnicodeEvent(pid int, s string) {
	u := utf16.Encode([]rune(s))
	if len(u) == 0 {
		return
	}
	C.ucu_unicode_event(C.int(pid), (*C.uint16_t)(unsafe.Pointer(&u[0])), C.int(len(u)))
}

// KeyStroke is a key code plus the modifier flags that produce a character.
type KeyStroke struct {
	Code  int
	Flags uint64
}

// Keymap returns the characters the current keyboard layout can type.
func Keymap() map[string]KeyStroke {
	var raw map[string][2]uint64
	if err := json.Unmarshal([]byte(takeString(C.ucu_keymap_json())), &raw); err != nil {
		return map[string]KeyStroke{}
	}
	out := make(map[string]KeyStroke, len(raw))
	for ch, v := range raw {
		out[ch] = KeyStroke{Code: int(v[0]), Flags: v[1]}
	}
	return out
}

// InputMethodEnabled reports whether an input method (Pinyin, Kana, …) is enabled,
// in which case letters sent as key events may be composed instead of typed. With
// UCU_NO_INPUT_METHOD, tests have text typed as on a Mac without one.
func InputMethodEnabled() bool {
	return os.Getenv("UCU_NO_INPUT_METHOD") == "" && C.ucu_input_method_enabled() != 0
}

// KeyTouch tells the input layer the agent is still working in a window, so that a web
// window it was made key for stays key.
func KeyTouch(wid uint32) { C.ucu_key_touch(C.uint32_t(wid)) }

// KeyWindow makes the window its app's key window, without bringing the app forward, until
// the agent has left it alone for 30 seconds: a background app carries out a command from
// its menu (Command-A, Command-C) only in its key window.
func KeyWindow(pid int, wid uint32) { C.ucu_key_window(C.int(pid), C.uint32_t(wid)) }

// KeyReleaseAll tells every window that was made key for an agent that it no longer is.
func KeyReleaseAll() { C.ucu_key_release_all() }
