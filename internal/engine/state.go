package engine

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"ucu/internal/platform"
)

const (
	maxNodes     = 400
	maxDiffNodes = 40 // more changed elements than this are sent as a full listing

	shotOmitted = "screenshot omitted, would be"
)

// nodeSig is what an agent sees of an element, used to report what an action changed.
type nodeSig struct {
	role, label, value          string
	x, y, w, h                  int
	unlisted                    int
	focused, selected, disabled bool
}

func sigOf(n platform.Node) nodeSig {
	return nodeSig{n.Role, n.Label, fmt.Sprint(n.Value), int(n.X), int(n.Y), int(n.W), int(n.H),
		n.Unlisted, n.Focused, n.Selected, n.Disabled}
}

// listing is what an agent sees of a window's elements, by id: what a session was shown
// last, or the window just before an action.
type listing map[int]nodeSig

// unread is in a listing in place of the elements that were not read, when the window has more.
const unread = -1

func listingFrom(s *platform.Snapshot) listing {
	l := listingOf(s.Nodes)
	if s.Truncated {
		l[unread] = nodeSig{value: "<nil>"}
	}
	return l
}

// tells is whether the window has elements with something to say, which sparse ones have not.
func (l listing) tells() bool {
	useful := 0
	for _, s := range l {
		if s.label != "" || s.value != "<nil>" {
			useful++
		}
	}
	return useful >= 4
}

func listingOf(nodes []platform.Node) listing {
	l := make(listing, len(nodes))
	for _, n := range nodes {
		l[n.ID] = sigOf(n)
	}
	return l
}

// diff is how the elements now differ from the listing. With either cut off nothing is known to
// be gone: a notice at the top pushes the last element out of what is read.
func (l listing) diff(now listing) uiDiff {
	d := uiDiff{touched: map[int]bool{}}
	_, before := l[unread]
	_, after := now[unread]
	d.partial = before || after
	for id, s := range now {
		if id == unread {
			continue
		}
		if p, ok := l[id]; !ok {
			d.appeared++
			d.touched[id] = true
		} else if p != s {
			d.updated++
			d.touched[id] = true
		}
	}
	for id := range l {
		if _, ok := now[id]; !ok && !d.partial {
			d.gone = append(d.gone, id)
		}
	}
	return d
}

// moves is whether the elements changed by more than one action's own mark on the element it
// was for, such as a field's new text, or a button or row that has the focus now.
func (d uiDiff) moves(was, now listing) bool {
	if !d.partial && d.appeared+len(d.gone) > 0 {
		return true
	}
	changed := 0
	for id := range d.touched {
		a, b := was[id], now[id]
		a.focused, b.focused, a.selected, b.selected = false, false, false, false
		if a != b && a.role != "" {
			changed++
		}
	}
	return changed > 1
}

var roleNames = map[string]string{
	"AXStaticText": "text", "AXTextField": "textfield", "AXTextArea": "textarea", "AXPopUpButton": "popup",
	"AXCheckBox": "checkbox", "AXRadioButton": "radio", "AXWebArea": "webarea", "AXScrollArea": "scrollarea",
	"AXMenuButton": "menubutton", "AXComboBox": "combobox", "AXDisclosureTriangle": "disclosure",
	"AXSearchField": "searchfield", "AXSecureTextField": "securefield", "AXCloseButton": "closebutton",
}

func roleName(n platform.Node) string {
	if r, ok := roleNames[n.Sub]; ok {
		return r
	}
	if r, ok := roleNames[n.Role]; ok {
		return r
	}
	return strings.ToLower(strings.TrimPrefix(n.Role, "AX"))
}

