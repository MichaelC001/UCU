package engine

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"

	"ucu/internal/platform"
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
func focusElement(t target, n *platform.Node) error {
	if n == nil {
		return errors.New("no element to focus")
	}
	if err := platform.AXFocus(t.app.PID, t.win.ID, n.ID); err == nil {
		if fresh, err := platform.AXInfo(t.app.PID, t.win.ID, n.ID); err == nil && fresh.Focused {
			return nil
		}
	}
	return platform.Click(t.input(), n.X+n.W/2, n.Y+n.H/2, 0, 1, n.Web, false)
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
	var node *platform.Node
	if named {
		if node, err = elementFor(t, a.Element, a.Target, ""); err != nil {
			return errorResult("%v", err)
		}
	}
	if err := yieldToUser(t.app.PID, t.app.Name); err != nil {
		return errorResult("%v", err)
	}
	if !named {
		if err := aimKeys(t, a.appArgs); err != nil {
			return errorResult("%v", err)
		}
		if node, err = focusedElement(t, a.Foreground); err != nil {
			return errorResult("%v", err)
		}
	}
	if err := e.confirmPayment(session, t, node); err != nil {
		return errorResult("%v", err)
	}
	opt := a.optsFor(session, true)
	e.begin(t, 0, 0, false, &opt)
	if node != nil && node.W > 0 {
		e.moveCursor(session, node.X+node.W/2, node.Y+node.H/2, t.win.ID)
	}
	// Text on one line is told by the field it went into: a Return may send the form, and
	// the field with it.
	var blank []byte
	watched := node != nil && node.TextInput && !strings.Contains(a.Text, "\n")
	rest := func() {
		if watched && secret(node) {
			blank = restingField(t, node)
		}
	}
	if a.Foreground {
		var points [][2]float64
		if node != nil && node.W > 0 {
			points = [][2]float64{{node.X + node.W/2, node.Y + node.H/2}}
		}
		var typeErr error
		err = e.inForeground(t, points, func() {
			for _, p := range points {
				platform.HIDClick(p[0], p[1], 0, 1)
				time.Sleep(80 * time.Millisecond)
			}
			if _, typeErr = (axField{t, node}).focus(); typeErr == nil {
				rest()
				typeErr = typeForeground(t, a.Text)
			}
		})
		if err == nil {
			err = typeErr
		}
		if err != nil {
			e.cursorFail(session)
			return errorResult("typing failed: %v", err)
		}
		settle()
		if watched {
			opt.judge(t, node, named, blank)
		}
		return e.state(t, fmt.Sprintf("Typed %d characters into %s via %s.", len([]rune(a.Text)), describeTarget(node, t), foregroundMethod), opt)
	}
	if named {
		if err := focusElement(t, node); err != nil {
			e.cursorFail(session)
			return errorResult("could not focus %s: %v", describeTarget(node, t), err)
		}
		time.Sleep(80 * time.Millisecond)
	}
	rest()
	method, err := insertText(t, node, a.Text)
	if err != nil {
		e.cursorFail(session)
		return errorResult("typing failed: %v", err)
	}
	settle()
	if watched {
		opt.judge(t, node, named, blank)
	}

	note := fmt.Sprintf("Typed %d characters into %s via %s.", len([]rune(a.Text)), describeTarget(node, t), method)
	if node != nil && !node.Web && !secret(node) && !strings.Contains(a.Text, "\n") {
		if fresh, err := platform.AXInfo(t.app.PID, t.win.ID, node.ID); err == nil {
			if v, ok := fresh.Value.(string); ok && !strings.Contains(v, a.Text) {
				note += " Warning: the field's value does not contain the typed text; check the screenshot."
			}
		}
	}
	return e.state(t, note, opt)
}

