package platform

import (
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The element tree of a window, read through UI Automation and listed the way the macOS
// side lists it: control types become macOS roles, ids stay the same while an element
// exists (keyed by its runtime id), and only what an agent can see or use is listed.

// controlRoles maps UI Automation control types onto macOS accessibility roles.
var controlRoles = map[int32]string{
	50000: "AXButton", 50001: "AXGroup", 50002: "AXCheckBox", 50003: "AXComboBox",
	50004: "AXTextField", 50005: "AXLink", 50006: "AXImage", 50007: "AXCell",
	50008: "AXList", 50009: "AXMenu", 50010: "AXMenuBar", 50011: "AXMenuItem",
	50012: "AXProgressIndicator", 50013: "AXRadioButton", 50014: "AXScrollBar", 50015: "AXSlider",
	50016: "AXIncrementor", 50017: "AXGroup", 50018: "AXTabGroup", 50019: "AXTab",
	50020: "AXStaticText", 50021: "AXToolbar", 50022: "AXHelpTag", 50023: "AXOutline",
	50024: "AXRow", 50025: "AXGroup", 50026: "AXGroup", 50027: "AXValueIndicator",
	50028: "AXTable", 50029: "AXRow", 50030: "AXTextArea", 50031: "AXMenuButton",
	50032: "AXWindow", 50033: "AXGroup", 50034: "AXGroup", 50035: "AXButton",
	50036: "AXTable", 50037: "AXTitleBar", 50038: "AXSplitter", 50039: "AXGroup",
	50040: "AXToolbar",
}

const (
	ctButton   = 50000
	ctComboBox = 50003
	ctEdit     = 50004
	ctListItem = 50007
	ctMenuBar  = 50010
	ctMenuItem = 50011
	ctMenu     = 50009
	ctText     = 50020
	ctTabItem  = 50019
	ctImage    = 50006
	ctDocument = 50030
	ctPane     = 50033
	ctTitleBar = 50037
	ctWindow   = 50032
	ctSpinner  = 50016
	ctSlider   = 50015
)

// interactiveRoles are listed even without a label (as on macOS).
var interactiveRoles = map[string]bool{
	"AXButton": true, "AXCheckBox": true, "AXRadioButton": true, "AXPopUpButton": true,
	"AXMenuButton": true, "AXComboBox": true, "AXTextField": true, "AXTextArea": true,
	"AXSlider": true, "AXIncrementor": true, "AXLink": true, "AXMenuItem": true,
	"AXMenuBarItem": true, "AXTab": true, "AXScrollArea": true, "AXWebArea": true, "AXRow": true,
	"AXCell": true, "AXOutline": true, "AXTable": true, "AXList": true,
}

// axRegistry holds a window's elements by id: the ones the last read listed, each kept
// alive so an action reaches the element that was listed.
type axRegistry struct {
	mu    sync.Mutex
	ids   map[string]int // runtime id → element id
	elems map[int]*comObject
	nodes []Node // the last full read, for hit tests
	paren map[int]int
	web   map[int]bool   // the elements of web pages
	over  map[int]hwnd   // the elements in another window than this one: a dialog or a menu over it
	parts map[int]string // the roles of a grid's rows and cells (gridParts)
	next  *atomic.Int64
	read  map[hwnd]bool // read once, it and its pop-ups: one still empty then is waited for no more
}

var (
	registriesMu    sync.Mutex
	elementCounters = map[int]*atomic.Int64{}
	registries      = map[[2]int]*axRegistry{}
)

func windowRegistry(pid int, wid uint32) *axRegistry {
	registriesMu.Lock()
	defer registriesMu.Unlock()
	k := [2]int{pid, int(wid)}
	r := registries[k]
	if r == nil {
		if elementCounters[pid] == nil {
			elementCounters[pid] = new(atomic.Int64)
		}
		r = &axRegistry{next: elementCounters[pid], ids: map[string]int{}, elems: map[int]*comObject{}, paren: map[int]int{}, web: map[int]bool{}, over: map[int]hwnd{}, read: map[hwnd]bool{}}
		registries[k] = r
	}
	return r
}

func (r *axRegistry) element(id int) (*comObject, error) {
	el := r.elems[id]
	if el == nil {
		return nil, fmt.Errorf("element %d is not in the latest state of this window; read the intended window again", id)
	}
	return el, nil
}

// windowOf is the top-level window an element is in: the one read, or a dialog or menu over it.
func (r *axRegistry) windowOf(id int, wid uint32) hwnd {
	if h := r.over[id]; h != 0 {
		return h
	}
	return hwnd(wid)
}

func (r *axRegistry) roleFor(id int, role string) string {
	if part := r.parts[id]; part != "" {
		return part
	}
	return role
}

// listedAs reports whether the last read listed the element with this role and name: one
// whose identity changes at every read (renumbered) is told by them.
func (r *axRegistry) listedAs(id int, p uiaProps) bool {
	for _, n := range r.nodes {
		if n.ID == id {
			return n.Role == r.roleFor(id, roleOf(p, n.Role == "AXMenuBarItem")) && (n.Label == p.name || n.Label == p.help)
		}
	}
	return false
}

// windowFor checks that the window id is a live window of the process.
func windowFor(pid int, wid uint32) (hwnd, error) {
	h := hwnd(wid)
	if !h.valid() {
		return 0, errors.New("the window is gone")
	}
	if p := ownerPID(h); p != pid && !ownedDialog(h, pid) {
		return 0, fmt.Errorf("window %d belongs to process %d, not %d", wid, p, pid)
	}
	return h, nil
}

type walk struct {
	reg                *axRegistry
	wid                uint32
	nodes              []Node
	parents            map[int]int
	keep               map[int]*comObject
	maxNodes           int
	maxDepth           int
	visited            int
	truncated, tooDeep bool
	inMenu             bool
	inMenuBar          bool
	inWeb              bool
	dx, dy             float64       // moves a minimized window's elements to where it comes back
	windows            map[hwnd]bool // the windows its elements are in
	in                 hwnd          // the top-level window of the element visited now
	tabSets            map[int]int   // by the id of what lists tabs: the most tabs one of them says there are
	tabCount           map[int]int   // and how many were listed
}

// drop takes back the nodes listed after the first n.
func (w *walk) drop(n int) {
	for _, node := range w.nodes[n:] {
		if el := w.keep[node.ID]; el != nil {
			el.release()
			delete(w.keep, node.ID)
		}
		delete(w.parents, node.ID)
	}
	w.nodes = w.nodes[:n]
}

// renumber gives elements that were listed under another id that id back.
func (w *walk) renumber(same map[int]int) {
	if len(same) == 0 {
		return
	}
	back := make(map[int]bool, len(same))
	for _, old := range same {
		back[old] = true
	}
	for key, id := range w.reg.ids {
		if old, ok := same[id]; ok {
			w.reg.ids[key] = old
		} else if back[id] {
			delete(w.reg.ids, key) // what the element was known by until now
		}
	}
	for id, old := range same {
		w.keep[old] = w.keep[id]
		delete(w.keep, id)
	}
	parents := make(map[int]int, len(w.parents))
	idOf := func(id int) int {
		if old, ok := same[id]; ok {
			return old
		}
		return id
	}
	for id, parent := range w.parents {
		parents[idOf(id)] = idOf(parent)
	}
	w.parents = parents
	for i := range w.nodes {
		w.nodes[i].ID = idOf(w.nodes[i].ID)
	}
}

type rectF struct{ x, y, w, h float64 }

func (a rectF) intersects(b rectF) bool {
	return a.x < b.x+b.w && b.x < a.x+a.w && a.y < b.y+b.h && b.y < a.y+a.h
}

func (a rectF) intersect(b rectF) rectF {
	x0, y0 := max(a.x, b.x), max(a.y, b.y)
	x1, y1 := min(a.x+a.w, b.x+b.w), min(a.y+a.h, b.y+b.h)
	return rectF{x0, y0, max(0, x1-x0), max(0, y1-y0)}
}

var infinite = rectF{-1e9, -1e9, 2e9, 2e9}

// iconicShift is how far a minimized window's elements move to sit where they come back
// to. Minimized, they are reported far off screen, placed from the client area's origin
// now: shifting by the window's frame left the fixture's 114 px too high (2026-12-12).
// The window comes back to its restored frame, its client area inside the usual borders.
func (h hwnd) iconicShift() (dx, dy float64) {
	if !h.iconic() {
		return 0, 0
	}
	var now point
	procClientToScreen.Call(uintptr(h), uintptr(unsafe.Pointer(&now)))
	var nc rect
	menu, _, _ := procGetMenu.Call(uintptr(h))
	dpi, _, _ := procGetDpiForWindow.Call(uintptr(h))
	procAdjustWindowRectExForDpi.Call(uintptr(unsafe.Pointer(&nc)), h.style()&^wsMinimize, menu, h.exStyle(), dpi)
	back := h.restored()
	return float64(back.Left - nc.Left - now.X), float64(back.Top - nc.Top - now.Y)
}

// plainText is a text value with its line breaks as \n. A rich edit control ends its text
// with a paragraph mark, "\r" when it is empty, that is not part of what was typed.
func plainText(v, class string) string {
	if strings.HasPrefix(strings.ToLower(class), "richedit") {
		v = strings.TrimSuffix(v, "\r")
	}
	return strings.ReplaceAll(strings.ReplaceAll(v, "\r\n", "\n"), "\r", "\n")
}

// visit lists el and walks its cached children. It takes ownership of el.
func (w *walk) visit(el *comObject, depth, emitDepth int, clip rectF, parentLabel string, parentID int) {
	keep := false
	defer func() {
		if !keep {
			el.release()
		}
	}()
	if depth > 48 {
		w.tooDeep = true
		return
	}
	if w.visited++; w.visited > 6000 || w.truncated {
		w.truncated = true
		return
	}
	p := readProps(el)
	if p.class == explorerTabClass && p.window != activeExplorerTab(hwnd(w.wid)) {
		return
	}
	p.x, p.y = p.x+w.dx, p.y+w.dy
	if w.windows != nil && p.window != 0 {
		w.windows[p.window] = true
		was := w.in
		w.in = p.window.root()
		defer func() { w.in = was }()
	}
	if p.controlType == ctTitleBar {
		return // minimize, maximize and close: manage_window does these
	}
	role := roleOf(p, w.inMenuBar)
	f := rectF{p.x, p.y, p.w, p.h}
	hasFrame := p.w > 0 && p.h > 0
	isTab := p.controlType == ctTabItem
	offscreen := depth > 0 && hasFrame && (p.offscreen || !f.intersects(clip))
	// Only a framed element hides what is in it: the popup in a XAML menu (File Explorer's
	// context menu) is offscreen and unbounded while its items are on screen (2026-12-12).
	// Not a tab: Notepad's tabs scrolled out of its narrow strip were missing (2026-12-13).
	if offscreen && !isTab {
		return
	}
	childClip := clip
	if hasFrame && (role == "AXScrollArea" || role == "AXWebArea") {
		childClip = clip.intersect(f)
	}
	label := p.name
	if label == "" {
		label = p.help
	}
	textInput := isTextInput(p, role)
	var actions []string
	// Pressed through UI Automation, the year of a page's date field did not take the focus a
	// click gives it, and the digits typed next went into the field before it (Chrome,
	// 2026-12-12): what a spinner does, it does with its buttons, its keys and its value.
	if p.controlType != ctSpinner && (p.invoke || p.toggle || p.selectable || p.expand) || p.controlType == ctMenuItem {
		actions = append(actions, "AXPress")
	}
	if p.rangeValue && !p.readOnly {
		actions = append(actions, "AXIncrement", "AXDecrement")
	}
	value := valueOf(p, role, textInput)
	valueText, _ := value.(string)
	wasWeb := w.inWeb
	w.inWeb = w.inWeb || role == "AXWebArea"
	defer func() { w.inWeb = wasWeb }()
	emit := false
	// VS Code's editor takes its text in a field without a width while its lines are not
	// wrapped: left out, the text that followed a click in the editor was refused, as no field
	// seemed to have the keyboard (2026-12-12).
	if depth > 0 && (hasFrame || p.focused && textInput || isTab && (label != "" || len(actions) > 0)) {
		switch {
		case interactiveRoles[role] || len(actions) > 0:
			emit = true
		case role == "AXStaticText":
			t := valueText
			if t == "" {
				t = label
			}
			emit = t != "" && t != parentLabel
		default:
			emit = label != "" || valueText != ""
		}
	}
	if emit && w.maxDepth > 0 && emitDepth >= w.maxDepth {
		for i := len(w.nodes) - 1; i >= 0; i-- {
			if w.nodes[i].ID == parentID {
				w.nodes[i].More++
				break
			}
		}
		emit = false
	}
	nextDepth, ownID, ownIdx := emitDepth, parentID, -1
	if emit {
		if len(w.nodes) >= w.maxNodes {
			w.truncated = true
			return
		}
		id := w.reg.idFor(p.key, el, w.keep)
		keep = true
		n := w.buildNode(id, el, p, role, label, value, actions, emitDepth, textInput)
		if w.inWeb {
			w.reg.web[id] = true
		}
		if w.in == hwnd(w.wid) {
			delete(w.reg.over, id)
		} else {
			w.reg.over[id] = w.in
		}
		ownIdx = len(w.nodes)
		w.nodes = append(w.nodes, n)
		w.parents[id] = parentID
		nextDepth, ownID = emitDepth+1, id
		if isTab {
			if w.tabCount == nil {
				w.tabCount, w.tabSets = map[int]int{}, map[int]int{}
			}
			w.tabCount[parentID]++
			w.tabSets[parentID] = max(w.tabSets[parentID], int(p.sizeOfSet))
		}
	}
	if isTab && (offscreen || !hasFrame) {
		return // what is in a tab out of sight (its close button) is out of sight too
	}
	wasMenu, wasBar := w.inMenu, w.inMenuBar
	if p.controlType == ctMenu {
		w.inMenu = true
	}
	w.inMenuBar = p.controlType == ctMenuBar
	ownLabel := parentLabel
	if emit {
		ownLabel = label
		if ownLabel == "" {
			ownLabel = valueText
		}
	}
	for _, child := range cachedChildren(el) {
		if w.truncated {
			child.release()
			continue
		}
		cc := childClip
		if w.inMenu {
			cc = infinite
		}
		w.visit(child, depth+1, nextDepth, cc, ownLabel, ownID)
	}
	// Tabs an app keeps unmade until shown still count in the set each tab tells of: the
	// listing says how many it leaves out.
	if ownIdx >= 0 && !w.truncated && w.tabSets[ownID] > w.tabCount[ownID] {
		w.nodes[ownIdx].Unlisted = w.tabSets[ownID] - w.tabCount[ownID]
	}
	w.inMenu, w.inMenuBar = wasMenu, wasBar
}

func roleOf(p uiaProps, inMenuBar bool) string {
	role := controlRoles[p.controlType]
	switch {
	case role == "":
		role = "AXGroup"
	case p.controlType == ctMenuItem && inMenuBar:
		role = "AXMenuBarItem"
	case p.controlType == ctComboBox && !p.valuePat:
		role = "AXPopUpButton" // a drop-down list without a text field
	case p.controlType == ctPane && p.scroll:
		role = "AXScrollArea"
	case p.controlType == ctDocument && (p.framework == "Chrome" || p.framework == "Gecko"): // Firefox
		role = "AXWebArea"
	case p.controlType == ctButton && p.toggle:
		role = "AXCheckBox" // a toggle button or switch, read as on or off
	}
	return role
}

const explorerText = "UIProperty"

// valueOf is what a control holds, nil when it does not tell.
func valueOf(p uiaProps, role string, textInput bool) any {
	switch {
	case p.toggle:
		return int(p.toggleState)
	case p.rangeValue && p.hasRange && !textInput:
		return p.rangeNow
	case p.selectable && role == "AXRadioButton": // without the pattern nobody knows
		if p.selected {
			return 1
		}
		return 0
	case p.valuePat || textInput && p.value != "":
		return plainText(p.value, p.class)
	}
	return nil
}

func isTextInput(p uiaProps, role string) bool {
	switch p.controlType {
	case ctEdit:
		// File Explorer shows a file's name, date and size so; the name is renamed in a field of
		// its own (Windows 11 23H2, 2026-12-14).
		return !p.readOnly && p.class != explorerText
	case ctDocument, ctComboBox:
		return !pageList(p) && (p.valuePat || p.text) && !p.readOnly && role != "AXWebArea" && role != "AXPopUpButton"
	}
	return false
}

// pageList reports a page's combo box without a text field: its <select>, which names itself
// the owner of a menu, or a list the page made itself. Both show a value as if it could be
// written (Chrome on Windows 11, 2026-12-12).
func pageList(p uiaProps) bool {
	return p.controlType == ctComboBox && p.framework == "Chrome" && !p.text
}

// idFor gives an element its id: the one it had when it was listed before.
func (r *axRegistry) idFor(key string, el *comObject, keep map[int]*comObject) int {
	id, ok := 0, false
	if key != "" {
		id, ok = r.ids[key]
	}
	if !ok {
		id = int(r.next.Add(1))
		if key != "" {
			r.ids[key] = id
		}
	}
	if prev := keep[id]; prev != nil && prev != el {
		prev.release()
	}
	keep[id] = el
	return id
}

// AXSnapshot walks a window's elements, plus the menus and pop-ups it has open. A scope
// (element id) limits the walk to that element's subtree; maxDepth > 0 gives an overview
// whose deepest nodes count what was left out.
func AXSnapshot(pid int, wid uint32, maxNodes, scope, maxDepth int) (*Snapshot, error) {
	if Quiet(pid) {
		return nil, ErrQuiet
	}
	h, err := windowFor(pid, wid)
	if err != nil {
		return nil, err
	}
	c, err := automation()
	if err != nil {
		return nil, err
	}
	hidden := showPages(h) // until now: its page may be empty yet
	reg := windowRegistry(pid, wid)
	reg.mu.Lock()
	defer reg.mu.Unlock()
	fr := h.frame()
	snap := &Snapshot{Title: h.title(), X: float64(fr.Left), Y: float64(fr.Top),
		W: float64(fr.Right - fr.Left), H: float64(fr.Bottom - fr.Top)}
	w := &walk{reg: reg, wid: wid, maxNodes: maxNodes, maxDepth: maxDepth,
		parents: map[int]int{}, keep: map[int]*comObject{}, windows: map[hwnd]bool{}, in: h}
	w.dx, w.dy = h.iconicShift()
	last := int(reg.next.Load())
	if scope > 0 {
		el, err := reg.element(scope)
		if err != nil {
			return nil, err
		}
		el.addRef()
		w.inWeb, w.in = reg.web[scope], reg.windowOf(scope, wid)
		cached, err := c.cache(el, c.subtree)
		el.release()
		if err != nil {
			return nil, err
		}
		w.visit(cached, 1, 0, infinite, "", 0)
		for id, el := range w.keep { // a scoped read adds to the registry
			if old := reg.elems[id]; old != nil && old != el {
				old.release()
			}
			reg.elems[id] = el
		}
		snap.Nodes, snap.Truncated = w.nodes, w.truncated || w.tooDeep
		return snap, nil
	}
	reg.parts = nil
	for _, win := range append([]hwnd{h}, popups(h)...) {
		if win != h && w.windows[win] {
			continue // UI Automation lists an owned dialog under its owner (UCU's own confirmation, 2026-12-12)
		}
		root, err := c.fromWindow(win)
		if err != nil {
			if win == h {
				return nil, err
			}
			continue
		}
		depth := 0
		if win != h {
			depth = 1 // a pop-up's own element is listed, as a menu hanging off the app is
		}
		w.in = win
		// A provider may build its tree only once asked: the daemon's confirmation banner
		// listed nothing at a first read that had a root element, and six elements 0.3 s
		// later; File Explorer's context menu was open in two pop-ups, and the click's
		// result listed none of its items (2026-12-12). A pop-up lists its own element too.
		// A minimized store app is suspended, and its frame stays empty.
		// Chromium lists its own buttons at once and the page a moment later: it makes that
		// tree only once somebody reads the window (Chrome 158: within a second, 2026-12-12).
		first, before, visited := !reg.read[win] && !win.iconic(), len(w.nodes), w.visited
		wasTrunc, wasDeep := w.truncated, w.tooDeep
		page := win == h && maxDepth == 0 && (hidden || first && win.chromium() && win.owner() == 0)
		limit := 1500 * time.Millisecond
		if page {
			limit = 2 * time.Second
		}
		for deadline := time.Now().Add(limit); ; {
			var cached *comObject
			if cached, err = c.cache(root, c.subtree); err != nil {
				break
			}
			w.visit(cached, depth, 0, infinite, "", 0)
			came := !first || len(w.nodes) > before+depth
			if came && page {
				came = HasPage(w.nodes[before:])
			}
			if came || time.Now().After(deadline) {
				break
			}
			w.drop(before)
			w.visited, w.truncated, w.tooDeep = visited, wasTrunc, wasDeep
			time.Sleep(150 * time.Millisecond)
		}
		reg.read[win] = true
		root.release()
		if err != nil && win == h {
			return nil, err
		}
	}
	w.renumber(renumbered(reg.nodes, w.nodes, last))
	reg.parts = gridParts(w.nodes)
	for i := range w.nodes {
		w.nodes[i].Role = reg.roleFor(w.nodes[i].ID, w.nodes[i].Role)
	}
	for id, el := range reg.elems {
		if w.keep[id] != el {
			el.release()
		}
	}
	reg.elems, reg.nodes, reg.paren = w.keep, w.nodes, w.parents
	snap.Nodes, snap.Truncated = w.nodes, w.truncated || w.tooDeep
	return snap, nil
}

// popups are the visible windows the window owns, such as drop-down lists, the dialogs a
// helper process shows for it (Chrome's folder chooser belongs to one of its utility
// processes), and the pop-ups its thread shows unowned, such as menus: Windows 11's
// File Explorer opens its context menu in such windows (2026-12-12).
func popups(owner hwnd) []hwnd {
	self := os.Getpid()
	_, tid := owner.pidTID()
	var out []hwnd
	for _, h := range enumWindows() {
		if h == owner || !h.visible() || h.cloaked() || h.pid() == self {
			continue
		}
		if h.owner() == owner || tid != 0 && popupOf(h, tid) {
			out = append(out, h)
		}
	}
	return out
}

// AwaitPopup notes what pop-ups a window has, and the function it returns waits for a new
// one: File Explorer shows its context menu about 2 s after the first right click, and the
// click's result came back without it (2026-12-12).
func AwaitPopup(wid uint32) (wait func()) {
	had := popups(hwnd(wid))
	return func() {
		for deadline := time.Now().Add(2500 * time.Millisecond); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			for _, h := range popups(hwnd(wid)) {
				if !slices.Contains(had, h) {
					return
				}
			}
		}
	}
}

