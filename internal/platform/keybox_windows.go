package platform

import (
	"errors"
	"strings"
	"sync"
	"time"
)

// Keys go to the control that has the focus, also when its tab is no longer the one shown:
// "New tab" pressed in Notepad behind the user showed a new text box and left the focus in
// the one before, and the keys that followed changed the user's own text there
// (Windows 11, 2026-12-13).

// settledBoxes are the boxes found to be the ones shown since KeysFor, by the window they are in.
var settledBoxes sync.Map

// KeysLand has the keys of a window go to a text box that is shown, or tells why they would
// not; then none may be sent. Call it before every key: where two boxes lie in one place, it
// reads the window's elements, once for each box after KeysFor.
func KeysLand(pid int, wid uint32) error {
	if w, ok := keyWindows.Load(pid); ok && w.(hwnd).valid() {
		wid = uint32(w.(hwnd)) // a dialog over the window, when the field is in it
	}
	win := hwnd(wid).root()
	for try := 0; ; try++ {
		at := focusIn(win)
		if at == 0 {
			// Nothing in the window has the focus: the keys went nowhere, and the text of a tab
			// just opened stayed empty (Notepad, 2026-12-14).
			box := mainBox(win)
			if box == 0 {
				return nil
			}
			err := takeFocus(box)
			debugf("nothing had the focus, now the %s: %v", box.class(), err)
			if err == nil && try < 4 {
				continue
			}
			if try < 2 {
				time.Sleep(100 * time.Millisecond) // a new tab's box may not be ready yet
				continue
			}
			return errors.New("nothing in the window has the keyboard focus, and its text box did not take it, so keys would go nowhere; click in the text box first")
		}
		if at == win {
			return nil
		}
		to, stale := shownBox(pid, wid, at)
		switch {
		case !stale:
			return nil
		case to == 0 || try == 2:
			return errors.New("the keyboard focus is in a text box that is not shown, as one of another tab, and could not be moved to one that is; click in the field first, or name it")
		}
		err := takeFocus(to)
		debugf("the focus was in a %s that is not shown, now in the one that is: %v", at.class(), err)
		time.Sleep(50 * time.Millisecond) // an app may put it back
	}
}

// KeysIn tells whether the keys of an element's window go into the element: false only for
// an edit control that certainly does not have the focus.
func KeysIn(pid int, wid uint32, id int) bool {
	el, _, err := listedElement(pid, wid, id)
	if err != nil {
		return true
	}
	defer el.release()
	h := classicEdit(el)
	return h == 0 || h.root() == h || h.holdsFocus()
}

// shownBox tells whether the control that has the focus is out of sight, and the one of its
// kind shown instead of it, 0 for none. Only what is certain counts: programs take keys in
// windows without a size (Java, XAML), and a field scrolled away still is the right one.
func shownBox(pid int, wid uint32, at hwnd) (to hwnd, stale bool) {
	kind := at.baseClass()
	if plainControl(kind) {
		return 0, false
	}
	edit := textBox(kind)
	seen := at.visible() && !at.empty()
	var same, over []hwnd // of its kind: all that are shown, and those in its place
	above, passed := hwnd(0), false
	for _, c := range enumChildren(at.root()) { // front to back
		if c == at {
			passed = true
			continue
		}
		if !c.visible() || c.empty() || !c.enabled() || c.baseClass() != kind {
			continue
		}
		same = append(same, c)
		if c.covers(at) {
			over = append(over, c)
			if !passed && above == 0 {
				above = c
			}
		}
	}
	if !seen {
		switch {
		case !edit && at.empty():
			return 0, false
		case len(over) == 1:
			return over[0], true
		case len(same) == 1:
			return same[0], true
		case at.root().class() == "CabinetWClass":
			if list := explorerList(at); list != 0 {
				return list, true
			}
		}
		return 0, edit && !at.empty()
	}
	if !edit || len(over) == 0 {
		return 0, false
	}
	if box, ok := settledBoxes.Load(at.root()); ok && box == at {
		return 0, false
	}
	listed := listedBoxes(pid, wid)
	if !listed[at] {
		for _, c := range over {
			if listed[c] {
				return c, true
			}
		}
	}
	if above != 0 && (listed[above] || !listed[at]) {
		return above, true
	}
	settledBoxes.Store(at.root(), at)
	return 0, false
}

// mainBox is the text box shown over most of a window, the front one when there are several, or
// 0: keys without a field are meant for it, as in an editor. A smaller one may be a search
// field, which shortcuts are not for. Dialogs and File Explorer see to their focus elsewhere
// (keyTarget, explorerKeys).
func mainBox(win hwnd) hwnd {
	if c := win.class(); c == dialogClass || c == "CabinetWClass" {
		return 0
	}
	area := func(h hwnd) int64 { r := h.rect(); return int64(r.Right-r.Left) * int64(r.Bottom-r.Top) }
	for _, c := range enumChildren(win) { // front to back
		if c.visible() && c.enabled() && textBox(c.baseClass()) && area(c)*2 > area(win) {
			return c
		}
	}
	return 0
}

// plainControl is a control that takes no text: a button a setup program has hidden may
// keep the focus, and the dialog still takes Return and Escape.
func plainControl(class string) bool {
	switch class {
	case "button", "static", "listbox", "combolbox", "scrollbar", dialogClass:
		return true
	}
	return strings.HasPrefix(class, "sys") || strings.HasPrefix(class, "msctls_")
}

func textBox(class string) bool { return class == "edit" || strings.HasPrefix(class, "richedit") }

func (h hwnd) empty() bool {
	r := h.rect()
	return r.Right-r.Left <= 1 || r.Bottom-r.Top <= 1
}

// covers reports whether a window lies over most of another.
func (h hwnd) covers(o hwnd) bool {
	a, b := h.rect(), o.rect()
	w := int64(min(a.Right, b.Right)) - int64(max(a.Left, b.Left))
	t := int64(min(a.Bottom, b.Bottom)) - int64(max(a.Top, b.Top))
	return w > 0 && t > 0 && w*t*10 >= int64(b.Right-b.Left)*int64(b.Bottom-b.Top)*8
}

// listedBoxes are the edit controls among a window's elements.
func listedBoxes(pid int, wid uint32) map[hwnd]bool {
	boxes := map[hwnd]bool{}
	snap, err := AXSnapshot(pid, wid, 2000, 0, 0)
	if err != nil {
		return boxes
	}
	for _, n := range snap.Nodes {
		if n.Role != "AXTextArea" && n.Role != "AXTextField" && !n.TextInput {
			continue
		}
		if el, _, err := listedElement(pid, wid, n.ID); err == nil {
			boxes[classicEdit(el)] = true
			el.release()
		}
	}
	return boxes
}
