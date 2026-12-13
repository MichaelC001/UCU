package engine

import (
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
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
	err := platform.AXFocus(t.app.PID, t.win.ID, n.ID)
	if err == nil {
		fresh, infoErr := platform.AXInfo(t.app.PID, t.win.ID, n.ID)
		if infoErr == nil && fresh.Focused {
			return nil
		}
		err = infoErr
		if err == nil {
			err = errors.New("it reads as unfocused")
		}
	}
	if tracing {
		log.Printf("focus on element %d did not take (%v); clicking its middle", n.ID, err)
	}
	return platform.Click(t.input(), n.X+n.W/2, n.Y+n.H/2, 0, 1, n.Web, false)
}

// plainLines has text break its lines at \n alone: \r\n reads back from a field as \n, so
// text with it looked unwritten and was written again, three times (2026-12-12).
func plainLines(text string) string { return strings.ReplaceAll(text, "\r\n", "\n") }

// lineSeparator is what a \n is typed as in the chat apps of QuietApps, where Return sends
// the message: a character, so nothing it needs (Shift held, for one) can go missing and
// send half a message. WeChat 4.2.1 on Windows breaks the line at it, and the phone that
// gets the message shows two lines and no odd character (2026-12-12).
const lineSeparator = "\u2028"

func (e *Engine) typeText(session string, a typeArgs) Result {
	a.Text = plainLines(a.Text)
	if a.Text == "" {
		return errorResult("text is empty")
	}
	a.Target = strings.TrimSpace(a.Target) // a blank label names no element
	t, err := resolveTarget(a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	unsent := ""
	if platform.Quiet(t.app.PID) && strings.Contains(a.Text, "\n") {
		if a.Text = strings.TrimRight(a.Text, "\n"); a.Text == "" {
			return errorResult("\\n only breaks a line in %s; press_key Return sends the message", t.app.Name)
		}
		a.Text = strings.ReplaceAll(a.Text, "\n", lineSeparator)
		unsent = " \\n only breaks a line here, and one at the end is left out: the message is not sent until you press_key Return."
	}
	named := a.Element != 0 || a.Target != ""
	var node *platform.Node
	if named {
		if node, err = elementFor(t, a.Element, a.Target, ""); err != nil {
			return errorResult("%v", err)
		}
	}
	if err := t.yield(node); err != nil {
		return errorResult("%v", err)
	}
	node = platform.IntoView(t.app.PID, t.win.ID, node)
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
	if !takesValue(node, a.Text) {
		need := focusNeed{what: "Typing here"}
		if node != nil && node.Web {
			need.web = "browser_type"
		}
		beside, err := e.takeFront(t, &a.appArgs, need)
		if err != nil {
			return errorResult("%v", err)
		}
		unsent += beside
	}
	opt := a.optsFor(session, true)
	relayed := relays(node)
	opt.blind = relayed || node == nil
	e.begin(t, 0, 0, false, &opt)
	platform.KeysFor(t.app.PID, t.windowOf(node))
	if node != nil && node.W > 0 {
		e.moveCursor(session, node.X+node.W/2, node.Y+node.H/2, t.win.ID)
	}
	if !a.Foreground && (node == nil || relayed) && indented(a.Text) {
		unsent += " A code editor may have indented these lines itself, on top of the spaces they begin with: check them."
	}
	// Text on one line is told by the field it went into: a Return may send the form, and
	// the field with it.
	var blank []byte
	field := axField{t, node}
	watched := node != nil && node.TextInput && !strings.Contains(a.Text, "\n")
	held := func() string {
		if node == nil || !node.TextInput || relayed || secret(node) {
			return ""
		}
		return plainLines(valueOf(t, node))
	}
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
		was := held()
		err = e.inForeground(t, points, func() error {
			for _, p := range points {
				if node.Focused && field.holdsKeys() {
					break
				}
				platform.HIDClick(p[0], p[1], 0, 1)
				time.Sleep(80 * time.Millisecond)
			}
			if _, err := field.focus(); err != nil {
				return err
			}
			rest()
			return typeForeground(t, a.Text)
		})
		if err != nil {
			e.cursorFail(session)
			return errorResult("typing failed: %v", err)
		}
		settle()
		if relayed || node == nil {
			opt.unread()
		} else if watched {
			opt.judge(t, node, named, blank)
		}
		return e.state(t, fmt.Sprintf("Typed %d characters into %s via %s.", len([]rune(a.Text)), describeTarget(node, t), foregroundMethod)+nothingReplaced(was, held(), a.Text)+unsent, opt)
	}
	if named && !platform.BesideUser(t.win.ID) { // there the text is written without the focus
		if field.holdsKeys() {
			platform.PageTakesKeys(t.win.ID)
		} else if err := focusElement(t, node); err != nil {
			e.cursorFail(session)
			return errorResult("could not focus %s: %v", describeTarget(node, t), err)
		} else {
			time.Sleep(80 * time.Millisecond)
		}
	}
	rest()
	was := held()
	lined := node != nil && node.TextInput && !node.Rich && !relayed && !secret(node) && strings.Contains(a.Text, "\n")
	method, shown, err := insertText(t, node, a.Text)
	if err != nil {
		e.cursorFail(session)
		return errorResult("typing failed: %v", err)
	}
	settle()
	if !shown || node == nil {
		opt.unread()
	} else if watched {
		opt.judge(t, node, named, blank)
		if v := held(); opt.probe.nodes != nil && !opt.probe.lists(node) && v != was && strings.Contains(v, a.Text) {
			opt.verdict = fmt.Sprintf("Result: confirmed, the field reads %q.", clip(v, 120))
			if opt.shot == shotIfUnchanged {
				opt.shot = shotNever
			}
		}
	} else if lined {
		switch lost, apart := breaksLost(t, node, a.Text, strings.Count(was, "\n")); {
		case apart:
			opt.verdict = "Result: not certain: the last line is in the field, but the lines do not stand together as they were typed. Read the field before going on."
		case lost > 0:
			opt.verdict = fmt.Sprintf("Result: not confirmed: the field shows the text without %d of its %d line breaks. Read it before going on; if the field takes several lines, put the cursor where a break is missing and press_key Return.", lost, strings.Count(a.Text, "\n"))
		}
	}

	note := fmt.Sprintf("Typed %d characters into %s via %s.", len([]rune(a.Text)), describeTarget(node, t), method)
	if shown {
		note += nothingReplaced(was, held(), a.Text)
	}
	if node != nil && !node.Web && !secret(node) && !strings.Contains(a.Text, "\n") {
		if fresh, err := platform.AXInfo(t.app.PID, t.win.ID, node.ID); err == nil {
			if v, ok := fresh.Value.(string); ok && !strings.Contains(v, a.Text) {
				note += " Warning: the field's value does not contain the typed text; check the screenshot."
			}
		}
	}
	if node == nil && !platform.Quiet(t.app.PID) {
		note += " The app does not tell which element has the focus, so make sure below that the text went where it should; passing the field as element types into that one."
	}
	return e.state(t, note+unsent, opt)
}

