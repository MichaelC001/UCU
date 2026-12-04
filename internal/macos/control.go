package macos

/*
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"encoding/json"
	"sync"
)

// PromptSpec describes a prompt panel, a banner at the top right of the screen the pointer
// is on. Token names it for DismissPrompt.
type PromptSpec struct {
	Token     string   `json:"token,omitempty"`
	Title     string   `json:"title"`
	Message   string   `json:"message,omitempty"`
	Buttons   []string `json:"buttons"`
	Default   int      `json:"default"`
	Countdown float64  `json:"countdown,omitempty"` // seconds until Default is chosen
	Icon      string   `json:"icon,omitempty"`      // an app bundle path, or an SF Symbol name
	Badge     string   `json:"badge,omitempty"`     // the small icon on its corner: an app bundle path, or "ucu"
	Tint      string   `json:"tint,omitempty"`      // "yellow" for a symbol that warns; otherwise grey
	Row       []int    `json:"row"`                 // the buttons shown, in order
	More      []int    `json:"more,omitempty"`      // the buttons behind "more"
	Danger    []int    `json:"danger,omitempty"`    // buttons drawn as destructive
}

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

// DismissPrompts closes all open prompts as unanswered.
func DismissPrompts() { C.ucu_prompt_dismiss_all() }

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

// ChainProc is a process with its environment.
type ChainProc struct {
	PID  int               `json:"pid"`
	Path string            `json:"path"`
	Env  map[string]string `json:"env"`
}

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

var (
	handlersMu   sync.Mutex
	statusAction func(action, arg string)
	hotkeyFired  func()
	siteInput    func(text string) (id string, existing bool, problem string)
)

// OnSiteInput sets what reads a website typed in the window: the entry to add, or the one
// already listed, or why it cannot be added. The window waits for it.
func OnSiteInput(f func(text string) (id string, existing bool, problem string)) {
	handlersMu.Lock()
	defer handlersMu.Unlock()
	siteInput = f
}

// OnStatusAction sets the handler for menu bar choices.
func OnStatusAction(f func(action, arg string)) {
	handlersMu.Lock()
	defer handlersMu.Unlock()
	statusAction = f
}

// OnPauseShortcut sets the handler for the pause shortcut.
func OnPauseShortcut(f func()) {
	handlersMu.Lock()
	defer handlersMu.Unlock()
	hotkeyFired = f
}
