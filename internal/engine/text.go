package engine

import (
	"errors"
	"fmt"
	"log"
	"math"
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
	// Not arguments of it, but agents pass them as for click: dropped, they left the text to
	// go wherever the focus was, a password perhaps into the user name.
	X *float64 `json:"x"`
	Y *float64 `json:"y"`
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
	err := t.inputFor(n).AXFocus(n.ID)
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

func (e *Engine) typeText(session string, a typeArgs) (result Result) {
	a.Text = plainLines(a.Text)
	if a.Text == "" {
		return errorResult("text is empty")
	}
	if a.X != nil || a.Y != nil {
		return errorResult("type_text takes no point, so nothing was typed: name the field, or click at the point first and then type without one")
	}
	a.Target = strings.TrimSpace(a.Target) // a blank label names no element
	t, err := e.inputTarget(a.App, a.Window)
	if err != nil {
		return errorResult("%v", err)
	}
	unsent := ""
	if platform.Quiet(t.app.PID) && strings.Contains(a.Text, "\n") {
		if a.Text = strings.TrimRight(a.Text, "\n"); a.Text == "" {
			if e.inProgram() {
				return errorResult("\\n only breaks a line in %s; press(\"Return\") sends the message", t.app.Name)
			}
			return errorResult("\\n only breaks a line in %s; press_key Return sends the message", t.app.Name)
		}
		a.Text = strings.ReplaceAll(a.Text, "\n", lineSeparator)
		unsent = " \\n only breaks a line here, and one at the end is left out: the message is not sent until you press_key Return."
	}
	named := a.Element != 0 || a.Target != ""
	var node *platform.Node
	if named {
		if a.Element != 0 {
			node, err = elementFor(t, a.Element, "", "")
		} else {
			node, err = locateField(t, a.Target)
		}
		if err != nil {
			return errorResult("%v", err)
		}
	}
	if disabled(t, node) {
		return errorResult("%s is disabled, so nothing was typed", describeTarget(node, t))
	}
	if err := t.yield(node); err != nil {
		return errorResult("%v", err)
	}
	node = platform.IntoView(t.app.PID, t.win.ID, node)
	if !named {
		if err := aimKeys(t, a.appArgs); err != nil {
			return errorResult("%v", err)
		}
		if err := landKeys(t, a.appArgs); err != nil {
			return errorResult("%v", err)
		}
		if node, err = focusedElement(t, a.Foreground); err != nil {
			return errorResult("%v", err)
		}
	}
	if t.field != nil && !named {
		node = t.field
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
	if !a.Foreground && (named || strings.TrimSpace(a.Window) != "") {
		t.others = notNamed(t, node)
	}
	defer opt.keepFileKeys(t.win.ID)()
	e.begin(t, 0, 0, false, &opt)
	platform.KeysFor(t.app.PID, t.windowOf(node))
	if node != nil && node.W > 0 {
		e.moveCursor(session, node.X+node.W/2, node.Y+node.H/2, t.win.ID)
	}
	if !a.Foreground && (node == nil || relayed) && indented(a.Text) {
		unsent += " A code editor may have indented these lines itself, on top of the spaces they begin with: check them."
	}
	if node != nil && node.TextInput && (named || secret(node)) {
		t.field = node
	}
	t.presses = e.guardPresses(session, t, nil)
	defer func() { result.secure = t.presses.secure || secret(node) }()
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
				if err := e.frontClick(t, p[0], p[1], 0, 1); err != nil {
					return err
				}
				time.Sleep(80 * time.Millisecond)
			}
			where, err := field.focus()
			if err != nil {
				return err
			}
			rest()
			if node != nil && secret(node) {
				t.stays = field.keepsKeys(node.Focused || where == intoField)
			}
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
		if err := checkUserTakeover(t); err != nil {
			e.cursorFail(session)
			return errorResult("typing failed: %v; nothing was typed", err)
		}
		if field.holdsKeys() {
			platform.PageTakesKeys(t.win.ID)
		} else if err := focusElement(t, node); err != nil {
			e.cursorFail(session)
			return errorResult("could not focus %s: %v", describeTarget(node, t), err)
		} else if now, err := platform.AXInfo(t.app.PID, t.win.ID, node.ID); e.prog == nil || node.Web || err != nil || !now.Focused {
			time.Sleep(80 * time.Millisecond) // it says when it has the focus, but a page says so early
		}
	}
	rest()
	was := held()
	lined := node != nil && node.TextInput && !node.Rich && !relayed && !secret(node) && strings.Contains(a.Text, "\n")
	method, shown, err := insertText(t, node, a.Text)
	if err != nil {
		e.cursorFail(session)
		if node != nil && node.Role == "AXTextArea" && !node.Web && !secret(node) && !strings.Contains(err.Error(), "nothing was typed") {
			if p, _ := docWindowPath(t.app.PID, t.win.ID); p != "" || docWindowHasUI(t.app.PID, t.win.ID) {
				return errorResult("typing failed: %v Note: any text already written to this document may not be marked modified yet; verify and save before closing.", err)
			}
		}
		return errorResult("typing failed: %v", err)
	}
	var docNote string
	var docMismatch bool
	if strings.HasPrefix(method, "accessibility") {
		docNote, docMismatch = markDocumentEdited(t, node)
	}
	e.settleInput(&opt)
	if opt.quiet {
	} else if !shown || node == nil {
		opt.unread()
	} else if watched {
		opt.judge(t, node, named, blank)
		if v := held(); opt.probe.nodes != nil && !opt.probe.lists(node) && v != was && strings.Contains(v, a.Text) {
			opt.verdict = fmt.Sprintf("Result: confirmed, the field reads %q.", clip(v, 120))
			opt.did = told(true)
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
			opt.did = told(false)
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
	if docNote != "" {
		note += docNote
		if docMismatch {
			opt.verdict = "Result: not confirmed:" + docNote
		}
	}
	if node == nil && !platform.Quiet(t.app.PID) {
		note += " The app does not tell which element has the focus, so make sure below that the text went where it should; passing the field as element types into that one."
	}
	r := e.state(t, note+unsent, opt)
	if docMismatch && r.Partial == "" {
		r.Partial = strings.TrimSpace(docNote)
	}
	return r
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

// disabled is whether the element takes nothing now. Keys sent for one went to the page
// around it and were reported as typed (2026-12-13).
func disabled(t target, n *platform.Node) bool {
	if n == nil || !n.Disabled {
		return false
	}
	now, err := platform.AXInfo(t.app.PID, t.win.ID, n.ID)
	return err != nil || now.Disabled
}

// errWriting is for a field whose app has not answered: written again in another way, the
// text could be in it twice.
func errWriting(line string) error {
	return fmt.Errorf("%w, and may still take the text (%d characters): read the field before typing it again", platform.ErrNoAnswer, len([]rune(line)))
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
	pid := t.app.PID
	if n == nil && platform.Quiet(pid) && platform.InputMethodEnabled() {
		// No accessibility to write through, and key codes would be composed (WeChat in
		// front with Pinyin on took "UCU名单测试abc" as "UCU'abc"): whole strings get past it.
		return "text key events (an input method is enabled)", true, typeStrings(t, text)
	}
	f := axField{t, n}
	if n != nil && secret(n) {
		f.t.stays = f.keepsKeys(true) // ready requires positive focus before sending keys
		t = f.t
	}
	if platform.TextByKeys() || n == nil || !n.TextInput {
		if err := f.ready(); err != nil {
			return "", false, fmt.Errorf("%w; nothing was typed", err)
		}
		if err := typeRunes(t, text, platform.Keymap()); err != nil {
			return "", false, err
		}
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
	return writePlainLines(f, t, n, text)
}

func writePlainLines(f textField, t target, n *platform.Node, text string) (how string, shown bool, err error) {
	pid, wid := t.app.PID, t.win.ID
	method, shown := "accessibility value", true
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if err := checkUserTakeover(t); err != nil {
			if i == 0 {
				return "", false, fmt.Errorf("%v; nothing was typed", err)
			}
			return "", false, fmt.Errorf("%v; %d of %d lines were typed, the rest was not", err, i, len(lines))
		}
		if i > 0 {
			if err := f.ready(); err != nil {
				return "", false, fmt.Errorf("%w; Return was not pressed after line %d, and nothing after it was typed", err, i)
			}
			if err := f.enter(); err != nil {
				return "", false, err
			}
		}
		if line == "" {
			continue
		}
		if i > 0 {
			if err := checkUserTakeover(t); err != nil {
				return "", false, fmt.Errorf("%v; %d of %d lines were typed (followed by Return), the rest was not", err, i, len(lines))
			}
		}
		// Native fields take an insertion at the caret; web fields (Chromium ignores
		// that) take a rewrite of the value, which pages receive as an input event.
		// Each is read back, since an accepted write is not proof the text arrived.
		rich := n.Web && (n.Rich || platform.EditorsReadAsFields && n.Role == "AXTextArea" && platform.Chromium(pid))
		was, known := readField(t, n)
		var err error
		if !rich && !n.Web {
			err = f.insert(line)
		}
		if errors.Is(err, platform.ErrNoAnswer) {
			return "", false, errWriting(line)
		}
		if !rich && !n.Web && err == nil {
			if valueContains(t, n, line) {
				method = "accessibility text insertion"
				continue
			}
			v, ok := readField(t, n)
			if !ok || !known {
				return "", false, errors.New("the write was accepted but the field cannot be read back; check it before typing again")
			}
			if v != was && v != "" {
				method = "accessibility text insertion" + rewritten
				continue
			}
		}
		if err := checkUserTakeover(t); err != nil {
			if i == 0 {
				return "", false, fmt.Errorf("%v; nothing was typed", err)
			}
			return "", false, fmt.Errorf("%v; %d of %d lines were typed, the rest was not", err, i, len(lines))
		}
		var before *probe
		if n.Web && !rich {
			before = elementsNow(t)
		}
		if !rich {
			err = f.splice(line)
		}
		if errors.Is(err, platform.ErrNoAnswer) {
			return "", false, errWriting(line)
		}
		if !rich && err == nil {
			if valueContains(t, n, line) {
				continue
			}
			v, ok := readField(t, n)
			if !ok || !known {
				return "", false, errors.New("the write was accepted but the field cannot be read back; check it before typing again")
			}
			if v != was && v != "" {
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
			// A page takes a write it accepted, but a window covered by others may tell of it
			// seconds late: typed again, the text was there twice (Chrome on cursor.com,
			// 2026-12-19, accessibility still behind after more than a second).
			if n.Web {
				return "accessibility value (the page does not show it yet; read the field before typing again)", false, nil
			}
		}
		if err := checkUserTakeover(t); err != nil {
			if i == 0 {
				return "", false, fmt.Errorf("%v; nothing was typed", err)
			}
			return "", false, fmt.Errorf("%v; %d of %d lines were typed, the rest was not", err, i, len(lines))
		}
		if err := f.ready(); err != nil {
			return "", false, fmt.Errorf("%w; the text was not typed", err)
		}
		if err := f.keys(line); err != nil {
			if len(lines) > 1 {
				return "", false, fmt.Errorf("line %d of %d: %w", i+1, len(lines), err)
			}
			return "", false, err
		}
		method = "text key events"
		if valueContains(t, n, line) {
			continue
		}
		switch valueOf(t, n) {
		case "": // a field that shows nothing may hold it all the same
			shown = false
		case was:
			if !known {
				return method, false, nil
			}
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
func typeStrings(t target, text string) error {
	var chunk []rune
	units, sent := 0, 0
	flush := func() error {
		if len(chunk) == 0 {
			return nil
		}
		if err := checkUserTakeover(t); err != nil {
			return cutShort(err, sent, text)
		}
		to, err := t.keyRoute(-1, true)
		if err != nil {
			return cutShort(err, sent, text)
		}
		unicodeEvent(to, string(chunk))
		time.Sleep(8 * time.Millisecond)
		t.presses.after(KeyCombo{Code: -1}, false)
		sent += len(chunk)
		chunk, units = chunk[:0], 0
		return nil
	}
	most := 20
	if t.stays != nil && (!t.chunkedStays || secret(t.field)) { // a password or dialog: the focus is looked at before each character
		most = 1
	}
	for _, r := range text {
		n := utf16.RuneLen(r)
		if units > 0 && units+n > most {
			if err := flush(); err != nil {
				return err
			}
		}
		chunk = append(chunk, r)
		units += n
	}
	return flush()
}

func cutShort(err error, sent int, text string) error {
	return fmt.Errorf("%w; %d of the %d characters were typed, the rest was not", err, sent, len([]rune(text)))
}

// elementsNow is the window's elements as they are, to tell later whether any changed.
func elementsNow(t target) *probe {
	snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0)
	if err != nil {
		return nil
	}
	return &probe{nodes: listingFrom(snap)}
}

// rewritten: a field that writes what it gets its own way (a phone number with spaces, a
// length limit) has taken the text; written again, it would be there twice.
const rewritten = " (the field changed the text; check its value)"

func valueOf(t target, n *platform.Node) string {
	v, _ := readField(t, n)
	return v
}

func readField(t target, n *platform.Node) (string, bool) {
	fresh, err := fieldNow(t, n)
	if err != nil {
		return "", false
	}
	v, ok := fresh.Value.(string)
	return v, ok
}

// remakes is whether the app may make a field anew under the same hands: Finder does, with
// the one a file's name is edited in, when it is written to, in the same place and with the
// focus (macOS 27.2, 2026-12-13). In any other app a field in that place is another one, as of
// the next step of a form.
func (t target) remakes(n *platform.Node) bool {
	return t.app.BundleID == "com.apple.finder" && !n.Web && !secret(n)
}

// fieldNow reads a field again, also one made anew.
func fieldNow(t target, n *platform.Node) (*platform.Node, error) {
	now, err := seeNode(t, n.ID)
	if err == nil || !t.remakes(n) {
		return now, err
	}
	at := focusedIn(t.app.PID, t.win.ID)
	if at == nil || at.Web || at.Role != n.Role || secret(at) || math.Abs(at.X-n.X) > 2 || math.Abs(at.Y-n.Y) > 2 {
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
func typeRunes(t target, text string, keymap map[string]KeyStroke) error {
	for i, r := range []rune(text) {
		if err := checkUserTakeover(t); err != nil {
			return cutShort(err, i, text)
		}
		_, mapped := keymap[string(r)]
		pid, err := t.keyRoute(keyOf(r).Code, !mapped && r != '\n' && r != '\t')
		if err != nil {
			return cutShort(err, i, text)
		}
		switch r {
		case '\n':
			pressCombo(pid, KeyCombo{Code: platform.KeyReturn})
		case '\t':
			pressCombo(pid, KeyCombo{Code: platform.KeyTab})
		default:
			if ks, ok := keymap[string(r)]; ok {
				pressCombo(pid, KeyCombo{Code: ks.Code, Flags: ks.Flags})
			} else {
				unicodeEvent(pid, string(r))
			}
		}
		time.Sleep(8 * time.Millisecond)
		t.presses.after(keyOf(r), r == '\t')
	}
	return nil
}
