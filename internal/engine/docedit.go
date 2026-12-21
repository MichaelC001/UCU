package engine

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf16"

	"ucu/internal/platform"
)

// Native macOS document dirty-marking and single-line bound text field commit.
//
// 1) Writing to an NSDocument text area through accessibility (AXSelectedText or AXValue)
// bypasses NSTextInputClient and the document's undo/change tracking, so isDocumentEdited
// stays false and autosave drops the change when the document closes. Sending a verified
// net-zero space + Delete edit through the guarded non-IME key channel registers the edit
// cleanly without deleting text when the space is rejected.
//
// 2) Setting AXValue directly on a native single-line non-password text field updates the
// visible control without driving SwiftUI or Cocoa bindings. Replacing the text through the
// edit pipeline (verified UTF-16 full selection, guarded non-IME unicode key events, and
// ending editing without pressing Return so default form buttons are never triggered) commits
// the value to the model. Once any edit key has been sent, callers never fall back to a
// second whole-field AXSetValue overwrite.

// Platform hooks for document dirty-marking and single-line commit; variables for tests.
var (
	docNeedsDirtyMark       = platform.NeedsDocumentDirtyMark
	docNeedsSingleLineCommit = platform.NeedsSingleLineEditCommit
	docQuiet                = platform.Quiet
	docWindowPath           = platform.AXWindowDocument
	docWindowHasUI          = platform.AXWindowHasDocumentUI
	docWindowEdited         = platform.AXWindowEdited
	docFocusedWindow        = platform.AXFocusedWindow
	docKeysTo               = platform.AXKeysTo
	docKeyWindow            = platform.KeyWindow
	docFocusElement         = focusElement
	docCollapseCaret        = platform.AXCollapseCaret
	docTextSelection        = platform.AXTextSelection
	docSelectWholeText      = platform.AXSelectWholeText
	docUnfocus              = platform.AXUnfocus
	docElementFocused       = platform.AXElementFocused
	docKeymap               = platform.Keymap
	docStatFile             = os.Stat
	docReadFile             = os.ReadFile
	docBelongsTo            = platform.BelongsTo
	docInFront              = func(pid int) bool { return inFront(pid) || frontmostPID() == pid }
)

type singleLineStatus int

const (
	editNotAttempted singleLineStatus = iota
	editCommitted
	editUncertain
)

type singleLineResult struct {
	status singleLineStatus
	note   string
	err    error
}

