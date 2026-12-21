package platform

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Actions, value writes, text insertion and keyboard focus on UI Automation elements.

// AXToggleSelected changes one item without changing the rest of the selection. Explorer
// reads the physical Ctrl key for pointer clicks (2026-12-12), so a background pointer
// event cannot substitute when the selection action fails.
func (t Target) AXToggleSelected(id int, x, y float64, atPoint bool) (handled, verified, selected bool, err error) {
	pid, wid := t.PID, t.Window

	explorer := hwnd(wid).class() == "CabinetWClass"
	var ids []int
	if explorer {
		reg := windowRegistry(pid, wid)
		reg.mu.Lock()
		if atPoint {
			// A hit for an ordinary click promotes to the nearest pressable element.
			// Ctrl-click needs the file item, even when the point is on a child.
			id = reg.deepestAt(x, y)
		}
		for ; id != 0; id = reg.paren[id] {
			ids = append(ids, id)
		}
		reg.mu.Unlock()
	} else if id != 0 {
		ids = []int{id}
	}
	for _, id := range ids {
		verified, selected, err := t.toggleSelectionItem(pid, wid, id, explorer)
		if err == errNoPattern {
			continue
		}
		debugf("Ctrl-click selection at element %d: verified=%t, selected=%t, error=%v", id, verified, selected, err)
		if !explorer && err != nil {
			break // This app still takes a pointer click if its accessibility action fails.
		}
		return true, verified, selected, err
	}
	if explorer {
		debugf("Explorer Ctrl-click: no selection action for elements %v", ids)
		return true, false, false, fmt.Errorf("no selectable file item was found")
	}
	return false, false, false, nil
}

func (t Target) toggleSelectionItem(pid int, wid uint32, id int, explorer bool) (verified, selected bool, err error) {
	el, h, err := listedElement(pid, wid, id)
	if err != nil {
		return false, false, err
	}
	defer el.release()
	p := pattern(el, patSelectionItem)
	if p == nil {
		return false, false, errNoPattern
	}
	defer p.release()
	before, err := selectionItemSelected(p)
	if err != nil {
		return false, false, err
	}

	const addToSelection, removeFromSelection = 4, 5
	action := addToSelection
	if before {
		action = removeFromSelection
	}
	if err := shielded(h, func() error {
		if err := t.check(); err != nil {
			return err
		}
		return hrResult("changing the selection", p.call(action))
	}); err != nil {
		return false, false, err
	}

	// Poll after re-enabling the window: its provider can process the selection asynchronously.
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		after, err := selectionItemSelected(p)
		if err == nil && after != before {
			return true, after, nil
		}
		if !explorer {
			return false, false, nil // The ordinary window inspection reports what changed.
		}
		left := time.Until(deadline)
		if left <= 0 {
			if err != nil {
				return false, false, err
			}
			return false, false, fmt.Errorf("the item's selected state did not change")
		}
		time.Sleep(min(left, 20*time.Millisecond))
	}
}

func selectionItemSelected(p *comObject) (bool, error) {
	const isSelected = 6
	var value int32
	err := hrResult("reading the item's selected state", p.call(isSelected, uintptr(unsafe.Pointer(&value))))
	return value != 0, err
}

// withElement runs f on a listed element, with the window shielded from coming forward.
// Pid 0, window 0 are the desktop's items (DesktopSnapshot), which are pressed to switch
// apps or open things, and are not shielded.
func withElement(pid int, wid uint32, id int, f func(el *comObject) error) error {
	el, h, err := listedElement(pid, wid, id)
	if err != nil {
		return err
	}
	defer el.release()
	if h == 0 {
		return f(el)
	}
	return shielded(h, func() error { return f(el) })
}

// listedElement is a listed element, for the caller to release, and its window (0 for the
// desktop's items).
func listedElement(pid int, wid uint32, id int) (*comObject, hwnd, error) {
	if Quiet(pid) {
		return nil, 0, ErrQuiet
	}
	var h hwnd
	if pid != 0 || wid != 0 {
		var err error
		if h, err = windowFor(pid, wid); err != nil {
			return nil, 0, err
		}
	}
	if _, err := automation(); err != nil {
		return nil, 0, err
	}
	reg := windowRegistry(pid, wid)
	reg.mu.Lock()
	defer reg.mu.Unlock()
	el, err := reg.element(id)
	if err != nil {
		return nil, 0, err
	}
	el.addRef()
	return el, h, nil
}

