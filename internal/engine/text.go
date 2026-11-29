package engine

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"

	"ucu/internal/macos"
)

type typeArgs struct {
	appArgs
	Element flexInt `json:"element"`
	Target  string  `json:"target"` // the field's label, instead of an id
	Text    string  `json:"text"`
}

// focusElement gives an element keyboard focus inside its app without activating it.
// Accessibility focus comes first (no events at all); a pointer event routed to the
// window is the fallback, e.g. for web inputs that ignore accessibility focus while their
// app is inactive. Not deliverClick: it answers a native text field with the same
// accessibility focus that was just refused.
func focusElement(t target, n *macos.Node) error {
	if n == nil {
		return errors.New("no element to focus")
	}
	if err := macos.AXFocus(t.app.PID, t.win.ID, n.ID); err == nil {
		if fresh, err := macos.AXInfo(t.app.PID, t.win.ID, n.ID); err == nil && fresh.Focused {
			return nil
		}
	}
	return macos.Click(t.input(), n.X+n.W/2, n.Y+n.H/2, 0, 1, n.Web)
}

func (e *Engine) typeText(session string, a typeArgs) Result {
	if a.Text == "" {
		return errorResult("text is empty")
	}
	a.Target = strings.TrimSpace(a.Target) // a blank label names no element
	t, err := resolveTarget(a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	named := a.Element != 0 || a.Target != ""
	var node *macos.Node
	if named {
		if node, err = elementFor(t, a.Element, a.Target, ""); err != nil {
			return errorResult("%v", err)
		}
	} else {
		node = macos.AXFocused(t.app.PID, t.win.ID)
	}
	if err := yieldToUser(t.app.PID, t.app.Name); err != nil {
		return errorResult("%v", err)
	}
	if err := e.confirmPayment(session, t, node); err != nil {
		return errorResult("%v", err)
	}
	opt := a.optsFor(session, true)
	e.begin(t, 0, 0, false, &opt)
	if node != nil && node.W > 0 {
		e.moveCursor(session, node.X+node.W/2, node.Y+node.H/2, t.win.ID)
	}
	if a.Foreground {
		var points [][2]float64
		if node != nil && node.W > 0 {
			points = [][2]float64{{node.X + node.W/2, node.Y + node.H/2}}
		}
		var typeErr error
		err = e.inForeground(t, points, func() {
			for _, p := range points {
				macos.HIDClick(p[0], p[1], 0, 1)
				time.Sleep(80 * time.Millisecond)
			}
			typeErr = typeForeground(t, a.Text)
		})
		if err == nil {
			err = typeErr
		}
		if err != nil {
			e.cursorFail(session)
			return errorResult("typing failed: %v", err)
		}
		settle()
		return e.state(t, fmt.Sprintf("Typed %d characters into %s via %s.", len([]rune(a.Text)), describeTarget(node, t), foregroundMethod), opt)
	}
	if named {
		if err := focusElement(t, node); err != nil {
			e.cursorFail(session)
			return errorResult("could not focus %s: %v", describeTarget(node, t), err)
		}
		time.Sleep(80 * time.Millisecond)
	}
	method, err := insertText(t, node, a.Text)
	if err != nil {
		e.cursorFail(session)
		return errorResult("typing failed: %v", err)
	}
	settle()

	note := fmt.Sprintf("Typed %d characters into %s via %s.", len([]rune(a.Text)), describeTarget(node, t), method)
	if node != nil && !node.Web && node.Sub != "AXSecureTextField" && !strings.Contains(a.Text, "\n") {
		if fresh, err := macos.AXInfo(t.app.PID, t.win.ID, node.ID); err == nil {
			if v, ok := fresh.Value.(string); ok && !strings.Contains(v, a.Text) {
				note += " Warning: the field's value does not contain the typed text; check the screenshot."
			}
		}
	}
	return e.state(t, note, opt)
}

func describeTarget(n *macos.Node, t target) string {
	if n == nil {
		return "the focused element of " + t.app.Name
	}
	return describe(n, t, 0, 0)
}

// insertText types with real key events unless an input method is enabled: it would
// compose the letters (Pinyin turns "hello" into candidates) and its candidate window
// would compete with the user's own typing. Then the text is written through
// accessibility: inserted at the caret for native fields, spliced into the value for
// web fields (Chromium reports that as an input event). A field that takes neither, as
// rich-text editors do, gets the text as whole strings in key events, which is not a
// key an input method composes; it is read back, since that is not certain. A password
// field is the exception (writeSecret). "\n" presses Return.
func insertText(t target, n *macos.Node, text string) (string, error) {
	pid, wid := t.app.PID, t.win.ID
	if n == nil && macos.Quiet(pid) && macos.InputMethodEnabled() {
		// No accessibility to write through, and key codes would be composed (WeChat in
		// front with Pinyin on took "UCU名单测试abc" as "UCU'abc"): whole strings get past it.
		for i, line := range strings.Split(text, "\n") {
			if i > 0 {
				pressCombo(pid, KeyCombo{Code: 36})
				time.Sleep(60 * time.Millisecond)
			}
			typeStrings(pid, line)
		}
		return "text key events (an input method is enabled)", nil
	}
	if !macos.InputMethodEnabled() || n == nil || !n.TextInput {
		typeRunes(pid, text, macos.Keymap())
		if macos.InputMethodEnabled() {
			return "key events (an input method is enabled and may compose them; pass a text field as element)", nil
		}
		return "key events", nil
	}
	f := axField{t, n}
	if n.Sub == "AXSecureTextField" {
		return writeSecret(f, n.Web, text), nil
	}
	method := "accessibility value"
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			f.enter()
		}
		if line == "" {
			continue
		}
		// Native fields take an insertion at the caret; web fields (Chromium ignores
		// that) take a rewrite of the value, which pages receive as an input event.
		// Each is read back, since an accepted write is not proof the text arrived.
		rich := n.Web && n.Rich
		if !rich && !n.Web && f.insert(line) == nil && valueContains(t, n, line) {
			method = "accessibility text insertion"
			continue
		}
		var before *probe
		if n.Web && !rich {
			before = elementsNow(t)
		}
		if !rich && f.splice(line) == nil {
			if valueContains(t, n, line) {
				continue
			}
			// A code editor's hidden input (Monaco, in Cursor) passes the text on to the
			// editor and empties itself: typing it again would write it twice.
			if before != nil {
				if after, err := macos.AXSnapshot(pid, wid, maxNodes, 0, 0); err == nil && before.treeChanged(after) {
					method = "accessibility value (the field passed it on to the page; the screenshot shows the result)"
					continue
				}
			}
		}
		f.keys(line)
		if valueContains(t, n, line) {
			method = "text key events"
			continue
		}
		return "", fmt.Errorf("this field did not take the text in the background (an input method is enabled, and it may have composed the key events); retry with foreground=true (it pastes the text)")
	}
	return method, nil
}