// popupOf reports whether a window is a pop-up of the thread tid, not one of its windows.
func popupOf(h hwnd, tid uint32) bool {
	if _, t := h.pidTID(); t != tid || h.style()&wsPopup == 0 || appWindow(h) {
		return false
	}
	r := h.rect()
	return r.Right > r.Left && r.Bottom > r.Top
}

// AXInfo re-reads an element from the window's registry.
func AXInfo(pid int, wid uint32, id int) (*Node, error) {
	if Quiet(pid) {
		return nil, ErrQuiet
	}
	c, err := automation()
	if err != nil {
		return nil, err
	}
	reg := windowRegistry(pid, wid)
	reg.mu.Lock()
	defer reg.mu.Unlock()
	el, err := reg.element(id)
	if err != nil {
		return nil, err
	}
	cached, err := c.cache(el, c.element)
	if err != nil {
		return nil, err
	}
	defer cached.release()
	p := readProps(cached)
	if known := reg.ids[p.key]; p.key != "" && known != id && (known != 0 || !reg.listedAs(id, p)) {
		return nil, fmt.Errorf("element %d is no longer there", id)
	}
	w := &walk{reg: reg, wid: wid, maxNodes: 1, inWeb: reg.web[id], in: reg.windowOf(id, wid), parents: map[int]int{}, keep: map[int]*comObject{}}
	if h, err := windowFor(pid, wid); err == nil {
		w.dx, w.dy = h.iconicShift()
	}
	cached.addRef()
	w.visit(cached, 1, 0, infinite, "", 0)
	for _, el := range w.keep {
		el.release() // the registry already holds this element
	}
	if len(w.nodes) == 0 {
		p.x, p.y = p.x+w.dx, p.y+w.dy
		role := roleOf(p, false)
		label := p.name
		if label == "" {
			label = p.help
		}
		textInput := isTextInput(p, role)
		n := w.buildNode(id, cached, p, role, label, valueOf(p, role, textInput), nil, 0, textInput)
		return &n, nil
	}
	n := w.nodes[0]
	n.ID = id
	return &n, nil
}

