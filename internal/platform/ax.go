//go:build darwin

package platform

/*
#include <stdlib.h>
#include "bridge.h"
int ucu_web_enable_test_probe(const char *ckey, int is_chromium, int err_code, double now, int *calls);
int ucu_web_enable_test_probe_delay(const char *ckey, int is_chromium, int err_code, double now, int delay_ms, int *calls);
double ucu_web_warmup_age_key(const char *ckey, double now);
void ucu_web_state_reset_key(const char *ckey);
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

// AXWebURLs returns every web page address along an element's ancestor chain (innermost to outermost).
func AXWebURLs(pid int, wid uint32, id int) []string {
	if Quiet(pid) {
		return nil
	}
	var out []string
	_ = decode(C.ucu_ax_web_urls(C.int(pid), C.uint32_t(wid), C.int(id)), &out)
	return out
}

// DesktopElementOwner returns the pid owning a registered desktop control (pid 0 / wid 0), or 0.
func DesktopElementOwner(id int) int {
	return int(C.ucu_ax_desktop_owner(C.int(id)))
}

// DesktopHit returns a concrete desktop item (Dock icon, menu bar item, or Finder desktop icon)
// at a global point, or nil on bare desktop background or inside an ordinary app window.
func DesktopHit(x, y float64) *Node {
	n, err := nodeResult(C.ucu_desktop_hit(C.double(x), C.double(y)), nil, "")
	if err != nil {
		return nil
	}
	return n
}

// AXWindowDocument returns the local file represented by a window, when supplied.
func AXWindowDocument(pid int, wid uint32) (path string, unverified bool) {
	if Quiet(pid) {
		return "", false
	}
	return takeString(C.ucu_ax_window_document(C.int(pid), C.uint32_t(wid))), false
}

// AXWindowEdited reports whether the window's document is marked edited, and whether the
// window exposes that attribute.
func AXWindowEdited(pid int, wid uint32) (edited, known bool) {
	if Quiet(pid) {
		return false, false
	}
	v := C.ucu_ax_window_edited(C.int(pid), C.uint32_t(wid))
	return v == 1, v >= 0
}

// AXWindowHasDocumentUI reports whether a window exposes document UI (document URL,
// proxy icon, or titlebar document actions button), including unsaved new documents.
func AXWindowHasDocumentUI(pid int, wid uint32) bool {
	if Quiet(pid) {
		return false
	}
	return C.ucu_ax_window_has_document_ui(C.int(pid), C.uint32_t(wid)) != 0
}

// AXUnfocus clears keyboard focus from an element without pressing Return and verifies
// via readback that focus is explicitly false.
func AXUnfocus(pid int, wid uint32, id int) bool {
	if Quiet(pid) {
		return false
	}
	return C.ucu_ax_unfocus(C.int(pid), C.uint32_t(wid), C.int(id)) != 0
}

// AXElementFocused performs a three-state focus check: (focused, known). When the
// accessibility attribute is missing or unreadable, known is false.
func AXElementFocused(pid int, wid uint32, id int) (focused, known bool) {
	if Quiet(pid) {
		return false, false
	}
	switch C.ucu_ax_element_focused(C.int(pid), C.uint32_t(wid), C.int(id)) {
	case 1:
		return true, true
	case 0:
		return false, true
	default:
		return false, false
	}
}

func axIsDocActionsDesc(desc string) bool {
	cs := C.CString(desc)
	defer C.free(unsafe.Pointer(cs))
	return C.ucu_ax_is_doc_actions_desc(cs) != 0
}

func axIsEditedStatusTitle(title string) bool {
	cs := C.CString(title)
	defer C.free(unsafe.Pointer(cs))
	return C.ucu_ax_is_edited_status_title(cs) != 0
}

// AXSelectWholeText selects the full UTF-16 text range of a non-password string field and
// returns its UTF-16 length and whether readback confirmed the selection.
func AXSelectWholeText(pid int, wid uint32, id int) (utf16Len int, ok bool) {
	if Quiet(pid) {
		return 0, false
	}
	var n C.int
	res := C.ucu_ax_select_whole_text(C.int(pid), C.uint32_t(wid), C.int(id), &n)
	return int(n), res != 0
}

// AXTextSelection returns the current UTF-16 selection range (location, length) of a
// non-password text field, or ok=false when unavailable.
func AXTextSelection(pid int, wid uint32, id int) (loc, length int, ok bool) {
	if Quiet(pid) {
		return 0, 0, false
	}
	var cloc, clen C.int
	if C.ucu_ax_text_selection(C.int(pid), C.uint32_t(wid), C.int(id), &cloc, &clen) == 0 {
		return 0, 0, false
	}
	return int(cloc), int(clen), true
}

// AXCollapseCaret collapses a non-empty text selection to a zero-length caret and verifies
// via readback that the selection is empty.
func AXCollapseCaret(pid int, wid uint32, id int) bool {
	if Quiet(pid) {
		return false
	}
	return C.ucu_ax_collapse_caret(C.int(pid), C.uint32_t(wid), C.int(id)) != 0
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
// behind and its windows keep their order. Without change it only looks.
func AXKeysTo(pid int, wid uint32, change bool) uint32 {
	if Quiet(pid) {
		return 0
	}
	return uint32(C.ucu_ax_keys_to(C.int(pid), C.uint32_t(wid), cbool(change)))
}

// KeysLand: AppKit takes the focus from a view that is hidden or taken out of its window, so
// keys do not go to one that is not shown.
func KeysLand(pid int, wid uint32) error { return nil }

// KeysIn: the app tells which element has the focus.
func KeysIn(pid int, wid uint32, id int) bool { return true }

// AXRowWords is what the row an element is in says now, text by text, or nil outside a row.
func AXRowWords(pid int, wid uint32, id int) []string {
	if Quiet(pid) {
		return nil
	}
	var out []string
	_ = decode(C.ucu_ax_row_words(C.int(pid), C.uint32_t(wid), C.int(id)), &out)
	return out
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

// Composing reports whether the app's focused field holds a word the input method has not
// finished, such as half-typed Pinyin.
func Composing(pid int) bool { return !Quiet(pid) && C.ucu_ax_composing(C.int(pid)) != 0 }

// AXSuggestionOf tells whether an element a page names as its focused one is a suggestion
// shown for a text field, which keeps the keys: 1 when it is, 0 when it is none, and -1 when
// it is in a list the page does not tie to the field.
func AXSuggestionOf(pid int, wid uint32, at, field int) int {
	if Quiet(pid) {
		return 0
	}
	return int(C.ucu_ax_suggestion_of(C.int(pid), C.uint32_t(wid), C.int(at), C.int(field)))
}

// AXWithin is whether an element is below another, or is it, in the app's tree.
func AXWithin(pid int, wid uint32, inner, outer int) bool {
	return !Quiet(pid) && C.ucu_ax_inside(C.int(pid), C.uint32_t(wid), C.int(inner), C.int(outer)) != 0
}

// AXItemOf is what a click on an element is for (see Windows').
func AXItemOf(_ int, _ uint32, n *Node) *Node { return n }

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
func (t Target) AXPerform(id int, action string) error {
	pid, wid := t.PID, t.Window

	if Quiet(pid) {
		return ErrQuiet
	}
	c, free := cstr(action)
	defer free()
	var cerr *C.char
	if err := t.check(); err != nil {
		return err
	}
	start := time.Now()
	if C.ucu_ax_perform(C.int(pid), C.uint32_t(wid), C.int(id), c, &cerr) == 0 {
		return unanswered(takeError(cerr, "action failed"), start)
	}
	return nil
}

// AXHover reveals hover-triggered UI in the background via AXShowAlternateUI, walking up
// to 6 ancestors from id. supported is false when no ancestor offers AXShowAlternateUI.
func AXHover(pid int, wid uint32, id int) (actedID int, supported bool, err error) {
	if Quiet(pid) {
		return 0, false, nil
	}
	var outID C.int
	var cerr *C.char
	rc := C.ucu_ax_hover(C.int(pid), C.uint32_t(wid), C.int(id), &outID, &cerr)
	if rc == 0 {
		return 0, false, nil
	}
	if rc < 0 {
		return 0, true, takeError(cerr, "background hover failed")
	}
	return int(outID), true, nil
}

// AXUnhover collapses the element previously expanded by AXHover in this window.
func AXUnhover(pid int, wid uint32) {
	if Quiet(pid) {
		return
	}
	C.ucu_ax_unhover(C.int(pid), C.uint32_t(wid))
}

// PopupHostWindow resolves an unowned popup window id (such as a context menu or
// borderless popover) to its host main window id, or 0 if not a popup or unresolvable.
func PopupHostWindow(pid int, wid uint32) uint32 {
	if Quiet(pid) {
		return 0
	}
	return uint32(C.ucu_ax_popup_host(C.int(pid), C.uint32_t(wid)))
}

// WindowRectCovered reports whether the rect inside wid is covered by another visible app
// window (or whether wid is not currently on screen).
func WindowRectCovered(pid int, wid uint32, x, y, w, h float64) bool {
	return C.ucu_window_rect_covered(C.int(pid), C.uint32_t(wid), C.double(x), C.double(y), C.double(w), C.double(h)) != 0
}

func startsWithASCIIAlnum(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	c := s[0]
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

// AXSetValue writes an element's value attribute, or chooses the option a pop-up button has
// by that name. When a native pop-up button is covered by another window and the option
// starts with an ASCII letter or digit, silent type-ahead selection is attempted first so
// no menu draws over the user's window; otherwise (or on fallback) the menu opens briefly
// once the user pauses.
func (t Target) AXSetValue(id int, value string) error {
	pid, wid := t.PID, t.Window

	if Quiet(pid) {
		return ErrQuiet
	}
	n, err := AXInfo(pid, wid, id)
	if err != nil {
		return err
	}
	if n.Web && n.TextInput && !Chromium(pid) {
		return t.setPageField(n, value)
	}
	if n.Role == "AXPopUpButton" && !n.Web {
		if WindowRectCovered(pid, wid, n.X, n.Y, n.W, n.H) && startsWithASCIIAlnum(value) {
			if err := t.check(); err != nil {
				return err
			}
			c, free := cstr(value)
			ok := C.ucu_ax_choose_silent(C.int(pid), C.uint32_t(wid), C.int(id), c) != 0
			free()
			if ok {
				return nil
			}
		}
		for deadline := time.Now().Add(5 * time.Second); UserIdleSeconds() < 1; time.Sleep(100 * time.Millisecond) {
			if time.Now().After(deadline) {
				return errors.New("the user is typing or using the mouse, and the list takes the keyboard while it is open, so it waits for a pause. Retry shortly")
			}
		}
	}
	if err := t.check(); err != nil {
		return err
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
func (t Target) AXMenu(path []string) error {
	pid := t.PID
	if Quiet(pid) {
		return ErrQuiet
	}
	b, _ := json.Marshal(path)
	c, free := cstr(string(b))
	defer free()
	var cerr *C.char
	if err := t.check(); err != nil {
		return err
	}
	start := time.Now()
	switch C.ucu_ax_menu(C.int(pid), c, &cerr) {
	case 0:
		return unanswered(takeError(cerr, "menu command failed"), start)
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
func (t Target) AXInsertText(id int, text string) error {
	pid, wid := t.PID, t.Window

	if Quiet(pid) {
		return ErrQuiet
	}
	c, free := cstr(text)
	defer free()
	var cerr *C.char
	start := time.Now()
	if err := t.check(); err != nil {
		return err
	}
	if C.ucu_ax_insert_text(C.int(pid), C.uint32_t(wid), C.int(id), c, &cerr) == 0 {
		return unanswered(takeError(cerr, "text insertion failed"), start)
	}
	if strings.Contains(text, "://") && !strings.ContainsAny(text, " \n") {
		for range 6 { // Safari completes it within 150 ms
			time.Sleep(50 * time.Millisecond)
			if err := t.check(); err != nil {
				return err
			}
			if C.ucu_ax_drop_completion(C.int(pid), C.uint32_t(wid), C.int(id), c) != 0 {
				break
			}
		}
	}
	return nil
}

// AXSpliceValue inserts text at the caret by rewriting the element's value; web pages
// receive it as an input event. Works without key events, input methods or the clipboard.
func (t Target) AXSpliceValue(id int, text string) error {
	pid, wid := t.PID, t.Window

	if Quiet(pid) {
		return ErrQuiet
	}
	if n, err := AXInfo(pid, wid, id); err == nil && n.Web && !Chromium(pid) && !focusedSoon(pid, wid, id, 400*time.Millisecond) {
		return errors.New("the field does not have the focus") // see setPageField
	}
	c, free := cstr(text)
	defer free()
	var cerr *C.char
	start := time.Now()
	if err := t.check(); err != nil {
		return err
	}
	if C.ucu_ax_splice_value(C.int(pid), C.uint32_t(wid), C.int(id), c, &cerr) == 0 {
		return unanswered(takeError(cerr, "value write failed"), start)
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

// AXChosen, AXChoose, AXSelectRange, AXSelectAll and AXTakesWhole are for Windows, whose lists and fields
// have no such way in common; here their values, keys and clicks do it.
func AXChosen(pid int, wid uint32, id int) (chosen string, ok bool) { return "", false }

func (t Target) AXChoose(id int, option string) error {

	return errors.New("not available on macOS")
}

func (t Target) AXSelectRange(id int, x, y float64, atPoint bool) (n int, handled bool, err error) {

	return 0, false, nil
}

func (t Target) AXSelectAll(id int) (bool, error) { return false, nil }

func AXTakesWhole(pid int, wid uint32, id int) bool { return false }

// AXToggleSelected is for where lists have an action that adds an item to what is selected;
// here a click with Command does it.
func (t Target) AXToggleSelected(id int, x, y float64, atPoint bool) (handled, verified, selected bool, err error) {

	return false, false, false, nil
}

// unanswered tells a request the app took and did not answer within the time set for its
// messages (half a second or one) from one that failed at once: the error is the same,
// kAXErrorCannotComplete.
func unanswered(err error, start time.Time) error {
	if strings.Contains(err.Error(), "(AX error -25204)") && time.Since(start) > 400*time.Millisecond {
		return ErrNoAnswer
	}
	return err
}

func webAXEnableProbe(key string, isChromium bool, errCode int, now float64) (fresh bool, calls int) {
	return webAXEnableProbeDelay(key, isChromium, errCode, now, 0)
}

func webAXEnableProbeDelay(key string, isChromium bool, errCode int, now float64, delayMS int) (fresh bool, calls int) {
	ck, free := cstr(key)
	defer free()
	var c C.int
	ch := C.int(0)
	if isChromium {
		ch = 1
	}
	got := C.ucu_web_enable_test_probe_delay(ck, ch, C.int(errCode), C.double(now), C.int(delayMS), &c)
	return got != 0, int(c)
}

func webAXWarmupAge(key string, now float64) float64 {
	ck, free := cstr(key)
	defer free()
	return float64(C.ucu_web_warmup_age_key(ck, C.double(now)))
}

func webAXStateReset(key string) {
	ck, free := cstr(key)
	defer free()
	C.ucu_web_state_reset_key(ck)
}

// StandsAlone reports whether a window is one an app works in, as a document's, and not a
// dialog or panel that came over another.
func StandsAlone(pid int, wid uint32) bool {
	return !Quiet(pid) && C.ucu_ax_stands_alone(C.int(pid), C.uint32_t(wid)) != 0
}

// BelongsTo reports whether a window of the app is wid, or a sheet, popover, menu or the like
// of it: what may lie over a place in wid that is clicked.
func BelongsTo(pid int, wid, other uint32) bool {
	return C.ucu_belongs_to(C.int(pid), C.uint32_t(wid), C.uint32_t(other)) != 0
}
