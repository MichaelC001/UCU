package platform

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// UI Automation: the client object, the cache request every window is read with, and the
// element and pattern methods UCU calls. A window is read in one cross-process request
// (BuildUpdatedCache over its whole subtree); everything after that reads the cache.

var (
	// CUIAutomation8: the older CUIAutomation class answers only IUIAutomation, and asking
	// it for IUIAutomation2 failed with E_NOINTERFACE (Windows 11 23H2, 2026-12-12).
	clsidCUIAutomation8 = windows.GUID{Data1: 0xe22ad333, Data2: 0xb25f, Data3: 0x460c, Data4: [8]byte{0x83, 0xd0, 0x05, 0x81, 0x10, 0x73, 0x95, 0xc9}}
	iidIUIAutomation2   = windows.GUID{Data1: 0x34723aff, Data2: 0x0c9d, Data3: 0x49d0, Data4: [8]byte{0x98, 0x96, 0x7a, 0xb5, 0x2d, 0xf8, 0xcd, 0x8a}}
)

// IUIAutomation(2) methods.
const (
	uiaElementFromHandle       = 6
	uiaGetFocusedElement       = 8
	uiaGetControlViewWalker    = 14
	uiaGetControlViewCondition = 18
	uiaCreateCacheRequest      = 20
	uiaPutAutoSetFocus         = 59
	uiaPutConnectionTimeout    = 61
	uiaPutTransactionTimeout   = 63
)

// IUIAutomationElement methods.
const (
	elSetFocus                = 3
	elBuildUpdatedCache       = 9
	elGetCurrentPropertyValue = 10
	elGetCachedPropertyValue  = 12
	elGetCurrentPattern       = 16
	elGetCachedChildren       = 19
	elGetCurrentControllerFor = 48
)

// Property ids.
const (
	propRuntimeID         = 30000
	propBounds            = 30001
	propProcessID         = 30002
	propControlType       = 30003
	propName              = 30005
	propHasKeyboardFocus  = 30008
	propIsEnabled         = 30010
	propAutomationID      = 30011
	propClassName         = 30012
	propHelpText          = 30013
	propIsPassword        = 30019
	propNativeWindow      = 30020
	propIsOffscreen       = 30022
	propFrameworkID       = 30024
	propHasExpandCollapse = 30028
	propHasInvoke         = 30031
	propHasRangeValue     = 30033
	propHasScroll         = 30034
	propHasSelectionItem  = 30036
	propHasText           = 30040
	propHasToggle         = 30041
	propHasValue          = 30043
	propValue             = 30045
	propValueReadOnly     = 30046
	propRangeValue        = 30047
	propRangeMin          = 30049
	propRangeMax          = 30050
	propExpandState       = 30070
	propIsSelected        = 30079
	propToggleState       = 30086
	propAriaProperties    = 30102
	propIsDataValid       = 30103 // IsDataValidForForm
	propSizeOfSet         = 30153
)

var cachedProps = []int{
	propRuntimeID, propBounds, propControlType, propName, propHasKeyboardFocus, propIsEnabled,
	propAutomationID, propClassName, propHelpText, propIsPassword, propNativeWindow, propIsOffscreen,
	propFrameworkID, propHasExpandCollapse, propHasInvoke, propHasRangeValue, propHasScroll,
	propHasSelectionItem, propHasText, propHasToggle, propHasValue, propValue, propValueReadOnly,
	propRangeValue, propRangeMin, propRangeMax, propExpandState, propIsSelected, propToggleState,
	propIsDataValid, propSizeOfSet,
}

// Pattern ids and their methods.
const (
	patInvoke         = 10000
	patValue          = 10002
	patRangeValue     = 10003
	patScroll         = 10004
	patExpandCollapse = 10005
	patSelectionItem  = 10010
	patText           = 10014
	patToggle         = 10015
	patWindow         = 10009
	patTextEdit       = 10032

	treeScopeElement = 1
	treeScopeSubtree = 7
)

type uiaClient struct {
	obj     *comObject
	subtree *comObject // cache request: the whole subtree, control view
	element *comObject // cache request: one element
}

var (
	uiaOnce sync.Once
	uia     *uiaClient
	uiaErr  error
)

