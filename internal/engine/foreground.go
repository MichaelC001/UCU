package engine

import (
	"fmt"
	"time"

	"ucu/internal/platform"
)

// inForeground runs fn with the target app in front, using real HID input, then puts
// the user's front app and pointer back. Only on the agent's explicit request, and only
// once the user pauses, because for that moment the user's keyboard and mouse are taken.
// Real clicks land on whatever is on screen, so every point fn will press must lie on
// the target's own window once it is in front.
func (e *Engine) inForeground(t target, points [][2]float64, fn func()) error {
	// Points outside the window frame are refused before anything is brought forward.
	for _, p := range points {
		if p[0] < t.win.X || p[1] < t.win.Y || p[0] >= t.win.X+t.win.W || p[1] >= t.win.Y+t.win.H {
			return fmt.Errorf("point (%.0f,%.0f) is outside the window of %s (scroll the element into view first); nothing was sent", p[0], p[1], t.app.Name)
		}
	}
	e.fg.Lock() // one call at a time may hold the real keyboard and mouse
	defer e.fg.Unlock()
	if err := waitUserIdle(); err != nil {
		return err
	}
	standDown(t.app.PID) // a watch from an earlier background action would send the app back
	prev := platform.KeyboardPID()
	mx, my := platform.MouseLocation()
	if err := platform.Activate(t.app.PID, t.win.ID); err != nil {
		return err
	}
	time.Sleep(120 * time.Millisecond)
	// A window on another desktop, or a full-screen one, arrives with the system's slide
	// between desktops, which takes about a second: wait for it rather than give up.
	arrived := func() (int, bool) {
		if !platform.HasKeyboard(t.app.PID) {
			return -1, false
		}
		for i, p := range points {
			if !platform.SameApp(t.app.PID, platform.WindowOwnerAt(p[0], p[1])) {
				return i, false
			}
		}
		return 0, true
	}
	at, ok := arrived()
	for deadline := time.Now().Add(2500 * time.Millisecond); !ok && time.Now().Before(deadline); at, ok = arrived() {
		time.Sleep(100 * time.Millisecond)
	}
	// Real HID events go to whoever has the keyboard, at whatever is on screen there;
	// never send them anywhere else.
	if !ok {
		e.restoreFront(prev, t.app.PID)
		if at < 0 {
			return fmt.Errorf("%s did not take the keyboard; nothing was sent", t.app.Name)
		}
		return fmt.Errorf("point (%.0f,%.0f) is not on a window of %s (scrolled out of view, outside the window, or covered); nothing was sent", points[at][0], points[at][1], t.app.Name)
	}
	fn()
	time.Sleep(150 * time.Millisecond)
	platform.ReleaseModifiers() // the user's keys must not inherit a modifier from ours
	e.restoreFront(prev, t.app.PID)
	platform.WarpMouse(mx, my)
	return nil
}

func (e *Engine) restoreFront(prev, target int) {
	if prev != 0 && prev != target {
		_ = platform.Activate(prev, 0)
	}
}

// RealInputToDialog clicks the given points of a dialog that takes nothing else, typing the
// password after the first when there is one. Always real keys, never a paste: a password
// must not pass through the clipboard. A secure field turns the input method off by itself.
func (e *Engine) RealInputToDialog(d platform.SysDialog, points [][2]float64, password string) error {
	keymap := platform.Keymap()
	for _, r := range password {
		if _, ok := keymap[string(r)]; !ok {
			return fmt.Errorf("the keyboard layout cannot type a character of the password")
		}
	}
	t := target{app: platform.App{PID: d.PID, Name: d.Owner}, win: platform.Window{ID: d.Window, X: d.X, Y: d.Y, W: d.W, H: d.H}}
	var covered error
	err := e.inForeground(t, points, func() {
		// The dialog's own window, not only its app's: a dialog closed meanwhile leaves the
		// app's main window there, and a password must never be typed into it.
		for _, p := range points {
			if !platform.WindowTakesPoint(d.Window, p[0], p[1]) {
				covered = fmt.Errorf("point (%.0f,%.0f) is not on the dialog's window; nothing was sent", p[0], p[1])
				return
			}
		}
		for i, p := range points {
			platform.HIDClick(p[0], p[1], 0, 1)
			time.Sleep(150 * time.Millisecond)
			if i == 0 && password != "" {
				if a, ok := keymap["a"]; ok { // over what an earlier try left there
					platform.HIDCombo(a.Code, flagCommand)
					time.Sleep(60 * time.Millisecond)
				}
				for _, r := range password {
					ks := keymap[string(r)]
					platform.HIDCombo(ks.Code, ks.Flags)
					time.Sleep(8 * time.Millisecond)
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
	})
	if err == nil {
		err = covered
	}
	return err
}

const foregroundMethod = "real input with the app briefly in front (your app and pointer were put back)"

// typeForeground types into the front app: real keys, or a paste when an input method
// would compose the keys. The user's clipboard is restored after the paste. Every key is
// looked up before the first is sent, so a character the layout lacks types nothing.
func typeForeground(t target, text string) error {
	keymap := platform.Keymap()
	if !platform.InputMethodEnabled() {
		for _, r := range text {
			if _, ok := keymap[string(r)]; !ok && r != '\n' {
				return fmt.Errorf("the keyboard layout cannot type %q in the foreground; leave out foreground", string(r))
			}
		}
		for _, r := range text {
			if r == '\n' {
				platform.HIDCombo(36, 0)
				continue
			}
			ks := keymap[string(r)]
			platform.HIDCombo(ks.Code, ks.Flags)
			time.Sleep(8 * time.Millisecond)
		}
		return nil
	}
	v, ok := keymap["v"]
	if !ok || !platform.ClipboardPut(text) {
		return fmt.Errorf("could not paste the text")
	}
	before := focusedValue(t)
	platform.HIDCombo(v.Code, flagCommand)
	awaitPaste(t, before)
	platform.ClipboardRestore()
	return nil
}

// awaitPaste waits until the paste has landed: the focused element's value changed, or 1.5 s
// for one that shows none (a password field). An app reads the clipboard when it gets to
// the paste: a busy browser took longer than the 300 ms once waited, and pasted the user's
// own clipboard, put back by then. Asking the clipboard who read it does not tell: other
// programs read it the moment it changes.
func awaitPaste(t target, before string) {
	for deadline := time.Now().Add(1500 * time.Millisecond); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if v := focusedValue(t); v != before {
			time.Sleep(50 * time.Millisecond) // the app may read the clipboard in parts
			return
		}
	}
}

// focusedValue is the value of the element with keyboard focus in the target window, "" when
// there is none to read.
func focusedValue(t target) string {
	if n := platform.AXFocused(t.app.PID, t.win.ID); n != nil && n.Value != nil {
		return fmt.Sprint(n.Value)
	}
	return ""
}