// buildNode constructs a Node from cached UI Automation properties, including password
// masking so both tree walks and single-element re-reads classify fields identically.
func (w *walk) buildNode(id int, el *comObject, p props, role, label string, value any, actions []string, depth int, textInput bool) Node {
	n := Node{
		ID: id, Role: w.reg.roleFor(id, role), Label: label, Value: value, X: p.x, Y: p.y, W: p.w, H: p.h,
		Actions: actions, Depth: depth, TextInput: textInput, Focused: p.focused,
		Selected: p.selected, Disabled: !p.enabled, Menu: w.inMenu, Window: uint32(w.in),
		Web: w.inWeb, Rich: w.inWeb && textInput && !p.validForm || role == "AXWebArea" && p.valuePat && !p.readOnly,
	}
	if role == "AXWindow" {
		n.Key = p.key
	}
	if p.password {
		n.Sub, n.Value = "AXSecureTextField", ""
	}
	if p.controlType == ctSpinner {
		n.Min, n.Max = p.rangeMin, p.rangeMax
	}
	if w.inWeb && textInput {
		n.Classes = p.class
	}
	if el != nil {
		n.Choice = w.inWeb && pageList(p) && strings.Contains(currentText(el, propAriaProperties), "haspopup=menu")
	}
	return n
}

