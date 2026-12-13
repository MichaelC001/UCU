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
	"strings"
	"time"
	"unsafe"
)

// AXSnapshot walks a window's accessibility tree, plus any open context or pop-up menu.
// Element ids stay the same across snapshots for elements that still exist. A scope
// (element id) limits the walk to that element's subtree; maxDepth > 0 gives an
// overview whose deepest nodes report how many descendants were left out.
func AXSnapshot(pid int, wid uint32, maxNodes, scope, maxDepth int) (*Snapshot, error) {
	if Quiet(pid) {
		return &Snapshot{}, nil // no elements: the screenshot and its text are the view
	}
	var cerr *C.char
	res := C.ucu_ax_snapshot(C.int(pid), C.uint32_t(wid), C.int(maxNodes), C.int(scope), C.int(maxDepth), &cerr)
	if res == nil {
		return nil, takeError(cerr, "accessibility snapshot failed")
	}
	var s Snapshot
	return &s, decode(res, &s)
}

func nodeResult(res *C.char, cerr *C.char, fallback string) (*Node, error) {
	if res == nil {
		return nil, takeError(cerr, fallback)
	}
	var n Node
	return &n, decode(res, &n)
}

// AXInfo re-reads an element from the window's registry.
func AXInfo(pid int, wid uint32, id int) (*Node, error) {
	if Quiet(pid) {
		return nil, ErrQuiet
	}
	var cerr *C.char
	return nodeResult(C.ucu_ax_info(C.int(pid), C.uint32_t(wid), C.int(id), &cerr), cerr, "element lookup failed")
}

// AXWebURL returns the address of the page an element is in, or "" outside web content.
func AXWebURL(pid int, wid uint32, id int) string {
	if Quiet(pid) {
		return ""
	}
	return takeString(C.ucu_ax_web_url(C.int(pid), C.uint32_t(wid), C.int(id)))
}

// AXWindowPresent reports whether the app has an accessibility element for a window.
func AXWindowPresent(pid int, wid uint32) bool {
	if Quiet(pid) {
		return true // the window list is all there is to go by
	}
	return C.ucu_ax_window_present(C.int(pid), C.uint32_t(wid)) != 0
}

// AXFocusedWindow is the window the app has focus in, on any desktop, or 0.
func AXFocusedWindow(pid int) uint32 {
	if Quiet(pid) {
		return 0
	}
	return uint32(C.ucu_ax_focused_window(C.int(pid)))
}

// AXKeysTo has the app's keys go to a window, when they go to another, and returns the
// window that still takes them, or 0 when it is this one or nobody can tell. The app stays
// behind and its windows keep their order. Without change it only looks, as for a window
// on another desktop.
func AXKeysTo(pid int, wid uint32, change bool) uint32 {
	if Quiet(pid) {
		return 0
	}
	return uint32(C.ucu_ax_keys_to(C.int(pid), C.uint32_t(wid), cbool(change)))
}

// AXHits reports what a hit test at a screen point says about an element: 1 when it
// gives the element, a part of it or its container; 0 when something else lies there; 2 when
// another window of the app does; -1 when the app gives no answer.
func AXHits(pid int, wid uint32, id int, x, y float64) int { return axHits(pid, wid, id, x, y, 2) }

// axHits takes what lies up to above levels over the element for it.
func axHits(pid int, wid uint32, id int, x, y float64, above int) int {
	if Quiet(pid) {
		return -1
	}
	return int(C.ucu_ax_hits(C.int(pid), C.uint32_t(wid), C.int(id), C.double(x), C.double(y), C.int(above)))
}

// AXHit returns the element at a screen point, promoted to its pressable ancestor,
// and registers it so it can be addressed by id.
func AXHit(pid int, wid uint32, x, y float64) (*Node, error) {
	if Quiet(pid) {
		return nil, ErrQuiet
	}
	var cerr *C.char
	return nodeResult(C.ucu_ax_hit(C.int(pid), C.uint32_t(wid), C.double(x), C.double(y), &cerr), cerr, "hit test failed")
}