func isSingleLineNativeField(n *platform.Node) bool {
	if n == nil || n.Web || secret(n) || !n.TextInput {
		return false
	}
	switch n.Role {
	case "AXTextField", "AXSearchField", "AXComboBox":
		return true
	}
	return false
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

func insertUTF16(s string, offset int, ins string) (string, bool) {
	if offset < 0 {
		return "", false
	}
	units := 0
	for i, r := range s {
		if units == offset {
			return s[:i] + ins + s[i:], true
		}
		units += utf16.RuneLen(r)
		if units > offset {
			return "", false
		}
	}
	if units == offset {
		return s + ins, true
	}
	return "", false
}

var errUserTakeover = errors.New("user resumed input")

// targetWindowFocused reports whether the app's active/focused window is t's target window
// (or a dialog/sheet belonging to it), or cannot be distinguished. Returns false only when
// another independent window of the same process clearly holds focus (such as the user
// typing in Chrome window A while UCU writes via accessibility into Chrome window B).
func targetWindowFocused(t target) bool {
	wid := t.windowOf(t.field)
	if wid == 0 {
		return true
	}
	if kw := keyboardWindow(); kw != 0 {
		return kw == wid || fgKeyboardIn(t.app.PID, wid)
	}
	if fw := docFocusedWindow(t.app.PID); fw != 0 && fw != wid && !docBelongsTo(t.app.PID, wid, fw) {
		return false
	}
	return true
}

// checkUserTakeover reports an error when the user has resumed physical input or IME
// composition in the target window (or a dialog/sheet belonging to it).
func checkUserTakeover(t target) error {
	if !targetWindowFocused(t) {
		return nil
	}
	if docInFront(t.app.PID) && userIdle() < 1.0 {
		return fmt.Errorf("%w: the user resumed working in %s", errUserTakeover, t.app.Name)
	}
	if composing(t.app.PID) {
		return fmt.Errorf("%w: the user is composing text with an input method in %s", errUserTakeover, t.app.Name)
	}
	return nil
}

// guardDocEditKey runs before every key sent during document dirty-marking or single-line
// edit replacement. It stops if the user resumed input or IME composition, if keys route to
// another window, or if positive keyboard focus in the target field cannot be confirmed.
func guardDocEditKey(t target, n *platform.Node) error {
	if err := checkUserTakeover(t); err != nil {
		return err
	}
	wid := t.windowOf(n)
	if to := keysTo(t.app.PID, wid); to != 0 {
		return blocked{fmt.Errorf("the keys of %s go to window %d now", t.app.Name, to)}
	}
	if fw := docFocusedWindow(t.app.PID); fw != 0 && wid != 0 && fw != wid {
		return blocked{fmt.Errorf("the keyboard focus of %s is in window %d, not window %d", t.app.Name, fw, wid)}
	}
	now, err := fieldNow(t, n)
	if err != nil || now.Role != n.Role || secret(now) != secret(n) {
		return errors.New("the target field is gone or changed")
	}
	where, at := (axField{t, n}).look(now)
	if at != nil && at.Window != 0 && wid != 0 && at.Window != wid {
		return fmt.Errorf("the keyboard focus is in another window (%d)", at.Window)
	}
	switch where {
	case intoField:
		return nil
	case elsewhere:
		return fmt.Errorf("the keyboard focus is in %s, not in the target field", describe(at, t, 0, 0))
	default:
		return errors.New("could not confirm keyboard focus in the target field")
	}
}

func fieldHoldsKeys(f axField) bool {
	if f.n == nil || !f.n.TextInput {
		return false
	}
	now, err := seeNode(f.t, f.n.ID)
	if err != nil || !now.Focused {
		return false
	}
	where, _ := f.look(now)
	return where == intoField
}

// routeToWindowForEdit ensures keys reach t.win when the app has multiple windows in the
// background, returning a restore function. When the app is frontmost and another window
// holds keys, it refuses to steal the user's active window.
func routeToWindowForEdit(t target) (restore func(), ok bool) {
	prevWin := docKeysTo(t.app.PID, t.win.ID, false)
	if prevWin == 0 {
		return func() {}, true
	}
	if docInFront(t.app.PID) {
		return func() {}, false
	}
	if other := docKeysTo(t.app.PID, t.win.ID, true); other != 0 {
		return func() {}, false
	}
	return func() {
		if !docInFront(t.app.PID) {
			docKeysTo(t.app.PID, prevWin, true)
		}
	}, true
}

// markDocumentEdited ensures a native macOS document window records an accessibility text
// write to its document text area as an edit so autosave does not discard it. Returns an
// extra note and whether the modified/saved state or field text could not be confirmed.
func markDocumentEdited(t target, n *platform.Node) (note string, mismatch bool) {
	if !docNeedsDirtyMark || n == nil || n.Web || !n.TextInput || secret(n) || n.Role != "AXTextArea" || docQuiet(t.app.PID) {
		return "", false
	}
	docPath, _ := docWindowPath(t.app.PID, t.win.ID)
	if docPath == "" && !docWindowHasUI(t.app.PID, t.win.ID) {
		return "", false
	}
	wantVal, hasWant := readField(t, n)
	if !hasWant {
		return " Warning: could not read the document text before marking it modified; save it explicitly to avoid losing changes.", true
	}
	if err := checkUserTakeover(t); err != nil {
		return fmt.Sprintf(" Warning: %v, so the document's modified state was not updated; save it explicitly to avoid losing changes.", err), true
	}
	if t.others == nil {
		t.others = notNamed(t, n)
	}
	restoreWin, ok := routeToWindowForEdit(t)
	if !ok {
		return " Warning: another window of this app is active in front, so the document's modified state was not updated automatically; save it explicitly to avoid losing changes.", true
	}
	defer restoreWin()

	docKeyWindow(t.app.PID, t.win.ID)
	t.field = n
	f := axField{t, n}
	if !fieldHoldsKeys(f) {
		if err := docFocusElement(t, n); err != nil {
			return " Warning: could not focus the document field to mark the document modified; save it explicitly to avoid losing changes.", true
		}
	}
	where, err := f.focus()
	if err != nil || where != intoField {
		return " Warning: could not confirm focus in the document field to mark the document modified; save it explicitly to avoid losing changes.", true
	}
	t.stays = func() error { return guardDocEditKey(t, n) }
	if err := t.stays(); err != nil {
		return fmt.Sprintf(" Warning: %v, so the document's modified state was not updated; save it explicitly.", err), true
	}
	if !docCollapseCaret(t.app.PID, t.win.ID, n.ID) {
		return " Warning: could not collapse the field selection before marking the document modified; save it explicitly to avoid losing changes.", true
	}
	caretLoc, caretLen, selOK := docTextSelection(t.app.PID, t.win.ID, n.ID)
	if !selOK || caretLen != 0 {
		return " Warning: could not verify an empty caret before marking the document modified; save it explicitly to avoid losing changes.", true
	}
	expectedMid, okIns := insertUTF16(wantVal, caretLoc, " ")
	if !okIns {
		return " Warning: caret position did not match the document text before marking it modified; save it explicitly to avoid losing changes.", true
	}

	to, err := t.keyRoute(-1, true)
	if err != nil {
		return " Warning: could not mark the document modified (" + err.Error() + "); save it explicitly.", true
	}
	unicodeEvent(to, " ")

	// Confirm the space actually landed at the exact caret position with zero selection
	// before sending Delete, so a rejected space can never delete existing text.
	spaceConfirmed := false
	var midVal string
	var hasMid bool
	for deadline := time.Now().Add(250 * time.Millisecond); ; time.Sleep(8 * time.Millisecond) {
		if gerr := guardDocEditKey(t, n); gerr != nil {
			return fmt.Sprintf(" Warning: sent a space while marking the document modified, then stopped before Delete (%v); check the document's value.", gerr), true
		}
		midVal, hasMid = readField(t, n)
		midLoc, midLen, midSelOK := docTextSelection(t.app.PID, t.win.ID, n.ID)
		if hasMid && midVal == expectedMid && midSelOK && midLoc == caretLoc+1 && midLen == 0 {
			spaceConfirmed = true
			break
		}
		if time.Now().After(deadline) {
			break
		}
	}
	if !spaceConfirmed {
		if hasMid && midVal == wantVal {
			return " Warning: the document did not accept the dirty-mark space, so Delete was not sent and the modified state was not updated; save it explicitly to avoid losing changes.", true
		}
		if hasMid {
			return fmt.Sprintf(" Warning: after sending the dirty-mark space, the document reads %q instead of the expected text, so Delete was not sent; check its value.", clip(midVal, 80)), true
		}
		return " Warning: could not verify the dirty-mark space in the document, so Delete was not sent; check its value.", true
	}

	to, err = t.keyRoute(platform.KeyDelete, false)
	if err != nil {
		return " Warning: sent a space while marking the document modified but could not send Delete (" + err.Error() + "); check the field's value.", true
	}
	pressCombo(to, KeyCombo{Code: platform.KeyDelete})

	var afterVal string
	var hasAfter bool
	for deadline := time.Now().Add(250 * time.Millisecond); ; time.Sleep(8 * time.Millisecond) {
		afterVal, hasAfter = readField(t, n)
		if hasAfter && afterVal == wantVal {
			break
		}
		if time.Now().After(deadline) {
			if hasAfter {
				return fmt.Sprintf(" Warning: after marking the document modified, the field reads %q instead of %q; check its value.", clip(afterVal, 80), clip(wantVal, 80)), true
			}
			return " Warning: could not read the field back after marking the document modified; check its value.", true
		}
	}

	// Confirm the document is either visibly marked modified or already saved on disk.
	// Avoid reading the file on every poll tick; check disk at most once after polling,
	// and skip reading when the file size does not even match wantVal.
	var sawKnownClean bool
	for deadline := time.Now().Add(300 * time.Millisecond); ; time.Sleep(8 * time.Millisecond) {
		edited, known := docWindowEdited(t.app.PID, t.win.ID)
		if known && edited {
			return "", false
		}
		if known {
			sawKnownClean = true
		}
		if time.Now().After(deadline) {
			break
		}
	}
	if docPath != "" {
		if fi, err := docStatFile(docPath); err == nil && fi.Size() == int64(len(wantVal)) {
			if data, err := docReadFile(docPath); err == nil && string(data) == wantVal {
				return "", false
			}
		}
	}
	if sawKnownClean {
		return " Warning: the document window still reports unmodified and the file on disk does not match the written text; save it explicitly before closing to avoid losing changes.", true
	}
	return " Warning: could not confirm whether the document window is marked modified; save it explicitly before closing to avoid losing changes.", true
}

// setSingleLineByEdit replaces the value of a native macOS single-line non-password text
// field through the editing pipeline so SwiftUI and Cocoa bindings receive the change.
// Callers may fall back to direct AXValue write ONLY when status == editNotAttempted and
// err == nil. Once any key or Delete has been sent, status is either editCommitted or
// editUncertain (never editNotAttempted).
func setSingleLineByEdit(t target, n *platform.Node, value string) singleLineResult {
	if !docNeedsSingleLineCommit || !isSingleLineNativeField(n) || strings.Contains(value, "\n") || docQuiet(t.app.PID) {
		return singleLineResult{status: editNotAttempted}
	}
	if err := checkUserTakeover(t); err != nil {
		return singleLineResult{err: fmt.Errorf("%v; nothing was written", err)}
	}
	if t.others == nil {
		t.others = notNamed(t, n)
	}
	restoreWin, ok := routeToWindowForEdit(t)
	if !ok {
		return singleLineResult{status: editNotAttempted}
	}
	defer restoreWin()

	docKeyWindow(t.app.PID, t.win.ID)
	t.field = n
	f := axField{t, n}
	if !fieldHoldsKeys(f) {
		if err := docFocusElement(t, n); err != nil {
			return singleLineResult{status: editNotAttempted}
		}
		for deadline := time.Now().Add(40 * time.Millisecond); !fieldHoldsKeys(f) && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		}
	}
	where, ferr := f.focus()
	if ferr != nil || where != intoField {
		return singleLineResult{status: editNotAttempted}
	}
	t.stays = func() error { return guardDocEditKey(t, n) }
	t.chunkedStays = true
	if err := t.stays(); err != nil {
		return singleLineResult{err: fmt.Errorf("%v; nothing was written", err)}
	}

	was, hasWas := readField(t, n)
	if !hasWas {
		return singleLineResult{status: editNotAttempted}
	}
	wantSelLen := utf16Len(was)
	selLen, selected := docSelectWholeText(t.app.PID, t.win.ID, n.ID)
	if selected && selLen != wantSelLen {
		selected = false
	}
	if !selected && wantSelLen > 0 {
		// Fall back to Command+A only when we can read back and verify the full selection range.
		ks, ok := docKeymap()["a"]
		if !ok {
			return singleLineResult{status: editNotAttempted}
		}
		to, kerr := t.keyRoute(ks.Code, false)
		if kerr != nil {
			return singleLineResult{err: fmt.Errorf("%v; nothing was written", kerr)}
		}
		pressCombo(to, KeyCombo{Code: ks.Code, Flags: platform.ShortcutFlag})
		for deadline := time.Now().Add(200 * time.Millisecond); ; time.Sleep(25 * time.Millisecond) {
			if gerr := guardDocEditKey(t, n); gerr != nil {
				return singleLineResult{err: fmt.Errorf("%v; nothing was written", gerr)}
			}
			cur, curOK := readField(t, n)
			loc, length, selOK := docTextSelection(t.app.PID, t.win.ID, n.ID)
			if curOK && cur == was && selOK && loc == 0 && length == wantSelLen {
				selLen = length
				selected = true
				break
			}
			if time.Now().After(deadline) {
				break
			}
		}
		if !selected {
			return singleLineResult{status: editNotAttempted}
		}
	}

	mutated := false
	if value == "" {
		if wantSelLen > 0 {
			to, kerr := t.keyRoute(platform.KeyDelete, false)
			if kerr != nil {
				return singleLineResult{err: fmt.Errorf("%v; nothing was written", kerr)}
			}
			pressCombo(to, KeyCombo{Code: platform.KeyDelete})
			mutated = true
			time.Sleep(30 * time.Millisecond)
		}
	} else {
		if kerr := typeStrings(t, value); kerr != nil {
			return singleLineResult{err: kerr}
		}
		mutated = true
	}

	// Verify the field accepted the edit before ending editing. Once mutated, a mismatch
	// (such as an auto-formatted field) reports editUncertain instead of falling back to a
	// second whole-field AXSetValue overwrite.
	accepted := false
	var lastVal string
	var hasLast bool
	for deadline := time.Now().Add(400 * time.Millisecond); ; time.Sleep(8 * time.Millisecond) {
		if gerr := checkUserTakeover(t); gerr != nil {
			return singleLineResult{
				status: editUncertain,
				note:   fmt.Sprintf(" Stopped before ending editing of %s because %v; did not overwrite it again.", describe(n, t, 0, 0), gerr),
			}
		}
		if now, ok := readField(t, n); ok {
			lastVal, hasLast = now, true
			if tookValue(*n, now, value) {
				accepted = true
				break
			}
		}
		if time.Now().After(deadline) {
			break
		}
	}
	if !accepted {
		if mutated {
			if hasLast {
				return singleLineResult{
					status: editUncertain,
					note:   fmt.Sprintf(" Typed into %s, which now shows %q instead of %q; did not overwrite it again.", describe(n, t, 0, 0), clip(lastVal, 80), clip(value, 80)),
				}
			}
			return singleLineResult{
				status: editUncertain,
				note:   fmt.Sprintf(" Typed into %s, but its value could not be read back; did not overwrite it again.", describe(n, t, 0, 0)),
			}
		}
		return singleLineResult{status: editNotAttempted}
	}

	if gerr := guardDocEditKey(t, n); gerr != nil {
		return singleLineResult{
			status: editUncertain,
			note:   fmt.Sprintf(" Typed into %s, then stopped before ending editing (%v); commit was not confirmed and it was not overwritten again.", describe(n, t, 0, 0), gerr),
		}
	}

	// End editing cleanly without pressing Return (which could activate a default button).
	// AppKit ignores AXFocused=false while a field editor is active; Tab commits the edit
	// and invokes controlTextDidEndEditing / Cocoa bindings without activating default buttons.
	// Preserve three-state focus (focused / unfocused / unknown): unknown focus is never
	// treated as unfocused or committed.
	if !docUnfocus(t.app.PID, t.win.ID, n.ID) {
		now, err := seeNode(t, n.ID)
		if err != nil {
			return singleLineResult{
				status: editUncertain,
				note:   fmt.Sprintf(" Typed into %s, but could not check its focus to end editing; commit was not confirmed and it was not overwritten again.", describe(n, t, 0, 0)),
			}
		}
		elFocused, elKnown := docElementFocused(t.app.PID, t.win.ID, n.ID)
		where, _ := f.look(now)
		isFocused := (elKnown && elFocused) || where == intoField
		isUnfocused := (elKnown && !elFocused && where != intoField) || (where == elsewhere && (!elKnown || !elFocused))
		switch {
		case isFocused:
			to, kerr := t.keyRoute(platform.KeyTab, false)
			if kerr != nil {
				return singleLineResult{
					status: editUncertain,
					note:   fmt.Sprintf(" Typed into %s, but could not send Tab to end editing (%v); commit was not confirmed and it was not overwritten again.", describe(n, t, 0, 0), kerr),
				}
			}
			pressCombo(to, KeyCombo{Code: platform.KeyTab})
		case isUnfocused:
			// Already confirmed unfocused; verify final value below.
		default:
			return singleLineResult{
				status: editUncertain,
				note:   fmt.Sprintf(" Typed into %s, but could not determine its focus state to end editing; commit was not confirmed and it was not overwritten again.", describe(n, t, 0, 0)),
			}
		}
	}

	// Confirm both positive evidence that focus left the field (explicit AXFocused=false or
	// focus elsewhere) and that its final value still matches. Unknown focus fails closed.
	var endReadable, stillFocused, confirmedUnfocused, hasFinal bool
	var finalVal string
	for deadline := time.Now().Add(250 * time.Millisecond); ; time.Sleep(8 * time.Millisecond) {
		now, err := seeNode(t, n.ID)
		if err == nil {
			endReadable = true
			elFocused, elKnown := docElementFocused(t.app.PID, t.win.ID, n.ID)
			where, _ := f.look(now)
			stillFocused = (elKnown && elFocused) || where == intoField
			confirmedUnfocused = (elKnown && !elFocused && where != intoField) || (where == elsewhere && (!elKnown || !elFocused))
			v, ok := now.Value.(string)
			finalVal, hasFinal = v, ok
			if confirmedUnfocused && hasFinal && tookValue(*n, finalVal, value) {
				return singleLineResult{status: editCommitted}
			}
		} else {
			endReadable = false
		}
		if time.Now().After(deadline) {
			break
		}
	}

	switch {
	case !endReadable:
		return singleLineResult{
			status: editUncertain,
			note:   fmt.Sprintf(" Typed into %s, but could not verify that editing ended; commit was not confirmed and it was not overwritten again.", describe(n, t, 0, 0)),
		}
	case stillFocused:
		return singleLineResult{
			status: editUncertain,
			note:   fmt.Sprintf(" Typed into %s, but the field remained focused and did not finish editing; commit was not confirmed and it was not overwritten again.", describe(n, t, 0, 0)),
		}
	case !confirmedUnfocused:
		return singleLineResult{
			status: editUncertain,
			note:   fmt.Sprintf(" Typed into %s, but could not confirm that it lost focus after ending editing; commit was not confirmed and it was not overwritten again.", describe(n, t, 0, 0)),
		}
	case hasFinal:
		return singleLineResult{
			status: editUncertain,
			note:   fmt.Sprintf(" Typed into %s, but after ending editing it shows %q instead of %q; did not overwrite it again.", describe(n, t, 0, 0), clip(finalVal, 80), clip(value, 80)),
		}
	default:
		return singleLineResult{
			status: editUncertain,
			note:   fmt.Sprintf(" Typed into %s, but its value could not be read back after ending editing; did not overwrite it again.", describe(n, t, 0, 0)),
		}
	}
}
