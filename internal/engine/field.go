package engine

import (
	"errors"
	"fmt"
	"image"
	"strings"
	"time"

	"ucu/internal/platform"
)

// Keys are sent to an app, which hands them to whatever has the focus: so before any is
// sent, the window and the field an agent named must have it.

// aimKeys makes the window the call names the one that takes its app's keys. Keys for one
// of two windows went into the other, wherever the app's focus was last (2026-12-12). A
// call that names no window means the app, and its keys go where its focus is. In the app
// the user has in front, the keys are theirs and stay in the window they work in.
func aimKeys(t target, a appArgs) error {
	if a.Foreground || strings.TrimSpace(a.Window) == "" {
		return nil
	}
	front := inFront(t.app.PID)
	guardFocus(t)
	// A window on another desktop takes them too: made main there, it stays there and the
	// user stays on theirs (Chrome, macOS 27.2, 2026-12-19).
	other := platform.AXKeysTo(t.app.PID, t.win.ID, !front)
	switch {
	case other == 0:
		return nil
	case front:
		return fmt.Errorf("the user has %s in front and works in its window %d, which gets its keys: nothing was sent to window %d; name the field to type into, or ask the user to leave the app to you for a moment", t.app.Name, other, t.win.ID)
	}
	return fmt.Errorf("the keys of %s go to its window %d, not to window %d, so nothing was sent; click in window %d first, or name the field to type into", t.app.Name, other, t.win.ID, t.win.ID)
}

// landKeys has the keys of a call that names no field go to a box that is shown, before
// anyone asks which has the focus (platform.KeysLand). The app the user has in front keeps
// its focus.
func landKeys(t target, a appArgs) error {
	if a.Foreground || inFront(t.app.PID) {
		return nil
	}
	platform.KeysFor(t.app.PID, t.win.ID)
	if err := platform.KeysLand(t.app.PID, t.win.ID); err != nil {
		return fmt.Errorf("%w; nothing was sent", err)
	}
	return nil
}

// keyForKeys has a Chromium window take keys in the background. Where a field got the focus
// through accessibility, without a click in the window, its app had no key window and dropped
// every key sent (Chrome 154, macOS 27.2, 2026-12-12).
func keyForKeys(t target) {
	if platform.Chromium(t.app.PID) {
		platform.KeyWindow(t.app.PID, t.win.ID)
	}
}

// focusedElement is where text goes that names no field, nil when the app does not tell. In
// a page without a focused field it goes to the page, which ignores it: five such letters
// were reported as typed (2026-12-12). Such an app names the page, or nothing until one of
// its fields was first clicked. In front, a page may find its focus again.
func focusedElement(t target, foreground bool) (*platform.Node, error) {
	var at *platform.Node
	for deadline := time.Now().Add(400 * time.Millisecond); ; time.Sleep(40 * time.Millisecond) {
		at = platform.AXFocused(t.app.PID, t.win.ID)
		if at != nil && at.Role == "AXWindow" {
			return nil, nil // it names its window when it has nothing better to name
		}
		if foreground || at != nil && (at.Role != "AXWebArea" || at.Rich) {
			return at, nil
		}
		if time.Now().After(deadline) {
			break
		}
	}
	// WebKit names the outer page also when a field or an editor in one of its frames has
	// the focus (macOS 27.2). The field says so itself, the editor does not.
	snap, err := platform.AXSnapshot(t.app.PID, t.win.ID, maxNodes, 0, 0)
	if err != nil {
		return at, nil
	}
	page, editor := false, false
	for _, n := range snap.Nodes {
		switch {
		case n.Role == "AXWebArea":
			page, editor = true, editor || n.Rich
		case n.Web && n.TextInput:
			if now, err := platform.AXInfo(t.app.PID, t.win.ID, n.ID); err == nil && now.Focused {
				return now, nil
			}
		}
	}
	if page && !editor {
		return nil, errors.New("no field of the page has the keyboard focus, so nothing was typed: name the field (element or target), or click it first. A page that takes keys itself, such as a game, gets them from press_key")
	}
	return at, nil
}

// textField is a text field as insertText writes into it; axField is the real one.
type textField interface {
	insert(line string) error // at the caret
	splice(line string) error // into the value
	ready() error             // nil when keys sent to the app go into the field
	keys(line string) error   // as key events no input method composes
	enter() error             // Return
}

type axField struct {
	t target
	n *platform.Node
}