// AXPerform runs an action on an element: "AXPress" selects, invokes, toggles or expands
// it, the first it supports; "AXIncrement" and "AXDecrement" step a slider, in a page with
// the arrow keys: Chromium writes a value only where text is typed, so its sliders and the
// parts of a date stayed as they were.
func (t Target) AXPerform(id int, action string) error {
	pid, wid := t.PID, t.Window

	action = "AX" + strings.TrimPrefix(action, "AX")
	if step := action == "AXIncrement" || action == "AXDecrement"; step {
		if n, err := AXInfo(pid, wid, id); err == nil && n.Web && !n.TextInput && t.AXFocus(id) == nil {
			const vkUp, vkDown = 0x26, 0x28
			key := vkUp
			if action == "AXDecrement" {
				key = vkDown
			}
			to, err := PrepareKey(pid, false)
			if err != nil {
				return err
			}
			if now, err := AXInfo(pid, wid, id); err != nil || !now.Focused {
				return errors.New("the control lost keyboard focus")
			}
			if err := t.check(); err != nil {
				return err
			}
			KeyEvent(to, key, 0, true)
			KeyEvent(to, key, 0, false)
			return nil
		}
	}
	if action == "AXPress" {
		if el, h, err := listedElement(pid, wid, id); err == nil && h != 0 {
			done, err := t.pressPosted(el, h)
			el.release()
			if done {
				return err
			}
		}
	}
	var shown map[hwnd]bool
	if pid == 0 && wid == 0 { // a desktop item: what it opens comes forward, as from a click
		shown = shownWindows()
	}
	err := withElement(pid, wid, id, func(el *comObject) error {
		if err := t.check(); err != nil {
			return err
		}
		switch action {
		case "AXPress":
			return invoke(el)
		case "AXIncrement", "AXDecrement":
			return stepRange(el, action == "AXIncrement")
		}
		return fmt.Errorf("the action %s is not available on Windows", action)
	})
	if err == nil && shown != nil {
		frontOpened(shown)
	}
	return err
}

// shownWindows are the top-level windows on screen.
func shownWindows() map[hwnd]bool {
	m := map[hwnd]bool{}
	for _, h := range enumWindows() {
		if h.visible() && !h.cloaked() {
			m[h] = true
		}
	}
	return m
}

// frontOpened brings forward a window a desktop item opened. A click on a notification
// icon lets its program's flyout take the foreground; a press through UI Automation does
// not, and a flyout without it does not close when the user clicks elsewhere (UCU's own
// panel stayed open, 2026-12-12). The press was allowed to take the focus.
func frontOpened(before map[hwnd]bool) {
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		for _, h := range enumWindows() {
			if before[h] || !h.visible() || h.cloaked() || h.exStyle()&(wsExTransparent|wsExNoActivate) != 0 {
				continue
			}
			if r := h.rect(); r.Right <= r.Left || r.Bottom <= r.Top {
				continue
			}
			time.Sleep(300 * time.Millisecond) // what opened it settles first
			if h.visible() && foregroundWindow().root() != h.root() {
				forceForeground(h)
			}
			return
		}
	}
}

// AXSetValue writes an element's value.
func (t Target) AXSetValue(id int, value string) error {
	pid, wid := t.PID, t.Window

	return withElement(pid, wid, id, func(el *comObject) error {
		if err := t.check(); err != nil {
			return err
		}
		return setValue(el, value)
	})
}

// AXFocus moves keyboard focus inside the app to an element, without activating the app.
// UI Automation's SetFocus activates the window (a classic edit control came forward:
// 2026-12-12), so a control with a window of its own gets the focus from a thread attached
// to its app's input, outside the shield: Windows refuses the focus to a control whose
// top-level window is disabled (Notepad's editor never took it). Other elements get it
// while the app's window cannot come forward, except in Chromium, which answers a focus
// request in a window that is not active by activating it, disabled or not: Chrome came
// forward and the user's idle time was reset, where a click on its address bar focused it
// with neither (2026-12-12). The caller clicks when this fails.
func (t Target) AXFocus(id int) error {
	pid, wid := t.PID, t.Window

	el, h, err := listedElement(pid, wid, id)
	if err != nil {
		return err
	}
	defer el.release()
	if c := nativeWindow(el); c != 0 && c.root() != c {
		if err := t.check(); err != nil {
			return err
		}
		noteExplorerClick(c.root(), c)
		return focusWithin(c)
	}
	if root := h.rootOwner(); root.chromium() && foregroundWindow().rootOwner() != root {
		if n, err := AXInfo(pid, wid, id); err == nil && n.Web && !n.TextInput {
			if err := t.check(); err != nil {
				return err
			}
			return focusInPage(root, n)
		}
		return errors.New("focusing an element of a Chromium window from the background brings the window forward")
	}
	if err := shielded(h, func() error {
		if err := t.check(); err != nil {
			return err
		}
		return focus(el)
	}); err != nil {
		return err
	}
	// UIA SetFocus on a background WinUI island (such as File Explorer's address bar) can
	// briefly activate the window; putting the user's window back clears the thread's focus,
	// leaving nothing focused even though SetFocus succeeded (Windows 11, 2026-12-21).
	// Re-attach thread focus to the XAML island hosting the element; if the field still does
	// not hold focus, report the miss so click falls back to a background pointer click.
	if root := h.rootOwner(); root != 0 {
		cur := focusIn(root)
		if cur == 0 && root.class() == "CabinetWClass" {
			if n, err := AXInfo(pid, wid, id); err == nil && n.W > 0 && n.H > 0 {
				if island := deepestChild(root, int32(math.Round(n.X+n.W/2)), int32(math.Round(n.Y+n.H/2))); isExplorerIsland(island) {
					_ = focusWithin(island)
					cur = focusIn(root)
				}
			}
		}
		if cur == 0 {
			return errors.New("the field did not take the focus")
		}
		if root.class() == "CabinetWClass" {
			if n, err := AXInfo(pid, wid, id); err == nil && n.TextInput && !n.Focused {
				return errors.New("the field did not take the focus")
			}
			noteExplorerClick(root, cur)
		}
	}
	return nil
}