func automation() (*uiaClient, error) {
	uiaOnce.Do(func() {
		comInit()
		var obj *comObject
		hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidCUIAutomation8)), 0, 1, // CLSCTX_INPROC_SERVER
			uintptr(unsafe.Pointer(&iidIUIAutomation2)), uintptr(unsafe.Pointer(&obj)))
		if failed(hr) || obj == nil {
			uiaErr = hrError("starting UI Automation", hr)
			return
		}
		// Patterns would otherwise move keyboard focus to the element first, which brings
		// some apps forward. A hung app holds a call for these many milliseconds at most.
		obj.call(uiaPutAutoSetFocus, 0)
		obj.call(uiaPutConnectionTimeout, 2000)
		obj.call(uiaPutTransactionTimeout, 3000)
		c := &uiaClient{obj: obj}
		var err error
		if c.subtree, err = c.cacheRequest(treeScopeSubtree, cachedProps); err == nil {
			c.element, err = c.cacheRequest(treeScopeElement, cachedProps)
		}
		uia, uiaErr = c, err
	})
	return uia, uiaErr
}

func (c *uiaClient) cacheRequest(scope int, properties []int) (*comObject, error) {
	var req *comObject
	if hr := c.obj.call(uiaCreateCacheRequest, uintptr(unsafe.Pointer(&req))); failed(hr) {
		return nil, hrError("cache request", hr)
	}
	for _, p := range properties {
		req.call(3, uintptr(p)) // AddProperty
	}
	req.call(7, uintptr(scope)) // put_TreeScope
	var cond *comObject
	if hr := c.obj.call(uiaGetControlViewCondition, uintptr(unsafe.Pointer(&cond))); !failed(hr) && cond != nil {
		req.call(9, uintptr(unsafe.Pointer(cond))) // put_TreeFilter
		cond.release()
	}
	return req, nil
}

// fromWindow is the element of a window. Every element UCU has comes from here, so an app
// it must not ask (Quiet) is refused here, whatever the caller.
func (c *uiaClient) fromWindow(h hwnd) (*comObject, error) {
	if Quiet(h.pid()) {
		return nil, ErrQuiet
	}
	var el *comObject
	if hr := c.obj.call(uiaElementFromHandle, uintptr(h), uintptr(unsafe.Pointer(&el))); failed(hr) || el == nil {
		return nil, hrError("reading the window", hr)
	}
	return el, nil
}

// cache reads an element (and with the subtree request its descendants) in one request.
func (c *uiaClient) cache(el *comObject, req *comObject) (*comObject, error) {
	var out *comObject
	var hr uintptr
	for range 3 { // a provider that is busy building its tree answers on a later try
		if hr = el.call(elBuildUpdatedCache, uintptr(unsafe.Pointer(req)), uintptr(unsafe.Pointer(&out))); !failed(hr) && out != nil {
			return out, nil
		}
	}
	return nil, hrError("reading elements", hr)
}

func cachedChildren(el *comObject) []*comObject {
	var arr *comObject
	if hr := el.call(elGetCachedChildren, uintptr(unsafe.Pointer(&arr))); failed(hr) || arr == nil {
		return nil
	}
	defer arr.release()
	return elements(arr)
}

// elements are those of an IUIAutomationElementArray.
func elements(arr *comObject) []*comObject {
	var n int32
	arr.call(3, uintptr(unsafe.Pointer(&n)))
	out := make([]*comObject, 0, n)
	for i := range n {
		var child *comObject
		if !failed(arr.call(4, uintptr(i), uintptr(unsafe.Pointer(&child)))) && child != nil {
			out = append(out, child)
		}
	}
	return out
}

func cachedProp(el *comObject, id int) variant {
	var v variant
	el.call(elGetCachedPropertyValue, uintptr(id), uintptr(unsafe.Pointer(&v)))
	return v
}

func currentProp(el *comObject, id int) variant {
	var v variant
	el.call(elGetCurrentPropertyValue, uintptr(id), uintptr(unsafe.Pointer(&v)))
	return v
}

func currentText(el *comObject, id int) string {
	v := currentProp(el, id)
	defer v.clear()
	return v.str()
}

func pattern(el *comObject, id int) *comObject {
	var p *comObject
	if hr := el.call(elGetCurrentPattern, uintptr(id), uintptr(unsafe.Pointer(&p))); failed(hr) {
		return nil
	}
	return p
}

// uiaProps is what one cached element says about itself.
type uiaProps struct {
	key                        string // runtime id: the same element across reads
	controlType                int32
	name, value, help, auto    string
	class, framework           string
	x, y, w, h                 float64
	focused, enabled           bool
	password, offscreen        bool
	invoke, toggle, selectable bool
	expand, valuePat, text     bool
	rangeValue, scroll         bool
	readOnly, selected         bool
	validForm                  bool
	expandState, toggleState   int32
	sizeOfSet                  int32
	rangeNow, rangeMin         float64
	rangeMax                   float64
	hasRange                   bool
	window                     hwnd
}

