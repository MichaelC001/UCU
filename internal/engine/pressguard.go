package engine

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"ucu/internal/platform"
)

// pressGuard asks before a key presses a button that sends, deletes or pays, as a click on it
// does. A call may send many keys, and an earlier one may move the focus: "Tab space" pressed
// "Delete" with a text field in focus as the call began (review of 2026-12-14).
type pressGuard struct {
	t       target
	ask     func(label string) error        // of the user, where the button's name calls for it
	askNode func(node *platform.Node) error // when set, passes the full focused button to confirmRisky
	at     *platform.Node           // what has the focus, as last read
	asked  string                   // the button last asked about
	secure bool
	locked *platform.Node // password field during a sequence

	awaits bool // a Tab may still be moving the focus
	stuck  bool // a Tab moved nothing, as in an editor: the next ones are not waited for
	moves  int  // consecutive keys whose focus changes may still be pending

	read time.Time // when at was read

	begun bool           // a key was about to go
	first *platform.Node // what had the focus then, once the window had been made ready for it

	left   bool      // a key has left the field the call is for
	all    int       // the key that selects all with the shortcut key, which leaves no field
	seen   time.Time // when all the window was last read for where that field's keys go
	untold bool      // and the app did not tell
	none   time.Time // when it was last read and nothing had the focus
}

// inField is asked before each key for the field a call names, until one leaves it.
func (g *pressGuard) inField(f axField) error {
	if g == nil {
		_, err := f.receives()
		return err
	}
	if g.left {
		return nil
	}
	if platform.FocusReadsWindow && time.Since(g.seen) < lookAgain {
		// In between, the field itself tells: that is one element to read.
		if g.untold {
			return nil
		}
		if n, err := seeNode(f.t, f.n.ID); err == nil && n.Focused && n.Role == f.n.Role && secret(n) == secret(f.n) {
			return nil
		}
	}
	where, err := f.receives()
	g.seen, g.untold = time.Now(), where == untold
	return err
}

// lookAgain is how long a look at a whole window stands for the next ones.
const lookAgain = 200 * time.Millisecond

// guardPresses is for the keys one call sends; focused is what has the focus now.
func (e *Engine) guardPresses(session string, t target, focused *platform.Node) *pressGuard {
	return &pressGuard{t: t, at: focused, read: time.Now(),
		ask:     func(label string) error { return e.confirmRisky(session, t, "press", label, nil, "") },
		askNode: func(n *platform.Node) error { return e.confirmRisky(session, t, "press", n.Label, n, "") }}
}

// focusShows is how long a focus a key has moved may take to be told of.
const focusShows = 250 * time.Millisecond

var focusedIn = platform.AXFocused // a variable for tests

// pressesButton is whether a key may press what has the focus.
func pressesButton(code int) bool {
	return code == platform.KeyReturn || code == platform.KeyKeypadEnter || code == platform.KeySpace
}

func isButton(n *platform.Node) bool {
	return n != nil && (strings.Contains(n.Role, "Button") || n.Role == "AXMenuItem")
}

func sameFocus(a, b *platform.Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ID == b.ID && a.Window == b.Window && a.Role == b.Role && a.Sub == b.Sub && a.Label == b.Label
}

// focus reads what has the focus. On Windows that reads the whole window, a tenth of a second
// in File Explorer.
func (g *pressGuard) focus() *platform.Node {
	n := focusedIn(g.t.app.PID, g.t.win.ID)
	g.read = time.Now()
	return n
}

// now is at, read again unless it was read just now.
func (g *pressGuard) now() *platform.Node {
	if g.at != nil && time.Since(g.read) < 30*time.Millisecond {
		return g.at
	}
	return g.focus()
}

// typing is now for a key that only types: where the whole window would have to be read, the
// element that had the focus tells whether it has it still. A page tells so of itself all the
// time (platform.AXFocused).
func (g *pressGuard) typing() *platform.Node {
	if platform.FocusReadsWindow && g.locked == nil {
		if g.at == nil && time.Since(g.none) < lookAgain {
			return nil
		}
		if g.at != nil && g.at.Role != "AXWebArea" {
			if n, err := seeNode(g.t, g.at.ID); err == nil && n.Focused {
				return n
			}
		}
	}
	n := g.now()
	if n == nil {
		g.none = time.Now()
	}
	return n
}