func (f axField) insert(line string) error {
	if err := checkUserTakeover(f.t); err != nil {
		return err
	}
	return f.t.inputFor(f.n).AXInsertText(f.n.ID, line)
}

func (f axField) splice(line string) error {
	if err := checkUserTakeover(f.t); err != nil {
		return err
	}
	return f.t.inputFor(f.n).AXSpliceValue(f.n.ID, line)
}

// keys types a password of a Chromium page one character at a time, as a password field has
// no input method (see PagesDropStrings).
func (f axField) keys(line string) error {
	pid := f.t.app.PID
	if platform.PagesDropStrings && secret(f.n) && f.n.Web && platform.Chromium(pid) {
		return typeRunes(f.t, line, platform.Keymap())
	}
	return typeStrings(f.t, line)
}

func (f axField) enter() error {
	if err := checkUserTakeover(f.t); err != nil {
		return err
	}
	to, err := f.t.keyRoute(platform.KeyReturn, false)
	if err != nil {
		return err
	}
	pressCombo(to, KeyCombo{Code: platform.KeyReturn})
	time.Sleep(60 * time.Millisecond)
	return nil
}

// ready lets delayed focus settle before the per-key checks. A password needs positive evidence.
func (f axField) ready() error {
	if platform.BesideUser(f.t.win.ID) {
		return errBeside
	}
	keyForKeys(f.t)
	if err := platform.KeysLand(f.t.app.PID, f.t.win.ID); err != nil {
		return err
	}
	where, err := f.focus()
	if where == untold && secret(f.n) {
		return errors.New("the app does not say that this field has the keyboard focus, so the password could end up somewhere else; type it with foreground=true, or have the user do it (ask_user)")
	}
	return err
}

// focus tells whether keys go into the field, with an error when they go elsewhere: a click
// that did nothing left the focus in another field. An app may tell of it a moment late.
func (f axField) focus() (destination, error) {
	if f.n == nil || !f.n.TextInput {
		return intoField, nil
	}
	for deadline := time.Now().Add(400 * time.Millisecond); ; time.Sleep(40 * time.Millisecond) {
		n := *f.n
		n.Focused = false // as it was when the agent looked
		if now, err := seeNode(f.t, f.n.ID); err == nil {
			n = *now
		}
		where, at := f.look(&n)
		switch {
		case where == intoField:
			return where, nil
		case time.Now().Before(deadline):
		case where == elsewhere:
			return where, fmt.Errorf("the keyboard focus is in %s, not in this field: the click on the field did not take", describe(at, f.t, 0, 0))
		default:
			return where, nil
		}
	}
}

// look is where keys go this moment, and the element the app names as its focused one. n is
// the field as it reads now.
func (f axField) look(n *platform.Node) (destination, *platform.Node) {
	pid, wid := f.t.app.PID, f.t.win.ID
	at := focusedIn(pid, wid)
	where := keysGo(n, at)
	if where == intoField && at != nil && at.TextInput && at.ID != n.ID && !f.t.remakes(n) && !partOf(pid, wid, n, at) {
		where = elsewhere // two fields, one over the other
	}
	if where == elsewhere && at.Web && !at.TextInput && at.Role != "AXWebArea" {
		switch platform.AXSuggestionOf(pid, wid, at.ID, f.n.ID) {
		case 1:
			where = intoField
		case -1:
			where = untold
		}
	}
	return where, at
}

// isWithin is whether an element is below another in the app's tree; a variable for tests.
var isWithin = platform.AXWithin

// partOf is whether the field and what has the focus, both for text, are one: a box and the text
// in it, or an editor and a part of it. A place in common does not make them so: a search box
// that popped up within the frame of the field took the rest of a text (review of 2026-12-14).
func partOf(pid int, wid uint32, n, at *platform.Node) bool {
	box := func(n *platform.Node) bool { return n.Role == "AXComboBox" || n.Role == "AXIncrementor" }
	return box(n) && isWithin(pid, wid, at.ID, n.ID) || (box(at) || at.Rich && n.Rich) && isWithin(pid, wid, n.ID, at.ID)
}