// AXFocused returns the app's focused element, or nil.
func AXFocused(pid int, wid uint32) *Node {
	if Quiet(pid) {
		return nil
	}
	n, err := nodeResult(C.ucu_ax_focused(C.int(pid), C.uint32_t(wid)), nil, "")
	if err != nil {
		return nil
	}
	return n
}

// AXSuggestionOf tells whether an element a page names as its focused one is a suggestion
// shown for a text field, which keeps the keys: 1 when it is, 0 when it is none, and -1 when
// it is in a list the page does not tie to the field.
func AXSuggestionOf(pid int, wid uint32, at, field int) int {
	if Quiet(pid) {
		return 0
	}
	return int(C.ucu_ax_suggestion_of(C.int(pid), C.uint32_t(wid), C.int(at), C.int(field)))
}

// AXForeign reports whether another process draws the element in this window (System
// Settings' open panel): such content takes accessibility actions only, no events.
func AXForeign(pid int, wid uint32, id int) bool {
	return !Quiet(pid) && C.ucu_ax_foreign(C.int(pid), C.uint32_t(wid), C.int(id)) != 0
}

// AXSelectRow selects the row an element sits in.
func AXSelectRow(pid int, wid uint32, id int) error {
	if Quiet(pid) {
		return ErrQuiet
	}
	var cerr *C.char
	if C.ucu_ax_select_row(C.int(pid), C.uint32_t(wid), C.int(id), &cerr) == 0 {
		return takeError(cerr, "selection failed")
	}
	return nil
}

// AXForeignCancel is the id of the Cancel button of a panel another process draws in the
// window, or 0.
func AXForeignCancel(pid int, wid uint32) int {
	if Quiet(pid) {
		return 0
	}
	return int(C.ucu_ax_foreign_cancel(C.int(pid), C.uint32_t(wid)))
}

// AXPerform runs an accessibility action such as "AXPress" on an element.
func AXPerform(pid int, wid uint32, id int, action string) error {
	if Quiet(pid) {
		return ErrQuiet
	}
	c, free := cstr(action)
	defer free()
	var cerr *C.char
	if C.ucu_ax_perform(C.int(pid), C.uint32_t(wid), C.int(id), c, &cerr) == 0 {
		return takeError(cerr, "action failed")
	}
	return nil
}

// AXSetValue writes an element's value attribute, or chooses the option a pop-up button has
// by that name. The button's menu opens for it and takes the user's keys for a moment, so
// that waits until they pause.
func AXSetValue(pid int, wid uint32, id int, value string) error {
	if Quiet(pid) {
		return ErrQuiet
	}
	n, err := AXInfo(pid, wid, id)
	if err != nil {
		return err
	}
	if n.Web && n.TextInput && !Chromium(pid) {
		return setPageField(pid, wid, n, value)
	}
	if n.Role == "AXPopUpButton" && !n.Web {
		for deadline := time.Now().Add(5 * time.Second); UserIdleSeconds() < 1; time.Sleep(100 * time.Millisecond) {
			if time.Now().After(deadline) {
				return errors.New("the user is typing or using the mouse, and the list takes the keyboard while it is open, so it waits for a pause. Retry shortly")
			}
		}
	}
	return axSetValue(pid, wid, id, value)
}

func axSetValue(pid int, wid uint32, id int, value string) error {
	c, free := cstr(value)
	defer free()
	var cerr *C.char
	if C.ucu_ax_set_value(C.int(pid), C.uint32_t(wid), C.int(id), c, &cerr) == 0 {
		return takeError(cerr, "set value failed")
	}
	return nil
}

// AXMenu presses a menu bar item by its title path, e.g. ["File", "Save"].
func AXMenu(pid int, path []string) error {
	if Quiet(pid) {
		return ErrQuiet
	}
	b, _ := json.Marshal(path)
	c, free := cstr(string(b))
	defer free()
	var cerr *C.char
	switch C.ucu_ax_menu(C.int(pid), c, &cerr) {
	case 0:
		return takeError(cerr, "menu command failed")
	case -1:
		C.free(unsafe.Pointer(cerr))
		return ErrMenuDisabled
	}
	return nil
}