// AXWebURL returns the address of the page an element is in, or "" outside web content: the
// value of the nearest document above it, read now.
func AXWebURL(pid int, wid uint32, id int) string {
	el, _, err := listedElement(pid, wid, id)
	if err != nil {
		return ""
	}
	defer func() { el.release() }()
	c, err := automation()
	if err != nil {
		return ""
	}
	var walker *comObject
	if failed(c.obj.call(uiaGetControlViewWalker, uintptr(unsafe.Pointer(&walker)))) || walker == nil {
		return ""
	}
	defer walker.release()
	for range 60 {
		cached, err := c.cache(el, c.element)
		if err != nil {
			return ""
		}
		p := readProps(cached)
		cached.release()
		if roleOf(p, false) == "AXWebArea" {
			return p.value
		}
		var parent *comObject
		if failed(walker.call(3, uintptr(unsafe.Pointer(el)), uintptr(unsafe.Pointer(&parent)))) || parent == nil { // GetParentElement
			return ""
		}
		el.release()
		el = parent
	}
	return ""
}

// AXWithin is whether an element is below another, or is it, in the app's tree.
func AXWithin(pid int, wid uint32, inner, outer int) bool {
	el, _, err := listedElement(pid, wid, inner)
	if err != nil {
		return false
	}
	defer func() { el.release() }()
	box, _, err := listedElement(pid, wid, outer)
	if err != nil {
		return false
	}
	defer box.release()
	c, err := automation()
	if err != nil {
		return false
	}
	var walker *comObject
	if failed(c.obj.call(uiaGetControlViewWalker, uintptr(unsafe.Pointer(&walker)))) || walker == nil {
		return false
	}
	defer walker.release()
	for range 60 {
		var same int32
		if !failed(c.obj.call(3, uintptr(unsafe.Pointer(el)), uintptr(unsafe.Pointer(box)), uintptr(unsafe.Pointer(&same)))) && same != 0 { // CompareElements
			return true
		}
		var parent *comObject
		if failed(walker.call(3, uintptr(unsafe.Pointer(el)), uintptr(unsafe.Pointer(&parent)))) || parent == nil { // GetParentElement
			return false
		}
		el.release()
		el = parent
	}
	return false
}