func readProps(el *comObject) uiaProps {
	var p uiaProps
	get := func(id int, f func(v *variant)) {
		v := cachedProp(el, id)
		f(&v)
		v.clear()
	}
	get(propRuntimeID, func(v *variant) {
		ids := v.ints()
		parts := make([]string, len(ids))
		for i, n := range ids {
			parts[i] = fmt.Sprint(n)
		}
		p.key = strings.Join(parts, ".")
	})
	get(propBounds, func(v *variant) {
		if r := v.doubles(); len(r) == 4 && !math.IsInf(r[0], 0) {
			p.x, p.y, p.w, p.h = r[0], r[1], r[2], r[3]
		}
	})
	get(propControlType, func(v *variant) { p.controlType = v.i4() })
	get(propName, func(v *variant) { p.name = v.str() })
	get(propValue, func(v *variant) { p.value = v.str() })
	get(propHelpText, func(v *variant) { p.help = v.str() })
	get(propAutomationID, func(v *variant) { p.auto = v.str() })
	get(propClassName, func(v *variant) { p.class = v.str() })
	get(propFrameworkID, func(v *variant) { p.framework = v.str() })
	get(propHasKeyboardFocus, func(v *variant) { p.focused = v.boolean() })
	get(propIsEnabled, func(v *variant) { p.enabled = v.boolean() })
	get(propIsPassword, func(v *variant) { p.password = v.boolean() })
	get(propIsOffscreen, func(v *variant) { p.offscreen = v.boolean() })
	get(propHasInvoke, func(v *variant) { p.invoke = v.boolean() })
	get(propHasToggle, func(v *variant) { p.toggle = v.boolean() })
	get(propHasSelectionItem, func(v *variant) { p.selectable = v.boolean() })
	get(propHasExpandCollapse, func(v *variant) { p.expand = v.boolean() })
	get(propHasValue, func(v *variant) { p.valuePat = v.boolean() })
	get(propHasText, func(v *variant) { p.text = v.boolean() })
	get(propHasRangeValue, func(v *variant) { p.rangeValue = v.boolean() })
	get(propHasScroll, func(v *variant) { p.scroll = v.boolean() })
	get(propValueReadOnly, func(v *variant) { p.readOnly = v.boolean() })
	get(propIsSelected, func(v *variant) { p.selected = v.boolean() })
	get(propIsDataValid, func(v *variant) { p.validForm = v.boolean() })
	get(propSizeOfSet, func(v *variant) { p.sizeOfSet = v.i4() })
	get(propExpandState, func(v *variant) { p.expandState = v.i4() })
	get(propToggleState, func(v *variant) { p.toggleState = v.i4() })
	get(propRangeValue, func(v *variant) { p.rangeNow, p.hasRange = v.r8() })
	get(propRangeMin, func(v *variant) { p.rangeMin, _ = v.r8() })
	get(propRangeMax, func(v *variant) { p.rangeMax, _ = v.r8() })
	get(propNativeWindow, func(v *variant) { p.window = hwnd(uint32(v.i4())) })
	if p.window != 0 && p.key != "" {
		// The roots of the two pop-ups of File Explorer's context menu, each a XAML island
		// of its own, had the same runtime id (2026-12-12).
		p.key += fmt.Sprintf("@%x", uintptr(p.window))
	}
	if p.controlType == ctSlider && p.window.trackBar() {
		// As its value it gives a percentage: "30" for 3 of 10 (Windows Forms, 2026-12-13).
		if pos, ok := sendWait(p.window, tbmGetPos, 0, 0); ok {
			p.value = strconv.Itoa(int(int32(pos)))
		}
	}
	// UI Automation reports the system's keyboard focus, which an app in the background
	// does not have; a control with a window of its own also counts as focused when it has
	// its app's focus, as on macOS.
	if !p.focused && p.window != 0 && p.window.root() != p.window {
		p.focused = p.window.holdsFocus()
	}
	return p
}

var errNoPattern = errors.New("the element does not support this")

