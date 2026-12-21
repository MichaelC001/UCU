package engine

import (
	"errors"
	"fmt"
	"strings"

	"ucu/internal/platform"
)

// The user in one window of a browser and an agent in another: what gives the agent's
// window the focus puts it in front of the user's (platform.BesideUser). A plain click and
// a value written into a field go without the focus, whatever the user is doing. The rest
// is settled here, as decided on 2026-12-12.

// yield is yieldToUser, except beside the user, where what needs no focus disturbs nobody
// and the rest waits in takeFront. An action on an element, or on none, the window does not
// take now is refused first.
func (t target) yield(n *platform.Node) error {
	if err := t.reached(n); err != nil {
		return fmt.Errorf("%w. Nothing was sent", err)
	}
	if platform.BesideUser(t.win.ID) {
		return platform.Reachable(t.app.PID)
	}
	return yieldToUser(t.app.PID, t.app.Name)
}

// reached tells why input would not get to an element, or to the window: a dialog over it
// waits for an answer. An element of that dialog is listed with the window, and gets it.
func (t target) reached(n *platform.Node) error {
	if n != nil && t.windowOf(n) != t.win.ID {
		return nil
	}
	return inputGets(t.win.ID)
}

// windowOf is the window an element is in: the target, or a dialog or menu over it.
func (t target) windowOf(n *platform.Node) uint32 {
	if n == nil || n.Window == 0 {
		return t.win.ID
	}
	return n.Window
}

// focusNeed is an action that needs the keyboard focus or the pointer.
type focusNeed struct {
	what string // begins a sentence: "Typing here"
	web  string // the browser_ tool that does it in the page, "" for none
}

// takeFront settles an action beside the user that needs the focus. With the extension in
// that browser the agent is sent to the tool that works in the tab. Else the action is done
// in front once the user pauses, with a note for the result, or not at all while they work.
func (e *Engine) takeFront(t target, a *appArgs, need focusNeed) (note string, err error) {
	if a.Foreground || !platform.BesideUser(t.win.ID) {
		return "", nil
	}
	why := fmt.Sprintf("the user is in another window of this browser. %s would put window %d in front of it, so nothing was done", need.what, t.win.ID)
	if need.web != "" && e.Browser.Has(t.app.PID) {
		if e.inProgram() {
			return "", fmt.Errorf("%s. Use tab(...) (tabs() lists the tabs): it works in the tab itself and leaves the windows alone. If it cannot do this, pass {foreground: true}, which waits for the user to pause", why)
		}
		return "", fmt.Errorf("%s. Use %s: it works in the tab itself and leaves the windows alone (browser_tabs lists the tabs). If it cannot do this, pass foreground=true, which waits for the user to pause", why, need.web)
	}
	if err := yieldToUser(t.app.PID, t.app.Name); err != nil {
		if e.inProgram() {
			return "", fmt.Errorf("%s. Wait until they pause, then pass {foreground: true}", why)
		}
		return "", fmt.Errorf("%s. Wait until they pause, then pass foreground=true", why)
	}
	a.Foreground = true
	return " The user has another window of this browser in front, so this window came in front of it for a moment, while they paused, and theirs was put back.", nil
}

// errBeside keeps keys that would be lost, or bring the window forward, from being sent.
var errBeside = errors.New("the user is in another window of this browser, and keys for this one need it in front; pass foreground=true once they pause")

// takesValue reports whether text goes into the element as a value, without keys.
func takesValue(n *platform.Node, text string) bool {
	return n != nil && n.TextInput && !n.Rich && !strings.Contains(text, "\n")
}
