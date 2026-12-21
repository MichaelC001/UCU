//go:build darwin

package platform

/*
#include <stdlib.h>
#include "bridge.h"
typedef struct { double x, y, w, h; } ucu_rect_t;
extern ucu_rect_t ucu_guide_dock_frame_c(double sx, double sy, double sw, double sh,
                                         double pw, double ph,
                                         double vx, double vy, double vw, double vh,
                                         double primaryH);
*/
import "C"

import "encoding/json"

// Prompt shows a panel that never takes keyboard focus and waits for a button; it
// returns the button index, or -1 when timeout seconds pass first or it is dismissed.
func Prompt(spec PromptSpec, timeout float64) int {
	b, _ := json.Marshal(spec)
	c, free := cstr(string(b))
	defer free()
	return int(C.ucu_prompt(c, C.double(timeout)))
}

// DismissPrompt closes one open prompt as unanswered.
func DismissPrompt(token string) {
	c, free := cstr(token)
	defer free()
	C.ucu_prompt_dismiss(c)
}

// BannerRoom is the height banners have on the lowest display, under the menu bar and above
// a Dock at the bottom.
func BannerRoom() float64 {
	screens, _ := Screens()
	room := 0.0
	for _, s := range screens {
		if h := s.H - 120; room == 0 || h < room {
			room = h
		}
	}
	return room
}

// StatusUpdate shows or refreshes the menu bar item from a JSON-encodable state.
func StatusUpdate(state any) {
	b, _ := json.Marshal(state)
	c, free := cstr(string(b))
	defer free()
	C.ucu_status_update(c)
}

// SetPauseShortcut installs the pause shortcut ("esc3", "esc2", "ctrl+opt+cmd+p", "off").
func SetPauseShortcut(spec string) {
	c, free := cstr(spec)
	defer free()
	C.ucu_hotkey_set(c)
}

// ClientName names the program a command-line call came from, starting at pid and
// skipping shells; empty when unknown.
func ClientName(pid int) string { return takeString(C.ucu_client_name(C.int(pid))) }

// ProcessChain is pid and its ancestors, nearest first, up to launchd.
func ProcessChain(pid int) []ChainProc {
	var out []ChainProc
	_ = decode(C.ucu_process_chain(C.int(pid)), &out)
	return out
}

// InputMonitoringGranted reports whether key events can be observed (pause shortcut).
func InputMonitoringGranted() bool { return C.ucu_listen_access() != 0 }

// RequestInputMonitoring asks the user for Input Monitoring (only on their request).
func RequestInputMonitoring() { C.ucu_listen_request() }

// ShowMainWindow opens the UCU window. With autoRequest, permissions never asked for
// before are requested one after another (first launch).
func ShowMainWindow(autoRequest bool) { C.ucu_main_window_show(cbool(autoRequest)) }

// EssentialPermissions reports whether the daemon has what it needs to see and operate apps.
func EssentialPermissions() bool { return AccessibilityTrusted(false) && ScreenRecordingGranted(false) }

// ScreenLocked reports whether the login session's screen is locked.
func ScreenLocked() bool { return C.ucu_screen_locked() != 0 }

// DisplayAsleep reports whether the main display is asleep.
func DisplayAsleep() bool { return C.ucu_display_asleep() != 0 }

// PagesOff is Windows', where the rest goes on while the display is off.
func PagesOff(wid uint32) string { return "" }

func guideDockFrame(sx, sy, sw, sh, pw, ph, vx, vy, vw, vh, primaryH float64) (x, y, w, h float64) {
	r := C.ucu_guide_dock_frame_c(C.double(sx), C.double(sy), C.double(sw), C.double(sh),
		C.double(pw), C.double(ph), C.double(vx), C.double(vy), C.double(vw), C.double(vh), C.double(primaryH))
	return float64(r.x), float64(r.y), float64(r.w), float64(r.h)
}