// invoke presses an element the way its pattern allows: invoke, toggle, select, or expand
// (collapse when it is open). A classic button whose pattern refuses (one in a minimized
// window: 2026-12-12, Windows 11 23H2) takes BM_CLICK, which presses it without a pointer.
func invoke(el *comObject) error {
	err := pressPattern(el)
	if err == nil || err == errNoPattern || errors.Is(err, ErrNoAnswer) {
		return err
	}
	if h := nativeWindow(el); h != 0 && strings.EqualFold(h.class(), "button") {
		if _, ok := sendWait(h, bmClick, 0, 0); !ok {
			return ErrNoAnswer
		}
		return nil
	}
	return err
}

const bmClick = 0x00F5

// pressPosted presses what a Windows Forms window holds by messages its app takes from its
// queue; done is false for other elements, and for those of it that are selected or opened.
// Pressed through UI Automation, such an element answers once its handler has returned: with
// a message box open that took 6.5 s, and until the box was closed nothing of the app could
// be read (2026-12-13, a button and one of a tool bar). A button, check box or radio button
// is a window, and takes the message that runs its click; the others, parts that a tool bar,
// a menu, a link or a grid draws, take a click of the mouse.
func (t Target) pressPosted(el *comObject, top hwnd) (done bool, err error) {
	h := nativeWindow(el)
	if h == 0 || h.baseClass() != "button" || !strings.HasPrefix(h.class(), "WindowsForms") {
		return t.pressDrawn(el, top)
	}
	if !h.enabled() || !h.root().enabled() {
		return true, errNotEnabled
	}
	held := holdFront(h)
	defer held.keep()
	mayFlash(h.rootOwner())
	if err := t.check(); err != nil {
		return true, err
	}
	if !postMessage(h, bmClick, 0, 0) {
		return true, errors.New("the app's queue took no message")
	}
	flush(h, 1)
	return true, nil
}

func (on Target) pressDrawn(el *comObject, top hwnd) (done bool, err error) {
	if !strings.HasPrefix(top.class(), "WindowsForms") {
		return false, nil
	}
	v := currentProp(el, propBounds)
	box := v.doubles()
	v.clear()
	if len(box) != 4 || box[2] <= 0 || box[3] <= 0 || math.IsInf(box[0], 0) {
		return false, nil
	}
	const ctHyperlink, ctSplitButton = 50005, 50031
	t := currentProp(el, propControlType)
	kind := t.i4()
	t.clear()
	switch kind {
	case ctButton, ctSplitButton, ctMenuItem, ctHyperlink, ctText:
	default:
		return false, nil
	}
	for pat, wanted := range map[int]bool{patInvoke: true, patSelectionItem: false, patExpandCollapse: kind == ctSplitButton} {
		p := pattern(el, pat)
		if p != nil {
			p.release()
		}
		if (p != nil) != wanted {
			return false, nil
		}
	}
	x, y := box[0]+box[2]/2, box[1]+box[3]/2
	at := deepestChild(top, int32(x), int32(y))
	if c := at.baseClass(); !strings.HasPrefix(at.class(), "WindowsForms") || c != "static" && !strings.HasPrefix(c, "window.") {
		return false, nil // a part of a control of the system's: a slider's, a drop-down list's
	}
	if enabled := currentProp(el, propIsEnabled); !enabled.boolean() || !top.enabled() {
		return true, errNotEnabled
	}
	return true, Click(Target{PID: top.pid(), Window: uint32(top), Before: on.Before}, x, y, 0, 1, false, false)
}

// pressPattern does what a click does. An item that can be selected is selected: invoking
// a file in File Explorer opened it, as a double click does (2026-12-12).
func pressPattern(el *comObject) error {
	if p := pattern(el, patSelectionItem); p != nil {
		defer p.release()
		return hrResult("select", p.call(3))
	}
	if p := pattern(el, patInvoke); p != nil {
		defer p.release()
		return hrResult("invoke", p.call(3))
	}
	if p := pattern(el, patToggle); p != nil {
		defer p.release()
		return hrResult("toggle", p.call(3))
	}
	if p := pattern(el, patExpandCollapse); p != nil {
		defer p.release()
		var state int32
		p.call(5, uintptr(unsafe.Pointer(&state)))
		if state == 1 { // expanded
			return hrResult("collapse", p.call(4))
		}
		return hrResult("expand", p.call(3))
	}
	return errNoPattern
}

func hrResult(what string, hr uintptr) error {
	if failed(hr) {
		return hrError(what, hr)
	}
	return nil
}

