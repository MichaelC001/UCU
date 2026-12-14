package platform

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Drop-down lists, sliders and ranges of a list, as a program sets them (run_script).

const (
	patSelection = 10001

	cbGetCurSel       = 0x0147
	cbGetCount        = 0x0146
	cbGetLBText       = 0x0148
	cbGetLBTextLen    = 0x0149
	cbSetCurSel       = 0x014E
	cbFindStringExact = 0x0158
	cbnSelChange      = 1
	cbnSelEndOK       = 9
	cbErr             = ^uintptr(0)
)

// AXChosen is what a drop-down list outside a page has chosen; ok is false when it does not
// tell. Many have no value: they name the item selected in them (WPF), or only answer the
// messages of a classic combo box.
func AXChosen(pid int, wid uint32, id int) (chosen string, ok bool) {
	el, _, err := listedElement(pid, wid, id)
	if err != nil {
		return "", false
	}
	defer el.release()
	if h := classicCombo(el); h != 0 {
		if i, answered := sendWait(h, cbGetCurSel, 0, 0); answered && i != cbErr {
			return comboText(h, i)
		} else if answered && i == cbErr && classicEdit(el) == 0 {
			return "", true
		}
	}
	if v, has := currentValue(el); has && v != "" {
		return v, true
	}
	p := pattern(el, patSelection)
	if p == nil {
		return "", false
	}
	defer p.release()
	var arr *comObject
	if failed(p.call(3, uintptr(unsafe.Pointer(&arr)))) || arr == nil { // GetCurrentSelection
		return "", false
	}
	defer arr.release()
	for _, item := range elements(arr) {
		if chosen == "" {
			chosen = itemText(item)
		}
		item.release()
	}
	return chosen, true
}

// AXChoose chooses an option of a drop-down list outside a page by its name, without the
// keyboard focus or the pointer. The error for an unknown option lists them.
func (t Target) AXChoose(id int, option string) error {
	pid, wid := t.PID, t.Window

	el, h, err := listedElement(pid, wid, id)
	if err != nil {
		return err
	}
	defer el.release()
	if c := classicCombo(el); c != 0 {
		if n, answered := sendWait(c, cbGetCount, 0, 0); answered && n > 0 && n != cbErr {
			return t.chooseClassic(c, int(n), option)
		}
	}
	return shielded(h, func() error { return t.chooseItem(el, h, option) })
}

// classicCombo is the window of a classic combo box the element is, or 0.
func classicCombo(el *comObject) hwnd {
	if h := nativeWindow(el); h != 0 && h.baseClass() == "combobox" {
		return h
	}
	return 0
}

func comboText(h hwnd, i uintptr) (string, bool) {
	n, ok := sendWait(h, cbGetLBTextLen, i, 0)
	if !ok || n == cbErr || n > 1<<16 {
		return "", false
	}
	buf := make([]uint16, n+1)
	if r, ok := sendWait(h, cbGetLBText, i, uintptr(unsafe.Pointer(&buf[0]))); !ok || r == cbErr {
		return "", false
	}
	return windows.UTF16ToString(buf), true
}

// chooseClassic selects the option and tells the window the combo box is in, as the list
// does when the user picks one: the message that selects tells nobody.
func (t Target) chooseClassic(h hwnd, count int, option string) error {
	p, err := windows.UTF16PtrFromString(option)
	if err != nil {
		return err
	}
	i, ok := sendWait(h, cbFindStringExact, cbErr, uintptr(unsafe.Pointer(p)))
	if !ok {
		return errors.New("the list did not answer")
	}
	if i == cbErr {
		var names []string
		for j := range min(count, 60) {
			if s, ok := comboText(h, uintptr(j)); ok {
				names = append(names, s)
			}
		}
		return noOption(option, names)
	}
	if h.style()&0x08000000 != 0 { // WS_DISABLED: it would take the message all the same
		return errors.New("the list is disabled")
	}
	if err := t.check(); err != nil {
		return err
	}
	if r, ok := sendWait(h, cbSetCurSel, i, 0); !ok || r == cbErr {
		return errors.New("the list did not take the option")
	}
	ctl, _, _ := procGetDlgCtrlID.Call(uintptr(h))
	for _, what := range []uintptr{cbnSelEndOK, cbnSelChange} {
		sendWait(h.parent(), wmCommand, what<<16|ctl&0xFFFF, uintptr(h))
	}
	return nil
}