// AXWindowPresent reports whether the window is still there.
func AXWindowPresent(pid int, wid uint32) bool {
	_, err := windowFor(pid, wid)
	return err == nil
}

// AXFocusedWindow is the window the app has its focus in, or 0.
func AXFocusedWindow(pid int) uint32 {
	for _, h := range appWindows(pid) {
		if _, tid := h.pidTID(); tid != 0 {
			if gi, ok := threadInfo(tid); ok && gi.hwndActive != 0 {
				return uint32(gi.hwndActive.root())
			}
		}
		return uint32(h) // the app's front window
	}
	return 0
}

// deepestAt is the listed element at a point that lies deepest in the tree, or 0.
func (r *axRegistry) deepestAt(x, y float64) int {
	best, bestDepth, bestArea := 0, -1, 0.0
	for _, n := range r.nodes {
		if x < n.X || y < n.Y || x >= n.X+n.W || y >= n.Y+n.H {
			continue
		}
		area := n.W * n.H
		if n.Depth > bestDepth || n.Depth == bestDepth && area < bestArea {
			best, bestDepth, bestArea = n.ID, n.Depth, area
		}
	}
	return best
}

func (r *axRegistry) related(a, b int) bool {
	for id := a; id != 0; id = r.paren[id] {
		if id == b {
			return true
		}
	}
	for id := b; id != 0; id = r.paren[id] {
		if id == a {
			return true
		}
	}
	return false
}