// setValue writes an element's value. A classic edit control, also the one in a combo box,
// has all its text selected and replaced, as a paste would: for WM_SETTEXT, which its value
// pattern sends, one in a combo box or with several lines tells nobody. The save dialog
// went on with the name it had shown before, and the file went to another folder under that
// name, though the new path read back (2026-12-12). Others take it through their value
// pattern.
func setValue(el *comObject, value string) error {
	if h := nativeWindow(el); h.trackBar() {
		return setTrackBar(h, value)
	}
	h := classicEdit(el)
	if h != 0 && h.baseClass() == "edit" {
		return replaceAll(h, value)
	}
	kind := currentProp(el, propControlType)
	slider := kind.i4() == ctSlider && currentText(el, propFrameworkID) != "Chrome"
	kind.clear()
	if slider { // by its number: the text some show as their value cannot be written
		if err := setRange(el, value); err != errNoPattern {
			return err
		}
	}
	err := errNoPattern
	if p := pattern(el, patValue); p != nil {
		b := newBSTR(value)
		err = hrResult("writing the value", p.call(3, b))
		freeBSTR(b)
		p.release()
	}
	if err != nil && h != 0 {
		return replaceAll(h, value)
	}
	if err == errNoPattern {
		return setRange(el, value)
	}
	return err
}

// replaceAll is replaceSelection for all the text of an edit control.
func replaceAll(h hwnd, text string) error {
	const emSetSel, esReadOnly, wsDisabled = 0x00B1, 0x0800, 0x08000000
	if h.style()&(esReadOnly|wsDisabled) != 0 { // it would take the text from a message all the same
		return errors.New("the text box is read-only or disabled")
	}
	if _, ok := sendWait(h, emSetSel, 0, ^uintptr(0)); !ok {
		return fmt.Errorf("selecting the text: %w", ErrNoAnswer)
	}
	return replaceSelection(h, text)
}

// classicEdit is the window of a classic edit or rich edit control the element is, or of
// the one in the combo box it is, or 0. A toolkit's own kind of these counts (Windows Forms,
// Delphi), which baseClass tells.
func classicEdit(el *comObject) hwnd {
	h := nativeWindow(el)
	if h == 0 {
		return 0
	}
	switch c := h.baseClass(); {
	case c == "edit" || strings.HasPrefix(c, "richedit"):
		return h
	case c == "combobox" || c == "comboboxex32" || c == "appcontrolhost": // the last in the save dialog
		var edits []hwnd
		for _, child := range enumChildren(h) {
			if child.baseClass() == "edit" && child.visible() {
				edits = append(edits, child)
			}
		}
		if len(edits) == 1 {
			return edits[0]
		}
	}
	return 0
}

// replaceSelection puts text in place of a classic edit control's selection, or at its
// caret, as a paste does: the control tells its app of the change, and it can be undone.
func replaceSelection(h hwnd, text string) error {
	if h.baseClass() == "edit" { // it breaks lines only at \r\n
		text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
	}
	p, _ := windows.UTF16PtrFromString(text)
	const emReplaceSel = 0x00C2
	if _, ok := sendWait(h, emReplaceSel, 1, uintptr(unsafe.Pointer(p))); !ok { // 1: can be undone
		return fmt.Errorf("writing the text: %w", ErrNoAnswer)
	}
	return nil
}

// nativeWindow is the window an element has of its own, or 0.
func nativeWindow(el *comObject) hwnd {
	v := currentProp(el, propNativeWindow)
	defer v.clear()
	return hwnd(uint32(v.i4()))
}

// sendWait sends a message and waits for the answer, up to 2 s; ok is false when the
// window did not answer. Windows carries the standard controls' messages across processes.
//
//go:uintptrescapes
func sendWait(h hwnd, msg uint32, w, l uintptr) (res uintptr, ok bool) {
	r, _, _ := procSendMessageTimeoutW.Call(uintptr(h), uintptr(msg), w, l, smtoAbortIfHung, 2000, uintptr(unsafe.Pointer(&res)))
	return res, r != 0
}

// currentValue reads the value pattern's value now.
func currentValue(el *comObject) (string, bool) {
	p := pattern(el, patValue)
	if p == nil {
		return "", false
	}
	defer p.release()
	var b unsafe.Pointer
	if failed(p.call(4, uintptr(unsafe.Pointer(&b)))) {
		return "", false
	}
	defer freeBSTR(uintptr(b))
	return bstrString(b), true
}

// focus gives the element keyboard focus inside its app.
func focus(el *comObject) error { return hrResult("focus", el.call(elSetFocus)) }