// chooseItem selects the item of that name. Most lists make their items only once open.
func (t Target) chooseItem(el *comObject, h hwnd, option string) error {
	if _, done, err := t.selectNamed(el, option); done {
		return err
	}
	x := pattern(el, patExpandCollapse)
	if x == nil {
		// One without items or a way to open it may take the option as its value; the caller
		// reads back whether it did.
		if err := t.check(); err != nil {
			return err
		}
		if err := setValue(el, option); err != errNoPattern {
			return err
		}
		return errors.New("it does not tell what it offers: click it, then click the option")
	}
	defer x.release()
	if err := t.check(); err != nil {
		return err
	}
	if err := hrResult("opening the list", x.call(3)); err != nil {
		return err
	}
	defer x.call(4) // closed again, whatever came of it
	var names []string
	for deadline := time.Now().Add(1500 * time.Millisecond); time.Now().Before(deadline); time.Sleep(80 * time.Millisecond) {
		in := []*comObject{el}
		if c, err := automation(); err == nil {
			for _, win := range popups(h) {
				if root, err := c.fromWindow(win); err == nil {
					defer root.release()
					in = append(in, root)
				}
			}
		}
		for _, root := range in {
			offered, done, err := t.selectNamed(root, option)
			if done {
				return err
			}
			if len(offered) > 0 {
				names = offered
			}
		}
	}
	return noOption(option, names)
}

// selectNamed selects the list item of that name under root; done is false when it has none,
// and names are those it has.
func (t Target) selectNamed(root *comObject, option string) (names []string, done bool, err error) {
	c, err := automation()
	if err != nil {
		return nil, true, err
	}
	cached, err := c.cache(root, c.subtree)
	if err != nil {
		return nil, false, nil
	}
	var visit func(el *comObject)
	visit = func(el *comObject) {
		defer el.release()
		if done {
			return
		}
		if p := readProps(el); p.controlType == ctListItem {
			name := p.name
			if name == "" || TypeName(name) {
				name = itemText(el)
			}
			names = append(names, name)
			if !strings.EqualFold(strings.TrimSpace(name), strings.TrimSpace(option)) {
				return
			}
			p := pattern(el, patSelectionItem)
			if p == nil {
				return
			}
			defer p.release()
			done, err = true, t.check()
			if err == nil {
				err = hrResult("choosing the option", p.call(3))
			}
			return
		}
		for _, child := range cachedChildren(el) {
			visit(child)
		}
	}
	visit(cached)
	return names, done, err
}

// itemText is the name of a list item, or that of the text in it: an item made of an object
// of the program's is named after its type (WPF).
func itemText(el *comObject) string {
	name := currentText(el, propName)
	if name != "" && !TypeName(name) {
		return name
	}
	c, err := automation()
	if err != nil {
		return name
	}
	cached, err := c.cache(el, c.subtree)
	if err != nil {
		return name
	}
	text := ""
	var visit func(el *comObject)
	visit = func(el *comObject) {
		defer el.release()
		if p := readProps(el); text == "" && p.controlType == ctText {
			text = p.name
		}
		for _, child := range cachedChildren(el) {
			visit(child)
		}
	}
	visit(cached)
	if text == "" {
		return name
	}
	return text
}

func noOption(option string, names []string) error {
	if len(names) == 0 {
		return errors.New("it shows no options: click it, then click the one to choose")
	}
	for i, s := range names {
		names[i] = strconv.Quote(s)
	}
	return fmt.Errorf("there is no option %q; it has %s", option, strings.Join(names, ", "))
}