// nothingReplaced says that text went in next to all a field held before, with what it reads now: an
// agent that had selected a file's name to type another got both in one, "confirmed" (VS
// Code, 2026-12-12). Text that takes the place of a selection leaves the field shorter.
func nothingReplaced(was, now, text string) string {
	switch {
	case strings.TrimSpace(was) == "" || len(now) != len(was)+len(text):
		return ""
	case len(now) > 120 || strings.Contains(now, "\n"):
		return " Nothing the field held before was replaced."
	}
	return fmt.Sprintf(" Nothing the field held before was replaced: it now reads %q.", now)
}

// breaksLost is how many line breaks of text did not reach a field that shows its lines, and
// had some breaks before: a Return goes as a key, which an app may drop (Chrome in the
// background, 2026-12-12). A field emptied by one has sent its form. apart is when no break
// is missing and the text is still not there in one piece.
func breaksLost(t target, n *platform.Node, text string, had int) (lost int, apart bool) {
	last := text[strings.LastIndexByte(strings.TrimRight(text, "\n"), '\n')+1:]
	if now, err := platform.AXInfo(t.app.PID, t.win.ID, n.ID); err == nil && now.Rich {
		return 0, false // an editor, which reads without its empty lines, and tells itself only now
	}
	for deadline := time.Now().Add(600 * time.Millisecond); ; time.Sleep(60 * time.Millisecond) {
		v := plainLines(valueOf(t, n))
		if strings.Contains(v, text) || !strings.Contains(v, strings.TrimRight(last, "\n")) {
			return 0, false
		}
		if time.Now().After(deadline) {
			lost = had + strings.Count(text, "\n") - strings.Count(v, "\n")
			return lost, lost <= 0
		}
	}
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
// wherever the focus is, so none is sent before the field has it (axField.ready). shown is
// false when the field showed nothing of what it was sent, which is no sign that the text
// did not arrive.
func insertText(t target, n *platform.Node, text string) (how string, shown bool, err error) {
	pid, wid := t.app.PID, t.win.ID
	if n == nil && platform.Quiet(pid) && platform.InputMethodEnabled() {
		// No accessibility to write through, and key codes would be composed (WeChat in
		// front with Pinyin on took "UCU名单测试abc" as "UCU'abc"): whole strings get past it.
		typeStrings(pid, text)
		return "text key events (an input method is enabled)", true, nil
	}
	f := axField{t, n}
	if platform.TextByKeys() || n == nil || !n.TextInput {
		if err := f.ready(); err != nil {
			return "", false, fmt.Errorf("%w; nothing was typed", err)
		}
		typeRunes(pid, text, platform.Keymap())
		if platform.InputMethodEnabled() {
			return "key events (an input method is enabled and may compose them; pass a text field as element)", true, nil
		}
		return "key events", true, nil
	}
	if secret(n) {
		method, err := writeSecret(f, n.Web, text)
		return method, true, err
	}
	if relays(n) {
		return "text key events", false, typeRelayed(f, text)
	}
	method, shown := "accessibility value", true
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			if err := f.ready(); err != nil {
				return "", false, fmt.Errorf("%w; Return was not pressed after line %d, and nothing after it was typed", err, i)
			}
			f.enter()
		}
		if line == "" {
			continue
		}
		// Native fields take an insertion at the caret; web fields (Chromium ignores
		// that) take a rewrite of the value, which pages receive as an input event.
		// Each is read back, since an accepted write is not proof the text arrived.
		rich := n.Web && (n.Rich || platform.EditorsReadAsFields && n.Role == "AXTextArea" && platform.Chromium(pid))
		was := valueOf(t, n)
		if !rich && !n.Web && f.insert(line) == nil {
			if valueContains(t, n, line) {
				method = "accessibility text insertion"
				continue
			}
			if v := valueOf(t, n); v != was && v != "" {
				method = "accessibility text insertion" + rewritten
				continue
			}
		}
		var before *probe
		if n.Web && !rich {
			before = elementsNow(t)
		}
		if !rich && f.splice(line) == nil {
			if valueContains(t, n, line) {
				continue
			}
			if v := valueOf(t, n); v != was && v != "" {
				method = "accessibility value" + rewritten
				continue
			}
			// A field may pass the text on to its page and empty itself (Monaco in Cursor,
			// before relays told of it): typing it again would write it twice.
			if before != nil {
				if after, err := platform.AXSnapshot(pid, wid, maxNodes, 0, 0); err == nil && before.treeChanged(after) {
					method = "accessibility value (the field passed it on to the page; the screenshot shows the result)"
					continue
				}
			}
		}
		if err := f.ready(); err != nil {
			return "", false, fmt.Errorf("%w; the text was not typed", err)
		}
		f.keys(line)
		method = "text key events"
		if valueContains(t, n, line) {
			continue
		}
		switch valueOf(t, n) {
		case "": // a field that shows nothing may hold it all the same
			shown = false
		case was:
			return "", false, fmt.Errorf("this field did not take the text in the background; retry with foreground=true (it pastes the text)")
		default:
			method += rewritten
		}
	}
	return method, shown, nil
}