// focusWithin gives a control the keyboard focus inside its own app. Its thread is not in
// front, so the app's active window changes without the app coming forward. A control that
// has the focus is left alone: Notepad's editor, in a thread of its own whose input is
// joined to its window's, read as unfocused after this, though a click had just put the
// caret in it, and the click that followed moved the caret (2026-12-12).
func focusWithin(h hwnd) error {
	if h.holdsFocus() {
		return nil
	}
	return takeFocus(h)
}

func takeFocus(h hwnd) error {
	user := userFront{front: settledForeground(), target: h}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	_, tid := h.pidTID()
	self := windows.GetCurrentThreadId()
	// Attaching input queues can already change the foreground. Pass on permission
	// while the original window is still known (Explorer, 2026-12-13).
	if user.front != 0 {
		procAllowSetForegroundWindow.Call(uintptr(user.front.pid()))
		// The first control of a window to get the focus makes the window its app's active one,
		// and a .NET window then came forward for 35 to 40 ms (Windows 11, 2026-12-14). keep
		// lets go of it, a twentieth of a second later.
		user.locked = user.front.rootOwner() != h.rootOwner() && lockFront()
	}
	if r, _, _ := procAttachThreadInput.Call(uintptr(self), uintptr(tid), 1); r == 0 {
		if user.locked {
			unlockFront()
		}
		return errors.New("could not reach the app's input")
	}
	if h.holdsFocus() { // a window that has the focus hears nothing when it gets it again
		procSetFocus.Call(0)
	}
	procSetFocus.Call(uintptr(h))
	procAttachThreadInput.Call(uintptr(self), uintptr(tid), 0)
	user.keep()
	if !h.holdsFocus() {
		gi, _ := threadInfo(tid)
		debugf("%s did not take the focus; %s has it", h.class(), gi.hwndFocus.class())
		return errors.New("the control did not take the focus")
	}
	return nil
}

// AXInsertText puts text in place of the element's selection, or at its caret: a classic
// edit control takes it as a paste would; other elements have their value rewritten, as
// UI Automation has no insertion without key events. Rewriting a classic multi-line box
// emptied it for a moment, which its app heard (2026-12-12).
func (t Target) AXInsertText(id int, text string) error {
	pid, wid := t.PID, t.Window

	return withElement(pid, wid, id, func(el *comObject) error {
		if h := classicEdit(el); h != 0 {
			if err := t.check(); err != nil {
				return err
			}
			return replaceSelection(h, text)
		}
		v, has := currentValue(el)
		if !has {
			return errNoPattern
		}
		before, selected, after, ok := selection(el)
		if !ok {
			before, selected, after = v, "", "" // no caret to go by: the text goes at the end
		}
		head, tail, fits := aroundSelection(v, before, selected, after)
		if !fits {
			return errors.New("the field does not tell where its caret is")
		}
		if err := t.check(); err != nil {
			return err
		}
		if err := setValue(el, head+text+tail); err != nil {
			return err
		}
		atEnd := tail == "" && currentText(el, propFrameworkID) == "Chrome" // where it leaves the caret
		if password := currentProp(el, propIsPassword); ok && !atEnd && !password.boolean() {
			if err := caretAfter(el, head+text, tail); err != nil {
				debugf("the caret was not put after the text written: %v", err)
			}
		}
		return nil
	})
}

// AXSpliceValue is AXInsertText: on Windows both rewrite the value.
func (t Target) AXSpliceValue(id int, text string) error {
	return t.AXInsertText(id, text)
}

// stepRange moves a slider or spinner by its small change.
func stepRange(el *comObject, up bool) error {
	p := pattern(el, patRangeValue)
	if p == nil {
		return errNoPattern
	}
	defer p.release()
	var now, step float64
	p.call(4, uintptr(unsafe.Pointer(&now)))
	p.call(9, uintptr(unsafe.Pointer(&step)))
	if step == 0 {
		step = 1
	}
	if !up {
		step = -step
	}
	return hrResult("setting the value", p.call(3, uintptr(math.Float64bits(now+step))))
}