// writeSecret writes into a password field, which shows no value: nothing written to it
// can be read back, and retrying typed the password two or three times. Each line is
// written once, by the first way the field accepts.
func writeSecret(f textField, web bool, text string) string {
	method := "accessibility value"
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			f.enter()
		}
		switch {
		case line == "":
		case !web && f.insert(line) == nil:
			method = "accessibility text insertion"
		case f.splice(line) == nil:
			method = "accessibility value"
		default:
			f.keys(line)
			method = "text key events"
		}
	}
	return method + " (a password field shows no value, so it was written once and not read back)"
}

// textField is a text field as insertText writes into it; axField is the real one.
type textField interface {
	insert(line string) error // at the caret
	splice(line string) error // into the value
	keys(line string)         // as whole strings in key events
	enter()                   // Return
}

type axField struct {
	t target
	n *macos.Node
}

func (f axField) insert(line string) error {
	return macos.AXInsertText(f.t.app.PID, f.t.win.ID, f.n.ID, line)
}

func (f axField) splice(line string) error {
	return macos.AXSpliceValue(f.t.app.PID, f.t.win.ID, f.n.ID, line)
}

func (f axField) keys(line string) { typeStrings(f.t.app.PID, line) }

func (f axField) enter() {
	pressCombo(f.t.app.PID, KeyCombo{Code: 36})
	time.Sleep(60 * time.Millisecond)
}

// typeStrings sends text as key events that carry whole strings instead of key codes,
// up to 20 UTF-16 units each (what one event holds), never splitting a character.
func typeStrings(pid int, text string) {
	var chunk []rune
	units := 0
	flush := func() {
		if len(chunk) > 0 {
			macos.UnicodeEvent(pid, string(chunk))
			time.Sleep(8 * time.Millisecond)
			chunk, units = chunk[:0], 0
		}
	}
	for _, r := range text {
		n := utf16.RuneLen(r)
		if units+n > 20 {
			flush()
		}
		chunk = append(chunk, r)
		units += n
	}
	flush()
}

// elementsNow is the window's elements as they are, to tell later whether any changed.
func elementsNow(t target) *probe {
	snap, err := macos.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0)
	if err != nil {
		return nil
	}
	return &probe{nodes: listingOf(snap.Nodes)}
}

