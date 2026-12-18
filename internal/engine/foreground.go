package engine

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"ucu/internal/control"
	"ucu/internal/platform"
)

// inForeground runs fn with the target app in front, using real HID input, then puts
// the user's front app and pointer back. Only on the agent's explicit request, and only
// once the user pauses, because for that moment the user's keyboard and mouse are taken.
// Real clicks land on whatever is on screen, so every point fn will press must lie on
// the target's own window once it is in front. Real keys go to whatever is in front, so fn
// sends each only while the target still has the keyboard, and returns its error otherwise: the user has gone
// elsewhere, and stays there.
func (e *Engine) inForeground(t target, points [][2]float64, fn func() error) error {
	// Points outside the window frame are refused before anything is brought forward.
	for _, p := range points {
		if p[0] < t.win.X || p[1] < t.win.Y || p[0] >= t.win.X+t.win.W || p[1] >= t.win.Y+t.win.H {
			return fmt.Errorf("point (%.0f,%.0f) is outside the window of %s (scroll the element into view first); nothing was sent", p[0], p[1], t.app.Name)
		}
	}
	if err := fgAdminHolds(); err != nil {
		return err
	}
	letGo, err := e.lockFrontUntil(t.beforeFront)
	if err != nil {
		return err
	}
	defer letGo()
	if err := e.ended(); err != nil {
		return fmt.Errorf("%w; nothing was sent", err)
	}
	if err := fgAdminHolds(); err != nil {
		return err
	}
	standDown(t.app.PID) // a watch from an earlier background action would send the app back
	prev := fgUserFront(t.app.PID)
	mx, my := pointerNow()
	if err := fgActivate(t.app.PID, t.win.ID); err != nil {
		return err
	}
	time.Sleep(fgActivateDelay)
	// A window on another desktop, or a full-screen one, arrives with the system's slide
	// between desktops, which takes about a second: wait for it rather than give up.
	arrived := func() (int, bool) {
		if !fgKeyboardIn(t.app.PID, t.win.ID) {
			return -1, false
		}
		for i, p := range points {
			if !fgPointIn(t.app.PID, t.win.ID, p[0], p[1]) {
				return i, false
			}
		}
		return 0, true
	}
	arriving := t.whileArriving
	if arriving == nil {
		arriving = t.beforeFront
	}
	at, ok := arrived()
	for deadline := time.Now().Add(2500 * time.Millisecond); !ok && time.Now().Before(deadline); at, ok = arrived() {
		if arriving != nil {
			if err := arriving(); err != nil {
				fgRestoreAfter(prev, t)
				return fmt.Errorf("%w; nothing was sent", err)
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	// Real HID events go to whoever has the keyboard, at whatever is on screen there;
	// never send them anywhere else.
	if !ok {
		if t.beforeFront != nil {
			if err := t.beforeFront(); err != nil {
				fgRestoreAfter(prev, t)
				return fmt.Errorf("%w; nothing was sent", err)
			}
		}
		fgRestoreAfter(prev, t)
		if at < 0 {
			return fmt.Errorf("window %d of %s did not take the keyboard; nothing was sent", t.win.ID, t.app.Name)
		}
		return fmt.Errorf("point (%.0f,%.0f) is not on the window of %s (scrolled out of view, outside the window, or covered); nothing was sent", points[at][0], points[at][1], t.app.Name)
	}
	if err := e.ended(); err != nil { // it took its time to come forward
		fgRestoreAfter(prev, t)
		return fmt.Errorf("%w; nothing was sent", err)
	}
	if t.beforeFront != nil {
		if err := t.beforeFront(); err != nil {
			fgRestoreAfter(prev, t)
			return fmt.Errorf("%w; nothing was sent", err)
		}
	}
	end := fgKeysOnlyTo(t.app.PID)
	e.inFront.Store(true)
	err = fn()
	e.inFront.Store(false)
	if errors.Is(err, errDragTakeover) {
		if t.userActive != nil {
			*t.userActive = true
		}
		end()
		fgReleaseMods()
		return err
	}
	afterX, afterY := pointerNow()
	time.Sleep(fgSettleDelay)
	end()
	if err == nil && fgKeysKept() > 0 {
		err = errLeft
	}
	fgReleaseMods() // the user's keys must not inherit a modifier from ours
	if errors.Is(err, errLeft) && prev.window == 0 && fgHasKeyboard(t.app.PID) {
		// Nobody came in front: some keys were kept back, and the app is still there, which is
		// no reason to leave it there (TextEdit stayed in front of the user's app, 2026-12-13).
		err = errors.New(strings.Replace(err.Error(), errLeft.Error(), keysKept, 1))
	}
	if errors.Is(err, errLeft) {
		if t.userActive != nil {
			*t.userActive = true
		}
		x, y := pointerNow()
		if n := len(points); n > 0 && math.Hypot(x-points[n-1][0], y-points[n-1][1]) < 2 { // not moved since
			fgWarpMouse(mx, my)
		}
		return err
	}
	// Check again after the settle delay: if the user started interacting meanwhile, leave
	// their pointer and focus alone without turning a completed action into an error.
	nowX, nowY := pointerNow()
	if interrupted() || !keyboardStays(t.app.PID, t.win.ID) || math.Hypot(nowX-afterX, nowY-afterY) >= 8 {
		if t.userActive != nil {
			*t.userActive = true
		}
		return err
	}
	fgRestoreAfter(prev, t)
	fgWarpMouse(mx, my)
	if prev.window == 0 { // an app may come forward once more for what it was sent
		fgGuardFocus(t.app.PID, t.win.ID, prev, 3*time.Second, platform.SendBacks)
	}
	return err
}

// lockFront waits for the real keyboard and mouse, which one call at a time may hold, and for
// the user to pause. Meanwhile they may have paused the agents, or shut them out of the app:
// a click that had waited for another call's long press went out all the same.
func (e *Engine) lockFront() (letGo func(), err error) {
	return e.lockFrontUntil(nil)
}

func (e *Engine) lockFrontUntil(check func() error) (letGo func(), err error) {
	for got := false; !got; {
		select {
		case e.fg <- struct{}{}:
			got = true
		case <-time.After(100 * time.Millisecond):
			if err := e.ended(); err != nil {
				return nil, err
			}
			if check != nil {
				if err := check(); err != nil {
					return nil, err
				}
			}
		}
	}
	letGo = func() { <-e.fg }
	if err := fgWaitIdle(e); err != nil {
		letGo()
		return nil, err
	}
	if check != nil {
		if err := check(); err != nil {
			letGo()
			return nil, err
		}
	}
	return letGo, nil
}

// maxClicks is the most clicks at one spot that have a meaning of their own.
const maxClicks = 3

// frontClick clicks with the real pointer, and looks before each click whether it still goes
// where the first went: one that closes the window leaves the next to what was under it.
func (e *Engine) frontClick(t target, x, y float64, button, count int) error {
	if t.ended == nil {
		t.ended = e.ended
	}
	t.atPoint()
	placePointer(x, y)
	first := windowThere(x, y) // perhaps a menu or a popover of the window's, open over it
	for i := range count {
		err := t.beforePoint(x, y)
		if there := windowThere(x, y); err == nil && (there != first || there != t.win.ID && windowApart(t, there)) {
			err = errCovered
		}
		if err != nil {
			return fmt.Errorf("%w; %d of the %d clicks were made", err, i, count)
		}
		hidClick(x, y, button, i+1)
	}
	return nil
}

// What clicks and acts in front; variables for tests.
var (
	keyboardPID    = platform.KeyboardPID
	keyboardWindow = platform.KeyboardWindow
	frontmostPID   = platform.FrontmostPID
	hidCombo       = platform.HIDCombo
	readKeymap     = platform.Keymap
	hidClick       = platform.ClickHere
	placePointer   = platform.PlacePointer
	pointerNow     = platform.MouseLocation
	keyboardStays  = platform.KeyboardStaysIn
	windowThere    = platform.WindowAt
	windowFrame    = platform.WindowFrame
	windowApart      = func(t target, other uint32) bool {
		if platform.BelongsTo(t.app.PID, t.win.ID, other) {
			return false
		}
		wins, _ := windowsBefore(t.app.PID) // in full screen a window's toolbar is a window too
		return !slices.ContainsFunc(wins, func(w platform.Window) bool { return w.ID == other && toolbarStrip(w, wins) })
	}
	frontTakes = func(t target, x, y float64) bool {
		return platform.KeyboardStaysIn(t.app.PID, t.win.ID) && platform.PointIn(t.app.PID, t.win.ID, x, y)
	}
	fgAdminHolds    = platform.AdminHoldsInput
	fgUserFront     = userFront
	fgActivate      = platform.Activate
	fgKeyboardIn    = platform.KeyboardIn
	fgPointIn       = platform.PointIn
	fgKeysOnlyTo    = platform.KeysOnlyTo
	fgKeysKept      = platform.KeysKept
	fgReleaseMods   = platform.ReleaseModifiers
	fgHasKeyboard   = platform.HasKeyboard
	fgWarpMouse     = platform.WarpMouse
	fgRestoreAfter  = func(f front, t target) { f.restoreAfter(t) }
	fgGuardFocus    = guardFocusFrom
	fgWaitIdle      = (*Engine).waitUserIdle
	fgActivateDelay = 120 * time.Millisecond
	fgSettleDelay   = 150 * time.Millisecond
)

const keysKept = "not all of the keys reached the app: something else in it or beside it had the keyboard"

var errCovered = errors.New("another window is over that place now")

var errLeft = errors.New("another window came in front meanwhile, perhaps the user's, and is left there")

var errDragTakeover = errors.New("the user took over the mouse or keyboard, so UCU stopped controlling the drag; check the page to see whether the action took effect")

// front is where the user's keyboard is: the app, and where the system goes by windows the
// window of it. Going back to the app alone brought another of the user's terminals forward
// once the one in use was minimized (Windows, 2026-12-12).
type front struct {
	pid    int
	window uint32
}

func frontNow() front { return front{keyboardPID(), keyboardWindow()} }

// userFront is frontNow before work on an app. A menu an agent opened in it from the
// background holds the keyboard while the user's app is in front: taken for the user's own,
// the app was left in front, "your app was put back" (Finder, 2026-12-13).
func userFront(pid int) front {
	f := frontNow()
	if f.window == 0 && f.pid == pid {
		f.pid = frontmostPID()
	}
	return f
}

// restore gives the user's window the keyboard back, or its app when the window is gone.
func (f front) restore() {
	if f.pid == 0 || f.window != 0 && fgActivate(f.pid, f.window) == nil {
		return
	}
	_ = fgActivate(f.pid, 0)
}

// restoreAfter is restore once t was in front, unless the user was in t already.
func (f front) restoreAfter(t target) {
	if f.pid != t.app.PID || f.window != 0 && f.window != t.win.ID {
		f.restore()
	}
}

var dialogFrontWait = 10 * time.Second // independent limit for RealInputToDialog waiting on e.fg

// RealInputToDialog clicks the given points of a dialog that takes nothing else, typing the
// password after the first when there is one. Always real keys, never a paste: a password
// must not pass through the clipboard. A secure field turns the input method off by itself.
// beforeSend, when non-nil, runs once foreground input is acquired and the dialog is verified,
// right before the first click is sent.
func (e *Engine) RealInputToDialog(d platform.SysDialog, points [][2]float64, password string, beforeSend func()) error {
	keymap := readKeymap()
	for _, r := range password {
		if _, ok := keymap[string(r)]; !ok {
			return fmt.Errorf("the keyboard layout cannot type a character of the password")
		}
	}
	// Re-verify the dialog's frame while waiting for foreground, after user idle, after
	// activation, and before every click and keystroke: a ~37 pt move would land the password
	// click on the username row.
	sent := false
	frontDeadline := time.Now().Add(dialogFrontWait)
	frameMatches := func(x, y, w, h, rx, ry, rw, rh float64) bool {
		return math.Abs(x-rx) <= 0.5 && math.Abs(y-ry) <= 0.5 && math.Abs(w-rw) <= 0.5 && math.Abs(h-rh) <= 0.5
	}
	dialogStill := func() error {
		if err := e.ended(); err != nil {
			return err
		}
		if d.Window == 0 {
			return nil
		}
		x, y, w, h, ok := windowFrame(d.PID, d.Window)
		if !ok || !frameMatches(x, y, w, h, d.X, d.Y, d.W, d.H) {
			if !sent {
				return control.ErrDialogMoved
			}
			return errors.New("the dialog moved or changed during input")
		}
		return nil
	}
	beforeDialog := func() error {
		if err := dialogStill(); err != nil {
			return err
		}
		if time.Now().After(frontDeadline) {
			return errors.New("timed out waiting for foreground input")
		}
		return nil
	}
	// While activating a dialog on another desktop, macOS slides its window frame across the
	// screen before it settles. Ignore changing frames during the slide, but once the frame
	// stays settled at a shifted position (2 consecutive matching polls), report ErrDialogMoved
	// immediately instead of waiting for the full arrival timeout.
	var lastX, lastY, lastW, lastH float64
	sameShift := 0
	whileDialogArriving := func() error {
		if err := e.ended(); err != nil {
			return err
		}
		if time.Now().After(frontDeadline) {
			return errors.New("timed out waiting for foreground input")
		}
		if d.Window == 0 {
			return nil
		}
		x, y, w, h, ok := windowFrame(d.PID, d.Window)
		if !ok || frameMatches(x, y, w, h, d.X, d.Y, d.W, d.H) {
			sameShift = 0
			return nil
		}
		if sameShift > 0 && frameMatches(x, y, w, h, lastX, lastY, lastW, lastH) {
			sameShift++
			if sameShift >= 2 {
				return control.ErrDialogMoved
			}
			return nil
		}
		lastX, lastY, lastW, lastH = x, y, w, h
		sameShift = 1
		return nil
	}
	t := target{ended: dialogStill, beforeFront: beforeDialog, whileArriving: whileDialogArriving, app: platform.App{PID: d.PID, Name: d.Owner}, win: platform.Window{ID: d.Window, X: d.X, Y: d.Y, W: d.W, H: d.H}}
	return e.inForeground(t, points, func() error {
		for i, p := range points {
			if err := dialogStill(); err != nil {
				return err
			}
			if windowThere(p[0], p[1]) != d.Window {
				return errCovered
			}
			if i == 0 && beforeSend != nil {
				beforeSend()
			}
			if err := e.frontClick(t, p[0], p[1], 0, 1); err != nil {
				return err
			}
			sent = true
			time.Sleep(150 * time.Millisecond)
			if i == 0 && password != "" {
				t.stays = t.dialogFocus(p[0], p[1])
				if a, ok := keymap["a"]; ok { // over what an earlier try left there
					if err := t.beforeKey(a.Code, true); err != nil {
						return err
					}
					hidCombo(a.Code, platform.ShortcutFlag)
					time.Sleep(60 * time.Millisecond)
				}
				for _, r := range password {
					if err := t.beforeKey(-1, true); err != nil {
						return err
					}
					ks := keymap[string(r)]
					hidCombo(ks.Code, ks.Flags)
					time.Sleep(8 * time.Millisecond)
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
		return nil
	})
}

// Hosted dialogs often expose no accessibility field. Follow secure event input
// and stop on physical interaction even when no element is available.
var secureEntry = platform.SecureEntry
var interrupted = platform.InputInterrupted

func (t target) dialogFocus(x, y float64) func() error {
	var field *platform.Node
	protected := false
	return func() error {
		at := focusedIn(t.app.PID, t.win.ID)
		secure := secureEntry()
		for deadline := time.Now().Add(time.Second); field == nil && !protected && !secure && !secret(at) && time.Now().Before(deadline); {
			time.Sleep(50 * time.Millisecond) // the click may take a moment to give it the focus
			at, secure = focusedIn(t.app.PID, t.win.ID), secureEntry()
		}
		if interrupted() || !frontTakes(t, x, y) || protected && !secure || field != nil && !sameFocus(field, at) || at != nil && at.TextInput && !secret(at) {
			return errors.New("the keyboard focus left the dialog password field")
		}
		if secret(at) {
			field = at
		}
		protected = secure
		if field == nil && !secure {
			return errors.New("could not confirm protected input in the dialog")
		}
		return nil
	}
}

const (
	foregroundMethod = "real input with the app briefly in front" + putBack
	putBack          = " (your app and pointer were put back)"
)

// typeForeground types into the front app: Unicode key events where the system has them,
// else real keys, or a paste when an input method would compose the keys. The user's
// clipboard is restored after the paste. Every key is looked up before the first is sent,
// so a character the layout lacks types nothing.
func typeForeground(t target, text string) (err error) {
	runes := []rune(text)
	before := func(i int) error {
		var err error
		if i > 0 {
			t.presses.after(keyOf(runes[i-1]), runes[i-1] == '\t')
		}
		code := -1
		if i < len(runes) {
			code = keyOf(runes[i]).Code
		}
		err = t.beforeKey(code, true)
		if err != nil {
			return fmt.Errorf("%w; %d of the %d characters were typed, the rest was not", err, i-platform.KeysKept(), len(runes))
		}
		return nil
	}
	if done, err := platform.HIDText(text, before); done {
		return err
	}
	keymap := platform.Keymap()
	lines := strings.Contains(text, lineSeparator) // no key has it, and a paste breaks lines without sending
	if secret(t.field) || !platform.InputMethodEnabled() && !lines {
		for _, r := range text {
			if _, ok := keymap[string(r)]; !ok && r != '\n' {
				return errors.New("the keyboard layout cannot type a character in the foreground; leave out foreground")
			}
		}
		for i, r := range runes {
			if err := before(i); err != nil {
				return err
			}
			if r == '\n' {
				platform.HIDCombo(platform.KeyReturn, 0)
				continue
			}
			ks := keymap[string(r)]
			platform.HIDCombo(ks.Code, ks.Flags)
			time.Sleep(8 * time.Millisecond)
		}
		if platform.KeysKept() > 0 {
			return before(len(runes))
		}
		return nil
	}
	if err := before(0); err != nil {
		return err
	}
	v, ok := keymap["v"]
	if !ok {
		return errors.New("could not paste the text")
	}
	if err := platform.ClipboardPut(strings.ReplaceAll(text, lineSeparator, "\n")); err != nil {
		return err
	}
	defer func() {
		if !platform.ClipboardRestore() {
			err = errors.Join(err, errors.New("the original clipboard could not be restored; check the field before repeating the input"))
		}
	}()
	was := focusedValue(t)
	if err := before(0); err != nil {
		return err
	}
	platform.HIDCombo(v.Code, platform.ShortcutFlag)
	awaitPaste(t, was)
	return nil
}

// awaitPaste waits until the paste has landed: the focused element's value changed, or 1.5 s
// for one that shows none (such as a rich editor or a field that does not expose its value). An app reads the clipboard when it gets to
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
