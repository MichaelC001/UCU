//go:build darwin

package platform

/*
#include <stdlib.h>
#include <stdint.h>
#include "bridge.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type popupPrefixKey struct {
	code int
	ch   uint16
}

type popupSilentOps struct {
	shows      func(pid int, wid uint32, id int, title string) bool
	windowIDs  func(pid int) map[uint32]bool
	frontPID   func() int
	keysTo     func(pid int, wid uint32, change bool) uint32
	keyWindow  func(pid int, wid uint32)
	focus      func(pid int, wid uint32, id int) error
	focused    func(pid int, wid uint32, id int) bool
	menuOpen   func(pid int, wid uint32, id int) bool
	closeMenus func(pid int)
	keyEvent   func(pid int, keycode int, ch uint16, down bool)
	keycode    func(ch uint16) int
	takeover   func(pid int, wid uint32) error
	sleep      func(time.Duration)
}

func (t Target) choosePopupSilent(id int, title string) (bool, error) {
	return runPopupSilent(t.PID, t.Window, id, title, popupSilentOps{
		shows: func(pid int, wid uint32, ident int, val string) bool {
			c, free := cstr(val)
			defer free()
			return C.ucu_ax_popup_shows(C.int(pid), C.uint32_t(wid), C.int(ident), c) != 0
		},
		windowIDs: func(pid int) map[uint32]bool {
			var ids []uint32
			_ = decode(C.ucu_app_onscreen_windows_json(C.int(pid)), &ids)
			out := make(map[uint32]bool, len(ids))
			for _, id := range ids {
				out[id] = true
			}
			return out
		},
		frontPID:  FrontmostPID,
		keysTo:    AXKeysTo,
		keyWindow: KeyWindow,
		focus:     axFocus,
		focused: func(pid int, wid uint32, ident int) bool {
			return C.ucu_ax_popup_focused(C.int(pid), C.uint32_t(wid), C.int(ident)) != 0
		},
		menuOpen: func(pid int, wid uint32, ident int) bool {
			return C.ucu_ax_popup_menu_open(C.int(pid), C.uint32_t(wid), C.int(ident)) != 0
		},
		closeMenus: func(pid int) { _ = AXCloseMenus(pid) },
		keyEvent: func(pid int, keycode int, ch uint16, down bool) {
			C.ucu_key_event(C.int(pid), C.int(keycode), 0, cbool(down), C.uint16_t(ch))
		},
		keycode: func(ch uint16) int { return int(C.ucu_ascii_keycode(C.uint16_t(ch))) },
		takeover: func(pid int, wid uint32) error {
			if err := t.check(); err != nil {
				return err
			}
			if (FrontmostPID() == pid || KeyboardPID() == pid) && UserIdleSeconds() < 1 {
				return errors.New("the user resumed working in the target app")
			}
			if Composing(pid) {
				return errors.New("the user is composing text with an input method in the target app")
			}
			return nil
		},
		sleep: time.Sleep,
	})
}

func popupPrefixKeys(title string, keycode func(uint16) int) []popupPrefixKey {
	trimmed := strings.TrimSpace(title)
	if !startsWithASCIIAlnum(trimmed) {
		return nil
	}
	lower := strings.ToLower(trimmed)
	limit := min(12, len(lower))
	keys := make([]popupPrefixKey, 0, limit)
	for i := 0; i < limit; i++ {
		ch := uint16(lower[i])
		kc := keycode(ch)
		if kc < 0 {
			break // stop before spaces or non-ASCII characters (Space opens the menu)
		}
		keys = append(keys, popupPrefixKey{code: kc, ch: ch})
	}
	return keys
}

func windowIDsSubset(now, before map[uint32]bool) bool {
	for id := range now {
		if !before[id] {
			return false
		}
	}
	return true
}

// runPopupSilent selects an option on a covered native NSPopUpButton via type-ahead only
// after positively confirming keyboard focus on the pop-up button in wid, and re-checking
// focus and user takeover before every key press.
//
// Returns (true, nil) when the option is selected, (false, nil) when safe to fall back to
// opening the menu (zero keys sent, or all keys delivered to the verified focused pop-up
// without matching), and (false, err) when aborted due to takeover or mid-sequence focus
// loss (caller must stop and report instead of falling back or retrying).
func runPopupSilent(pid int, wid uint32, id int, title string, ops popupSilentOps) (bool, error) {
	if ops.shows(pid, wid, id, title) {
		return true, nil
	}
	keys := popupPrefixKeys(title, ops.keycode)
	if len(keys) == 0 {
		return false, nil
	}
	if err := ops.takeover(pid, wid); err != nil {
		return false, err
	}

	beforeWins := ops.windowIDs(pid)
	var prevKeyWin uint32
	if ops.frontPID() != pid {
		prevKeyWin = ops.keysTo(pid, wid, false)
		if prevKeyWin != 0 && prevKeyWin != wid {
			if ops.keysTo(pid, wid, true) != 0 {
				return false, nil
			}
		}
	}
	defer func() {
		if prevKeyWin != 0 && prevKeyWin != wid && ops.frontPID() != pid {
			ops.keysTo(pid, prevKeyWin, true)
		}
	}()

	ops.keyWindow(pid, wid)
	ops.sleep(5 * time.Millisecond)
	if err := ops.focus(pid, wid, id); err != nil {
		return false, nil
	}
	gotFocus := false
	for i := 0; i < 8; i++ {
		if ops.focused(pid, wid, id) {
			gotFocus = true
			break
		}
		ops.sleep(5 * time.Millisecond)
	}
	if ops.menuOpen(pid, wid, id) || !windowIDsSubset(ops.windowIDs(pid), beforeWins) {
		ops.closeMenus(pid)
		return false, nil
	}
	if !gotFocus {
		// Keyboard focus on the pop-up button in wid could not be confirmed: send zero keys
		// and fall back to opening the menu.
		return false, nil
	}

	sent := 0
	for _, k := range keys {
		if err := ops.takeover(pid, wid); err != nil {
			if ops.menuOpen(pid, wid, id) {
				ops.closeMenus(pid)
			}
			if sent == 0 {
				return false, err
			}
			return false, fmt.Errorf("stopped selecting %q after sending %d of %d prefix keys (%w); check the window before retrying", title, sent, len(keys), err)
		}
		if !ops.focused(pid, wid, id) || !windowIDsSubset(ops.windowIDs(pid), beforeWins) {
			if ops.menuOpen(pid, wid, id) {
				ops.closeMenus(pid)
			}
			if sent == 0 {
				return false, nil
			}
			return false, fmt.Errorf("stopped selecting %q after sending %d of %d prefix keys because keyboard focus left the pop-up button; check the window before retrying", title, sent, len(keys))
		}
		// Always pair key-down with key-up so no key is ever left pressed.
		ops.keyEvent(pid, k.code, k.ch, true)
		ops.sleep(5 * time.Millisecond)
		ops.keyEvent(pid, k.code, k.ch, false)
		sent++
		ops.sleep(10 * time.Millisecond)
		if ops.menuOpen(pid, wid, id) || !windowIDsSubset(ops.windowIDs(pid), beforeWins) {
			ops.closeMenus(pid)
			return false, fmt.Errorf("stopped selecting %q after sending %d of %d prefix keys because a menu or window appeared unexpectedly; check the window before retrying", title, sent, len(keys))
		}
	}

	// AppKit commits NSPopUpButton type-ahead after ~1.0 s of pause (measured 1.05 s on macOS 27.2).
	for i := 0; i < 80; i++ {
		if ops.shows(pid, wid, id, title) {
			return true, nil
		}
		if err := ops.takeover(pid, wid); err != nil {
			if ops.shows(pid, wid, id, title) {
				return true, nil
			}
			return false, fmt.Errorf("stopped waiting for %q after sending %d prefix keys (%w); check the window before retrying", title, sent, err)
		}
		if ops.menuOpen(pid, wid, id) || (i%3 == 0 && !windowIDsSubset(ops.windowIDs(pid), beforeWins)) {
			ops.closeMenus(pid)
			if ops.shows(pid, wid, id, title) {
				return true, nil
			}
			return false, fmt.Errorf("stopped waiting for %q after sending %d prefix keys because a menu or window appeared unexpectedly; check the window before retrying", title, sent)
		}
		if !ops.focused(pid, wid, id) {
			if ops.shows(pid, wid, id, title) {
				return true, nil
			}
			return false, fmt.Errorf("stopped waiting for %q after sending %d prefix keys because keyboard focus left the pop-up button; check the window before retrying", title, sent)
		}
		ops.sleep(20 * time.Millisecond)
	}
	return ops.shows(pid, wid, id, title), nil
}