func clip(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// Actions not worth listing: pressing is what click does, scrolling is the scroll tool.
// ShowAlternateUI is kept visible so agents know a control can reveal hover UI in the background.
var quietActions = map[string]bool{
	"Press": true, "ShowMenu": true, "Confirm": true, "Raise": true, "Cancel": true, "Pick": true,
	"ShowDefaultUI": true, "ScrollLeftByPage": true,
	"ScrollRightByPage": true, "ScrollUpByPage": true, "ScrollDownByPage": true,
}

func isContainer(role string) bool {
	switch role {
	case "AXScrollArea", "AXWebArea", "AXGroup", "AXList", "AXTable", "AXOutline":
		return true
	}
	return false
}

// turnsOn is a check box, radio button or switch.
func turnsOn(n platform.Node) bool {
	return n.Role == "AXCheckBox" || n.Role == "AXRadioButton" || n.Sub == "AXSwitch" || n.Sub == "AXToggle"
}

// listedValue is an element's value in the words of the listings, also wherever an agent or
// its program asks for one or gets one: a program read 1 where the listing said "on", and
// its own check stopped it half way, three times of three (2026-12-13).
func listedValue(n platform.Node) string {
	if n.Value == nil {
		return ""
	}
	v := fmt.Sprint(n.Value)
	if turnsOn(n) {
		return map[string]string{"0": "off", "1": "on", "2": "mixed", "false": "off", "true": "on"}[v]
	}
	return v
}

func formatNode(n platform.Node, v View) string {
	var b strings.Builder
	depth := n.Depth
	if depth > 10 {
		depth = 10
	}
	b.WriteString(strings.Repeat("  ", depth))
	b.WriteString(strconv.Itoa(n.ID))
	b.WriteByte(' ')
	b.WriteString(roleName(n))
	value := listedValue(n)
	if n.Role == "AXStaticText" && n.Label == "" {
		n.Label, value = shownName(n), ""
	}
	if n.Label != "" {
		b.WriteString(" " + strconv.Quote(clip(n.Label, 120)))
	}
	if value != "" {
		b.WriteString(" = " + strconv.Quote(clip(value, 120)))
	}
	px, py := v.ToPixel(n.X+n.W/2, n.Y+n.H/2)
	fmt.Fprintf(&b, " @%d,%d", px, py)
	if isContainer(n.Role) {
		fmt.Fprintf(&b, " (%dx%d)", int(n.W*v.Scale), int(n.H*v.Scale))
	}
	var extra []string
	for _, a := range n.Actions {
		if !quietActions[a] {
			extra = append(extra, a)
		}
	}
	if len(extra) > 0 {
		b.WriteString(" actions=" + strings.Join(extra, ","))
	}
	for _, f := range []struct {
		on   bool
		name string
	}{{n.Focused, "focused"}, {n.Selected, "selected"}, {n.Disabled, "disabled"}} {
		if f.on {
			b.WriteString(" " + f.name)
		}
	}
	if relays(&n) {
		b.WriteString(" (shows none of its text; see the screenshot, or ocr:true)")
	}
	if n.More > 0 {
		fmt.Fprintf(&b, " (+%d inside; get_app_state scope=%d expands it)", n.More, n.ID)
	}
	if n.Unlisted > 0 {
		fmt.Fprintf(&b, " (+%d more not listed by the app)", n.Unlisted)
	}
	return b.String()
}

// stateText renders the window header and element list.
func stateText(t target, snap *platform.Snapshot, shot string, extra stateExtra) string {
	var b strings.Builder
	w, h := t.view.PixelSize()
	var main, menu []platform.Node
	changed := ""
	if snap != nil && !snap.Elided {
		for _, n := range snap.Nodes {
			if n.Menu {
				menu = append(menu, n)
			} else {
				main = append(main, n)
			}
		}
		main, menu = hideWrappers(compactNodes(main)), hideWrappers(liftDepth(menu))
		if changed = changedLines(append(slices.Clone(main), menu...), t.view, extra); changed == "" {
			extra.brief = false
		}
	}
	if extra.brief {
		// The agent knows this window; only a picture that comes along needs a line.
		if shot != shotOmitted {
			fmt.Fprintf(&b, "Window %d: %q — %s %dx%d px.\n", t.win.ID, t.win.Title, shot, w, h)
		}
	} else {
		if !extra.second {
			fmt.Fprintf(&b, "App: %s (%s, pid %d)\n", t.app.Name, t.app.BundleID, t.app.PID)
		}
		fmt.Fprintf(&b, "Window %d: %q — %s %dx%d px. Every x,y here and in tool arguments is a screenshot pixel.\n",
			t.win.ID, t.win.Title, shot, w, h)
	}
	for _, line := range extra.notes {
		b.WriteString(line + "\n")
	}
	if snap != nil && !snap.Elided {
		if changed != "" {
			b.WriteString("Changed (other elements and ids are as before):\n" + changed)
			return b.String()
		}
		b.WriteString("Elements (id role \"label\" = value @center):\n")
		for _, n := range main {
			b.WriteString(formatNode(n, t.view) + "\n")
		}
		if len(menu) > 0 {
			b.WriteString("Open menu (click an item id to choose it, press_key Escape to close):\n")
			for _, n := range menu {
				b.WriteString(formatNode(n, t.view) + "\n")
			}
		}
		if snap.Truncated {
			fmt.Fprintf(&b, "… more elements omitted (limit %d); use overview or scope to explore the rest.\n", maxNodes)
		}
		if len(main) < 4 && len(extra.ocr) == 0 {
			b.WriteString("The accessibility tree is sparse here; use the screenshot and pixel coordinates, or ocr:true.\n")
		}
	}
	if len(extra.ocr) > 0 {
		b.WriteString("Text recognized in the screenshot (click it with x,y):\n")
		for _, tb := range extra.ocr {
			fmt.Fprintf(&b, "  ocr %s @%d,%d\n", strconv.Quote(clip(tb.Text, 120)), tb.X+tb.W/2, tb.Y+tb.H/2)
		}
	}
	if len(extra.windows) > 0 {
		b.WriteString("Other windows of this app (pass window=<id>):")
		for _, ow := range extra.windows {
			fmt.Fprintf(&b, " %d %q;", ow.ID, clip(ow.Title, 40))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// changedLines lists only the elements an action changed, plus the ids that went away. Empty
// when the full listing is wanted: it was asked for, or most of its lines changed.
func changedLines(shown []platform.Node, v View, extra stateExtra) string {
	if extra.only == nil {
		return ""
	}
	var b strings.Builder
	lines := uiDiff{touched: map[int]bool{}}
	for _, n := range shown {
		if extra.only[n.ID] || slices.ContainsFunc(n.Folded, func(id int) bool { return extra.only[id] }) {
			lines.touched[n.ID] = true
			n.Depth = 0
			b.WriteString(formatNode(n, v) + "\n")
		}
	}
	if !lines.brief(len(shown)) {
		return ""
	}
	if b.Len() == 0 && len(extra.gone) == 0 {
		b.WriteString("(only containers, which are not listed)\n")
	}
	if len(extra.gone) > 0 && extra.count {
		fmt.Fprintf(&b, "Gone: %d elements\n", len(extra.gone))
	} else if len(extra.gone) > 0 {
		b.WriteString("Gone: " + idRanges(extra.gone) + "\n")
	}
	return b.String()
}

// idRanges writes sorted ids compactly: "12, 15-19, 23".
func idRanges(ids []int) string {
	sort.Ints(ids)
	var parts []string
	for i := 0; i < len(ids); {
		j := i
		for j+1 < len(ids) && ids[j+1] == ids[j]+1 {
			j++
		}
		if j > i {
			parts = append(parts, fmt.Sprintf("%d-%d", ids[i], ids[j]))
		} else {
			parts = append(parts, strconv.Itoa(ids[i]))
		}
		i = j + 1
	}
	return strings.Join(parts, ", ")
}

const unchangedSummary = "Elements unchanged since the last state; their ids and positions are the same."

// uiDiff is how a window's elements differ from what the agent saw last.
type uiDiff struct {
	touched           map[int]bool // updated or new
	updated, appeared int
	gone              []int
	partial           bool // a listing was cut off
}

// certain counts the elements that did change: of a listing that was cut off, others may only
// have come into what is read.
func (d uiDiff) certain() int {
	if d.partial {
		return d.updated
	}
	return len(d.touched) + len(d.gone)
}

func (d uiDiff) empty() bool { return len(d.touched)+len(d.gone) == 0 }

// brief reports whether listing only the changes says it all: few elements changed and
// most of the window is as the agent last saw it.
func (d uiDiff) brief(total int) bool {
	return len(d.touched) <= maxDiffNodes && len(d.touched)*2 <= total
}

func (d uiDiff) summary() string {
	if d.empty() {
		return unchangedSummary
	}
	return fmt.Sprintf("UI changed: %d updated, %d appeared, %d gone.", d.updated, d.appeared, len(d.gone))
}

// sessionListings are the elements last reported to each session, of one window.
type sessionListings map[string]listing

// seenBy is what a session saw last of every window, and setSeen puts that back.
func (e *Engine) seenBy(session string) map[string]listing {
	e.seenMu.Lock()
	defer e.seenMu.Unlock()
	was := map[string]listing{}
	for window, by := range e.seen {
		if l, ok := by[session]; ok {
			was[window] = l
		}
	}
	return was
}

func (e *Engine) setSeen(session string, was map[string]listing) {
	e.seenMu.Lock()
	defer e.seenMu.Unlock()
	for window, by := range e.seen {
		if l, ok := was[window]; ok {
			by[session] = l
		} else {
			delete(by, session)
		}
	}
}

// diffSince compares the new element set with what the session saw of the window last
// time and remembers the new one. known is false on the session's first look at the
// window, though another session may have read it: element ids are shared, what each
// session saw is its own.
func (e *Engine) diffSince(session, window string, snap *platform.Snapshot) (d uiDiff, known bool) {
	e.seenMu.Lock()
	defer e.seenMu.Unlock()
	if e.seen == nil {
		e.seen = map[string]sessionListings{}
	}
	if e.seen[window] == nil {
		e.seen[window] = sessionListings{}
	}
	prev, known := e.seen[window][session]
	cur := listingFrom(snap)
	e.seen[window][session] = cur
	if !known {
		return d, false
	}
	return prev.diff(cur), true
}
