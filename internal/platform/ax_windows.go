package platform

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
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
	emittedWin         map[hwnd]bool // child HWNDs that emitted at least one node
	activeTab          hwnd          // active ShellTabWindowClass for CabinetWClass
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
	if p.class == explorerTabClass {
		active := w.activeTab
		if active == 0 {
			active = activeExplorerTab(hwnd(w.wid))
		}
		if p.window != active {
			return
		}
	}
	p.x, p.y = p.x+w.dx, p.y+w.dy
	if w.windows != nil && p.window != 0 {
		w.windows[p.window] = true
		was := w.in
		w.in = p.window.root()
		defer func() { w.in = was }()
	}
	beforeNodes := len(w.nodes)
	if w.emittedWin != nil && p.window != 0 {
		win := p.window
		defer func() {
			if len(w.nodes) > beforeNodes {
				w.emittedWin[win] = true
			}
		}()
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
	// Scrollable lists/tables/trees clip wide rows visually to their viewport: in File
	// Explorer with the Details pane open, a Details-view row extends horizontally under the
	// Details pane, pushing its unclipped midpoint onto the pane (2026-12-18).
	if hasFrame && (role == "AXScrollArea" || role == "AXWebArea" || p.scroll && (role == "AXList" || role == "AXTable" || role == "AXOutline")) {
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
		np := p
		if hasFrame && clip != infinite && !isTab && !w.inMenu && role != "AXSlider" {
			if vis := f.intersect(clip); vis.w > 0 && vis.h > 0 {
				np.x, np.y, np.w, np.h = vis.x, vis.y, vis.w, vis.h
			}
		}
		n := w.buildNode(id, el, np, role, label, value, actions, emitDepth, textInput)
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
	var activeTab hwnd
	if h.class() == "CabinetWClass" {
		activeTab = activeExplorerTab(h)
	}
	w := &walk{reg: reg, wid: wid, maxNodes: maxNodes, maxDepth: maxDepth,
		parents: map[int]int{}, keep: map[int]*comObject{}, windows: map[hwnd]bool{},
		emittedWin: map[hwnd]bool{}, activeTab: activeTab, in: h}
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
		// After Ctrl+L opens Windows 11 File Explorer's WinUI address bar, BuildUpdatedCache
		// on CabinetWClass can omit ShellTabWindowClass and DesktopChildSiteBridge subtrees
		// without returning an error (Windows 11 23H2, 2026-12-18). Read any missing subwindow
		// directly from its own HWND.
		if win == h && h.class() == "CabinetWClass" {
			for _, sub := range explorerMissingSubwindows(h, activeTab, w.emittedWin) {
				if subRoot, subErr := c.fromWindow(sub); subErr == nil {
					if cached, cacheErr := c.cache(subRoot, c.subtree); cacheErr == nil {
						w.in = h
						w.visit(cached, 0, 0, infinite, "", 0)
					}
					subRoot.release()
				}
			}
		}
	}
	w.renumber(renumbered(reg.nodes, w.nodes, last))
	reg.parts = gridParts(w.nodes)
	for i := range w.nodes {
		w.nodes[i].Role = reg.roleFor(w.nodes[i].ID, w.nodes[i].Role)
	}
	appendUnownedTooltips(h, w)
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
func (w *walk) buildNode(id int, el *comObject, p uiaProps, role, label string, value any, actions []string, depth int, textInput bool) Node {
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
	urls := AXWebURLs(pid, wid, id)
	if len(urls) == 0 {
		return ""
	}
	return urls[0]
}

// AXWebURLs returns every web page address along an element's ancestor chain (innermost to
// outermost), deduplicated.
func AXWebURLs(pid int, wid uint32, id int) []string {
	el, _, err := listedElement(pid, wid, id)
	if err != nil {
		return nil
	}
	defer func() { el.release() }()
	c, err := automation()
	if err != nil {
		return nil
	}
	var walker *comObject
	if failed(c.obj.call(uiaGetControlViewWalker, uintptr(unsafe.Pointer(&walker)))) || walker == nil {
		return nil
	}
	defer walker.release()
	var urls []string
	for range 60 {
		cached, err := c.cache(el, c.element)
		if err != nil {
			break
		}
		p := readProps(cached)
		cached.release()
		if roleOf(p, false) == "AXWebArea" && p.value != "" && !slices.Contains(urls, p.value) {
			urls = append(urls, p.value)
		}
		var parent *comObject
		if failed(walker.call(3, uintptr(unsafe.Pointer(el)), uintptr(unsafe.Pointer(&parent)))) || parent == nil { // GetParentElement
			break
		}
		el.release()
		el = parent
	}
	return urls
}

// DesktopElementOwner returns the pid owning a registered desktop control (pid 0 / wid 0), or 0.
func DesktopElementOwner(id int) int {
	el, _, err := listedElement(0, 0, id)
	if err != nil {
		return 0
	}
	defer el.release()
	v := currentProp(el, propProcessID)
	defer v.clear()
	return int(v.i4())
}

// DesktopHit returns a concrete desktop item (desktop icon, taskbar item, or shell overlay item)
// at a global point, or nil on bare desktop background or inside an ordinary app window.
func DesktopHit(x, y float64) *Node {
	h := windowAtPoint(point{int32(x), int32(y)}).root()
	if h == 0 {
		return nil
	}
	cls := h.class()
	isShell := cls == "Progman" || cls == "WorkerW" || cls == "Shell_TrayWnd" || cls == "Shell_SecondaryTrayWnd" ||
		(strings.Contains(cls, "Overflow") && isExplorer(h.pid())) ||
		(cls == coreWindow && IsDesktopShell(h.pid()))
	if !isShell {
		return nil
	}
	c, err := automation()
	if err != nil {
		return nil
	}
	root, err := c.fromWindow(h)
	if err != nil {
		return nil
	}
	cached, err := c.cache(root, c.subtree)
	root.release()
	if err != nil {
		return nil
	}
	defer cached.release()
	return deepestDesktopHit(cached, x, y, 0)
}

func deepestDesktopHit(el *comObject, x, y float64, depth int) *Node {
	if depth > 20 {
		return nil
	}
	p := readProps(el)
	if p.offscreen || p.w <= 0 || p.h <= 0 || x < p.x || y < p.y || x >= p.x+p.w || y >= p.y+p.h {
		return nil
	}
	children := cachedChildren(el)
	defer func() {
		for _, ch := range children {
			ch.release()
		}
	}()
	for i := len(children) - 1; i >= 0; i-- {
		if got := deepestDesktopHit(children[i], x, y, depth+1); got != nil {
			return got
		}
	}
	role := roleOf(p, false)
	if role == "AXWindow" || role == "AXGroup" || role == "AXList" || role == "AXScrollArea" || role == "AXTable" || role == "AXToolbar" {
		return nil
	}
	label := p.name
	if label == "" {
		label = p.help
	}
	if label == "" {
		return nil
	}
	return &Node{Role: role, Label: label, X: p.x, Y: p.y, W: p.w, H: p.h}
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

// AXWindowEdited, AXUnfocus, AXSelectWholeText, AXCollapseCaret, AXHover and AXUnhover
// are macOS-specific helpers; Windows uses UI Automation and real-pointer hover.
func AXWindowEdited(pid int, wid uint32) (edited, known bool) { return false, false }
func AXWindowHasDocumentUI(pid int, wid uint32) bool          { return false }
func AXUnfocus(pid int, wid uint32, id int) bool              { return false }
func AXElementFocused(pid int, wid uint32, id int) (bool, bool) {
	return false, false
}
func AXSelectWholeText(pid int, wid uint32, id int) (int, bool) {
	return 0, false
}
func AXTextSelection(pid int, wid uint32, id int) (int, int, bool) { return 0, 0, false }
func AXCollapseCaret(pid int, wid uint32, id int) bool             { return false }
func AXHover(pid int, wid uint32, id int) (int, bool, error) { return 0, false, nil }
func AXUnhover(pid int, wid uint32)                          {}
func PopupHostWindow(pid int, wid uint32) uint32             { return 0 }
func WindowRectCovered(pid int, wid uint32, x, y, w, h float64) bool {
	return false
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

func AXForeignCancel(pid int, wid uint32) int { return 0 }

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