// types is whether a key may type a character, as one without a name does.
func types(code int) bool {
	for _, named := range platform.NamedKeys {
		if named == code {
			return false
		}
	}
	return true
}

// Each focus-moving key gets its own baseline. Otherwise the first of two
// delayed focus changes could satisfy the wait for the second.
func (g *pressGuard) prepare(code int) error {
	if g == nil {
		return nil
	}
	if g.awaits && !g.stuck || g.moves != 0 && pressesButton(code) {
		// Do not delay a run of arrow keys. Before activating the selection, allow the last
		// move to finish. After one move the first change is it; after several it may be an
		// earlier one's, however long it stays, so they get all the time there is.
		was := g.at
		for until := time.Now().Add(focusShows); ; time.Sleep(25 * time.Millisecond) {
			now := g.focus()
			moved := now != nil && !sameFocus(now, was)
			if moved && g.moves <= 1 || time.Now().After(until) {
				g.at, g.stuck = now, !moved
				break
			}
		}
		g.moves = 0
	}
	g.awaits = false
	if g.locked == nil && secret(g.at) {
		g.locked, g.secure = g.at, true
	}
	if !pressesButton(code) {
		return nil
	}
	n := g.now()
	g.at = n
	if !isButton(n) {
		return nil
	}
	name := fmt.Sprintf("%d/%d/%s/%s", n.Window, n.ID, n.Role, n.Label)
	if name != g.asked {
		var err error
		if g.askNode != nil {
			err = g.askNode(n)
		} else {
			err = g.ask(n.Label)
		}
		if err != nil {
			return err
		}
		g.asked, g.read = name, time.Time{} // the user may have taken their time
	}
	return nil
}

var (
	errFocusChanged = errors.New("the keyboard focus changed while checking the button")
	// errOtherButton has the key checked once more, with the user asked about that button. A
	// message box in the background gives its button the focus only as the first key is made
	// ready for it, and that key was refused in every one (Windows 11, 2026-12-14).
	errOtherButton = fmt.Errorf("%w", errFocusChanged)
)

func (g *pressGuard) verify(code int) error {
	if g == nil {
		return nil
	}
	if !g.begun {
		// A message box in the background has no focus to tell of before.
		if g.begun, g.first = true, g.at; g.first == nil {
			g.first = g.focus()
		}
	}
	press := pressesButton(code)
	if !press && g.locked == nil && !types(code) {
		return nil
	}
	// A form may go on to the next box by itself, and that may be one for a password.
	var now *platform.Node
	if press {
		now = g.now()
	} else {
		now = g.typing()
	}
	// Finder makes the field a file is renamed in anew after the first characters: that asks
	// for nothing (macOS 27.2, 2026-12-14).
	if press && !sameFocus(g.at, now) {
		if isButton(g.at) {
			return errFocusChanged
		}
		if isButton(now) {
			g.at = now
			return errOtherButton
		}
	}
	if g.locked != nil && !sameFocus(g.locked, now) {
		return errors.New("the keyboard focus left the password field")
	}
	if secret(now) {
		g.locked = now
		g.secure = true
	}
	g.at = now
	return nil
}

func (g *pressGuard) after(k KeyCombo, moves bool) {
	if g == nil {
		return
	}
	g.read = time.Time{}
	g.awaits = k.Code == platform.KeyTab
	if k.Code == platform.KeyTab || k.Code == platform.KeyEscape || pressesButton(k.Code) && k.Code != platform.KeySpace ||
		k.Flags&^(platform.FlagShift|platform.KeyImpliedFlags[k.Code]) != 0 && k.Code != g.all {
		g.left = true
	}
	if moves && !pressesButton(k.Code) {
		g.moves++
	} else {
		g.moves = 0
	}
	if k.Code == platform.KeyTab {
		g.locked = nil
	}
}
