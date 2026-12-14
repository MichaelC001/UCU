package platform

import (
	"fmt"
	"strings"
	"time"
	"unsafe"
)

// selection is the text before, in and after the element's selection or caret, from its
// text pattern; ok is false when the element has none.
func selection(el *comObject) (before, selected, after string, ok bool) {
	p := pattern(el, patText)
	if p == nil {
		return
	}
	defer p.release()
	var arr *comObject
	if failed(p.call(5, uintptr(unsafe.Pointer(&arr)))) || arr == nil { // GetSelection
		return
	}
	defer arr.release()
	var n int32
	arr.call(3, uintptr(unsafe.Pointer(&n)))
	if n < 1 {
		return
	}
	var sel *comObject
	if failed(arr.call(4, 0, uintptr(unsafe.Pointer(&sel)))) || sel == nil {
		return
	}
	defer sel.release()
	var doc *comObject
	if failed(p.call(7, uintptr(unsafe.Pointer(&doc)))) || doc == nil { // get_DocumentRange
		return
	}
	defer doc.release()
	// Chrome gives the caret of the page, also when it is in another field.
	var off, past int32
	if failed(sel.call(5, rangeStart, uintptr(unsafe.Pointer(doc)), rangeStart, uintptr(unsafe.Pointer(&off)))) { // CompareEndpoints
		off = 0
	}
	if failed(sel.call(5, rangeEnd, uintptr(unsafe.Pointer(doc)), rangeEnd, uintptr(unsafe.Pointer(&past)))) {
		past = 0
	}
	// head: document start .. selection start; tail: selection end .. document end.
	head, tail := clone(doc), clone(doc)
	if head == nil || tail == nil {
		head.release()
		tail.release()
		return
	}
	defer head.release()
	defer tail.release()
	head.call(15, rangeEnd, uintptr(unsafe.Pointer(sel)), rangeStart) // MoveEndpointByRange
	tail.call(15, rangeStart, uintptr(unsafe.Pointer(sel)), rangeEnd)
	before, selected, after = rangeText(head), rangeText(sel), rangeText(tail)
	// All of a field selected, or the caret after its last character, ends past the field by
	// that count too: text for what was selected went in behind it (Chrome 154, 2026-12-13).
	if (off < 0 || past > 0) && plainField(before+selected+after) != plainField(rangeText(doc)) {
		return "", "", "", false
	}
	return before, selected, after, true
}

// The ends of a text range.
const rangeStart, rangeEnd = 0, 1

func rangeText(r *comObject) string {
	var b unsafe.Pointer
	if failed(r.call(12, ^uintptr(0), uintptr(unsafe.Pointer(&b)))) { // GetText(-1)
		return ""
	}
	defer freeBSTR(uintptr(b))
	return bstrString(b)
}

// caretAfter puts the caret of an element whose value is now head+tail between the two.
// Written, the value left it at the end in Chromium: of two lines typed in the middle of a
// text, the second went after all of it, ten times of ten (2026-12-12). The element's text
// shows the new value a moment after it was written.
func caretAfter(el *comObject, head, tail string) error {
	for deadline := time.Now().Add(600 * time.Millisecond); ; time.Sleep(30 * time.Millisecond) {
		before, _, after, ok := selection(el)
		if !ok {
			return errNoPattern
		}
		all, want := asTyped(before+after), asTyped(head)
		if rest, shown := strings.CutPrefix(all, want); shown && strings.TrimRight(rest, "\n") == strings.TrimRight(asTyped(tail), "\n") {
			if asTyped(before) == want {
				return nil
			}
			moveCaret(el, want)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("it stands after %d characters instead of %d", len([]rune(asTyped(before))), len([]rune(want)))
		}
	}
}

// asTyped is text of a text pattern with its breaks as \n and without what is only drawn.
func asTyped(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), placeholder, "")
}

// moveCaret puts an element's caret where head is all its text before it.
func moveCaret(el *comObject, head string) {
	p := pattern(el, patText)
	if p == nil {
		return
	}
	defer p.release()
	var doc *comObject
	if failed(p.call(7, uintptr(unsafe.Pointer(&doc)))) || doc == nil { // get_DocumentRange
		return
	}
	defer doc.release()
	at := clone(doc)
	defer at.release()
	if at == nil {
		return
	}
	at.call(15, rangeStart, uintptr(unsafe.Pointer(doc)), rangeEnd)
	for range 4 { // what counts as one character to a range is the app's affair: a break, an emoji
		before := clone(doc)
		if before == nil {
			return
		}
		before.call(15, rangeEnd, uintptr(unsafe.Pointer(at)), rangeStart)
		off := len([]rune(head)) - len([]rune(asTyped(rangeText(before))))
		before.release()
		if off == 0 {
			at.call(16) // Select
			return
		}
		const character = 0
		var moved int32
		at.call(13, character, uintptr(int32(off)), uintptr(unsafe.Pointer(&moved)))
	}
}

func clone(r *comObject) *comObject {
	var out *comObject
	if failed(r.call(3, uintptr(unsafe.Pointer(&out)))) {
		return nil
	}
	return out
}
