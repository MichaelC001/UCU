package engine

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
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
	guardFocus(t.app.PID)
	other := platform.AXKeysTo(t.app.PID, t.win.ID, t.win.Onscreen && !front)
	switch {
	case other == 0:
		return nil
	case front:
		return fmt.Errorf("the user has %s in front and works in its window %d, which gets its keys: nothing was sent to window %d; name the field to type into, or ask the user to leave the app to you for a moment", t.app.Name, other, t.win.ID)
	}
	return fmt.Errorf("the keys of %s go to its window %d, not to window %d, so nothing was sent; click in window %d first, or name the field to type into", t.app.Name, other, t.win.ID, t.win.ID)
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
	keys(line string)         // as key events no input method composes
	enter()                   // Return
}

type axField struct {
	t target
	n *platform.Node
}

func (f axField) insert(line string) error {
	return platform.AXInsertText(f.t.app.PID, f.t.win.ID, f.n.ID, line)
}

func (f axField) splice(line string) error {
	return platform.AXSpliceValue(f.t.app.PID, f.t.win.ID, f.n.ID, line)
}

// keys types a password of a Chromium page one character at a time, as a password field has no
// input method. An event with two or more characters is what an input method commits, to
// Chromium, which drops that while the window is not the key window of its app
// (WidgetBase::ImeCommitText): three times of four, more of a password typed after what was
// there did not arrive (Chrome 154, 2026-12-12).
func (f axField) keys(line string) {
	pid := f.t.app.PID
	if secret(f.n) && f.n.Web && platform.Chromium(pid) {
		typeRunes(pid, line, platform.Keymap())
		return
	}
	typeStrings(pid, line)
}

func (f axField) enter() {
	pressCombo(f.t.app.PID, KeyCombo{Code: 36})
	time.Sleep(60 * time.Millisecond)
}

// ready looks whether the text field has the focus. An app that tells nothing of its focus
// gets text all the same, but no password.
func (f axField) ready() error {
	keyForKeys(f.t)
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
	pid, wid := f.t.app.PID, f.t.win.ID
	for deadline := time.Now().Add(400 * time.Millisecond); ; time.Sleep(40 * time.Millisecond) {
		n := *f.n
		n.Focused = false // as it was when the agent looked
		if now, err := platform.AXInfo(pid, wid, f.n.ID); err == nil {
			n = *now
		}
		at := platform.AXFocused(pid, wid)
		where := keysGo(&n, at)
		if where == elsewhere && at.Web && !at.TextInput && at.Role != "AXWebArea" {
			switch platform.AXSuggestionOf(pid, wid, at.ID, f.n.ID) {
			case 1:
				where = intoField
			case -1:
				where = untold
			}
		}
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

// secret reports a password field.
func secret(n *platform.Node) bool { return n.Sub == "AXSecureTextField" }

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
			f.enter()
		}
		switch {
		case line == "":
		case !web && f.insert(line) == nil:
			method = "accessibility text insertion"
		case f.splice(line) == nil:
			method = "accessibility value"
		default:
			if err := f.ready(); err != nil {
				return "", fmt.Errorf("%w; nothing was typed", err)
			}
			f.keys(line)
			method = "text key events"
		}
	}
	return method, nil
}

// judge has the state tell whether the text reached the field, by the field itself.
func (o *stateOpts) judge(t target, n *platform.Node, named bool, blank []byte) {
	if secret(n) {
		var shown bool
		if o.verdict, shown = secretVerdict(t, n, blank); shown && o.shot == shotIfUnchanged {
			o.shot = shotNever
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
	const caretWidth = 4 // pixels, at most
	a, err1 := png.Decode(bytes.NewReader(before))
	b, err2 := png.Decode(bytes.NewReader(after))
	if err1 != nil || err2 != nil || a.Bounds() != b.Bounds() {
		return false
	}
	var box image.Rectangle
	n := 0
	r = r.Intersect(a.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if colorDistance(a.At(x, y), b.At(x, y)) > 40 {
				n++
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return n >= 8 && box.Dx() > caretWidth
}