// keepsKeys is asked before each character of a password: a page may move the focus at the
// first one, and the user may click in another field; the rest would show there. What the app
// said of the focus as the typing began is what it has to go on saying: many pages and system
// dialogs tell nothing of it, and are typed into as before.
func (f axField) keepsKeys(knew bool) func() error {
	return func() error {
		// Nothing is sent while the app tells of no focus for a moment, as it may between two.
		for deadline := time.Now().Add(200 * time.Millisecond); ; time.Sleep(20 * time.Millisecond) {
			now, err := seeNode(f.t, f.n.ID)
			if err != nil {
				if time.Now().After(deadline) {
					return errors.New("the password field is no longer available")
				}
				continue
			}
			if !secret(now) {
				return errors.New("the field is no longer protected")
			}
			n := *now
			where, at := f.look(&n)
			if at != nil && at.TextInput && at.ID != n.ID && at.Role == n.Role {
				where = elsewhere // two fields, one over the other
			}
			if where == intoField {
				knew = true
			}
			if (where == intoField || where == untold && !knew) && platform.KeysIn(f.t.app.PID, f.t.win.ID, n.ID) {
				return nil
			}
			if time.Now().After(deadline) {
				return errors.New("the keyboard focus left the password field")
			}
		}
	}
}

// holdsKeys reports whether the field has the keyboard already. It then keeps its caret, and
// the selection the text is to replace, which the click that gives a field the focus drops:
// with all of a file's name selected, the new name went in behind the old (VS Code on
// Windows 11, 2026-12-12).
func (f axField) holdsKeys() bool {
	if f.n == nil || !f.n.TextInput {
		return false
	}
	now, err := platform.AXInfo(f.t.app.PID, f.t.win.ID, f.n.ID)
	if err != nil || !now.Focused {
		return false
	}
	where, _ := f.look(now)
	return where == intoField
}

// secret reports a password field.
func secret(n *platform.Node) bool { return n != nil && n.Sub == "AXSecureTextField" }

// relays reports a page's field that passes on what is typed and keeps none of it: the
// hidden field of a code editor (Monaco: an editing context, or a text area before) and of a
// terminal (xterm.js). Written as a value, text stays in a terminal's field and never
// reaches the terminal, three times of three; of a code editor nothing can be read back, and
// text that had arrived was reported as failed (VS Code on Windows 11, 2026-12-12).
func relays(n *platform.Node) bool {
	if n == nil || !n.Web || !n.TextInput {
		return false
	}
	for _, c := range strings.Fields(n.Classes) {
		if c == "native-edit-context" || c == "inputarea" || c == "xterm-helper-textarea" {
			return true
		}
	}
	return false
}

// destination is where keys sent to an app go, by what it says of its focus.
type destination int

const (
	intoField destination = iota
	elsewhere
	untold
)

// keysGo judges whether keys go into the text field n, read just now, when the app names at
// as its focused element, nil for none. The focus may be in a part of the field (a combo
// box's text) or in the editor the field is a part of. Anything else that takes text is
// elsewhere, and so is the rest of a page, which tells its focus exactly (but see
// AXSuggestionOf); a native app may name its window or a list when it has nothing better to
// name.
func keysGo(n, at *platform.Node) destination {
	switch {
	case at == nil:
		if n.Focused {
			return intoField
		}
		return untold
	case at.ID == n.ID:
		return intoField
	case at.Window != 0 && n.Window != 0 && at.Window != n.Window:
		return elsewhere
	case at.TextInput:
		if secret(at) == secret(n) && (encloses(n, at) || encloses(at, n)) {
			return intoField
		}
		return elsewhere
	case n.Focused: // the app names something in front of the field, not instead of it
		return intoField
	case at.Web:
		return elsewhere
	}
	return untold
}

func encloses(out, in *platform.Node) bool {
	const slack = 1
	return in.W > 0 && in.X >= out.X-slack && in.Y >= out.Y-slack && in.X+in.W <= out.X+out.W+slack && in.Y+in.H <= out.Y+out.H+slack
}