// AXSelectRange is a click with Shift on an item of a list: it selects from the one item
// selected to this one. Lists read the real Shift key, so a posted click that carries it
// selects the one item alone. handled is false for what is no such item.
func (t Target) AXSelectRange(id int, x, y float64, atPoint bool) (n int, handled bool, err error) {
	pid, wid := t.PID, t.Window

	reg := windowRegistry(pid, wid)
	reg.mu.Lock()
	if atPoint || id == 0 {
		id = reg.deepestAt(x, y)
	}
	byID := map[int]Node{}
	for _, node := range reg.nodes {
		byID[node.ID] = node
	}
	for id != 0 && byID[id].Role != ItemRole && byID[id].Role != "AXRow" {
		id = reg.paren[id]
	}
	listOf := func(id int) int {
		for id = reg.paren[id]; id != 0; id = reg.paren[id] {
			if r := byID[id].Role; r == "AXList" || r == "AXTable" || r == "AXOutline" {
				return id
			}
		}
		return 0
	}
	var ids []int
	if id != 0 {
		list := listOf(id)
		for _, node := range reg.nodes {
			if node.Role == byID[id].Role && listOf(node.ID) == list {
				ids = append(ids, node.ID)
			}
		}
	}
	reg.mu.Unlock()
	if id == 0 {
		return 0, false, nil
	}
	items := map[int]*comObject{}
	defer func() {
		for _, p := range items {
			p.release()
		}
	}()
	var chosen []int
	var h hwnd
	for _, at := range ids {
		el, win, err := listedElement(pid, wid, at)
		if err != nil {
			return 0, true, err
		}
		p := pattern(el, patSelectionItem)
		el.release()
		if p == nil {
			if at == id {
				return 0, false, nil
			}
			continue
		}
		h, items[at] = win, p
		if on, err := selectionItemSelected(p); err == nil && on {
			chosen = append(chosen, at)
		}
	}
	if len(chosen) != 1 {
		return 0, true, fmt.Errorf("a click with Shift selects from the one item selected before, and %d in view are: nothing was clicked. Click the first one, then this one with Shift, or each with Ctrl", len(chosen))
	}
	from, to := slices.Index(ids, chosen[0]), slices.Index(ids, id)
	if from > to {
		from, to = to, from
	}
	for _, at := range ids[from : to+1] {
		p := items[at]
		if p == nil || at == chosen[0] {
			continue
		}
		const addToSelection = 4
		if err := shielded(h, func() error {
			if err := t.check(); err != nil {
				return err
			}
			return hrResult("adding to the selection", p.call(addToSelection))
		}); err != nil {
			return 0, true, err
		}
	}
	for deadline := time.Now().Add(500 * time.Millisecond); ; time.Sleep(20 * time.Millisecond) {
		n = 0
		for _, at := range ids[from : to+1] {
			if p := items[at]; p != nil {
				if on, err := selectionItemSelected(p); err == nil && on {
					n++
				}
			}
		}
		if n == to-from+1 {
			return n, true, nil
		}
		if time.Now().After(deadline) {
			return n, true, fmt.Errorf("%d of the %d items are selected", n, to-from+1)
		}
	}
}

// AXSelectAll selects all the text of a classic edit control, which may not know Ctrl+A.
func (t Target) AXSelectAll(id int) (bool, error) {
	el, _, err := listedElement(t.PID, t.Window, id)
	if err != nil {
		return false, err
	}
	defer el.release()
	const emSetSel = 0x00B1
	if h := classicEdit(el); h != 0 {
		if err := t.check(); err != nil {
			return false, err
		}
		_, ok := sendWait(h, emSetSel, 0, ^uintptr(0))
		if !ok {
			return false, ErrNoAnswer
		}
		return true, nil
	}
	return false, nil
}

// setRange writes the number of a slider or spinner that has no value as text, and reads it
// back: a slider may go by steps.
func setRange(el *comObject, value string) error {
	p := pattern(el, patRangeValue)
	if p == nil {
		return errNoPattern
	}
	defer p.release()
	want, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil {
		return fmt.Errorf("it takes a number, not %q", value)
	}
	var now, least, most float64
	var fixed int32
	p.call(5, uintptr(unsafe.Pointer(&fixed)))
	p.call(6, uintptr(unsafe.Pointer(&most)))
	p.call(7, uintptr(unsafe.Pointer(&least)))
	ranged := most > least
	if ranged && (want < least || want > most) {
		return fmt.Errorf("it goes from %v to %v, so it does not take %s", least, most, value)
	}
	const byHand = "Move it as a person does: click the place on it that stands for the value, or click it and then press_key Left, Right, Up or Down"
	if fixed != 0 {
		return errors.New("the app lets nobody write this value. " + byHand)
	}
	if err := hrResult("setting the value", p.call(3, uintptr(math.Float64bits(want)))); err != nil {
		if errors.Is(err, ErrNoAnswer) {
			return err
		}
		return fmt.Errorf("the app did not take the value (%w). %s", err, byHand)
	}
	if !failed(p.call(4, uintptr(unsafe.Pointer(&now)))) && math.Abs(now-want) > 1e-6*max(1, math.Abs(want)) {
		return fmt.Errorf("it was set to %s and now holds %v", value, now)
	}
	return nil
}

const (
	tbmGetPos      = 0x0400
	tbmGetRangeMin = 0x0401
	tbmGetRangeMax = 0x0402
	tbsVertical    = 0x0002
)

// trackBar is whether a window is a classic slider. baseClass knows Windows' own controls
// only: for the slider of a .NET window it gives the name .NET made of the class.
func (h hwnd) trackBar() bool {
	return h != 0 && strings.Contains(strings.ToLower(h.class()), "msctls_trackbar32")
}

