//go:build darwin

package platform

/*
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
	"sync"
)

// SystemDialogOwners are the system processes whose dialogs ask the user something.
var SystemDialogOwners = []string{"SecurityAgent", "coreautha", "UserNotificationCenter", "系统设置", "System Settings"}

// SystemDialogs lists the dialogs on screen owned by the named processes.
func SystemDialogs(owners []string) []SysDialog {
	b, _ := json.Marshal(owners)
	c, free := cstr(string(b))
	defer free()
	var out []SysDialog
	_ = decode(C.ucu_system_dialogs(c), &out)
	return out
}

// SystemDialogShots lists the windows that may show a dialog now, from the window list
// alone.
func SystemDialogShots(window uint32) []SysShot {
	var out []SysShot
	_ = decode(C.ucu_system_dialog_shots(C.uint32_t(window)), &out)
	return out
}

// PressSystemDialog presses a button of a system dialog by its exact title.
func PressSystemDialog(d SysDialog, title string) error {
	c, free := cstr(title)
	defer free()
	if C.ucu_system_dialog_press(C.int(d.PID), C.uint32_t(d.Window), c) == 0 {
		return errors.New("the dialog ignored the press")
	}
	return nil
}

// FillSystemDialog writes a password into a system dialog's password field.
func FillSystemDialog(d SysDialog, secret string) error {
	c, free := cstr(secret)
	defer free()
	if C.ucu_system_dialog_fill(C.int(d.PID), C.uint32_t(d.Window), c) == 0 {
		return errors.New("the dialog has no password field that takes it")
	}
	return nil
}

// WatchDialogInput passively watches (listen-only tap) for non-UCU clicks on this dialog
// window or keys directed to it. ok is false when the listen-only tap could not be created.
func WatchDialogInput(pid int, wid uint32) (touched func() bool, ok bool, stop func()) {
	h := C.ucu_watch_dialog_input_start(C.int(pid), C.uint32_t(wid))
	if h == 0 {
		return func() bool { return false }, false, func() {}
	}
	var mu sync.Mutex
	stopped, seen := false, false
	return func() bool {
			mu.Lock()
			defer mu.Unlock()
			if !stopped && C.ucu_watch_dialog_input_touched(h) != 0 {
				seen = true
			}
			return seen
		}, true, func() {
			mu.Lock()
			if stopped {
				mu.Unlock()
				return
			}
			if C.ucu_watch_dialog_input_touched(h) != 0 {
				seen = true
			}
			stopped = true
			mu.Unlock()
			C.ucu_watch_dialog_input_stop(h)
		}
}
