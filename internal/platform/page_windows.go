package platform

import (
	"errors"
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// What a Chromium window and its page do only through the older accessibility interface
// (IAccessible): tell whether anything in the window has the keyboard, give it back to the
// page, and click in the page without the window coming forward. Measured with two windows
// of one test Chrome, the user in the other (2026-12-12): posted presses and all ways of
// giving the focus brought the window in front within 15 ms, with the foreground locked,
// the window disabled or not activatable; a default action and a written value did not.

// BesideUser reports whether the user is in another window of the browser a window belongs
// to: one process, which Windows lets bring any of its windows forward, so a press or the
// keyboard focus here puts this window in front of theirs.
func BesideUser(wid uint32) bool {
	h, front := hwnd(wid), settledForeground()
	return h.rootOwner().chromium() && front != 0 && front.pid() == h.pid() && front.rootOwner() != h.rootOwner()
}

var (
	iidAccessible                  = windows.GUID{Data1: 0x618736e0, Data2: 0x3c3d, Data3: 0x11cf, Data4: [8]byte{0x81, 0x0c, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	procAccessibleObjectFromWindow = windows.NewLazySystemDLL("oleacc.dll").NewProc("AccessibleObjectFromWindow")
)

// IAccessible methods.
const (
	accChildCount      = 8
	accChild           = 9
	accFocus           = 18
	accSelect          = 21
	accLocation        = 22
	accHitTest         = 24
	accDoDefaultAction = 25
)

func accessibleOf(h hwnd) (*comObject, error) {
	const objidClient = 0xFFFFFFFC
	comInit()
	var acc *comObject
	hr, _, _ := procAccessibleObjectFromWindow.Call(uintptr(h), objidClient, uintptr(unsafe.Pointer(&iidAccessible)), uintptr(unsafe.Pointer(&acc)))
	if failed(hr) || acc == nil {
		return nil, hrError("reading the page", hr)
	}
	return acc, nil
}

// itself names the object a method is called on, not a child of it.
var itself = &variant{vt: vtI4}

// answer is the element a method put in v, with a reference of its own: acc for the object
// itself, nil for none.
func answer(acc *comObject, v *variant) *comObject {
	const vtDispatch = 9
	switch {
	case v.vt == vtI4:
		acc.addRef()
		return acc
	case v.vt == vtDispatch && v.ptr != nil:
		found := (*comObject)(v.ptr)
		defer found.release()
		return found.queryInterface(&iidAccessible)
	}
	return nil
}

// pageAt is the window of the page a Chromium window shows at a point.
func pageAt(root hwnd, x, y float64) hwnd {
	for _, c := range enumChildren(root) {
		if c.class() == "Chrome_RenderWidgetHostHWND" && c.visible() {
			if r := c.rect(); int32(x) >= r.Left && int32(x) < r.Right && int32(y) >= r.Top && int32(y) < r.Bottom {
				return c
			}
		}
	}
	return 0
}

// ModifiedPagePress requires a real page pointer event. Chromium's UI Automation
// AddToSelection called a custom ARIA option's default click without Ctrl (2026-12-13).
func ModifiedPagePress(wid uint32, node *Node, x, y float64, flags uint64) (bool, error) {
	root := hwnd(wid)
	if flags&(FlagControl|FlagShift) == 0 || !root.chromium() {
		return false, nil
	}
	page := pageAt(root, x, y)
	if page == 0 && (node == nil || !node.Web) {
		return false, nil
	}
	if page == 0 || root.iconic() || BesideUser(wid) || flags & ^uint64(FlagControl|FlagShift) != 0 {
		return true, errors.New("no click was sent: this page cannot receive the requested modifiers from here; make the item visible and retry with foreground=true after the user pauses")
	}
	return true, nil
}

// bounds is where an element is on screen.
func bounds(el *comObject) (x, y, w, h float64, err error) {
	var l, t, width, height int32
	hr := el.call(accLocation, uintptr(unsafe.Pointer(&l)), uintptr(unsafe.Pointer(&t)), uintptr(unsafe.Pointer(&width)), uintptr(unsafe.Pointer(&height)), uintptr(unsafe.Pointer(itself)))
	return float64(l), float64(t), float64(width), float64(height), hrResult("finding the element", hr)
}

// liesIn reports whether an element lies in n.
func liesIn(el *comObject, n *Node) bool {
	const slack = 2
	x, y, w, h, err := bounds(el)
	return err == nil && w > 0 && h > 0 && x >= n.X-slack && y >= n.Y-slack && x+w <= n.X+n.W+slack && y+h <= n.Y+n.H+slack
}

// partIn is the part of an element that lies in n, or nil. At a point in a control the
// browser draws itself Chromium names the whole control: the year of a date field was taken
// for covered by that field (AXNodeObject::AccessibilityHitTest, 2026-12-12).
func partIn(el *comObject, n *Node, deep int) *comObject {
	var count int32
	if failed(el.call(accChildCount, uintptr(unsafe.Pointer(&count)))) {
		return nil
	}
	for i := int32(1); i <= min(count, 40); i++ {
		which := &variant{vt: vtI4}
		*(*int32)(unsafe.Pointer(&which.ptr)) = i
		var found *comObject
		if failed(el.call(accChild, uintptr(unsafe.Pointer(which)), uintptr(unsafe.Pointer(&found)))) || found == nil {
			continue
		}
		child := found.queryInterface(&iidAccessible)
		found.release()
		if child == nil {
			continue
		}
		if liesIn(child, n) {
			return child
		}
		if deep > 1 {
			if part := partIn(child, n, deep-1); part != nil {
				child.release()
				return part
			}
		}
		child.release()
	}
	return nil
}

// pageElement is the element of a page shown at a point, which must lie in n: the element
// UI Automation names, or a part of it.
func pageElement(root hwnd, n *Node, x, y float64) (*comObject, error) {
	page := pageAt(root, x, y)
	if page == 0 {
		return nil, errors.New("no page is shown at that point")
	}
	acc, err := accessibleOf(page)
	if err != nil {
		return nil, err
	}
	defer acc.release()
	at := func() *comObject {
		el := acc
		el.addRef()
		for range 20 {
			var hit variant
			if hr := el.call(accHitTest, uintptr(int32(x)), uintptr(int32(y)), uintptr(unsafe.Pointer(&hit))); failed(hr) || hit.vt == vtI4 {
				break
			}
			next := answer(el, &hit)
			if next == nil {
				break
			}
			el.release()
			el = next
		}
		return el
	}
	// Chromium answers from what it knew, and asks the page for the next time.
	at().release()
	time.Sleep(60 * time.Millisecond)
	el := at()
	if liesIn(el, n) {
		return el, nil
	}
	defer el.release()
	if part := partIn(el, n, 3); part != nil {
		return part, nil
	}
	return nil, fmt.Errorf("something else of the page is at (%.0f,%.0f), over the element", x, y)
}

// PageShows reports whether a page shows an element of it at a point, as the page says.
func PageShows(pid int, wid uint32, n *Node, x, y float64) bool {
	el, err := pageElement(hwnd(wid), n, x, y)
	if err != nil {
		return false
	}
	el.release()
	return true
}

// AXClick clicks an element of a page at a point with the element's default action: the page
// gets pointerdown, mousedown, mouseup and click, and counts them as the user's (Chromium's
// kDoDefault), and a field becomes the one its page types into.
func AXClick(wid uint32, n *Node, x, y float64) error {
	root := hwnd(wid)
	el, err := pageElement(root, n, x, y)
	if err != nil {
		return err
	}
	defer el.release()
	mayFlash(root)
	defer mayFlash(root)
	return hrResult("clicking the element", el.call(accDoDefaultAction, uintptr(unsafe.Pointer(itself))))
}

// focusInPage gives a control of a page in the background the focus without a press, which
// opens a drop-down list. The browser asks to come forward for it only when its page does
// not have the window's keyboard yet.
func focusInPage(root hwnd, n *Node) error {
	if BesideUser(uint32(root)) {
		return errors.New("focusing an element here would bring the window in front of the user's")
	}
	el, err := pageElement(root, n, n.X+n.W/2, n.Y+n.H/2)
	if err != nil {
		return err
	}
	defer el.release()
	focusPage(root)
	return takeAccFocus(root, el)
}

// restorePageFocus asks Chromium's FocusManager to restore its stored view without
// calling SetForegroundWindow or triggering COM/MSAA activation.
func restorePageFocus(root hwnd) {
	const waActive = 1
	sendWait(root, wmActivate, waActive, 0)
	sendWait(root, wmSetFocus, 0, 0)
	flush(root, 1)
}

func takeAccFocus(root hwnd, el *comObject) error {
	const takeFocus = 1
	user := holdFront(root)
	hr := el.call(accSelect, takeFocus, uintptr(unsafe.Pointer(itself)))
	flush(root, 1)
	if user.keep() {
		// Putting the user's window back sent Chromium WM_ACTIVATE(WA_INACTIVE), which
		// cleared the focus accSelect just gave it (2026-12-18). Restore it quietly.
		restorePageFocus(root)
	}
	return hrResult("focus", hr)
}

// focusPage gives the page of a Chromium window behind the user's the keyboard when nothing
// in the window has it. Sent back from the front, such a window takes the keyboard from its
// page and drops every key posted after (form fields and Ctrl+L stayed without effect,
// 2026-12-12); the page itself goes on naming the same element as focused. That element is
// given the focus it has, which the page does not hear of, and the window the keyboard.
func focusPage(root hwnd) { givePageKeys(root, false) }

// PageTakesKeys gives a Chromium window's page the keyboard also when the browser's own bar
// has it, as the press of a click in the page does and an accessibility press does not: after
// Ctrl+L and Escape, a button of the page was pressed and the text typed next went into the
// address field, for which Chrome asked its search engine (2026-12-12). It goes before the
// press, which may move the page's own focus.
func PageTakesKeys(wid uint32) { givePageKeys(hwnd(wid).rootOwner(), true) }

// IntoView is for where the window lists elements of a page that the page does not show.
func IntoView(pid int, wid uint32, n *Node) *Node { return n }

// BarHasKeys is for where a press leaves the keyboard with the browser's own bar; here
// PageTakesKeys gives it to the page.
func BarHasKeys(pid int, wid uint32) bool { return false }

func givePageKeys(root hwnd, fromBar bool) {
	if !root.chromium() || root.iconic() || BesideUser(uint32(root)) || foregroundWindow().rootOwner() == root.rootOwner() {
		return
	}
	focused := func(h hwnd) (acc, el *comObject) {
		acc, err := accessibleOf(h)
		if err != nil {
			return nil, nil
		}
		var v variant
		if failed(acc.call(accFocus, uintptr(unsafe.Pointer(&v)))) {
			return acc, nil
		}
		return acc, answer(acc, &v)
	}
	r := root.rect()
	page := pageAt(root, float64(r.Left+r.Right)/2, float64(r.Top+r.Bottom)/2)
	if page == 0 {
		return
	}
	win, el := focused(root)
	defer win.release()
	if win == nil { // not to be read
		return
	}
	if el != nil { // the page has it, or the bar
		_, y, _, h, err := bounds(el)
		el.release()
		if inBar := err == nil && y >= float64(r.Top) && y+h/2 < float64(page.rect().Top); !fromBar || !inBar {
			return
		}
	} else {
		// Try restoring Chromium's stored focus view via window messages first: MSAA
		// accSelect(SELFLAG_TAKEFOCUS) can activate Chrome even when another app is in front,
		// and putting the user's window back immediately clears the page focus again (2026-12-18).
		restorePageFocus(root)
		if w2, e2 := focused(root); w2 != nil {
			w2.release()
			if e2 != nil {
				e2.release()
				debugf("the page of %s regained focus via WM_ACTIVATE/WM_SETFOCUS", root.class())
				return
			}
		}
	}
	doc, el := focused(page)
	defer doc.release()
	if el == nil {
		return
	}
	defer el.release()
	err := takeAccFocus(root, el)
	debugf("the page of %s did not have the keyboard; given to it: %v", root.class(), err)
}
