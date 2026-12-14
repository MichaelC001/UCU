package platform

/*
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"errors"
	"log"
	"strings"
	"time"
)

// AXFocus moves keyboard focus inside the app to an element, without activating the app.
func (t Target) AXFocus(id int) error {
	pid, wid := t.PID, t.Window

	if Quiet(pid) {
		return ErrQuiet
	}
	n, err := AXInfo(pid, wid, id)
	if err != nil {
		return err
	}
	if n.Web && focusBringsForward(pid) {
		if n.TextInput {
			return errors.New("focus given to a field of this page brings its browser forward; a click does not")
		}
		return t.focusInPage(n)
	}
	if err := t.check(); err != nil {
		return err
	}
	if err := axFocus(pid, wid, id); err != nil {
		return err
	}
	if n.Web || !n.TextInput {
		return nil
	}
	// The name of a file in Finder answers that it took the focus and did not: a click does
	// what was meant, it selects the file (macOS 27.2, 2026-12-13).
	if !focusedSoon(pid, wid, id, 200*time.Millisecond) {
		return errors.New("the field did not take the focus")
	}
	return nil
}

func axFocus(pid int, wid uint32, id int) error {
	var cerr *C.char
	if C.ucu_ax_focus(C.int(pid), C.uint32_t(wid), C.int(id), &cerr) == 0 {
		return takeError(cerr, "focus failed")
	}
	return nil
}

func focusedSoon(pid int, wid uint32, id int, within time.Duration) bool {
	for deadline := time.Now().Add(within); ; time.Sleep(20 * time.Millisecond) {
		if n, err := AXInfo(pid, wid, id); err == nil && n.Focused {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// focusBringsForward reports an app whose pages bring it in front of the user's when one of
// their elements is given the focus through accessibility. Safari does so each time once it
// was in front, for good after the third time in ten seconds, as it is not sent back more
// often (macOS 27.2, 2026-12-13). A click in a field and Tab from there leave it behind.
func focusBringsForward(pid int) bool {
	if Chromium(pid) || FrontmostPID() == pid {
		return false
	}
	app, ok := AppByPID(pid)
	return ok && !strings.HasPrefix(app.BundleID, "org.mozilla.")
}

// maxTabs is how far from a text field an element that takes no click (a list, which would
// open) is reached by Tab.
const maxTabs = 8

// focusInPage gives the focus to an element of a page that is no text field: with Tab from
// what has the focus or from the text field before it, or back from the one after it. The
// app is sent back at once when neither does it and it comes forward for its focus.
func (t Target) focusInPage(n *Node) error {
	pid, wid := t.PID, t.Window
	if n.Focused {
		return nil
	}
	if snap, err := AXSnapshot(pid, wid, 400, 0, 0); err == nil {
		place := map[int]int{}
		for i, m := range snap.Nodes {
			place[m.ID] = i
		}
		if at, ok := place[n.ID]; ok {
			here := -1
			if f := AXFocused(pid, wid); f != nil && f.Web {
				if i, listed := place[f.ID]; listed && i < at {
					here = i
				}
			}
			before, after := -1, -1
			for i, m := range snap.Nodes {
				if !m.Web || !m.TextInput || m.Disabled || m.Rich || m.Sub == "AXSecureTextField" || m.W < 4 || m.H < 4 {
					continue
				}
				if i < at {
					before = i
				} else if after < 0 {
					after = i
				}
			}
			tabs := func(flags uint64) bool { return t.tabTo(n.ID, flags) }
			switch {
			case here >= before && here >= 0 && tabs(0):
				return nil
			case before >= 0 && t.clickInto(&snap.Nodes[before]) && tabs(0):
				return nil
			case after >= 0 && t.clickInto(&snap.Nodes[after]) && tabs(FlagShift):
				return nil
			}
		}
	}
	user := KeyboardPID()
	if err := t.check(); err != nil {
		return err
	}
	if err := axFocus(pid, wid, n.ID); err != nil {
		return err
	}
	for deadline := time.Now().Add(400 * time.Millisecond); user != 0 && user != pid && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if FrontmostPID() == pid {
			_ = Activate(user, 0)
			NotePutBack(pid)
			log.Printf("pid %d came forward for the focus of its page; gave the keyboard back to pid %d", pid, user)
			break
		}
	}
	return nil
}

func (t Target) clickInto(n *Node) bool {
	pid, wid := t.PID, t.Window
	n = IntoView(pid, wid, n)

	wins, _ := Windows(pid)
	for _, w := range wins {
		if w.ID == wid {
			t.OriginX, t.OriginY = w.X, w.Y
		}
	}
	x, y := n.X+n.W/2, n.Y+n.H/2
	if axHits(pid, wid, n.ID, x, y, 2) == 0 { // something lies over it
		return false
	}
	return Click(t, x, y, 0, 1, true, false) == nil && focusedSoon(pid, wid, n.ID, 400*time.Millisecond)
}

// tabTo presses Tab until the element has the focus. Each press waits for the focus to move:
// keys sent on while it has not would go past the element.
func (t Target) tabTo(id int, flags uint64) bool {
	pid, wid := t.PID, t.Window
	for range maxTabs {
		was := 0
		if f := AXFocused(pid, wid); f != nil {
			was = f.ID
		}
		to, _ := PrepareKey(pid, false)
		if t.check() != nil {
			return false
		}
		KeyEvent(to, KeyTab, flags, true)
		time.Sleep(12 * time.Millisecond)
		KeyEvent(to, KeyTab, flags, false)
		moved := false
		for deadline := time.Now().Add(400 * time.Millisecond); !moved && time.Now().Before(deadline); {
			time.Sleep(20 * time.Millisecond)
			if n, err := AXInfo(pid, wid, id); err == nil && n.Focused {
				return true
			}
			f := AXFocused(pid, wid)
			moved = f != nil && f.ID != was
		}
		if !moved {
			return false
		}
	}
	return false
}

// setPageField writes a field of a WebKit page. The field gets the focus first: a write to
// one for numbers went into the field that had it, and replaced what that held (Safari, macOS
// 27.2, 2026-12-13).
func (t Target) setPageField(n *Node, value string) error {
	pid, wid := t.PID, t.Window
	now, err := AXInfo(pid, wid, n.ID)
	if err != nil {
		return err
	}
	if !now.Focused && !t.clickInto(n) {
		return errors.New("the field did not take the focus, so nothing was written")
	}
	if err := t.check(); err != nil {
		return err
	}
	return axSetValue(pid, wid, n.ID, value)
}
