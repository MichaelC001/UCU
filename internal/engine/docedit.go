package engine

import (
	"fmt"
	"strings"
	"time"

	"ucu/internal/platform"
)

// Native macOS document dirty-marking and single-line bound text field commit.
//
// 1) Writing to an NSDocument text control through accessibility (AXSelectedText or AXValue)
// bypasses NSTextInputClient and the document's undo/change tracking, so isDocumentEdited
// stays false and autosave drops the change when the document closes. Sending a net-zero
// space + backspace edit through the non-IME key channel and reading the value back registers
// the edit cleanly.
//
// 2) Setting AXValue directly on a native single-line non-password text field updates the
// visible control without driving SwiftUI or Cocoa bindings. Replacing the text through the
// edit pipeline (UTF-16 full selection, non-IME unicode key events, and ending editing without
// pressing Return so default form buttons are never triggered) commits the value to the model.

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

// routeToWindowForEdit ensures keys reach t.win when the app has multiple windows in the
// background, returning a restore function. When the app is frontmost and another window
// holds keys, it refuses to steal the user's active window.
func routeToWindowForEdit(t target) (restore func(), ok bool) {
	prevWin := platform.AXKeysTo(t.app.PID, t.win.ID, false)
	if prevWin == 0 {
		return func() {}, true
	}
	if inFront(t.app.PID) {
		return func() {}, false
	}
	if other := platform.AXKeysTo(t.app.PID, t.win.ID, true); other != 0 {
		return func() {}, false
	}
	return func() {
		if !inFront(t.app.PID) {
			platform.AXKeysTo(t.app.PID, prevWin, true)
		}
	}, true
}

// markDocumentEdited ensures a native macOS document window records an accessibility text
// write as an edit so autosave does not discard it. Returns an extra note and whether a
// value mismatch occurred that makes the result uncertain.
func markDocumentEdited(t target, n *platform.Node) (note string, mismatch bool) {
	if !platform.NeedsDocumentDirtyMark || n == nil || n.Web || !n.TextInput || secret(n) || platform.Quiet(t.app.PID) {
		return "", false
	}
	docPath, _ := platform.AXWindowDocument(t.app.PID, t.win.ID)
	if docPath == "" {
		return "", false
	}
	wantVal, hasWant := readField(t, n)

	restoreWin, ok := routeToWindowForEdit(t)
	if !ok {
		return " Warning: another window of this app is active in front, so the document's modified state was not updated automatically; save it to avoid losing changes.", true
	}
	defer restoreWin()

	platform.KeyWindow(t.app.PID, t.win.ID)
	t.field = n
	f := axField{t, n}
	if !f.holdsKeys() {
		if err := focusElement(t, n); err != nil {
			return " Warning: could not focus the document field to mark the document modified; save it explicitly to avoid losing changes.", true
		}
	}
	where, err := f.focus()
	if err != nil || where != intoField {
		return " Warning: could not confirm focus in the document field to mark the document modified; save it explicitly to avoid losing changes.", true
	}
	if !platform.AXCollapseCaret(t.app.PID, t.win.ID, n.ID) {
		return " Warning: could not collapse the field selection before marking the document modified; save it explicitly to avoid losing changes.", true
	}

	to, err := t.keyRoute(-1, true)
	if err != nil {
		return " Warning: could not mark the document modified (" + err.Error() + "); save it explicitly.", true
	}
	unicodeEvent(to, " ")
	time.Sleep(20 * time.Millisecond)

	to, err = t.keyRoute(platform.KeyDelete, false)
	if err != nil {
		return " Warning: sent a space while marking the document modified but could not send Delete (" + err.Error() + "); check the field's value.", true
	}
	pressCombo(to, KeyCombo{Code: platform.KeyDelete})
	time.Sleep(40 * time.Millisecond)

	if hasWant {
		var afterVal string
		var hasAfter bool
		for deadline := time.Now().Add(250 * time.Millisecond); ; time.Sleep(25 * time.Millisecond) {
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
	}
	// Give AppKit a moment to flush the undo/document edited flag.
	for deadline := time.Now().Add(200 * time.Millisecond); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
		if edited, known := platform.AXWindowEdited(t.app.PID, t.win.ID); !known || edited {
			break
		}
	}
	return "", false
}

// setSingleLineByEdit replaces the value of a native macOS single-line non-password text
// field through the editing pipeline so SwiftUI and Cocoa bindings receive the change.
// When committed is false and err is nil, the caller may fall back to a direct AXValue write.
func setSingleLineByEdit(t target, n *platform.Node, value string) (committed bool, err error) {
	if !platform.NeedsSingleLineEditCommit || !isSingleLineNativeField(n) || strings.Contains(value, "\n") || platform.Quiet(t.app.PID) {
		return false, nil
	}
	restoreWin, ok := routeToWindowForEdit(t)
	if !ok {
		return false, nil
	}
	defer restoreWin()

	platform.KeyWindow(t.app.PID, t.win.ID)
	t.field = n
	f := axField{t, n}
	if !f.holdsKeys() {
		if err := focusElement(t, n); err != nil {
			return false, nil
		}
		time.Sleep(40 * time.Millisecond)
	}
	where, ferr := f.focus()
	if ferr != nil || where != intoField {
		return false, nil
	}

	was, hasWas := readField(t, n)
	selLen, selected := platform.AXSelectWholeText(t.app.PID, t.win.ID, n.ID)
	if !selected && (!hasWas || was != "") {
		// Fall back to Command+A when the field does not accept AXSelectedTextRange.
		if ks, ok := platform.Keymap()["a"]; ok {
			to, kerr := t.keyRoute(ks.Code, false)
			if kerr != nil {
				return false, kerr
			}
			pressCombo(to, KeyCombo{Code: ks.Code, Flags: platform.ShortcutFlag})
			time.Sleep(40 * time.Millisecond)
			selLen = len(was)
			selected = true
		} else {
			return false, nil
		}
	}

	if value == "" {
		if selLen > 0 {
			to, kerr := t.keyRoute(platform.KeyDelete, false)
			if kerr != nil {
				return false, kerr
			}
			pressCombo(to, KeyCombo{Code: platform.KeyDelete})
			time.Sleep(30 * time.Millisecond)
		}
	} else {
		if kerr := typeStrings(t, value); kerr != nil {
			return false, kerr
		}
		time.Sleep(40 * time.Millisecond)
	}

	// Verify the field accepted the edit before ending editing.
	accepted := false
	for deadline := time.Now().Add(400 * time.Millisecond); ; time.Sleep(30 * time.Millisecond) {
		if now, ok := readField(t, n); ok && tookValue(*n, now, value) {
			accepted = true
			break
		}
		if time.Now().After(deadline) {
			break
		}
	}
	if !accepted {
		return false, nil
	}

	// End editing cleanly without pressing Return (which could activate a default button).
	// AppKit ignores AXFocused=false while a field editor is active; Tab commits the edit
	// and invokes controlTextDidEndEditing / Cocoa bindings without activating default buttons.
	if !platform.AXUnfocus(t.app.PID, t.win.ID, n.ID) {
		if now, err := platform.AXInfo(t.app.PID, t.win.ID, n.ID); err == nil && now.Focused {
			if to, kerr := t.keyRoute(platform.KeyTab, false); kerr == nil {
				pressCombo(to, KeyCombo{Code: platform.KeyTab})
				time.Sleep(40 * time.Millisecond)
			}
		}
	}
	time.Sleep(30 * time.Millisecond)
	return true, nil
}