// AXForget drops the element registry of a window.
func AXForget(pid int, wid uint32) { C.ucu_ax_forget(C.int(pid), C.uint32_t(wid)) }

// AXInsertText inserts text at an element's insertion point without key events,
// so input methods cannot compose it. Focus the element first.
func AXInsertText(pid int, wid uint32, id int, text string) error {
	if Quiet(pid) {
		return ErrQuiet
	}
	c, free := cstr(text)
	defer free()
	var cerr *C.char
	if C.ucu_ax_insert_text(C.int(pid), C.uint32_t(wid), C.int(id), c, &cerr) == 0 {
		return takeError(cerr, "text insertion failed")
	}
	if strings.Contains(text, "://") && !strings.ContainsAny(text, " \n") {
		for range 6 { // Safari completes it within 150 ms
			time.Sleep(50 * time.Millisecond)
			if C.ucu_ax_drop_completion(C.int(pid), C.uint32_t(wid), C.int(id), c) != 0 {
				break
			}
		}
	}
	return nil
}

// AXSpliceValue inserts text at the caret by rewriting the element's value; web pages
// receive it as an input event. Works without key events, input methods or the clipboard.
func AXSpliceValue(pid int, wid uint32, id int, text string) error {
	if Quiet(pid) {
		return ErrQuiet
	}
	if n, err := AXInfo(pid, wid, id); err == nil && n.Web && !Chromium(pid) && !focusedSoon(pid, wid, id, 400*time.Millisecond) {
		return errors.New("the field does not have the focus") // see setPageField
	}
	c, free := cstr(text)
	defer free()
	var cerr *C.char
	if C.ucu_ax_splice_value(C.int(pid), C.uint32_t(wid), C.int(id), c, &cerr) == 0 {
		return takeError(cerr, "value write failed")
	}
	return nil
}

// AXWindow minimizes, restores, moves, resizes or raises a window without activating
// its app. x,y and w,h are global points.
func AXWindow(pid int, wid uint32, action string, x, y, w, h float64) error {
	if Quiet(pid) {
		return ErrQuiet
	}
	c, free := cstr(action)
	defer free()
	var cerr *C.char
	if C.ucu_ax_window(C.int(pid), C.uint32_t(wid), c, C.double(x), C.double(y), C.double(w), C.double(h), &cerr) == 0 {
		return takeError(cerr, "window action failed")
	}
	return nil
}

// AXWindowMinimized reports whether a window is minimized.
func AXWindowMinimized(pid int, wid uint32) bool {
	if Quiet(pid) {
		return false
	}
	return C.ucu_ax_window_minimized(C.int(pid), C.uint32_t(wid)) != 0
}

// AXCloseMenus closes any open menu of the app; it returns how many were closed.
func AXCloseMenus(pid int) int {
	if Quiet(pid) {
		return 0
	}
	return int(C.ucu_ax_close_menus(C.int(pid)))
}

// AwaitPopup is for Windows; a menu opened on macOS is there when the call that opened it
// returns.
func AwaitPopup(wid uint32) (wait func()) { return func() {} }

// AXMenus lists the top-level menus, or the items under a path, without opening menus.
func AXMenus(pid int, path []string) ([]MenuItem, error) {
	if Quiet(pid) {
		return nil, ErrQuiet
	}
	b, _ := json.Marshal(path)
	c, free := cstr(string(b))
	defer free()
	var cerr *C.char
	res := C.ucu_ax_menus(C.int(pid), c, &cerr)
	if res == nil {
		return nil, takeError(cerr, "reading menus failed")
	}
	var out []MenuItem
	err := decode(res, &out)
	return out, err
}

// AXToggleSelected is for where lists have an action that adds an item to what is selected;
// here a click with Command does it.
func AXToggleSelected(pid int, wid uint32, id int) error {
	return errors.New("macOS has no action for that")
}