// setTrackBar moves a classic slider and tells the window it is in, as the user's drag does.
// Its value pattern answers that it was written, and the slider stays (Windows Forms,
// 2026-12-13).
func setTrackBar(h hwnd, value string) error {
	const (
		setPos                  = 0x0405
		hScroll, vScroll        = 0x0114, 0x0115
		thumbPosition, endTrack = 4, 8
	)
	number, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	want := int32(number)
	if err != nil || float64(want) != number {
		return fmt.Errorf("it takes a whole number, not %q", value)
	}
	if !h.enabled() {
		return errNotEnabled
	}
	least, ok := sendWait(h, tbmGetRangeMin, 0, 0)
	most, ok2 := sendWait(h, tbmGetRangeMax, 0, 0)
	if !ok || !ok2 {
		return fmt.Errorf("reading the slider: %w", ErrNoAnswer)
	}
	if want < int32(least) || want > int32(most) {
		return fmt.Errorf("it goes from %d to %d", int32(least), int32(most))
	}
	if _, ok := sendWait(h, setPos, 1, uintptr(want)); !ok {
		return fmt.Errorf("moving the slider: %w", ErrNoAnswer)
	}
	msg := uint32(hScroll)
	if h.style()&tbsVertical != 0 {
		msg = vScroll
	}
	for _, what := range []uintptr{thumbPosition | uintptr(uint16(want))<<16, endTrack} {
		if _, ok := sendWait(h.parent(), msg, what, uintptr(h)); !ok {
			return fmt.Errorf("moving the slider: %w", ErrNoAnswer)
		}
	}
	if now, ok := sendWait(h, tbmGetPos, 0, 0); ok && int32(now) != want {
		return fmt.Errorf("it was set to %d and now holds %d", want, int32(now))
	}
	return nil
}

// AXSlide moves a classic slider, named by itself or a part of it, to the value that has its
// thumb at a point. It is for when the user's pointer is over the window, which takes the
// thumb along in a drag (PointerOver). handled is false for anything else.
func (t Target) AXSlide(id int, x, y float64) (handled bool, err error) {
	reg := windowRegistry(t.PID, t.Window)
	reg.mu.Lock()
	var slider, thumb Node
	for _, n := range reg.nodes {
		switch {
		case n.Role == controlRoles[ctSlider] && reg.related(id, n.ID):
			slider = n
		case n.Role == "AXValueIndicator" && slider.ID != 0 && reg.paren[n.ID] == slider.ID:
			thumb = n
		}
	}
	el := reg.elems[slider.ID]
	if el != nil {
		el.addRef()
	}
	reg.mu.Unlock()
	if el == nil {
		return false, nil
	}
	defer el.release()
	h := nativeWindow(el)
	if !h.trackBar() || thumb.ID == 0 {
		return false, nil
	}
	pos, ok := sendWait(h, tbmGetPos, 0, 0)
	least, ok2 := sendWait(h, tbmGetRangeMin, 0, 0)
	most, ok3 := sendWait(h, tbmGetRangeMax, 0, 0)
	if !ok || !ok2 || !ok3 || int32(most) <= int32(least) {
		return false, nil
	}
	span := float64(int32(most) - int32(least))
	part := float64(int32(pos)-int32(least)) / span
	from, size, thumbAt, at := slider.X, slider.W, thumb.X+thumb.W/2, x
	if h.style()&tbsVertical != 0 {
		from, size, thumbAt, at = slider.Y, slider.H, thumb.Y+thumb.H/2, y
	}
	want, ok := slideTo(part, (thumbAt-from)/size, (at-from)/size)
	if !ok {
		return false, nil
	}
	if err := t.check(); err != nil {
		return true, err
	}
	return true, setTrackBar(h, strconv.Itoa(int(int32(least))+int(math.Round(want*span))))
}

// slideTo is the part of a slider's range at a place along it, both from 0 to 1, going by
// where its thumb is now: it stops short of both ends by the same distance. Its values may
// go either way.
func slideTo(part, thumb, at float64) (want float64, ok bool) {
	back := math.Abs(thumb-part) > math.Abs(thumb-(1-part))
	if back {
		part = 1 - part
	}
	margin := 0.03
	if d := 1 - 2*part; math.Abs(d) > 0.2 {
		margin = (thumb - part) / d
	}
	if margin < -0.02 || margin > 0.25 {
		return 0, false // not laid out as a slider is
	}
	want = min(max((at-margin)/(1-2*margin), 0), 1)
	if back {
		want = 1 - want
	}
	return want, true
}

// AXTakesWhole is whether a field is a classic edit control, which takes a whole text from a
// message, a password too, without the focus.
func AXTakesWhole(pid int, wid uint32, id int) bool {
	el, _, err := listedElement(pid, wid, id)
	if err != nil {
		return false
	}
	defer el.release()
	h := classicEdit(el)
	return h != 0 && h.baseClass() == "edit"
}