func valueContains(t target, n *macos.Node, s string) bool {
	// Chromium updates its accessibility tree asynchronously after a write.
	for deadline := time.Now().Add(600 * time.Millisecond); ; time.Sleep(60 * time.Millisecond) {
		if fresh, err := macos.AXInfo(t.app.PID, t.win.ID, n.ID); err == nil {
			if v, ok := fresh.Value.(string); ok && strings.Contains(v, s) {
				return true
			}
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// typeRunes sends each character as the key that produces it on the current layout,
// so web pages and SwiftUI bindings see real key events; other characters go as Unicode.
func typeRunes(pid int, text string, keymap map[string]KeyStroke) {
	for _, r := range text {
		switch r {
		case '\n':
			pressCombo(pid, KeyCombo{Code: 36})
		case '\t':
			pressCombo(pid, KeyCombo{Code: 48})
		default:
			if ks, ok := keymap[string(r)]; ok {
				pressCombo(pid, KeyCombo{Code: ks.Code, Flags: ks.Flags})
			} else {
				macos.UnicodeEvent(pid, string(r))
			}
		}
		time.Sleep(8 * time.Millisecond)
	}
}

func pressCombo(pid int, k KeyCombo) {
	macos.KeyEvent(pid, k.Code, k.Flags, true)
	time.Sleep(12 * time.Millisecond)
	macos.KeyEvent(pid, k.Code, k.Flags, false)
}

type keyArgs struct {
	appArgs
	Key string `json:"key"`
}

func (e *Engine) pressKey(session string, a keyArgs) Result {
	t, err := resolveTarget(a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	keymap := macos.Keymap()
	var combos []KeyCombo
	for _, spec := range strings.Fields(a.Key) {
		k, err := ParseKey(spec, keymap)
		if err != nil {
			return errorResult("%v", err)
		}
		combos = append(combos, k)
	}
	if len(combos) == 0 {
		return errorResult("key is empty")
	}
	if err := yieldToUser(t.app.PID, t.app.Name); err != nil {
		return errorResult("%v", err)
	}
	focused := macos.AXFocused(t.app.PID, t.win.ID)
	if focused != nil {
		// Return or Space on a focused button presses it.
		for _, k := range combos {
			if (k.Code == 36 || k.Code == 76 || k.Code == 49) && strings.Contains(focused.Role, "Button") {
				if err := e.confirmRisky(session, t, "press", focused.Label); err != nil {
					return errorResult("%v", err)
				}
				break
			}
		}
		if err := e.confirmPayment(session, t, focused); err != nil {
			return errorResult("%v", err)
		}
	}
	opt := a.optsFor(session, true)
	e.begin(t, 0, 0, false, &opt)
	if n := focused; n != nil && n.W > 0 {
		e.moveCursor(session, n.X+n.W/2, n.Y+n.H/2, t.win.ID)
	}
	if a.Foreground {
		if err := e.inForeground(t, nil, func() {
			for _, k := range combos {
				macos.HIDCombo(k.Code, k.Flags)
				time.Sleep(30 * time.Millisecond)
			}
		}); err != nil {
			e.cursorFail(session)
			return errorResult("%v", err)
		}
	} else if id := foreignCancel(t, combos); id != 0 {
		if err := macos.AXPerform(t.app.PID, t.win.ID, id, "AXPress"); err != nil {
			e.cursorFail(session)
			return errorResult("%v", err)
		}
		settleDirect(&opt)
		return e.state(t, fmt.Sprintf("Pressed %s: this panel takes no keys from the background, so its Cancel button was pressed.", a.Key), opt)
	} else {
		for _, k := range combos {
			if k.Flags&flagCommand != 0 { // a menu command: carried out in the app's key window only
				macos.KeyWindow(t.app.PID, t.win.ID)
				break
			}
		}
		for _, k := range combos {
			pressCombo(t.app.PID, k)
			time.Sleep(30 * time.Millisecond)
		}
	}
	settle()
	return e.state(t, fmt.Sprintf("Pressed %s.", a.Key), opt)
}

// foreignCancel is, for Escape alone in a panel another process draws in the window
// (System Settings' open panel, which takes no keys from the background), the panel's
// Cancel button; else 0.
func foreignCancel(t target, combos []KeyCombo) int {
	if len(combos) != 1 || combos[0].Code != 53 || combos[0].Flags != 0 {
		return 0
	}
	return macos.AXForeignCancel(t.app.PID, t.win.ID)
}

type setValueArgs struct {
	appArgs
	Element flexInt `json:"element"`
	Target  string  `json:"target"`
	Value   string  `json:"value"`
}

func (e *Engine) setValue(session string, a setValueArgs) Result {
	t, err := resolveTarget(a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	n, err := elementFor(t, a.Element, a.Target, "")
	if err == nil && n == nil {
		err = fmt.Errorf("pass element (an id from get_app_state) or target (its label)")
	}
	if err != nil {
		return errorResult("%v", err)
	}
	if err := yieldToUser(t.app.PID, t.app.Name); err != nil {
		return errorResult("%v", err)
	}
	if err := e.confirmPayment(session, t, n); err != nil {
		return errorResult("%v", err)
	}
	opt := a.optsFor(session, true)
	e.begin(t, 0, 0, false, &opt)
	e.moveCursor(session, n.X+n.W/2, n.Y+n.H/2, t.win.ID)
	if err := macos.AXSetValue(t.app.PID, t.win.ID, n.ID, a.Value); err != nil {
		e.cursorFail(session)
		return errorResult("%v", err)
	}
	settleDirect(&opt)
	note := fmt.Sprintf("Set the value of %s.", describe(n, t, 0, 0))
	if n.Web || n.TextInput {
		note += " Web pages and SwiftUI views may ignore direct value writes; use type_text if the app does not react."
	}
	return e.state(t, note, opt)
}