func describeTarget(n *platform.Node, t target) string {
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
// field is the exception (writeSecret). "\n" presses Return. Keys, Return among them, go
// wherever the focus is, so none is sent before the field has it (axField.ready).
func insertText(t target, n *platform.Node, text string) (string, error) {
	pid, wid := t.app.PID, t.win.ID
	if n == nil && platform.Quiet(pid) && platform.InputMethodEnabled() {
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
	f := axField{t, n}
	if !platform.InputMethodEnabled() || n == nil || !n.TextInput {
		if err := f.ready(); err != nil {
			return "", fmt.Errorf("%w; nothing was typed", err)
		}
		typeRunes(pid, text, platform.Keymap())
		if platform.InputMethodEnabled() {
			return "key events (an input method is enabled and may compose them; pass a text field as element)", nil
		}
		return "key events", nil
	}
	if secret(n) {
		return writeSecret(f, n.Web, text)
	}
	method := "accessibility value"
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			if err := f.ready(); err != nil {
				return "", fmt.Errorf("%w; Return was not pressed after line %d, and nothing after it was typed", err, i)
			}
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
				if after, err := platform.AXSnapshot(pid, wid, maxNodes, 0, 0); err == nil && before.treeChanged(after) {
					method = "accessibility value (the field passed it on to the page; the screenshot shows the result)"
					continue
				}
			}
		}
		if err := f.ready(); err != nil {
			return "", fmt.Errorf("%w; the text was not typed", err)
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

// typeStrings sends text as key events that carry whole strings instead of key codes,
// up to 20 UTF-16 units each (what one event holds), never splitting a character.
func typeStrings(pid int, text string) {
	var chunk []rune
	units := 0
	flush := func() {
		if len(chunk) > 0 {
			platform.UnicodeEvent(pid, string(chunk))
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
	snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0)
	if err != nil {
		return nil
	}
	return &probe{nodes: listingOf(snap.Nodes)}
}

func valueContains(t target, n *platform.Node, s string) bool {
	// Chromium updates its accessibility tree asynchronously after a write.
	for deadline := time.Now().Add(600 * time.Millisecond); ; time.Sleep(60 * time.Millisecond) {
		if fresh, err := platform.AXInfo(t.app.PID, t.win.ID, n.ID); err == nil {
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
				platform.UnicodeEvent(pid, string(r))
			}
		}
		time.Sleep(8 * time.Millisecond)
	}
}

func pressCombo(pid int, k KeyCombo) {
	platform.KeyEvent(pid, k.Code, k.Flags, true)
	time.Sleep(12 * time.Millisecond)
	platform.KeyEvent(pid, k.Code, k.Flags, false)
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
	keymap := platform.Keymap()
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
	if err := aimKeys(t, a.appArgs); err != nil {
		return errorResult("%v", err)
	}
	focused := platform.AXFocused(t.app.PID, t.win.ID)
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
				platform.HIDCombo(k.Code, k.Flags)
				time.Sleep(30 * time.Millisecond)
			}
		}); err != nil {
			e.cursorFail(session)
			return errorResult("%v", err)
		}
	} else if id := foreignCancel(t, combos); id != 0 {
		if err := platform.AXPerform(t.app.PID, t.win.ID, id, "AXPress"); err != nil {
			e.cursorFail(session)
			return errorResult("%v", err)
		}
		settleDirect(&opt)
		return e.state(t, fmt.Sprintf("Pressed %s: this panel takes no keys from the background, so its Cancel button was pressed.", a.Key), opt)
	} else {
		keyForKeys(t)
		for _, k := range combos {
			if k.Flags&flagCommand != 0 { // a menu command: carried out in the app's key window only
				platform.KeyWindow(t.app.PID, t.win.ID)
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
	return platform.AXForeignCancel(t.app.PID, t.win.ID)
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
	if err == nil && secret(n) {
		err = fmt.Errorf("a password field accepts a value written directly and may stay empty, so nothing was written; use type_text")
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
	if err := platform.AXSetValue(t.app.PID, t.win.ID, n.ID, a.Value); err != nil {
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