// AXRowWords is what the row or list item an element is in says now, text by text, or nil
// outside one.
func AXRowWords(pid int, wid uint32, id int) []string {
	reg := windowRegistry(pid, wid)
	reg.mu.Lock()
	roles := make(map[int]string, len(reg.nodes))
	for _, n := range reg.nodes {
		roles[n.ID] = n.Role
	}
	row := 0
	for at := id; at != 0; at = reg.paren[at] {
		if roles[at] == "AXRow" || roles[at] == ItemRole && row == 0 { // a grid's cells have that role too
			row = at
		}
	}
	el := reg.elems[row]
	if row == 0 || el == nil {
		reg.mu.Unlock()
		return nil
	}
	el.addRef()
	reg.mu.Unlock()
	defer el.release()
	words := []string{}
	c, err := automation()
	if err != nil {
		return words
	}
	// In one request: text by text a click on a list took 40 to 50 ms longer (Windows 11,
	// 2026-12-14).
	cached, err := c.cache(el, c.subtree)
	if err != nil {
		return words
	}
	parts := 0
	var read func(el *comObject)
	read = func(el *comObject) {
		defer el.release()
		if parts++; parts > 8 {
			return
		}
		p := readProps(el)
		role := roleOf(p, false)
		if v, ok := valueOf(p, role, isTextInput(p, role)).(string); ok && v != "" && !p.password {
			words = append(words, v)
		} else if p.name != "" {
			words = append(words, p.name)
		}
		for _, child := range cachedChildren(el) {
			read(child)
		}
	}
	read(cached)
	return words
}