// indented reports whether a line after the first begins with a space or a tab.
func indented(text string) bool {
	return strings.Contains(text, "\n ") || strings.Contains(text, "\n\t")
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

// rewritten: a field that writes what it gets its own way (a phone number with spaces, a
// length limit) has taken the text; written again, it would be there twice.
const rewritten = " (the field changed the text; check its value)"

func valueOf(t target, n *platform.Node) string {
	fresh, err := fieldNow(t, n)
	if err != nil {
		return ""
	}
	v, _ := fresh.Value.(string)
	return v
}

// fieldNow reads a field again. Finder makes the one a file's name is edited in anew when
// it is written to, in the same place and with the focus (macOS 27.2, 2026-12-13).
func fieldNow(t target, n *platform.Node) (*platform.Node, error) {
	now, err := platform.AXInfo(t.app.PID, t.win.ID, n.ID)
	if err == nil || secret(n) {
		return now, err
	}
	at := platform.AXFocused(t.app.PID, t.win.ID)
	if at == nil || at.Role != n.Role || secret(at) || math.Abs(at.X-n.X) > 2 || math.Abs(at.Y-n.Y) > 2 {
		return nil, err
	}
	return at, nil
}

func valueContains(t target, n *platform.Node, s string) bool {
	// Chromium updates its accessibility tree asynchronously after a write.
	for deadline := time.Now().Add(600 * time.Millisecond); ; time.Sleep(60 * time.Millisecond) {
		if fresh, err := fieldNow(t, n); err == nil {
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
			pressCombo(pid, KeyCombo{Code: platform.KeyReturn})
		case '\t':
			pressCombo(pid, KeyCombo{Code: platform.KeyTab})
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
	if err := t.yield(nil); err != nil {
		return errorResult("%v", err)
	}
	if err := aimKeys(t, a.appArgs); err != nil {
		return errorResult("%v", err)
	}
	focused := platform.AXFocused(t.app.PID, t.win.ID)
	if focused != nil {
		// Return or Space on a focused button presses it.
		for _, k := range combos {
			if (k.Code == platform.KeyReturn || k.Code == platform.KeyKeypadEnter || k.Code == platform.KeySpace) && strings.Contains(focused.Role, "Button") {
				if err := e.confirmRisky(session, t, "press", focused.Label); err != nil {
					return errorResult("%v", err)
				}
				break
			}
		}
	}
	in := focused
	if in == nil && platform.Chromium(t.app.PID) { // Return may still send the page's form
		in = pageOf(t)
	}
	if err := e.confirmPayment(session, t, in); err != nil {
		return errorResult("%v", err)
	}
	beside, err := e.takeFront(t, &a.appArgs, focusNeed{what: "A key here"})
	if err != nil {
		return errorResult("%v", err)
	}
	opt := a.optsFor(session, true)
	e.begin(t, 0, 0, false, &opt)
	if n := focused; n != nil && n.W > 0 {
		e.moveCursor(session, n.X+n.W/2, n.Y+n.H/2, t.win.ID)
	}
	if a.Foreground {
		if err := e.inForeground(t, nil, func() error {
			for i, k := range combos {
				if err := t.keysHere(); err != nil {
					return fmt.Errorf("%w; %d of the %d keys were pressed, the rest was not", err, i, len(combos))
				}
				platform.HIDCombo(k.Code, k.Flags)
				time.Sleep(30 * time.Millisecond)
			}
			return nil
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
			if k.Flags&platform.FlagCommand != 0 { // a menu command: carried out in the app's key window only
				platform.KeyWindow(t.app.PID, t.win.ID)
				break
			}
		}
		for i, k := range combos {
			if i > 0 { // the one before may have closed the window, or opened a dialog over it
				if err := platform.InputReaches(t.win.ID); err != nil {
					beside += fmt.Sprintf(" Only the first %d of the %d keys: %v.", i, len(combos), err)
					break
				}
			}
			pressCombo(t.app.PID, k)
			time.Sleep(30 * time.Millisecond)
		}
	}
	settle()
	if slices.ContainsFunc(combos, func(k KeyCombo) bool {
		return k.Flags&platform.FlagCommand != 0 || k.Code == platform.KeyReturn || k.Code == platform.KeyKeypadEnter || k.Code == platform.KeyEscape
	}) {
		opt.retry = commandTakes
	}
	return e.state(t, fmt.Sprintf("Pressed %s.%s", a.Key, beside), opt)
}

// pageOf is the web page a window shows, or nil.
func pageOf(t target) *platform.Node {
	snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0)
	if err != nil {
		return nil
	}
	for i := range snap.Nodes {
		if snap.Nodes[i].Role == "AXWebArea" {
			return &snap.Nodes[i]
		}
	}
	return nil
}

// foreignCancel is, for Escape alone in a panel another process draws in the window
// (System Settings' open panel, which takes no keys from the background), the panel's
// Cancel button; else 0.
func foreignCancel(t target, combos []KeyCombo) int {
	if len(combos) != 1 || combos[0].Code != platform.KeyEscape || combos[0].Flags != 0 {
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
	if err := t.yield(n); err != nil {
		return errorResult("%v", err)
	}
	if err := e.confirmPayment(session, t, n); err != nil {
		return errorResult("%v", err)
	}
	if pick, ok := (pickKeys{t}).pick(n, a.Value); ok {
		return e.setByKeys(session, t, n, a, pick)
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
	switch {
	case n.Web && !n.TextInput:
		if now := shownValue(t, n); now != strings.TrimSpace(a.Value) && now == asShown(n.Value) {
			note = fmt.Sprintf("%s did not take the written value. %s", describe(n, t, 0, 0), byHand(n))
		}
	case n.TextInput:
		note += " A direct value write may be ignored by " + platform.TypedInto + "; use type_text if the app does not react."
	}
	return e.state(t, note, opt)
}