// writeSecret writes into a password field, which shows no value: nothing written to it
// can be read back, and retrying typed the password two or three times. Each line is
// written once, by the first way the field accepts.
func writeSecret(f textField, web bool, text string) (string, error) {
	method := "accessibility value"
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			if err := f.ready(); err != nil {
				return "", fmt.Errorf("%w; the password is in the field, and Return was not pressed", err)
			}
			if err := f.enter(); err != nil {
				return "", err
			}
		}
		if line == "" {
			continue
		}
		err := errors.New("a page's field takes no insertion")
		if !web {
			err = f.insert(line)
			method = "accessibility text insertion"
		}
		if errors.Is(err, errUserTakeover) {
			if i == 0 {
				return "", fmt.Errorf("%w; nothing was typed", err)
			}
			return "", fmt.Errorf("%w; part of the password is in the field", err)
		}
		if err != nil && !errors.Is(err, platform.ErrNoAnswer) {
			err = f.splice(line)
			method = "accessibility value"
		}
		if errors.Is(err, errUserTakeover) {
			if i == 0 {
				return "", fmt.Errorf("%w; nothing was typed", err)
			}
			return "", fmt.Errorf("%w; part of the password is in the field", err)
		}
		switch {
		case errors.Is(err, platform.ErrNoAnswer):
			return "", errWriting(line)
		case err != nil:
			if err := f.ready(); err != nil {
				return "", fmt.Errorf("%w; nothing was typed", err)
			}
			if err := f.keys(line); err != nil {
				return "", fmt.Errorf("%w; part of the password is in the field", err)
			}
			method = "text key events"
		}
	}
	return method, nil
}

// typeRelayed types into a field that relays what it gets. Nothing can be read back, so each
// line is sent once, while the field has the focus.
func typeRelayed(f textField, text string) error {
	for i, line := range strings.Split(text, "\n") {
		if err := f.ready(); err != nil {
			if i == 0 {
				return fmt.Errorf("%w; nothing was typed", err)
			}
			return fmt.Errorf("%w; the lines up to line %d were typed, the rest was not", err, i)
		}
		if i > 0 {
			if err := f.enter(); err != nil {
				return err
			}
		}
		if line != "" {
			if err := f.keys(line); err != nil {
				return fmt.Errorf("line %d: %w", i+1, err)
			}
		}
	}
	return nil
}

// unread has the state say that nothing confirms the text, with the picture to see it in:
// told that the typing had failed, an agent typed it all again (Codex in VS Code, 2026-12-12).
func (o *stateOpts) unread() {
	if o.shot == shotIfUnchanged {
		o.shot = shotAlways
	}
	if o.probe != nil {
		o.probe.unread = true
	}
}

// judge has the state tell whether the text reached the field, by the field itself.
func (o *stateOpts) judge(t target, n *platform.Node, named bool, blank []byte) {
	if secret(n) {
		var shown bool
		if o.verdict, shown = secretVerdict(t, n, blank); shown {
			o.did = told(true)
			if o.shot == shotIfUnchanged {
				o.shot = shotNever
			}
		}
	} else if named && o.probe != nil {
		o.probe.field = n.ID
	}
}

// restingField is the window's picture once the password field has come to rest: pages fade
// in the outline of a field that gets the focus. Nil when the window has no picture.
func restingField(t target, n *platform.Node) []byte {
	last := pictureOf(t)
	for range 4 {
		time.Sleep(120 * time.Millisecond)
		now := pictureOf(t)
		if last == nil || now == nil || !fieldChanged(last, now, fieldRect(t, n)) {
			return now
		}
		last = now
	}
	return last
}

// secretVerdict says whether something was typed into a password field, which the elements
// do not tell: its dots show in the picture. An agent told of no change typed it again.
func secretVerdict(t target, n *platform.Node, before []byte) (verdict string, shown bool) {
	if before == nil {
		return "Result: typed. Nothing confirms it: a password field does not show its value, and this window has no picture.", false
	}
	for look := range 4 {
		if look > 0 {
			time.Sleep(150 * time.Millisecond)
		}
		if now := pictureOf(t); now != nil && fieldChanged(before, now, fieldRect(t, n)) {
			return "Result: confirmed, the password field shows what was typed, as dots. Its value is never returned; do not type it again.", true
		}
	}
	return "Result: not confirmed: the password field looks as before. Check the screenshot before typing again, or the password could be in it twice.", false
}

func pictureOf(t target) []byte {
	pw, ph := t.view.PixelSize()
	png, _ := platform.CaptureWindow(t.win.ID, pw, ph)
	return png
}

func fieldRect(t target, n *platform.Node) image.Rectangle {
	x0, y0 := t.view.ToPixel(n.X, n.Y)
	x1, y1 := t.view.ToPixel(n.X+n.W, n.Y+n.H)
	return image.Rect(x0, y0, x1, y1)
}

// fieldChanged reports whether more than a blinking caret differs inside r.
func fieldChanged(before, after []byte, r image.Rectangle) bool {
	a, b, ok := decodePair(before, after)
	if !ok {
		return false
	}
	c := changeIn(a, b, r.Intersect(a.Bounds()))
	return c.n >= 8 && c.box.Dx() > caretWidth
}