// AXHits reports what lies at a screen point by the window's last listing: 1 the element,
// a part of it or its container; 0 something else; -1 nothing is known.
func AXHits(pid int, wid uint32, id int, x, y float64) int {
	reg := windowRegistry(pid, wid)
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if len(reg.nodes) == 0 {
		return -1
	}
	at := reg.deepestAt(x, y)
	switch {
	case at == 0:
		return -1
	case reg.related(at, id):
		return 1
	}
	return 0
}

// AXHit returns the element at a screen point, promoted to the nearest one that can be
// pressed, from a fresh read of the window.
func AXHit(pid int, wid uint32, x, y float64) (*Node, error) {
	if _, err := AXSnapshot(pid, wid, 2000, 0, 0); err != nil {
		return nil, err
	}
	reg := windowRegistry(pid, wid)
	reg.mu.Lock()
	defer reg.mu.Unlock()
	at := reg.deepestAt(x, y)
	if at == 0 {
		return nil, fmt.Errorf("no element at %.0f,%.0f", x, y)
	}
	byID := map[int]Node{}
	for _, n := range reg.nodes {
		byID[n.ID] = n
	}
	for id := at; id != 0; id = reg.paren[id] {
		if len(byID[id].Actions) > 0 {
			n := byID[id]
			return &n, nil
		}
	}
	n := byID[at]
	return &n, nil
}

// AXFocused returns the element with keyboard focus in the window, or nil. The pages of a
// Chromium window each name a focused element all the time, itself when there is none, but
// its address field only while it has the keyboard: what was typed after Ctrl+L seemed to
// go to the page of the list under that field (2026-12-12). A dialog over the window is
// listed with it, but has a focus of its own.
func AXFocused(pid int, wid uint32) *Node {
	snap, err := AXSnapshot(pid, wid, 2000, 0, 0)
	if err != nil {
		return nil
	}
	browser := hwnd(wid).chromium()
	var found *Node
	for i := range snap.Nodes { // the deepest one comes last
		n := &snap.Nodes[i]
		if in := hwnd(n.Window); n.Window != wid && in.captioned() {
			continue
		}
		switch {
		case !n.Focused || browser && found != nil && n.Role == "AXWebArea" && !n.Rich:
		case browser && n.TextInput && !n.Web:
			return n
		default:
			found = n
		}
	}
	return found
}

// AXKeysTo: keys are posted to the window they are for (KeysFor), wherever the app has its
// focus.
func AXKeysTo(pid int, wid uint32, change bool) uint32 { return 0 }

// StandsAlone: see AXKeysTo.
func StandsAlone(pid int, wid uint32) bool { return false }

// BelongsTo: PointIn has looked at the window already.
func BelongsTo(pid int, wid, other uint32) bool { return true }

// AXSuggestionOf tells whether an element a page names as its focused one is a suggestion
// shown for a text field, which keeps the keys: 1 when it is, 0 when it is none, and -1 when
// it is in a list the page does not tie to the field. Chromium names the option
// aria-activedescendant points at, and the list it is in as what the field controls.
func AXSuggestionOf(pid int, wid uint32, at, field int) int {
	option, err := AXInfo(pid, wid, at)
	if err != nil {
		return 0
	}
	input, _, err := listedElement(pid, wid, field)
	if err != nil {
		return 0
	}
	defer input.release()
	c, err := automation()
	if err != nil {
		return 0
	}
	var lists *comObject
	if hr := input.call(elGetCurrentControllerFor, uintptr(unsafe.Pointer(&lists))); !failed(hr) && lists != nil {
		defer lists.release()
		x, y := option.X+option.W/2, option.Y+option.H/2
		all := elements(lists)
		for i, el := range all {
			if cached, err := c.cache(el, c.element); err == nil {
				if p := readProps(cached); x >= p.x && x <= p.x+p.w && y >= p.y && y <= p.y+p.h {
					cached.release()
					for _, rest := range all[i:] {
						rest.release()
					}
					return 1
				}
				cached.release()
			}
			el.release()
		}
	}
	if option.Role == controlRoles[ctListItem] {
		return -1
	}
	return 0
}

// AXItemOf is what a click on an element is for: the file, for its name in File Explorer. The
// focus given to the name selected nothing, and Return then opened another folder
// (2026-12-14).
func AXItemOf(pid int, wid uint32, n *Node) *Node {
	if n.Role != controlRoles[ctEdit] || n.TextInput || n.Web || hwnd(wid).class() != "CabinetWClass" {
		return n
	}
	reg := windowRegistry(pid, wid)
	reg.mu.Lock()
	up := reg.paren[n.ID]
	reg.mu.Unlock()
	if item, err := AXInfo(pid, wid, up); up != 0 && err == nil && item.Role == ItemRole {
		return item
	}
	return n
}

// AXForeign: no other process draws elements into a window on Windows that UCU knows of.
func AXForeign(pid int, wid uint32, id int) bool { return false }

func AXSelectRow(pid int, wid uint32, id int) error { return errUnsupported("selecting a row") }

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

func AXForeignCancel(pid int, wid uint32) int { return 0 }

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
	return shielded(h, func() error {
		if err := t.check(); err != nil {
			return err
		}
		return focus(el)
	})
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

// AXForget drops the element registry of a window.
func AXForget(pid int, wid uint32) {
	registriesMu.Lock()
	r := registries[[2]int{pid, int(wid)}]
	delete(registries, [2]int{pid, int(wid)})
	registriesMu.Unlock()
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, el := range r.elems {
		el.release()
	}
	r.elems = map[int]*comObject{}
}

func errUnsupported(what string) error {
	return fmt.Errorf("%s is not available on Windows yet", what)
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
